//go:build windows

package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/kachick/dotfiles/cmd/winit-reg/internal/windows"
)

func usage() string {
	return `Usage: winit-reg [SUB] [OPTIONS]

Windows initialization to modify default settings

$ winit-reg.exe list
$ winit-reg.exe run --action disable_beeps
$ winit-reg.exe run --all
`
}

type namedAction struct {
	name string
	run  func()
}

// Keep user-scope actions before HKLM so non-elevated runs behave predictably.
var actions = []namedAction{
	{name: "disable_beeps", run: windows.DisableBeeps},
	{name: "regain_verbose_context_menu", run: windows.RegainVerboseContextMenu},
	{name: "enable_long_path", run: windows.EnableLongPath},
}

func findAction(name string) (func(), bool) {
	for _, action := range actions {
		if action.name == name {
			return action.run, true
		}
	}
	return nil, false
}

func printActions() {
	fmt.Println(`Supported actions:`)

	for _, action := range actions {
		fmt.Printf("  - %s\n", action.name)
	}
}

// # https://github.com/kachick/times_kachick/issues/214
func main() {
	runCmd := flag.NewFlagSet("run", flag.ExitOnError)
	actionFlag := runCmd.String("action", "", "which action you want to do")
	allFlag := runCmd.Bool("all", false, "do ALL if you trust me")

	flag.Usage = func() {
		// https://github.com/golang/go/issues/57059#issuecomment-1336036866
		fmt.Printf("%s", usage()+"\n\n")
		flag.PrintDefaults()
	}

	flag.Parse()

	if len(os.Args) < 2 {
		flag.Usage()

		os.Exit(1)
	}

	switch os.Args[1] {
	case "list":
		// TODO: prints current settings

		printActions()
	case "run":
		err := runCmd.Parse(os.Args[2:])
		if err != nil {
			flag.Usage()
		}

		if *allFlag {
			if *actionFlag != "" {
				log.Fatalln("Specify either --all or one --action, not both together")
			}

			for _, action := range actions {
				log.Println(action.name)
				action.run()
			}

			return
		}

		f, known := findAction(*actionFlag)
		if !known {
			printActions()
			os.Exit(1)
		}
		f()
	default:
		flag.Usage()

		os.Exit(1)
	}
}
