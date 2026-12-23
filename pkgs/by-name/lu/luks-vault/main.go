package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func usage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  vault                                           # Interactive TUI menu
  vault menu                                      # Interactive TUI menu
  vault init [PATH] [--size 512M] [--label NAME] [--password] [--no-fido2]
                                                  # Uses YubiKey first when connected
  vault open [PATH] [--password]
  vault close [PATH|--all]
  vault label [PATH] [--name NAME]
  vault keys [list] [PATH]
  vault keys add [PATH] [--label NAME] [--device PATH]
  vault keys label [PATH] [--slot N] [--name NAME]
  vault keys remove [PATH] [--slot N]
  vault status

Environment:
  VAULT_DIR   Extra directory to scan for *.luks containers
`)
}

// reorderFlags moves flags before positional arguments so Go's flag.FlagSet
// accepts forms like `vault open /path/to/vault.luks --password`.
func reorderFlags(args []string, boolFlags []string) ([]string, []string) {
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") {
			flagArgs = append(flagArgs, arg)
			name := strings.TrimLeft(arg, "-")
			isBool := arg == "-h" || arg == "--help" || slices.Contains(boolFlags, name)
			if !strings.Contains(arg, "=") && !isBool && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		posArgs = append(posArgs, arg)
	}
	return flagArgs, posArgs
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		if !isTerminalFile(os.Stdin) || !isTerminalFile(os.Stdout) {
			return cmdStatus(stdout)
		}
		return cmdMenu(stdout, stderr)
	}

	switch args[0] {
	case "-h", "--help", "help":
		usage(stdout)
		return nil
	case "menu":
		return cmdMenu(stdout, stderr)
	case "init":
		return cmdInit(args[1:], stdout, stderr)
	case "open":
		return cmdOpen(args[1:], stdout, stderr)
	case "close":
		return cmdClose(args[1:], stdout, stderr)
	case "label":
		return cmdLabel(args[1:], stdout, stderr)
	case "keys":
		return cmdKeys(args[1:], stdout, stderr)
	case "status":
		return cmdStatus(stdout)
	case "_preview":
		return cmdPreview(args[1:], stdout)
	default:
		return fmt.Errorf("unknown command %q (run 'vault --help')", args[0])
	}
}

func cmdMenu(stdout, stderr io.Writer) error {
	selfExe, err := os.Executable()
	if err != nil {
		selfExe = "vault"
	}
	return runMenuLoop(selfExe, menuUI{}, stdout, stderr)
}

func cmdInit(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vault init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	size := fs.String("size", defaultInitSize, "Container size (e.g. 256M, 1G)")
	label := fs.String("label", "", "Filesystem label (defaults to file stem, max 16 chars)")
	passwordOnly := fs.Bool("password", false, "Create with a passphrase first instead of YubiKey-first")
	noFido2 := fs.Bool("no-fido2", false, "Skip interactive YubiKey (FIDO2) enrollment prompt")

	flagArgs, posArgs := reorderFlags(args, []string{"password", "no-fido2"})
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	path := defaultInitPath()
	if len(posArgs) > 0 {
		path = posArgs[0]
	}
	if len(posArgs) > 1 {
		return errors.New("vault init accepts at most one path argument")
	}
	if !*noFido2 && !*passwordOnly && isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout) {
		if devices, err := listFido2Devices(); err == nil && len(devices) > 0 {
			return runInitFido2First((menuUI{}).withDefaults(), path, *size, *label, stdout, stderr)
		}
	}
	if err := initVault(path, *size, *label, stdout, stderr); err != nil {
		return err
	}
	if !*noFido2 && isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout) {
		if err := promptEnrollFido2Loop((menuUI{}).withDefaults(), path, true, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
			return err
		}
	}
	return nil
}

func resolveSingleVaultPath(args []string, wantOpen bool, stderr io.Writer) (string, error) {
	if len(args) > 1 {
		return "", errors.New("expected at most one path argument")
	}
	if len(args) == 1 {
		return args[0], nil
	}
	vaults, err := discoverVaults()
	if err != nil {
		return "", err
	}
	var candidates []vaultInfo
	for _, v := range vaults {
		if wantOpen && v.State == stateLocked {
			continue
		}
		candidates = append(candidates, v)
	}
	if len(candidates) == 0 {
		if wantOpen {
			return "", errors.New("no open vaults found")
		}
		return "", errors.New("no *.luks vaults found (create one with 'vault init')")
	}
	if len(candidates) == 1 {
		return candidates[0].Path, nil
	}
	var buf strings.Builder
	for _, v := range candidates {
		buf.WriteString(formatMenuVaultLine(v))
		buf.WriteByte('\n')
	}
	choice, err := selectMenuItemWithFzf([]string{
		"--height=40%",
		"--layout=reverse",
		"--border",
		"--ansi",
		"--delimiter=\t",
		"--nth=2",
		"--with-nth=2",
		"--accept-nth=1",
		"--print-query",
		"--expect=",
	}, strings.NewReader(buf.String()), stderr)
	if err != nil {
		return "", err
	}
	if choice.Path == "" {
		return "", errMenuCanceled
	}
	return choice.Path, nil
}

func cmdOpen(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vault open", flag.ContinueOnError)
	fs.SetOutput(stderr)
	passwordOnly := fs.Bool("password", false, "Skip FIDO2 and unlock with passphrase directly")

	flagArgs, posArgs := reorderFlags(args, []string{"password"})
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	path, err := resolveSingleVaultPath(posArgs, false, stderr)
	if err != nil {
		if errors.Is(err, errMenuCanceled) {
			return nil
		}
		return err
	}
	_, err = openVault(path, *passwordOnly, stdout, stderr)
	return err
}

func cmdClose(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vault close", flag.ContinueOnError)
	fs.SetOutput(stderr)
	all := fs.Bool("all", false, "Close all open or attached vaults")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *all {
		vaults, err := discoverVaults()
		if err != nil {
			return err
		}
		closed := 0
		for _, v := range vaults {
			if v.State != stateLocked {
				if err := closeVault(v.Path, stdout, stderr); err != nil {
					return err
				}
				closed++
			}
		}
		if closed == 0 {
			fmt.Fprintln(stdout, "No open vaults.")
		}
		return nil
	}
	path, err := resolveSingleVaultPath(fs.Args(), true, stderr)
	if err != nil {
		if errors.Is(err, errMenuCanceled) {
			return nil
		}
		return err
	}
	return closeVault(path, stdout, stderr)
}

func cmdLabel(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vault label", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "New ext4 volume label (defaults to file stem, max 16 bytes)")

	flagArgs, posArgs := reorderFlags(args, nil)
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	path, err := resolveSingleVaultPath(posArgs, false, stderr)
	if err != nil {
		if errors.Is(err, errMenuCanceled) {
			return nil
		}
		return err
	}
	return relabelVault(path, *name, stdout, stderr)
}

func cmdKeys(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return cmdKeysList(nil, stdout, stderr)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, `Usage:
  vault keys [list] [PATH]
  vault keys add [PATH] [--label NAME] [--device PATH]
  vault keys label [PATH] [--slot N] [--name NAME]
  vault keys remove [PATH] [--slot N]
