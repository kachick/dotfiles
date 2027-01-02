package main

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func usage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  clipring daemon [--socket PATH] [--pinned PATH] [--max-history N]
  clipring pick [--socket PATH]
  clipring popup [--socket PATH]
  clipring list [--socket PATH]
  clipring get [--socket PATH] ID
  clipring select [--socket PATH] [--paste] ID
  clipring pin [--socket PATH] ID
  clipring unpin [--socket PATH] ID
  clipring delete [--socket PATH] ID
  clipring clear [--socket PATH] [--all]
  clipring status [--socket PATH]
`)
}

func resolveSocketPath(flagVal string) (string, error) {
	if flagVal != "" {
		return flagVal, nil
	}
	return defaultSocketPath()
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		usage(stdout)
		return nil
	}

	switch args[0] {
	case "--help", "-h", "help":
		usage(stdout)
		return nil
	case "daemon":
		return cmdDaemon(args[1:], stderr)
	case "pick":
		return cmdPick(args[1:], stderr)
	case "popup":
		return cmdPopup(args[1:], stderr)
	case "list":
		return cmdList(args[1:], stdout, stderr)
	case "get":
		return cmdGet(args[1:], stdout, stderr)
	case "select":
		return cmdSelect(args[1:], stderr)
	case "pin":
		return cmdIDOp("pin", args[1:], stderr)
	case "unpin":
		return cmdIDOp("unpin", args[1:], stderr)
	case "delete":
		return cmdIDOp("delete", args[1:], stderr)
	case "clear":
		return cmdClear(args[1:], stderr)
	case "status":
		return cmdStatus(args[1:], stdout, stderr)
	case "_preview":
		return cmdPreview(args[1:], stdout, stderr)
	case "_help":
		return runHelp(stdout)
	default:
		return fmt.Errorf("unknown command %q (run 'clipring --help')", args[0])
	}
}

func cmdDaemon(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path (default $XDG_RUNTIME_DIR/clipring/daemon.sock)")
	pinnedFlag := fs.String("pinned", "", "Pinned entries JSON path (default $XDG_DATA_HOME/clipring/pinned.json)")
	maxHistory := fs.Int("max-history", defaultMaxHistory, "Maximum unpinned history entries")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	pinnedPath := *pinnedFlag
	if pinnedPath == "" {
		pinnedPath, err = defaultPinnedPath()
		if err != nil {
			return err
		}
	}

	st, err := newStore(*maxHistory, pinnedPath)
	if err != nil {
		return err
	}

	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	d := newDaemon(st, socketPath, log)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go runWaylandWatcher(ctx, d, log)

	return d.listenAndServe(ctx)
}

// runWaylandWatcher probes the Wayland compositor for ext_data_control_manager_v1
// or zwlr_data_control_manager_v1. On compositors like GNOME Mutter that do not
// expose either protocol, it logs once and exits so the GNOME bridge handles sync.
func runWaylandWatcher(ctx context.Context, d *daemon, log *slog.Logger) {
	wlSock, err := waylandSocketPath()
	if err != nil {
		log.Info("wayland socket unavailable; waiting for bridge", "reason", err)
		return
	}

	backoff := 500 * time.Millisecond
	for {
		client, err := connectWaylandDataControl(wlSock, log, func(mime string, data []byte) {
			d.store.add(mime, data)
		})
		if err != nil {
			if errors.Is(err, errWaylandUnsupported) {
				log.Info("wayland data-control not exposed by compositor; waiting for bridge")
				return
			}
			if ctx.Err() != nil {
				return
			}
			log.Warn("wayland data-control connect failed; retrying", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				backoff = min(backoff*2, 5*time.Second)
				continue
			}
		}

		backoff = 500 * time.Millisecond
		d.setWaylandBackend(client)
		log.Info("wayland backend active", "protocol", client.Name())

		runErr := client.run(ctx)
		_ = client.Close()
		d.setWaylandBackend(nil)

		if ctx.Err() != nil {
			return
		}
		log.Warn("wayland backend disconnected; reconnecting", "err", runErr)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func cmdPick(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring pick", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	selfExe, err := os.Executable()
	if err != nil {
		selfExe = "clipring"
	}
	return runPicker(socketPath, selfExe, stderr)
}

func cmdPopup(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring popup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	selfExe, err := os.Executable()
	if err != nil {
		selfExe = "clipring"
	}
	return runPopup(socketPath, selfExe)
}

func cmdList(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	resp, err := callDaemon(socketPath, ipcRequest{Op: "list"})
	if err != nil {
		return err
	}
	for _, e := range resp.Entries {
		fmt.Fprintln(stdout, formatPickerLine(e))
	}
	return nil
}

func cmdGet(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("clipring get requires an entry ID")
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	resp, err := callDaemon(socketPath, ipcRequest{Op: "get", ID: fs.Arg(0)})
	if err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(resp.DataB64)
	if err != nil {
		return err
	}
	_, err = stdout.Write(raw)
	return err
}

func cmdSelect(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring select", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	paste := fs.Bool("paste", false, "Paste into the previously focused window after copying")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("clipring select requires an entry ID")
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	_, err = callDaemon(socketPath, ipcRequest{Op: "select", ID: fs.Arg(0), Paste: *paste})
	return err
}

func cmdIDOp(op string, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring "+op, flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("clipring %s requires an entry ID", op)
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	_, err = callDaemon(socketPath, ipcRequest{Op: op, ID: fs.Arg(0)})
	return err
}

func cmdClear(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring clear", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	all := fs.Bool("all", false, "Also clear pinned entries")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	_, err = callDaemon(socketPath, ipcRequest{Op: "clear", IncludePinned: *all})
	return err
}

func cmdStatus(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	resp, err := callDaemon(socketPath, ipcRequest{Op: "status"})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Backend: %s\nEntries: %d (pinned: %d)\n", resp.Backend, resp.Total, resp.PinCnt)
	return nil
}

func cmdPreview(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("clipring _preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socketFlag := fs.String("socket", "", "Unix socket path")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return nil
	}
	socketPath, err := resolveSocketPath(*socketFlag)
	if err != nil {
		return err
	}
	return runPreview(socketPath, fs.Arg(0), stdout)
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "clipring: %v\n", err)
		os.Exit(1)
	}
}
