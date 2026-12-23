package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	menuExpectKeys = "ctrl-n,ctrl-k,ctrl-o,ctrl-x"

	menuActionOpen       = "Open (YubiKey / passphrase)"
	menuActionOpenManual = "Open with passphrase"
	menuActionClose      = "Close (unmount & lock)"
	menuActionFiles      = "Open in file manager"
	menuActionKeys       = "Manage keys (YubiKey / FIDO2)"
	menuActionLabel      = "Rename label (ext4)"
	menuActionInit       = "Create new vault (init)"
	menuActionCloseAll   = "Close all open vaults"

	keyActionAdd    = "Add YubiKey (FIDO2)"
	keyActionLabel  = "Label a key slot"
	keyActionRemove = "Remove key slot"
	keyActionBack   = "Back"
)

var errMenuCanceled = errors.New("selection canceled")

type menuChoice struct {
	Query string
	Key   string
	Path  string
}

type menuUI struct {
	listVaults    func() ([]vaultInfo, error)
	selectItem    func(fzfArgs []string, input io.Reader, stderr io.Writer) (menuChoice, error)
	chooseAction  func(header string, options []string, stderr io.Writer) (string, error)
	inputText     func(prompt, placeholder, value string, stderr io.Writer) (string, error)
	inputOptional func(prompt, placeholder, value string, stderr io.Writer) (string, error)
	confirm       func(prompt string, defaultYes bool, stderr io.Writer) (bool, error)
	openVault     func(path string, passwordOnly bool, stdout, stderr io.Writer) (string, error)
	closeVault    func(path string, stdout, stderr io.Writer) error
	initVault     func(path, sizeRaw, label string, stdout, stderr io.Writer) error
	relabelVault  func(path, label string, stdout, stderr io.Writer) error
	openFiles     func(mountpoint string) error
	readMeta      func(path string) (luksMetadata, error)
	listFido2     func() ([]fido2Device, error)
	enrollKey     func(path, devicePath, label string, stdout, stderr io.Writer) (int, error)
	removeKey     func(path string, slotID int, stdout, stderr io.Writer) error
	labelKey      func(path string, slotID int, label string, stderr io.Writer) error
}

func (ui menuUI) withDefaults() menuUI {
	if ui.listVaults == nil {
		ui.listVaults = discoverVaults
	}
	if ui.selectItem == nil {
		ui.selectItem = selectMenuItemWithFzf
	}
	if ui.chooseAction == nil {
		ui.chooseAction = chooseMenuActionWithGum
	}
	if ui.inputText == nil {
		ui.inputText = inputTextWithGum
	}
	if ui.inputOptional == nil {
		ui.inputOptional = inputOptionalTextWithGum
	}
	if ui.confirm == nil {
		ui.confirm = confirmWithGum
	}
	if ui.openVault == nil {
		ui.openVault = openVault
	}
	if ui.closeVault == nil {
		ui.closeVault = closeVault
	}
	if ui.initVault == nil {
		ui.initVault = initVault
	}
	if ui.relabelVault == nil {
		ui.relabelVault = relabelVault
	}
	if ui.openFiles == nil {
		ui.openFiles = openInFileManager
	}
	if ui.readMeta == nil {
		ui.readMeta = readLuksMetadata
	}
	if ui.listFido2 == nil {
		ui.listFido2 = listFido2Devices
	}
	if ui.enrollKey == nil {
		ui.enrollKey = enrollFido2Key
	}
	if ui.removeKey == nil {
		ui.removeKey = removeKeySlot
	}
	if ui.labelKey == nil {
		ui.labelKey = setKeyslotLabel
	}
	return ui
}

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	stat, err := f.Stat()
	if err != nil {
		return false
	}
	return (stat.Mode() & os.ModeCharDevice) != 0
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isCancelExitError(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && (exitErr.ExitCode() == 1 || exitErr.ExitCode() == 130)
}

func parseMenuFzfOutput(raw string) menuChoice {
	trimmed := strings.TrimSuffix(raw, "\n")
	if trimmed == "" {
		return menuChoice{}
	}
	lines := strings.Split(trimmed, "\n")
	choice := menuChoice{
		Query: strings.TrimSpace(lines[0]),
	}
	if len(lines) >= 2 {
		choice.Key = strings.TrimSpace(lines[1])
	}
	if len(lines) >= 3 {
		choice.Path = strings.TrimSpace(lines[2])
	}
	return choice
}

