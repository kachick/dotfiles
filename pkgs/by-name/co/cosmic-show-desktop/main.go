// cosmic-show-desktop toggles showing the desktop on the active COSMIC
// workspace using the COSMIC Wayland toplevel management protocols.
//
// Sunset criteria: remove this tool and replace the `Super+d` binding in
// `home-manager/cosmic.nix` once upstream implements native ShowDesktop
// (https://github.com/pop-os/cosmic-comp/issues/1504).
package main

import (
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/kachick/dotfiles/internal/safeguard"
)

type toggleMode int

const (
	modeNoop toggleMode = iota
	modeMinimize
	modeRestore
)

type persistedState struct {
	Hidden []string `json:"hidden"`
}

type toplevelSnapshot struct {
	identifier     string
	cosmicHandleID uint32
	minimized      bool
	sticky         bool
	workspaces     map[uint32]struct{}
}

type compositorSnapshot struct {
	activeWorkspaces map[uint32]struct{}
	toplevels        []toplevelSnapshot
}

type togglePlan struct {
	mode      toggleMode
	handleIDs []uint32
	nextSaved []string
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "cosmic-show-desktop: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("cosmic-show-desktop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	statePathFlag := fs.String("state-file", "", "override state file path")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: cosmic-show-desktop [--state-file <path>]")
		fmt.Fprintln(stderr, "Toggle showing the desktop on the active COSMIC workspace.")
		fmt.Fprintln(stderr, "Upstream tracking: https://github.com/pop-os/cosmic-comp/issues/1504")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	statePath := *statePathFlag
	if statePath == "" {
		var err error
		statePath, err = defaultStatePath()
		if err != nil {
			return err
		}
	}

	socketPath, err := waylandSocketPath()
	if err != nil {
		return err
	}

	_ = stdout
	return toggleDesktop(socketPath, statePath)
}

func defaultStatePath() (string, error) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	dir, err := safeguard.SafeChildPath(runtimeDir, "cosmic-show-desktop")
	if err != nil {
		return "", err
	}
	return safeguard.SafeChildPath(dir, "state.json")
}

func toggleDesktop(socketPath, statePath string) error {
	client, err := connectCosmicWayland(socketPath)
	if err != nil {
		return err
	}
	defer client.close()

	snap, err := client.snapshot()
	if err != nil {
		return err
	}

	saved, err := loadHiddenState(statePath)
	if err != nil {
		return err
	}

	plan := planToggle(snap, saved)
	switch plan.mode {
	case modeMinimize:
		if err := client.setMinimized(plan.handleIDs, true); err != nil {
			return err
		}
		if err := saveHiddenState(statePath, plan.nextSaved); err != nil {
			return err
		}
	case modeRestore:
		if err := client.setMinimized(plan.handleIDs, false); err != nil {
			return err
		}
		if err := clearHiddenState(statePath); err != nil {
			return err
		}
	case modeNoop:
		// Clear stale state when nothing can be restored so future toggles start clean.
		if len(saved) > 0 {
			if err := clearHiddenState(statePath); err != nil {
				return err
			}
		}
	}
	return nil
}

// planToggle decides whether to minimize visible windows on the active
// workspace or restore windows previously hidden by this tool.
func planToggle(snap compositorSnapshot, savedHidden []string) togglePlan {
	var visibleHandles []uint32
	var visibleIDs []string
	minimizedByID := make(map[string]uint32)

	for _, tl := range snap.toplevels {
		if tl.cosmicHandleID == 0 || !isOnActiveWorkspace(tl, snap.activeWorkspaces) {
			continue
		}
		if tl.minimized {
			if tl.identifier != "" {
				minimizedByID[tl.identifier] = tl.cosmicHandleID
			}
			continue
		}
		visibleHandles = append(visibleHandles, tl.cosmicHandleID)
		if tl.identifier != "" {
			visibleIDs = append(visibleIDs, tl.identifier)
		}
	}

	if len(visibleHandles) > 0 {
		return togglePlan{
			mode:      modeMinimize,
			handleIDs: visibleHandles,
			nextSaved: visibleIDs,
		}
	}

	var restoreHandles []uint32
	for _, id := range savedHidden {
		if handleID, ok := minimizedByID[id]; ok {
			if !slices.Contains(restoreHandles, handleID) {
				restoreHandles = append(restoreHandles, handleID)
			}
		}
	}
	if len(restoreHandles) > 0 {
		return togglePlan{
			mode:      modeRestore,
			handleIDs: restoreHandles,
		}
	}

	return togglePlan{mode: modeNoop}
}

func isOnActiveWorkspace(tl toplevelSnapshot, activeWorkspaces map[uint32]struct{}) bool {
	if len(activeWorkspaces) == 0 || tl.sticky {
		return true
	}
	for wsID := range tl.workspaces {
		if _, ok := activeWorkspaces[wsID]; ok {
			return true
		}
	}
	return false
}

func loadHiddenState(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading state file %s: %w", path, err)
	}
	var st persistedState
	if err := json.Unmarshal(data, &st, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("parsing state file %s: %w", path, err)
	}
	return st.Hidden, nil
}

func saveHiddenState(path string, hidden []string) error {
	if hidden == nil {
		hidden = []string{}
	}
	data, err := json.Marshal(persistedState{Hidden: hidden})
	if err != nil {
		return fmt.Errorf("encoding state: %w", err)
	}
	return safeguard.WriteFileAtomic(path, data, 0o600, 0o700)
}

func clearHiddenState(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing state file %s: %w", path, err)
	}
	return nil
}

func waylandSocketPath() (string, error) {
	display := os.Getenv("WAYLAND_DISPLAY")
	if display == "" {
		return "", errors.New("WAYLAND_DISPLAY is not set")
	}
	if filepath.IsAbs(display) {
		return display, nil
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	return filepath.Join(runtimeDir, display), nil
}
