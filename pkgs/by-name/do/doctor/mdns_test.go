package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestParseNMConnections(t *testing.T) {
	raw := "Home\\:WiFi:11111111-1111-1111-1111-111111111111:802-11-wireless:wlp2s0\n" +
		"Wired connection 1:22222222-2222-2222-2222-222222222222:802-3-ethernet:enp3s0\n" +
		"lo:33333333-3333-3333-3333-333333333333:loopback:lo\n"

	conns, err := parseNMConnections([]byte(raw), true)
	if err != nil {
		t.Fatalf("parseNMConnections failed: %v", err)
	}
	if len(conns) != 3 {
		t.Fatalf("expected 3 connections, got %d", len(conns))
	}
	if conns[0].Name != "Home:WiFi" || conns[0].Device != "wlp2s0" || !conns[0].Active {
		t.Fatalf("unexpected first connection: %+v", conns[0])
	}
	if conns[1].Name != "Wired connection 1" || conns[1].Type != "802-3-ethernet" {
		t.Fatalf("unexpected second connection: %+v", conns[1])
	}
}

func TestParseNMConnectionsRejectsMalformedLine(t *testing.T) {
	if _, err := parseNMConnections([]byte("broken:line\n"), true); err == nil {
		t.Fatal("expected error for malformed nmcli line")
	}
}

func TestParseResolvectlMDNS(t *testing.T) {
	raw := "Global: yes\nLink 2 (enp3s0): yes\nLink 3 (wlp2s0): resolve\nLink 4 (tailscale0): no\n"
	parsed, err := parseResolvectlMDNS([]byte(raw))
	if err != nil {
		t.Fatalf("parseResolvectlMDNS failed: %v", err)
	}
	if parsed.Global != "yes" {
		t.Fatalf("expected Global=yes, got %q", parsed.Global)
	}
	if parsed.Links["enp3s0"] != "yes" || parsed.Links["wlp2s0"] != "resolve" || parsed.Links["tailscale0"] != "no" {
		t.Fatalf("unexpected links: %+v", parsed.Links)
	}
}

func TestRunMDNSStatus(t *testing.T) {
	env := mdnsEnv{
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			key := name + " " + strings.Join(args, " ")
			switch key {
			case "nmcli --terse --escape yes --fields NAME,UUID,TYPE,DEVICE connection show --active":
				return []byte("Cafe WiFi:uuid-cafe:802-11-wireless:wlp2s0\nlo:uuid-lo:loopback:lo\n"), nil
			case "nmcli --get-values connection.mdns connection show uuid uuid-cafe":
				return []byte("-1\n"), nil
			case "resolvectl mdns":
				return []byte("Global: yes\nLink 3 (wlp2s0): resolve\n"), nil
			default:
				return nil, fmt.Errorf("unexpected command: %s", key)
			}
		},
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"mdns"}, &stdout, &stderr, env); err != nil {
		t.Fatalf("run mdns failed: %v", err)
	}
	out := stdout.String()
	for _, want := range []string{
		"systemd-resolved Global MulticastDNS: yes",
		"Cafe WiFi (802-11-wireless, wlp2s0)",
		"NetworkManager connection.mdns: default (resolve) | resolved: resolve",
		"doctor mdns allow --connection 'Cafe WiFi'",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, out)
		}
	}
	if strings.Contains(out, "uuid-lo") {
		t.Errorf("loopback connection should not appear in LAN list:\n%s", out)
	}
}

func TestRunMDNSAllowAutoSelectSingleLAN(t *testing.T) {
	var ran [][]string
	env := mdnsEnv{
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			key := name + " " + strings.Join(args, " ")
			switch key {
			case "nmcli --terse --escape yes --fields NAME,UUID,TYPE,DEVICE connection show --active":
				return []byte("HomeNet:uuid-home:802-11-wireless:wlp2s0\ntailscale0:uuid-ts:tun:tailscale0\n"), nil
			case "resolvectl mdns":
				return []byte("Global: yes\nLink 3 (wlp2s0): yes\n"), nil
			default:
				return nil, fmt.Errorf("unexpected command: %s", key)
			}
		},
		runCmd: func(name string, args ...string) error {
			ran = append(ran, append([]string{name}, args...))
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"mdns", "allow"}, &stdout, &stderr, env); err != nil {
		t.Fatalf("run mdns allow failed: %v", err)
	}
	if len(ran) != 2 {
		t.Fatalf("expected 2 commands, got %v", ran)
	}
	if strings.Join(ran[0], " ") != "nmcli connection modify uuid uuid-home connection.mdns 2" {
		t.Fatalf("unexpected modify command: %v", ran[0])
	}
	if strings.Join(ran[1], " ") != "nmcli connection up uuid uuid-home" {
		t.Fatalf("unexpected up command: %v", ran[1])
	}
	if !strings.Contains(stdout.String(), "systemd-resolved on wlp2s0: yes") {
		t.Fatalf("expected resolved confirmation, got:\n%s", stdout.String())
	}
}

func TestRunMDNSAllowFailsClosedWhenMultipleActiveLANs(t *testing.T) {
	env := mdnsEnv{
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			return []byte("HomeWiFi:uuid-1:802-11-wireless:wlp2s0\nWired:uuid-2:802-3-ethernet:enp3s0\n"), nil
		},
		runCmd: func(name string, args ...string) error {
			t.Fatalf("runCmd should not be called when ambiguous: %s %v", name, args)
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	err := run([]string{"mdns", "allow"}, &stdout, &stderr, env)
	if err == nil {
		t.Fatal("expected error when multiple active LAN connections exist")
	}
	if !strings.Contains(err.Error(), "multiple active LAN connections") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunMDNSDenyExplicitConnection(t *testing.T) {
	var ran [][]string
	env := mdnsEnv{
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			key := name + " " + strings.Join(args, " ")
			switch key {
			case "nmcli --terse --escape yes --fields NAME,UUID,TYPE,DEVICE connection show --active":
				return []byte("HomeWiFi:uuid-1:802-11-wireless:wlp2s0\nWired:uuid-2:802-3-ethernet:enp3s0\n"), nil
			case "nmcli --terse --escape yes --fields NAME,UUID,TYPE,DEVICE connection show":
				return []byte("HomeWiFi:uuid-1:802-11-wireless:wlp2s0\nWired:uuid-2:802-3-ethernet:enp3s0\n"), nil
			case "resolvectl mdns":
				return []byte("Global: yes\nLink 2 (enp3s0): resolve\n"), nil
			default:
				return nil, fmt.Errorf("unexpected command: %s", key)
			}
		},
		runCmd: func(name string, args ...string) error {
			ran = append(ran, append([]string{name}, args...))
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	if err := run([]string{"mdns", "deny", "--connection", "Wired"}, &stdout, &stderr, env); err != nil {
		t.Fatalf("run mdns deny failed: %v", err)
	}
	if len(ran) != 2 {
		t.Fatalf("expected 2 commands, got %v", ran)
	}
	if strings.Join(ran[0], " ") != "nmcli connection modify uuid uuid-2 connection.mdns 1" {
		t.Fatalf("unexpected modify command: %v", ran[0])
	}
}
