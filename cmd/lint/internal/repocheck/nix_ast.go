package repocheck

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os/exec"
	"strings"
)

type nixParseOutput struct {
	File string   `json:"file"`
	Root *nixNode `json:"root"`
}

// nixNode matches the subset of `iets parse --json` node fields needed by
// repocheck. Unknown fields are ignored so future iets versions remain compatible.
type nixNode struct {
	Kind  string           `json:"kind"`
	Start int              `json:"start"`
	End   int              `json:"end"`
	Path  []jsontext.Value `json:"path"`
	// Value holds a child node on "bind" nodes, or a literal scalar on "int"/"float" nodes.
	Value   jsontext.Value   `json:"value"`
	Binds   []*nixNode       `json:"binds"`
	Parts   []jsontext.Value `json:"parts"`
	Body    *nixNode         `json:"body"`
	Func    *nixNode         `json:"func"`
	Args    []*nixNode       `json:"args"`
	Subject *nixNode         `json:"subject"`
	Name    string           `json:"name"`
	Then    *nixNode         `json:"then"`
	Else    *nixNode         `json:"else"`
	Items   []*nixNode       `json:"items"`
	Expr    *nixNode         `json:"expr"`
}

func (n *nixNode) bindValue() *nixNode {
	if n == nil || n.Value.Kind() != '{' {
		return nil
	}
	var child nixNode
	if err := json.Unmarshal(n.Value, &child); err != nil {
		return nil
	}
	return &child
}

type flakeInputURL struct {
	rawURL string
	quoted string
	line   int
}

func parseNixFile(path string) (*nixNode, error) {
	cmd := exec.Command("iets", "parse", "--json", path)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("running iets parse on %s: %w\n%s", path, err, msg)
		}
		return nil, fmt.Errorf("running iets parse on %s: %w", path, err)
	}

	var parsed nixParseOutput
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &parsed); err != nil {
		return nil, fmt.Errorf("decoding iets parse JSON for %s: %w", path, err)
	}
	if parsed.Root == nil {
		return nil, fmt.Errorf("iets parse returned empty root for %s", path)
	}
	return parsed.Root, nil
}

func extractFlakeInputURLs(root *nixNode, src []byte) []flakeInputURL {
	if root == nil || root.Kind != "attrs" {
		return nil
	}

	var urls []flakeInputURL
	for _, bind := range root.Binds {
		if bind == nil || bind.Kind != "bind" {
			continue
		}
		segs, ok := staticAttrPath(bind.Path)
		if !ok || len(segs) == 0 || segs[0] != "inputs" {
			continue
		}
		collectInputURLs(segs[1:], bind.bindValue(), src, &urls)
	}
	return urls
}

func collectInputURLs(relPath []string, val *nixNode, src []byte, out *[]flakeInputURL) {
	if val == nil {
		return
	}

	if len(relPath) >= 2 && relPath[len(relPath)-1] == "url" {
		if raw, ok := staticStringValue(val); ok {
			quoted := ""
			if val.Start >= 0 && val.End <= len(src) && val.Start <= val.End {
				quoted = string(src[val.Start:val.End])
			} else {
				quoted = fmt.Sprintf("%q", raw)
			}
			*out = append(*out, flakeInputURL{
				rawURL: raw,
				quoted: quoted,
				line:   lineNumberAtOffset(src, val.Start),
			})
		}
		return
	}

	if val.Kind != "attrs" {
		return
	}
	for _, bind := range val.Binds {
		if bind == nil || bind.Kind != "bind" {
			continue
		}
		segs, ok := staticAttrPath(bind.Path)
		if !ok || len(segs) == 0 {
			continue
		}
		nextPath := make([]string, 0, len(relPath)+len(segs))
		nextPath = append(nextPath, relPath...)
		nextPath = append(nextPath, segs...)
		collectInputURLs(nextPath, bind.bindValue(), src, out)
	}
}

func staticAttrPath(rawPath []jsontext.Value) ([]string, bool) {
	segs := make([]string, 0, len(rawPath))
	for _, elem := range rawPath {
		if elem.Kind() != '"' {
			return nil, false
		}
		var s string
		if err := json.Unmarshal(elem, &s); err != nil {
			return nil, false
		}
		segs = append(segs, s)
	}
	return segs, true
}

func staticStringValue(n *nixNode) (string, bool) {
	if n == nil || n.Kind != "string" {
		return "", false
	}
	var b strings.Builder
	for _, part := range n.Parts {
		if part.Kind() != '"' {
			return "", false
		}
		var s string
		if err := json.Unmarshal(part, &s); err != nil {
			return "", false
		}
		b.WriteString(s)
	}
	return b.String(), true
}

func lineNumberAtOffset(src []byte, offset int) int {
	if offset < 0 {
		offset = 0
	}
	if offset > len(src) {
		offset = len(src)
	}
	return 1 + bytes.Count(src[:offset], []byte("\n"))
}
