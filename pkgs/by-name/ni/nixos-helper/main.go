package main

import (
	"fmt"
	"os"
)

func run(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: nixos-helper <assign-user-avatars|tailscale-resolved> [args...]")
	}

	subcommand := args[0]
	rest := args[1:]
	switch subcommand {
	case "assign-user-avatars":
		return runAssignUserAvatars(rest, defaultAvatarOptions())
	case "tailscale-resolved":
		return runTailscaleResolved(rest, defaultTailscaleResolvedEnv())
	default:
		return fmt.Errorf("unknown subcommand %q", subcommand)
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "nixos-helper: %v\n", err)
		os.Exit(1)
	}
}
