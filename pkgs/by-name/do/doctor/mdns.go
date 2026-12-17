package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
)

type mdnsEnv struct {
	cmdOutput func(name string, args ...string) ([]byte, error)
	runCmd    func(name string, args ...string) error
}

func defaultMDNSEnv() mdnsEnv {
	withCLocale := func(cmd *exec.Cmd) *exec.Cmd {
		// Force C locale so nmcli and resolvectl output stays stable for parsing.
		cmd.Env = append(os.Environ(), "LC_ALL=C")
		return cmd
	}
	return mdnsEnv{
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			cmd := withCLocale(exec.Command(name, args...))
			out, err := cmd.Output()
			if err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
					return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(exitErr.Stderr)))
				}
				return nil, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
			}
			return out, nil
		},
		runCmd: func(name string, args ...string) error {
			cmd := withCLocale(exec.Command(name, args...))
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg != "" {
					return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
				}
				return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
			}
			return nil
		},
	}
}

type nmConnection struct {
	Name   string
	UUID   string
	Type   string
	Device string
	Active bool
}

type resolvectlMDNS struct {
	Global string
	Links  map[string]string
}

func isLANConnectionType(connType string) bool {
	return connType == "802-11-wireless" || connType == "802-3-ethernet"
}

// splitTerseFields splits a single nmcli --terse --escape yes line into fields,
// unescaping `\:` and `\\` produced by nmcli.
func splitTerseFields(line string) []string {
	var fields []string
	var cur strings.Builder
	escaped := false
	for i := range len(line) {
		ch := line[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == ':' {
			fields = append(fields, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if escaped {
		cur.WriteByte('\\')
	}
	fields = append(fields, cur.String())
	return fields
}

func parseNMConnections(data []byte, active bool) ([]nmConnection, error) {
	var conns []nmConnection
	for rawLine := range strings.SplitSeq(string(data), "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" {
			continue
		}
		fields := splitTerseFields(line)
		if len(fields) != 4 {
			return nil, fmt.Errorf("unexpected nmcli output line %q: expected 4 fields, got %d", line, len(fields))
		}
		conns = append(conns, nmConnection{
			Name:   fields[0],
			UUID:   fields[1],
			Type:   fields[2],
			Device: fields[3],
			Active: active,
		})
	}
	return conns, nil
}

func parseResolvectlMDNS(data []byte) (resolvectlMDNS, error) {
	result := resolvectlMDNS{
		Links: make(map[string]string),
	}
	for rawLine := range strings.SplitSeq(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if val, ok := strings.CutPrefix(line, "Global:"); ok {
			result.Global = strings.TrimSpace(val)
			continue
		}
		if rest, ok := strings.CutPrefix(line, "Link "); ok {
			openIdx := strings.IndexByte(rest, '(')
			closeIdx := strings.Index(rest, "):")
			if openIdx < 0 || closeIdx < 0 || closeIdx <= openIdx+1 {
				return resolvectlMDNS{}, fmt.Errorf("unexpected resolvectl mdns line %q", line)
			}
			iface := rest[openIdx+1 : closeIdx]
			mode := strings.TrimSpace(rest[closeIdx+2:])
			result.Links[iface] = mode
		}
	}
	return result, nil
}

func formatNMCLIMDNS(raw string) string {
	val := strings.TrimSpace(raw)
	switch val {
	case "-1", "default", "":
		return "default (resolve)"
	case "0", "no":
		return "0 (no)"
	case "1", "resolve":
		return "1 (resolve)"
	case "2", "yes":
		return "2 (yes)"
	default:
		return val
	}
}

func isMDNSAllowedValue(raw string) bool {
	val := strings.TrimSpace(raw)
	return val == "2" || val == "yes"
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func printMDNSUsage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  doctor mdns
  doctor mdns allow [--connection <NAME|UUID>]
  doctor mdns deny [--connection <NAME|UUID>]

Commands:
  (none)  Show active LAN connections, mDNS state, and ready-to-run commands
  allow   Enable mDNS announcements (connection.mdns=2) for a trusted LAN profile
  deny    Reset a profile to resolve-only mode (connection.mdns=1)
`)
}

func runMDNS(args []string, stdout, stderr io.Writer, env mdnsEnv) error {
	if len(args) == 0 {
		return runMDNSStatus(stdout, env)
	}

	switch args[0] {
	case "--help":
		printMDNSUsage(stdout)
		return nil
	case "allow":
		return runMDNSSet(args[1:], true, stdout, stderr, env)
	case "deny":
		return runMDNSSet(args[1:], false, stdout, stderr, env)
	default:
		printMDNSUsage(stderr)
		return fmt.Errorf("unknown mdns subcommand %q", args[0])
	}
}

func runMDNSStatus(stdout io.Writer, env mdnsEnv) error {
	activeOut, err := env.cmdOutput("nmcli", "--terse", "--escape", "yes", "--fields", "NAME,UUID,TYPE,DEVICE", "connection", "show", "--active")
	if err != nil {
		return err
	}
	activeConns, err := parseNMConnections(activeOut, true)
	if err != nil {
		return err
	}

	resolvOut, err := env.cmdOutput("resolvectl", "mdns")
	if err != nil {
		return err
	}
	resolved, err := parseResolvectlMDNS(resolvOut)
	if err != nil {
		return err
	}

	globalMode := resolved.Global
	if globalMode == "" {
		globalMode = "unknown"
	}
	fmt.Fprintf(stdout, "systemd-resolved Global MulticastDNS: %s\n", globalMode)
	if globalMode != "yes" {
		fmt.Fprintln(stdout, "  Note: Global MulticastDNS is not 'yes'; per-connection announcements are capped by systemd-resolved.")
	}

	var lanConns []nmConnection
	for _, c := range activeConns {
		if isLANConnectionType(c.Type) {
			lanConns = append(lanConns, c)
		}
	}

	if len(lanConns) == 0 {
		fmt.Fprintln(stdout, "\nNo active Wi-Fi or Ethernet NetworkManager connections found.")
		return nil
	}

	fmt.Fprintln(stdout, "\nActive LAN connections:")
	for _, c := range lanConns {
		mdnsRaw, err := env.cmdOutput("nmcli", "--get-values", "connection.mdns", "connection", "show", "uuid", c.UUID)
		if err != nil {
			return err
		}
		nmMode := formatNMCLIMDNS(string(mdnsRaw))
		resolvedMode := resolved.Links[c.Device]
		if resolvedMode == "" {
			resolvedMode = "unknown"
		}
		fmt.Fprintf(stdout, "  - %s (%s, %s)\n", c.Name, c.Type, c.Device)
		fmt.Fprintf(stdout, "    UUID: %s\n", c.UUID)
		fmt.Fprintf(stdout, "    NetworkManager connection.mdns: %s | resolved: %s\n", nmMode, resolvedMode)

		if isMDNSAllowedValue(string(mdnsRaw)) {
			fmt.Fprintf(stdout, "    Disable announcements: doctor mdns deny --connection %s\n", shellQuote(c.Name))
		} else {
			fmt.Fprintf(stdout, "    Allow announcements:   doctor mdns allow --connection %s\n", shellQuote(c.Name))
			fmt.Fprintf(stdout, "    Raw nmcli equivalent:  nmcli connection modify uuid %s connection.mdns 2 && nmcli connection up uuid %s\n", shellQuote(c.UUID), shellQuote(c.UUID))
		}
	}

	return nil
}

func resolveTargetConnection(target string, activeConns, allConns []nmConnection) (nmConnection, error) {
	if target == "" {
		var lanConns []nmConnection
		for _, c := range activeConns {
			if isLANConnectionType(c.Type) {
				lanConns = append(lanConns, c)
			}
		}
		if len(lanConns) == 0 {
			return nmConnection{}, errors.New("no active Wi-Fi or Ethernet connection found; pass --connection <NAME|UUID>")
		}
		if len(lanConns) > 1 {
			names := make([]string, 0, len(lanConns))
			for _, c := range lanConns {
				names = append(names, fmt.Sprintf("%s (%s)", c.Name, c.UUID))
			}
			return nmConnection{}, fmt.Errorf("multiple active LAN connections found (%s); pass --connection <NAME|UUID>", strings.Join(names, ", "))
		}
		return lanConns[0], nil
	}

	activeUUIDs := make(map[string]nmConnection, len(activeConns))
	for _, c := range activeConns {
		activeUUIDs[c.UUID] = c
	}

	var matches []nmConnection
	for _, c := range allConns {
		if c.UUID == target || c.Name == target {
			if activeConn, ok := activeUUIDs[c.UUID]; ok {
				c.Active = true
				c.Device = activeConn.Device
			}
			matches = append(matches, c)
		}
	}
	if len(matches) == 0 {
		return nmConnection{}, fmt.Errorf("connection %q not found; run \"doctor mdns\" to inspect active connections", target)
	}
	if len(matches) > 1 {
		uuids := make([]string, 0, len(matches))
		for _, m := range matches {
			uuids = append(uuids, m.UUID)
		}
		slices.Sort(uuids)
		return nmConnection{}, fmt.Errorf("multiple connections match %q (UUIDs: %s); specify --connection <UUID>", target, strings.Join(uuids, ", "))
	}
	return matches[0], nil
}

func runMDNSSet(args []string, allow bool, stdout, stderr io.Writer, env mdnsEnv) error {
	sub := "deny"
	modeVal := "1"
	modeDesc := "1 (resolve only)"
	if allow {
		sub = "allow"
		modeVal = "2"
		modeDesc = "2 (yes, announce enabled)"
	}

	fs := flag.NewFlagSet("doctor mdns "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	connFlag := fs.String("connection", "", "NetworkManager connection name or UUID")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments: %v (use --connection <NAME|UUID>)", fs.Args())
	}

	activeOut, err := env.cmdOutput("nmcli", "--terse", "--escape", "yes", "--fields", "NAME,UUID,TYPE,DEVICE", "connection", "show", "--active")
	if err != nil {
		return err
	}
	activeConns, err := parseNMConnections(activeOut, true)
	if err != nil {
		return err
	}

	var allConns []nmConnection
	if *connFlag != "" {
		allOut, err := env.cmdOutput("nmcli", "--terse", "--escape", "yes", "--fields", "NAME,UUID,TYPE,DEVICE", "connection", "show")
		if err != nil {
			return err
		}
		allConns, err = parseNMConnections(allOut, false)
		if err != nil {
			return err
		}
	}

	target, err := resolveTargetConnection(*connFlag, activeConns, allConns)
	if err != nil {
		return err
	}

	if err := env.runCmd("nmcli", "connection", "modify", "uuid", target.UUID, "connection.mdns", modeVal); err != nil {
		return err
	}

	if target.Active {
		if err := env.runCmd("nmcli", "connection", "up", "uuid", target.UUID); err != nil {
			return err
		}
	}

	fmt.Fprintf(stdout, "Updated %q (%s): connection.mdns=%s\n", target.Name, target.UUID, modeDesc)
	if !target.Active {
		fmt.Fprintf(stdout, "Connection is not currently active; the setting will apply next time it connects.\n")
		return nil
	}

	if resolvOut, err := env.cmdOutput("resolvectl", "mdns"); err == nil {
		if resolved, parseErr := parseResolvectlMDNS(resolvOut); parseErr == nil && target.Device != "" {
			if mode, ok := resolved.Links[target.Device]; ok {
				fmt.Fprintf(stdout, "systemd-resolved on %s: %s\n", target.Device, mode)
			}
		}
	}
	return nil
}