func formatMenuVaultLine(v vaultInfo) string {
	var stateCell string
	switch v.State {
	case stateOpen:
		stateCell = fmt.Sprintf("\x1b[32m%-10s\x1b[0m", v.State)
	case stateUnlocked, stateAttached:
		stateCell = fmt.Sprintf("\x1b[33m%-10s\x1b[0m", v.State)
	default:
		stateCell = fmt.Sprintf("\x1b[2m%-10s\x1b[0m", v.State)
	}
	mp := v.Mountpoint
	if mp == "" {
		mp = "-"
	}
	display := fmt.Sprintf("%-20s %s %-10s %s", v.Name, stateCell, formatBytes(v.SizeBytes), mp)
	return v.Path + "\t" + display
}

func menuFzfArgs(selfExe string) []string {
	previewCmd := fmt.Sprintf("%s _preview {1}", shellQuote(selfExe))
	header := fmt.Sprintf(
		"ENTER: open/close | ^N: new | ^K: keys | ^O: files | ^X: actions | ^/: preview\n%-20s %-10s %-10s %s",
		"NAME", "STATE", "SIZE", "MOUNTPOINT",
	)
	return []string{
		"--height=75%",
		"--tmux=90%,70%",
		"--layout=reverse",
		"--min-height=20+",
		"--border",
		"--no-separator",
		"--header-border=horizontal",
		"--border-label-pos=2",
		"--color=label:blue",
		"--border-label=🔐 LUKS Vault",
		"--header=" + header,
		"--bind=ctrl-/:change-preview-window(down,60%|hidden|)",
		"--print-query",
		"--expect=" + menuExpectKeys,
		"--ansi",
		"--delimiter=\t",
		"--nth=2",
		"--with-nth=2",
		"--accept-nth=1",
		"--preview=" + previewCmd,
		"--preview-window=right,60%",
		"--preview-border=line",
	}
}

func selectMenuItemWithFzf(fzfArgs []string, input io.Reader, stderr io.Writer) (menuChoice, error) {
	fzfBin, err := exec.LookPath("fzf")
	if err != nil {
		return menuChoice{}, err
	}
	cmd := exec.Command(fzfBin, fzfArgs...)
	cmd.Stdin = input
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			switch exitErr.ExitCode() {
			case 130:
				return menuChoice{}, errMenuCanceled
			case 1:
				choice := parseMenuFzfOutput(out.String())
				if choice.Query == "" && choice.Key == "" && choice.Path == "" {
					return menuChoice{}, errMenuCanceled
				}
				return choice, nil
			}
		}
		return menuChoice{}, fmt.Errorf("fzf failed: %w", err)
	}
	return parseMenuFzfOutput(out.String()), nil
}

func runGumOutput(args []string, stderr io.Writer) (string, error) {
	gumBin, err := exec.LookPath("gum")
	if err != nil {
		return "", err
	}
	cmd := exec.Command(gumBin, args...)
	cmd.Stdin = os.Stdin
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if isCancelExitError(err) {
			return "", errMenuCanceled
		}
		return "", fmt.Errorf("gum %s failed: %w", args[0], err)
	}
	return strings.TrimSpace(out.String()), nil
}

func chooseMenuActionWithGum(header string, options []string, stderr io.Writer) (string, error) {
	args := make([]string, 0, 2+len(options))
	args = append(args, "choose", "--header="+header)
	args = append(args, options...)
	return runGumOutput(args, stderr)
}

func inputTextWithGum(prompt, placeholder, value string, stderr io.Writer) (string, error) {
	val, err := inputOptionalTextWithGum(prompt, placeholder, value, stderr)
	if err != nil {
		return "", err
	}
	if val == "" {
		return "", errMenuCanceled
	}
	return val, nil
}

func inputOptionalTextWithGum(prompt, placeholder, value string, stderr io.Writer) (string, error) {
	args := []string{
		"input",
		"--prompt=" + prompt,
		"--placeholder=" + placeholder,
	}
	if value != "" {
		args = append(args, "--value="+value)
	}
	return runGumOutput(args, stderr)
}

func confirmWithGum(prompt string, defaultYes bool, stderr io.Writer) (bool, error) {
	gumBin, err := exec.LookPath("gum")
	if err != nil {
		return false, err
	}
	args := []string{"confirm", prompt}
	if defaultYes {
		args = append(args, "--default=true")
	} else {
		args = append(args, "--default=false")
	}
	cmd := exec.Command(gumBin, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			switch exitErr.ExitCode() {
			case 1:
				return false, nil
			case 130:
				return false, errMenuCanceled
			}
		}
		return false, fmt.Errorf("gum confirm failed: %w", err)
	}
	return true, nil
}

