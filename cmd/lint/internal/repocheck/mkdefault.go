package repocheck

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/kachick/dotfiles/cmd/lint/internal/fileutils"
)

const allowUnusedMkDefaultMarker = "repocheck: allow-unused-mkdefault"

var allowUnusedMkDefaultRe = regexp.MustCompile(`#\s*repocheck:\s*allow-unused-mkdefault\b(.*)$`)

type mkDefaultSite struct {
	File        string   `json:"file"`
	Scope       string   `json:"scope"`
	Path        []string `json:"path"`
	Line        int      `json:"line"`
	Allowed     bool     `json:"-"`
	AllowLine   int      `json:"-"`
	AllowReason string   `json:"-"`
}

func (s mkDefaultSite) key() string {
	return fmt.Sprintf("%s:%d:%s", s.File, s.Line, strings.Join(s.Path, "."))
}

// CheckMkDefaultAllows validates `repocheck: allow-unused-mkdefault` annotations
// without evaluating Nix expressions, so `task lint` stays fast.
func CheckMkDefaultAllows(root string) error {
	_, errs, err := collectMkDefaultSites(root)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	return errors.Join(errs...)
}

// CheckMkDefaultUsage verifies that every `lib.mkDefault` in nixos/ and
// home-manager/ (excluding generated hardware-configuration.nix) is actually
// overridden in at least one flake configuration, unless explicitly opted out
// with `# repocheck: allow-unused-mkdefault: <reason>` (for example, options
// meant to be overridden by external private host repositories).
func CheckMkDefaultUsage(root string) error {
	sites, allowErrs, err := collectMkDefaultSites(root)
	if err != nil {
		return errors.Join(append(allowErrs, err)...)
	}
	if len(sites) == 0 {
		return errors.Join(allowErrs...)
	}

	overridden, evalErr := evaluateMkDefaultOverrides(root, sites)
	if evalErr != nil {
		return errors.Join(append(allowErrs, evalErr)...)
	}

	errs := append([]error(nil), allowErrs...)
	errs = append(errs, validateMkDefaultOverrides(sites, overridden)...)
	return errors.Join(errs...)
}

func validateMkDefaultOverrides(sites []mkDefaultSite, overridden map[string]bool) []error {
	var errs []error
	for _, site := range sites {
		isOverridden := overridden[site.key()]
		optPath := strings.Join(site.Path, ".")
		switch {
		case !isOverridden && !site.Allowed:
			errs = append(errs, fmt.Errorf(
				"%s:%d: unused lib.mkDefault on %s (not overridden by any configuration; drop mkDefault or add `# %s: <reason>`)",
				site.File, site.Line, optPath, allowUnusedMkDefaultMarker,
			))
		case isOverridden && site.Allowed:
			errs = append(errs, fmt.Errorf(
				"%s:%d: stale `# %s` on %s (now overridden by a configuration; remove the allow comment)",
				site.File, site.AllowLine, allowUnusedMkDefaultMarker, optPath,
			))
		}
	}
	return errs
}

func collectMkDefaultSites(root string) ([]mkDefaultSite, []error, error) {
	walker, err := fileutils.GetWalkerIn(root)
	if err != nil {
		return nil, nil, fmt.Errorf("walking %s: %w", root, err)
	}

	var (
		sites []mkDefaultSite
		errs  []error
	)

	for _, fullPath := range walker.GetAllNix() {
		rel, err := filepath.Rel(root, fullPath)
		if err != nil {
			rel = fullPath
		}
		slashRel := filepath.ToSlash(rel)

		scope, ok := mkDefaultScopeForFile(slashRel)
		if !ok {
			continue
		}

		src, err := os.ReadFile(fullPath)
		if err != nil {
			errs = append(errs, fmt.Errorf("reading %s: %w", slashRel, err))
			continue
		}

		// Skip `iets parse` when the file mentions neither mkDefault nor the allow marker.
		if !bytes.Contains(src, []byte("mkDefault")) && !bytes.Contains(src, []byte(allowUnusedMkDefaultMarker)) {
			continue
		}

		ast, err := parseNixFile(fullPath)
		if err != nil {
			errs = append(errs, err)
			continue
		}

		fileSites := extractMkDefaultSites(ast, src, slashRel, scope)
		fileErrs := attachAllowComments(src, slashRel, fileSites)
		sites = append(sites, fileSites...)
		errs = append(errs, fileErrs...)
	}

	return sites, errs, nil
}

