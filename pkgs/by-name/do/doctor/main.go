package main

import (
	"fmt"
	"io"
	"os"
)

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage: doctor <command> [args...]

Commands:
  mdns    Inspect and toggle per-connection mDNS announcements

Run "doctor <command> --help" for command details.
`)
}

func run(args []string, stdout, stderr io.Writer, env mdnsEnv) error {
	if len(args) == 0 {
		return runMDNS(nil, stdout, stderr, env)
	}

	switch args[0] {
	case "--help":
		printUsage(stdout)
		return nil
	case "mdns":
		return runMDNS(args[1:], stdout, stderr, env)
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr, defaultMDNSEnv()); err != nil {
		fmt.Fprintf(os.Stderr, "doctor: %v\n", err)
		os.Exit(1)
	}
}
