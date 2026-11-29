package main

import (
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"
)

type tailscaleResolvedEnv struct {
	cmdOutput   func(name string, args ...string) ([]byte, error)
	runCmd      func(name string, args ...string) error
	ifaceExists func(name string) bool
	sleep       func(time.Duration)
}

func defaultTailscaleResolvedEnv() tailscaleResolvedEnv {
	return tailscaleResolvedEnv{
		cmdOutput: func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).Output()
		},
		runCmd: func(name string, args ...string) error {
			return exec.Command(name, args...).Run()
		},
		ifaceExists: func(name string) bool {
			_, err := net.InterfaceByName(name)
			return err == nil
		},
		sleep: time.Sleep,
	}
}

func parseMagicDNSSuffix(data []byte) (string, error) {
	var status struct {
		MagicDNSSuffix string `json:"MagicDNSSuffix"`
	}
	if err := json.Unmarshal(data, &status); err != nil {
		return "", err
	}
	return strings.TrimSpace(status.MagicDNSSuffix), nil
}

func runTailscaleResolved(args []string, e tailscaleResolvedEnv) error {
	fs := flag.NewFlagSet("tailscale-resolved", flag.ContinueOnError)
	tailscaleBin := fs.String("tailscale", "tailscale", "path to tailscale binary")
	resolvectlBin := fs.String("resolvectl", "resolvectl", "path to resolvectl binary")
	iface := fs.String("interface", "tailscale0", "Tailscale network interface name")
	dnsServer := fs.String("dns", "100.100.100.100", "Tailscale MagicDNS server address")
	attempts := fs.Int("attempts", 15, "maximum number of polling attempts")
	interval := fs.Duration("interval", 2*time.Second, "polling interval between attempts")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	for attempt := range *attempts {
		if out, err := e.cmdOutput(*tailscaleBin, "status", "--json"); err == nil {
			if suffix, parseErr := parseMagicDNSSuffix(out); parseErr == nil && suffix != "" && e.ifaceExists(*iface) {
				if err := e.runCmd(*resolvectlBin, "dns", *iface, *dnsServer); err != nil {
					return fmt.Errorf("setting DNS for %s: %w", *iface, err)
				}
				if err := e.runCmd(*resolvectlBin, "domain", *iface, suffix); err != nil {
					return fmt.Errorf("setting domain for %s: %w", *iface, err)
				}
				return nil
			}
		}
		if attempt+1 < *attempts {
			e.sleep(*interval)
		}
	}

	return errors.New("timed out waiting for Tailscale MagicDNSSuffix and interface")
}