func mkDefaultScopeForFile(slashRel string) (string, bool) {
	if filepath.Base(slashRel) == "hardware-configuration.nix" {
		return "", false
	}
	switch {
	case strings.HasPrefix(slashRel, "nixos/"):
		return "nixos", true
	case strings.HasPrefix(slashRel, "home-manager/"):
		return "hm", true
	default:
		return "", false
	}
}

func extractMkDefaultSites(root *nixNode, src []byte, slashRel, scope string) []mkDefaultSite {
	var sites []mkDefaultSite
	walkModuleBody(root, nil, false, src, slashRel, scope, &sites)
	return sites
}

func walkModuleBody(node *nixNode, prefix []string, topLevelAttrs bool, src []byte, slashRel, scope string, out *[]mkDefaultSite) {
	if node == nil {
		return
	}

	switch node.Kind {
	case "lambda", "let", "with", "assert":
		walkModuleBody(node.Body, prefix, len(prefix) == 0, src, slashRel, scope, out)
	case "paren":
		walkModuleBody(node.Expr, prefix, topLevelAttrs, src, slashRel, scope, out)
	case "if":
		walkModuleBody(node.Then, prefix, topLevelAttrs, src, slashRel, scope, out)
		walkModuleBody(node.Else, prefix, topLevelAttrs, src, slashRel, scope, out)
	case "apply":
		if isMkDefaultCall(node) {
			if len(prefix) > 0 {
				*out = append(*out, mkDefaultSite{
					File:  slashRel,
					Scope: scope,
					Path:  slices.Clone(prefix),
					Line:  lineNumberAtOffset(src, node.Start),
				})
			}
			return
		}
		if name, ok := appliedFuncName(node.Func); ok {
			switch name {
			case "mkIf":
				if len(node.Args) >= 2 {
					walkModuleBody(node.Args[1], prefix, topLevelAttrs, src, slashRel, scope, out)
				}
			case "mkMerge":
				if len(node.Args) >= 1 && node.Args[0] != nil && node.Args[0].Kind == "list" {
					for _, item := range node.Args[0].Items {
						walkModuleBody(item, prefix, topLevelAttrs, src, slashRel, scope, out)
					}
				}
			case "mkOrder", "mkOverride":
				if len(node.Args) >= 2 {
					walkModuleBody(node.Args[1], prefix, topLevelAttrs, src, slashRel, scope, out)
				}
			case "mkBefore", "mkAfter":
				if len(node.Args) >= 1 {
					walkModuleBody(node.Args[0], prefix, topLevelAttrs, src, slashRel, scope, out)
				}
			}
		}
	case "attrs":
		hasOptionsKey := false
		if topLevelAttrs && len(prefix) == 0 {
			for _, bind := range node.Binds {
				if bind == nil || bind.Kind != "bind" {
					continue
				}
				if segs, ok := staticAttrPath(bind.Path); ok && len(segs) >= 1 && segs[0] == "options" {
					hasOptionsKey = true
					break
				}
			}
		}

		for _, bind := range node.Binds {
			if bind == nil || bind.Kind != "bind" {
				continue
			}
			segs, ok := staticAttrPath(bind.Path)
			if !ok || len(segs) == 0 {
				continue
			}
			if topLevelAttrs && len(prefix) == 0 && (segs[0] == "imports" || segs[0] == "options" || segs[0] == "_module") {
				continue
			}
			// Strip the `config` wrapper in `{ options = ...; config = ...; }` modules.
			if hasOptionsKey && len(prefix) == 0 && segs[0] == "config" {
				walkModuleBody(bind.bindValue(), segs[1:], false, src, slashRel, scope, out)
				continue
			}

			nextPath := make([]string, 0, len(prefix)+len(segs))
			nextPath = append(nextPath, prefix...)
			nextPath = append(nextPath, segs...)
			walkModuleBody(bind.bindValue(), nextPath, false, src, slashRel, scope, out)
		}
	}
}