`)
		return nil
	case "list":
		return cmdKeysList(args[1:], stdout, stderr)
	case "add":
		return cmdKeysAdd(args[1:], stdout, stderr)
	case "label":
		return cmdKeysLabel(args[1:], stdout, stderr)
	case "remove":
		return cmdKeysRemove(args[1:], stdout, stderr)
	default:
		return cmdKeysList(args, stdout, stderr)
	}
}

func cmdKeysList(args []string, stdout, stderr io.Writer) error {
	path, err := resolveSingleVaultPath(args, false, stderr)
	if err != nil {
		if errors.Is(err, errMenuCanceled) {
			return nil
		}
		return err
	}
	meta, err := readLuksMetadata(canonicalPath(path))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Vault: %s (%s)\n", canonicalPath(path), formatKeysOverview(meta))
	for _, s := range meta.Slots {
		fmt.Fprintf(stdout, "  %s\n", formatKeySlotSummary(s))
	}
	return nil
}

func cmdKeysAdd(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vault keys add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "FIDO2 device path (e.g. /dev/hidraw3; defaults to interactive detection)")
	label := fs.String("label", "", "Optional label for this key slot (e.g. yk5c-main)")

	flagArgs, posArgs := reorderFlags(args, nil)
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	path, err := resolveSingleVaultPath(posArgs, false, stderr)
	if err != nil {
		if errors.Is(err, errMenuCanceled) {
			return nil
		}
		return err
	}

	ui := (menuUI{}).withDefaults()
	devPath := strings.TrimSpace(*device)
	keyLabel := strings.TrimSpace(*label)

	if devPath == "" {
		if isTerminalFile(os.Stdin) {
			devPath, err = pickFido2DeviceInteractive(ui, stderr)
			if err != nil {
				if errors.Is(err, errMenuCanceled) {
					return nil
				}
				return err
			}
		} else {
			devPath = "auto"
		}
	}
	if keyLabel == "" && isTerminalFile(os.Stdin) {
		keyLabel, err = ui.inputOptional("Key label (optional, e.g. yk5c-main)> ", "yk5c-main", "", stderr)
		if err != nil {
			if errors.Is(err, errMenuCanceled) {
				return nil
			}
			return err
		}
	}
	_, err = enrollFido2Key(path, devPath, keyLabel, stdout, stderr)
	return err
}

func cmdKeysLabel(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vault keys label", flag.ContinueOnError)
	fs.SetOutput(stderr)
	slotRaw := fs.String("slot", "", "Keyslot number to label")
	name := fs.String("name", "", "Label text (max 64 bytes)")

	flagArgs, posArgs := reorderFlags(args, nil)
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	path, err := resolveSingleVaultPath(posArgs, false, stderr)
	if err != nil {
		if errors.Is(err, errMenuCanceled) {
			return nil
		}
		return err
	}
	canon := canonicalPath(path)
	meta, err := readLuksMetadata(canon)
	if err != nil {
		return err
	}

	ui := (menuUI{}).withDefaults()
	var slotID int
	var currentLabel string
	if strings.TrimSpace(*slotRaw) != "" {
		slotID, err = parseSlotArg(*slotRaw)
		if err != nil {
			return err
		}
		for _, s := range meta.Slots {
			if s.SlotID == slotID {
				currentLabel = s.Label
				break
			}
		}
	} else {
		slot, err := chooseKeySlotInteractive(ui, "Select key slot to label", meta.Slots, stderr)
		if err != nil {
			if errors.Is(err, errMenuCanceled) {
				return nil
			}
			return err
		}
		slotID = slot.SlotID
		currentLabel = slot.Label
	}

	newLabel := strings.TrimSpace(*name)
	if newLabel == "" {
		newLabel, err = ui.inputText("Key label> ", "yk5c-main", currentLabel, stderr)
		if err != nil {
			if errors.Is(err, errMenuCanceled) {
				return nil
			}
			return err
		}
	}
	if err := setKeyslotLabel(canon, slotID, newLabel, stderr); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Labeled slot %d as %q\n", slotID, strings.TrimSpace(newLabel))
	return nil
}

func cmdKeysRemove(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vault keys remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	slotRaw := fs.String("slot", "", "Keyslot number to remove")

	flagArgs, posArgs := reorderFlags(args, nil)
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	path, err := resolveSingleVaultPath(posArgs, false, stderr)
	if err != nil {
		if errors.Is(err, errMenuCanceled) {
			return nil
		}
		return err
	}
	canon := canonicalPath(path)
	meta, err := readLuksMetadata(canon)
	if err != nil {
		return err
	}
	if len(meta.Slots) <= 1 {
		return errors.New("refusing to remove the last remaining keyslot")
	}

	ui := (menuUI{}).withDefaults()
	var target luksKeySlot
	if strings.TrimSpace(*slotRaw) != "" {
		slotID, err := parseSlotArg(*slotRaw)
		if err != nil {
			return err
		}
		found := false
		for _, s := range meta.Slots {
			if s.SlotID == slotID {
				target = s
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("keyslot %d not found", slotID)
		}
	} else {
		target, err = chooseKeySlotInteractive(ui, "Select key slot to remove", meta.Slots, stderr)
		if err != nil {
			if errors.Is(err, errMenuCanceled) {
				return nil
			}
			return err
		}
	}

	if isTerminalFile(os.Stdin) {
		prompt := fmt.Sprintf("Remove %s from %s?", formatKeySlotSummary(target), filepath.Base(canon))
		if target.Type == "password" && countSlotsByType(meta.Slots, "password") <= 1 {
			prompt = fmt.Sprintf("WARNING: remove the ONLY passphrase slot (slot %d)? You will lose passphrase fallback!", target.SlotID)
		}
		ok, err := ui.confirm(prompt, false, stderr)
		if err != nil {
			if errors.Is(err, errMenuCanceled) {
				return nil
			}
			return err
		}
		if !ok {
			return nil
		}
	}
	return removeKeySlot(canon, target.SlotID, stdout, stderr)
}

func cmdStatus(stdout io.Writer) error {
	vaults, err := discoverVaults()
	if err != nil {
		return err
	}
	if len(vaults) == 0 {
		fmt.Fprintln(stdout, "No *.luks vaults found.")
		return nil
	}
	fmt.Fprintf(stdout, "%-20s %-10s %-10s %s\n", "NAME", "STATE", "SIZE", "MOUNTPOINT / PATH")
	for _, v := range vaults {
		loc := v.Mountpoint
		if loc == "" {
			loc = v.Path
		}
		fmt.Fprintf(stdout, "%-20s %-10s %-10s %s\n", v.Name, v.State, formatBytes(v.SizeBytes), loc)
	}
	return nil
}

func cmdPreview(args []string, stdout io.Writer) error {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		fmt.Fprintln(stdout, "No vault selected.\nPress Ctrl-N to create a new vault.")
		return nil
	}
	loops, _ := queryLoopDevices()
	blocks, _ := queryLsblk()
	v := inspectVaultPath(args[0], loops, blocks)

	fmt.Fprintf(stdout, "Path:       %s\n", v.Path)
	fmt.Fprintf(stdout, "State:      %s\n", v.State)
	fmt.Fprintf(stdout, "Size:       %s\n", formatBytes(v.SizeBytes))
	if v.Label != "" {
		fmt.Fprintf(stdout, "Label:      %s\n", v.Label)
	}
	if v.LoopDev != "" {
		fmt.Fprintf(stdout, "Loop:       %s\n", v.LoopDev)
	}
	if v.MapperDev != "" {
		fmt.Fprintf(stdout, "Mapper:     %s\n", v.MapperDev)
	}
	if v.Mountpoint != "" {
		fmt.Fprintf(stdout, "Mountpoint: %s\n", v.Mountpoint)
	}
	if summary := luksSummary(v.Path); summary != "" {
		fmt.Fprintf(stdout, "\nLUKS2 Header:\n%s\n", summary)
	}
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "vault: %v\n", err)
		os.Exit(1)
	}
}