func openInFileManager(mountpoint string) error {
	cmd := exec.Command("xdg-open", mountpoint)
	return cmd.Start()
}

func pickFido2DeviceInteractive(ui menuUI, stderr io.Writer) (string, error) {
	for {
		devices, err := ui.listFido2()
		if err != nil {
			return "", err
		}
		switch len(devices) {
		case 0:
			retry, err := ui.confirm("No FIDO2 key detected. Plug in a YubiKey and retry?", true, stderr)
			if err != nil {
				return "", err
			}
			if !retry {
				return "", errMenuCanceled
			}
		case 1:
			fmt.Fprintf(stderr, "Using FIDO2 device %s (%s)\n", devices[0].Path, devices[0].Description)
			return devices[0].Path, nil
		default:
			options := make([]string, 0, len(devices))
			byOption := make(map[string]string, len(devices))
			for _, d := range devices {
				opt := fmt.Sprintf("%s  %s", d.Path, d.Description)
				options = append(options, opt)
				byOption[opt] = d.Path
			}
			chosen, err := ui.chooseAction("Select FIDO2 device to enroll", options, stderr)
			if err != nil {
				return "", err
			}
			return byOption[chosen], nil
		}
	}
}

func enrollOneFido2Interactive(ui menuUI, vaultPath, unlockKeyFile string, stdout, stderr io.Writer) error {
	devicePath, err := pickFido2DeviceInteractive(ui, stderr)
	if err != nil {
		return err
	}
	label, err := ui.inputOptional("Key label (optional, e.g. yk5c-main)> ", "yk5c-main", "", stderr)
	if err != nil {
		return err
	}
	if unlockKeyFile != "" {
		_, err = enrollFido2KeyWithUnlock(vaultPath, devicePath, label, unlockKeyFile, stdout, stderr)
		return err
	}
	_, err = ui.enrollKey(vaultPath, devicePath, label, stdout, stderr)
	return err
}

func promptEnrollFido2Loop(ui menuUI, vaultPath string, askFirst bool, stdout, stderr io.Writer) error {
	_, err := promptEnrollFido2LoopWithUnlock(ui, vaultPath, "", askFirst, stdout, stderr)
	return err
}

func promptEnrollFido2LoopWithUnlock(ui menuUI, vaultPath, unlockKeyFile string, askFirst bool, stdout, stderr io.Writer) (int, error) {
	if askFirst {
		ok, err := ui.confirm("Enroll a YubiKey (FIDO2) now? (passphrase remains as fallback)", true, stderr)
		if err != nil || !ok {
			return 0, err
		}
	}
	enrolled := 0
	for {
		if err := enrollOneFido2Interactive(ui, vaultPath, unlockKeyFile, stdout, stderr); err != nil {
			if errors.Is(err, errMenuCanceled) {
				return enrolled, nil
			}
			return enrolled, err
		}
		enrolled++
		more, err := ui.confirm("Enroll another YubiKey (e.g. backup key)?", false, stderr)
		if err != nil || !more {
			return enrolled, err
		}
		fmt.Fprintln(stderr, "Swap or plug in the next YubiKey before continuing.")
	}
}

func runInitFido2First(ui menuUI, path, size, label string, stdout, stderr io.Writer) error {
	ui = ui.withDefaults()
	absPath, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	keyBytes, keyFile, cleanupKey, err := createTempBootstrapKey()
	if err != nil {
		return err
	}
	defer cleanupKey()

	if err := initVaultWithKey(absPath, size, label, keyBytes, keyFile, stdout, stderr); err != nil {
		return err
	}
	cleanupFile := true
	defer func() {
		if cleanupFile {
			_ = os.Remove(absPath)
		}
	}()

	fmt.Fprintln(stderr, "YubiKey detected: enrolling FIDO2 key first (no passphrase required).")
	enrolled, err := promptEnrollFido2LoopWithUnlock(ui, absPath, keyFile, false, stdout, stderr)
	if err != nil && !errors.Is(err, errMenuCanceled) {
		return err
	}
	if enrolled == 0 {
		return errors.New("canceled before enrolling any FIDO2 key; removed unfinished vault")
	}

	if addPass, err := ui.confirm("Add a fallback passphrase too? (optional; skip for YubiKey-only)", false, stderr); err == nil && addPass {
		if err := addFallbackPassphrase(absPath, keyFile, stderr); err != nil {
			fmt.Fprintf(stderr, "warning: failed to add fallback passphrase: %v\n", err)
		}
	}

	if err := removeBootstrapKey(absPath, keyFile, stderr); err != nil {
		return err
	}
	cleanupFile = false
	fmt.Fprintf(stdout, "Ready: %s (FIDO2 keys=%d)\n", absPath, enrolled)
	return nil
}