func isMkDefaultCall(node *nixNode) bool {
	if node == nil || node.Kind != "apply" || len(node.Args) == 0 {
		return false
	}
	name, ok := appliedFuncName(node.Func)
	return ok && name == "mkDefault"
}

func appliedFuncName(fn *nixNode) (string, bool) {
	if fn == nil {
		return "", false
	}
	switch fn.Kind {
	case "var":
		return fn.Name, fn.Name != ""
	case "select":
		segs, ok := staticAttrPath(fn.Path)
		if !ok || len(segs) == 0 {
			return "", false
		}
		return segs[len(segs)-1], true
	case "paren":
		return appliedFuncName(fn.Expr)
	default:
		return "", false
	}
}

type allowDirective struct {
	line   int
	reason string
	used   bool
}

func attachAllowComments(src []byte, slashRel string, sites []mkDefaultSite) []error {
	lines := strings.Split(string(src), "\n")
	var (
		errs       []error
		directives = make(map[int]*allowDirective)
	)

	for i, line := range lines {
		lineNum := i + 1
		m := allowUnusedMkDefaultRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		rest := strings.TrimSpace(m[1])
		reason, hasColon := strings.CutPrefix(rest, ":")
		reason = strings.TrimSpace(reason)
		if !hasColon || reason == "" {
			errs = append(errs, fmt.Errorf(
				"%s:%d: `# %s` requires a reason (`# %s: <reason>`)",
				slashRel, lineNum, allowUnusedMkDefaultMarker, allowUnusedMkDefaultMarker,
			))
			continue
		}
		directives[lineNum] = &allowDirective{
			line:   lineNum,
			reason: reason,
		}
	}

	for i := range sites {
		siteLine := sites[i].Line
		if d, ok := directives[siteLine]; ok {
			sites[i].Allowed = true
			sites[i].AllowLine = d.line
			sites[i].AllowReason = d.reason
			d.used = true
			continue
		}
		// Walk upward through contiguous comment lines directly above the mkDefault line.
		for ln := siteLine - 1; ln >= 1; ln-- {
			trimmed := strings.TrimSpace(lines[ln-1])
			if !strings.HasPrefix(trimmed, "#") {
				break
			}
			if d, ok := directives[ln]; ok {
				sites[i].Allowed = true
				sites[i].AllowLine = d.line
				sites[i].AllowReason = d.reason
				d.used = true
				break
			}
		}
	}

	var unusedLines []int
	for ln, d := range directives {
		if !d.used {
			unusedLines = append(unusedLines, ln)
		}
	}
	slices.Sort(unusedLines)
	for _, ln := range unusedLines {
		errs = append(errs, fmt.Errorf(
			"%s:%d: orphaned `# %s` (no mkDefault found on this line or immediately below)",
			slashRel, ln, allowUnusedMkDefaultMarker,
		))
	}

	return errs
}

func evaluateMkDefaultOverrides(root string, sites []mkDefaultSite) (map[string]bool, error) {
	expr := buildMkDefaultEvalExpr(sites)
	cmd := exec.Command(
		"iets",
		"eval",
		"--impure",
		"--json",
		"--lint", "all=off",
		"--expr", expr,
	)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "IETS_PROGRESS=false")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("evaluating mkDefault usage via iets eval: %w\n%s", err, msg)
		}
		return nil, fmt.Errorf("evaluating mkDefault usage via iets eval: %w", err)
	}

	var result map[string]bool
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		return nil, fmt.Errorf("decoding iets eval mkDefault result: %w", err)
	}
	return result, nil
}

