package main

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestRunTailscaleResolved(t *testing.T) {
	t.Run("polls until MagicDNSSuffix and tailscale0 are ready then configures resolvectl", func(t *testing.T) {
		var calls [][]string
		pollCount := 0
		e := tailscaleResolvedEnv{
			cmdOutput: func(name string, args ...string) ([]byte, error) {
				pollCount++
				if pollCount == 1 {
					return nil, errors.New("tailscaled starting")
				}
				return []byte(`{"MagicDNSSuffix":"tailnet.ts.net"}`), nil
			},
			runCmd: func(name string, args ...string) error {
				calls = append(calls, append([]string{name}, args...))
				return nil
			},
			ifaceExists: func(name string) bool {
				return name == "tailscale0" && pollCount >= 2
			},
			sleep: func(time.Duration) {},
		}

		err := runTailscaleResolved([]string{
			"--tailscale", "/bin/tailscale",
			"--resolvectl", "/bin/resolvectl",
			"--attempts", "3",
			"--interval", "1ms",
		}, e)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := [][]string{
			{"/bin/resolvectl", "dns", "tailscale0", "100.100.100.100"},
			{"/bin/resolvectl", "domain", "tailscale0", "tailnet.ts.net", "~ts.net"},
			{"/bin/resolvectl", "flush-caches"},
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("skips cleanly when Tailscale is stopped", func(t *testing.T) {
		e := tailscaleResolvedEnv{
			cmdOutput: func(string, ...string) ([]byte, error) {
				return []byte(`{"BackendState":"Stopped"}`), nil
			},
			runCmd: func(string, ...string) error {
				t.Fatal("runCmd should not be called when Tailscale is stopped")
				return nil
			},
			ifaceExists: func(string) bool { return true },
			sleep:       func(time.Duration) { t.Fatal("should not sleep when stopped") },
		}

		if err := runTailscaleResolved([]string{"--attempts", "2", "--interval", "1ms"}, e); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("returns error when attempts are exhausted", func(t *testing.T) {
		e := tailscaleResolvedEnv{
			cmdOutput: func(string, ...string) ([]byte, error) {
				return []byte(`{}`), nil
			},
			runCmd: func(string, ...string) error {
				t.Fatal("runCmd should not be called when MagicDNSSuffix is empty")
				return nil
			},
			ifaceExists: func(string) bool { return true },
			sleep:       func(time.Duration) {},
		}

		if err := runTailscaleResolved([]string{"--attempts", "2", "--interval", "1ms"}, e); err == nil {
			t.Fatal("expected timeout error, got nil")
		}
	})
}