func chooseKeySlotInteractive(ui menuUI, header string, slots []luksKeySlot, stderr io.Writer) (luksKeySlot, error) {
	options := make([]string, 0, len(slots))
	byOption := make(map[string]luksKeySlot, len(slots))
	for _, s := range slots {
		opt := formatKeySlotSummary(s)
		options = append(options, opt)
		byOption[opt] = s
	}
	chosen, err := ui.chooseAction(header, options, stderr)
	if err != nil {
		return luksKeySlot{}, err
	}
	return byOption[chosen], nil
}

func runMenuKeys(ui menuUI, vaultPath string, stdout, stderr io.Writer) error {
	ui = ui.withDefaults()
	for {
		meta, err := ui.readMeta(vaultPath)
		if err != nil {
			return err
		}
		var headerLines []string
		headerLines = append(headerLines, fmt.Sprintf("Keys for %s (%s)", filepath.Base(vaultPath), formatKeysOverview(meta)))
		for _, s := range meta.Slots {
			headerLines = append(headerLines, "  - "+formatKeySlotSummary(s))
		}
		header := strings.Join(headerLines, "\n")

		actions := []string{keyActionAdd, keyActionLabel}
		if len(meta.Slots) > 1 {
			actions = append(actions, keyActionRemove)
		}
		actions = append(actions, keyActionBack)

		action, err := ui.chooseAction(header, actions, stderr)
		if errors.Is(err, errMenuCanceled) || action == keyActionBack {
			return nil
		}
		if err != nil {
			return err
		}

		switch action {
		case keyActionAdd:
			if err := promptEnrollFido2Loop(ui, vaultPath, false, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
				fmt.Fprintf(stderr, "error: %v\n", err)
			}
		case keyActionLabel:
			slot, err := chooseKeySlotInteractive(ui, "Select key slot to label", meta.Slots, stderr)
			if errors.Is(err, errMenuCanceled) {
				continue
			}
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				continue
			}
			newLabel, err := ui.inputText("Key label> ", "yk5c-main", slot.Label, stderr)
			if errors.Is(err, errMenuCanceled) {
				continue
			}
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				continue
			}
			if err := ui.labelKey(vaultPath, slot.SlotID, newLabel, stderr); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
			} else {
				fmt.Fprintf(stdout, "Labeled slot %d as %q\n", slot.SlotID, strings.TrimSpace(newLabel))
			}
		case keyActionRemove:
			slot, err := chooseKeySlotInteractive(ui, "Select key slot to remove", meta.Slots, stderr)
			if errors.Is(err, errMenuCanceled) {
				continue
			}
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				continue
			}
			prompt := fmt.Sprintf("Remove %s from %s?", formatKeySlotSummary(slot), filepath.Base(vaultPath))
			if slot.Type == "password" && countSlotsByType(meta.Slots, "password") <= 1 {
				prompt = fmt.Sprintf("WARNING: remove the ONLY passphrase slot (slot %d)? You will lose passphrase fallback!", slot.SlotID)
			}
			ok, err := ui.confirm(prompt, false, stderr)
			if errors.Is(err, errMenuCanceled) || !ok {
				continue
			}
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				continue
			}
			if err := ui.removeKey(vaultPath, slot.SlotID, stdout, stderr); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
			}
		}
	}
}

func countSlotsByType(slots []luksKeySlot, kind string) int {
	n := 0
	for _, s := range slots {
		if s.Type == kind {
			n++
		}
	}
	return n
}

func parseSlotArg(raw string) (int, error) {
	id, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || id < 0 {
		return -1, fmt.Errorf("invalid slot id %q", raw)
	}
	return id, nil
}