const mkDefaultEvalHelpers = `  hasSuffix = suf: s:
    let
      slen = builtins.stringLength s;
      suflen = builtins.stringLength suf;
    in slen >= suflen && builtins.substring (slen - suflen) suflen s == suf;
  collectFiles = nodes:
    builtins.concatMap (n:
      if (n.disabled or false) then []
      else
        (if builtins.isString (n.file or null) then [ n.file ] else [])
        ++ collectFiles (n.imports or [])
    ) nodes;
  unwrapValue = v:
    if builtins.isAttrs v && (v._type or null) == "if" then
      if v.condition then unwrapValue v.content else { found = false; }
    else if builtins.isAttrs v && (v._type or null) == "override" then
      { found = true; prio = v.priority; value = v.content; }
    else
      { found = true; prio = 100; value = v; };
  lookupNested = val: rest: curPrio:
    let u = unwrapValue val; in
    if !u.found then null
    else
      let nextPrio = if u.prio != 100 then u.prio else curPrio; in
      if rest == [] then nextPrio
      else if builtins.isAttrs u.value && builtins.hasAttr (builtins.head rest) u.value then
        lookupNested u.value.${builtins.head rest} (builtins.tail rest) nextPrio
      else null;
  resolveOption = opts: path:
    let
      go = cur: rest:
        if builtins.isAttrs cur && (cur._type or null) == "option" then
          { found = true; opt = cur; inherit rest; }
        else if rest == [] || !(builtins.isAttrs cur) || !(builtins.hasAttr (builtins.head rest) cur) then
          { found = false; }
        else
          go cur.${builtins.head rest} (builtins.tail rest);
    in go opts path;
  defPrio = def: rest:
    if rest == [] then
      let u = unwrapValue def.value; in if u.found then u.prio else null
    else
      lookupNested def.value rest 100;
  isOverriddenIn = resolved:
    if resolved.rest == [] then
      (resolved.opt.highestPrio or 1000) < 1000
    else
      builtins.any (d:
        let p = defPrio d resolved.rest; in p != null && p < 1000
      ) (resolved.opt.definitionsWithLocations or []);
  # Use module graph instead of definitionsWithLocations to find configs importing a file:
  # nixpkgs drops lower-priority mkDefault entries from definitionsWithLocations once overridden.
  wrapConfig = c: {
    options = c.options;
    files = collectFiles (c.graph or []);
  };
  evalSites = nixosConfigs: allHm: sites:
    let
      wrappedNixos = map wrapConfig nixosConfigs;
      wrappedHm = map wrapConfig allHm;
      checkSite = site:
        let
          configs = if site.scope == "nixos" then wrappedNixos else wrappedHm;
          fileSuffix = "/" + site.file;
          relevant = builtins.filter (c: builtins.any (hasSuffix fileSuffix) c.files) configs;
          resolved = builtins.filter (r: r.found) (map (c: resolveOption c.options site.path) relevant);
        in builtins.any isOverriddenIn resolved;
    in builtins.listToAttrs (map (s: { name = s.key; value = checkSite s; }) sites);
`

func buildMkDefaultEvalExpr(sites []mkDefaultSite) string {
	var b strings.Builder
	b.WriteString("let\n")
	b.WriteString("  f = builtins.getFlake (toString ./.);\n")
	b.WriteString(mkDefaultEvalHelpers)
	b.WriteString(`  nixosConfigs = builtins.attrValues f.nixosConfigurations;
  hmStandalone = builtins.attrValues f.homeConfigurations;
  hmInNixos = builtins.concatMap (c:
    if builtins.hasAttr "home-manager" c.options then
      map (u: u.configuration) (builtins.attrValues (c.options.home-manager.users.valueMeta.attrs or {}))
    else []
  ) nixosConfigs;
  allHm = hmStandalone ++ hmInNixos;
  sites = [
`)
	for _, site := range sites {
		b.WriteString("    { key = ")
		b.WriteString(strconv.Quote(site.key()))
		b.WriteString("; file = ")
		b.WriteString(strconv.Quote(site.File))
		b.WriteString("; scope = ")
		b.WriteString(strconv.Quote(site.Scope))
		b.WriteString("; path = [ ")
		for _, seg := range site.Path {
			b.WriteString(strconv.Quote(seg))
			b.WriteByte(' ')
		}
		b.WriteString("]; }\n")
	}
	b.WriteString("  ];\n")
	b.WriteString("in evalSites nixosConfigs allHm sites\n")
	return b.String()
}