func runMenuInit(ui menuUI, stdout, stderr io.Writer) error {
	defPath := defaultInitPath()
	path, err := ui.inputText("Vault path> ", defPath, defPath, stderr)
	if err != nil {
		return err
	}
	size, err := ui.inputText("Size (e.g. 512M, 2G)> ", defaultInitSize, defaultInitSize, stderr)
	if err != nil {
		return err
	}
	if devices, err := ui.listFido2(); err == nil && len(devices) > 0 {
		return runInitFido2First(ui, path, size, "", stdout, stderr)
	}
	if err := ui.initVault(path, size, "", stdout, stderr); err != nil {
		return err
	}
	return promptEnrollFido2Loop(ui, path, true, stdout, stderr)
}

func runMenuLoop(selfExe string, ui menuUI, stdout, stderr io.Writer) error {
	ui = ui.withDefaults()
	for {
		vaults, err := ui.listVaults()
		if err != nil {
			return err
		}

		var buf strings.Builder
		byPath := make(map[string]vaultInfo, len(vaults))
		for _, v := range vaults {
			byPath[v.Path] = v
			buf.WriteString(formatMenuVaultLine(v))
			buf.WriteByte('\n')
		}

		choice, err := ui.selectItem(menuFzfArgs(selfExe), strings.NewReader(buf.String()), stderr)
		if errors.Is(err, errMenuCanceled) {
			return nil
		}
		if err != nil {
			return err
		}

		selected, hasSelected := byPath[choice.Path]

		switch choice.Key {
		case "ctrl-n":
			if err := runMenuInit(ui, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
				fmt.Fprintf(stderr, "error: %v\n", err)
			}
			continue
		case "ctrl-k":
			if !hasSelected {
				fmt.Fprintf(stderr, "no vault selected\n")
				continue
			}
			if err := runMenuKeys(ui, selected.Path, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
				fmt.Fprintf(stderr, "error: %v\n", err)
			}
			continue
		case "ctrl-o":
			if !hasSelected || selected.Mountpoint == "" {
				fmt.Fprintf(stderr, "vault is not mounted\n")
				continue
			}
			if err := ui.openFiles(selected.Mountpoint); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
			}
			continue
		case "ctrl-x":
			var actions []string
			if hasSelected {
				if selected.State == stateOpen {
					actions = append(actions, menuActionFiles, menuActionClose)
				} else {
					actions = append(actions, menuActionOpen, menuActionOpenManual)
				}
				actions = append(actions, menuActionKeys, menuActionLabel)
			}
			actions = append(actions, menuActionInit, menuActionCloseAll)
			header := "Vault action"
			if hasSelected {
				header = fmt.Sprintf("Action for %s", selected.Name)
			}
			action, err := ui.chooseAction(header, actions, stderr)
			if errors.Is(err, errMenuCanceled) {
				continue
			}
			if err != nil {
				return err
			}
			switch action {
			case menuActionOpen:
				if _, err := ui.openVault(selected.Path, false, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			case menuActionOpenManual:
				if _, err := ui.openVault(selected.Path, true, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			case menuActionClose:
				if err := ui.closeVault(selected.Path, stdout, stderr); err != nil {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			case menuActionFiles:
				if err := ui.openFiles(selected.Mountpoint); err != nil {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			case menuActionKeys:
				if err := runMenuKeys(ui, selected.Path, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			case menuActionLabel:
				suggested := sanitizeExt4Label(selected.Path)
				newLabel, err := ui.inputText("New ext4 label (max 16 bytes)> ", suggested, suggested, stderr)
				if errors.Is(err, errMenuCanceled) {
					continue
				}
				if err != nil {
					fmt.Fprintf(stderr, "error: %v\n", err)
					continue
				}
				if err := ui.relabelVault(selected.Path, newLabel, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			case menuActionInit:
				if err := runMenuInit(ui, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			case menuActionCloseAll:
				for _, v := range vaults {
					if v.State != stateLocked {
						if err := ui.closeVault(v.Path, stdout, stderr); err != nil {
							fmt.Fprintf(stderr, "error: %v\n", err)
						}
					}
				}
			}
			continue
		default:
			if !hasSelected {
				if len(vaults) == 0 {
					if err := runMenuInit(ui, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
						fmt.Fprintf(stderr, "error: %v\n", err)
					}
				}
				continue
			}
			if selected.State == stateOpen {
				if err := ui.closeVault(selected.Path, stdout, stderr); err != nil {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			} else {
				if _, err := ui.openVault(selected.Path, false, stdout, stderr); err != nil && !errors.Is(err, errMenuCanceled) {
					fmt.Fprintf(stderr, "error: %v\n", err)
				}
			}
		}
	}
}
