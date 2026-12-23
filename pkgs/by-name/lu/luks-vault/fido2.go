package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	defaultFido2RP      = "io.systemd.cryptsetup"
	vaultLabelTokenType = "luks-vault-label"
	maxKeyLabelLen      = 64
)

var errNoFido2Match = errors.New("no matching FIDO2 token or device available")

type luksDumpJSON struct {
	Keyslots map[string]luksKeyslotJSON `json:"keyslots"`
	Tokens   map[string]luksTokenJSON   `json:"tokens"`
}

type luksKeyslotJSON struct {
	Type string `json:"type"`
}

type luksTokenJSON struct {
	Type      string   `json:"type"`
	Keyslots  []string `json:"keyslots"`
	Label     string   `json:"label"`
	Fido2Cred string   `json:"fido2-credential"`
	Fido2Salt string   `json:"fido2-salt"`
	Fido2RP   string   `json:"fido2-rp"`
	ClientPIN *bool    `json:"fido2-clientPin-required"`
	UP        *bool    `json:"fido2-up-required"`
	UV        *bool    `json:"fido2-uv-required"`
}

type fido2TokenInfo struct {
	TokenID    int
	Keyslot    int
	Credential string
	Salt       string
	RP         string
	ClientPIN  bool
	UP         bool
	UV         bool
	Label      string
}

type keyLabelToken struct {
	TokenID int
	Keyslot int
	Label   string
}

type luksKeySlot struct {
	SlotID           int
	Type             string // "password", "fido2", "recovery", etc.
	TokenID          int    // -1 when no token is attached
	Label            string
	CredentialPrefix string
	ClientPIN        bool
	UP               bool
	UV               bool
}

type luksMetadata struct {
	Slots       []luksKeySlot
	Fido2Tokens []fido2TokenInfo
	LabelTokens []keyLabelToken
}

type fido2Device struct {
	Path        string
	Description string
}

func boolOrDefault(v *bool, def bool) bool {
	if v == nil {
		return def
	}
	return *v
}

func parseLuksDumpJSON(data []byte) (luksMetadata, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return luksMetadata{}, errors.New("empty LUKS2 JSON metadata")
	}
	var raw luksDumpJSON
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return luksMetadata{}, fmt.Errorf("parse LUKS2 JSON metadata: %w", err)
	}

	labelsBySlot := make(map[int]string)
	var labelTokens []keyLabelToken
	var fido2Tokens []fido2TokenInfo
	fido2BySlot := make(map[int]fido2TokenInfo)
	tokenTypeBySlot := make(map[int]string)
	tokenIDBySlot := make(map[int]int)

	// Sort token IDs so higher token IDs deterministically win if duplicate labels exist.
	tokenIDs := make([]int, 0, len(raw.Tokens))
	for idStr := range raw.Tokens {
		if id, err := strconv.Atoi(idStr); err == nil {
			tokenIDs = append(tokenIDs, id)
		}
	}
	sort.Ints(tokenIDs)

	for _, id := range tokenIDs {
		tok := raw.Tokens[strconv.Itoa(id)]
		switch tok.Type {
		case vaultLabelTokenType:
			for _, ksStr := range tok.Keyslots {
				ks, err := strconv.Atoi(ksStr)
				if err != nil {
					continue
				}
				labelTokens = append(labelTokens, keyLabelToken{
					TokenID: id,
					Keyslot: ks,
					Label:   tok.Label,
				})
				labelsBySlot[ks] = tok.Label
			}
		case "systemd-fido2":
			rp := tok.Fido2RP
			if rp == "" {
				rp = defaultFido2RP
			}
			for _, ksStr := range tok.Keyslots {
				ks, err := strconv.Atoi(ksStr)
				if err != nil {
					continue
				}
				info := fido2TokenInfo{
					TokenID:    id,
					Keyslot:    ks,
					Credential: tok.Fido2Cred,
					Salt:       tok.Fido2Salt,
					RP:         rp,
					ClientPIN:  boolOrDefault(tok.ClientPIN, true),
					UP:         boolOrDefault(tok.UP, true),
					UV:         boolOrDefault(tok.UV, false),
				}
				fido2Tokens = append(fido2Tokens, info)
				fido2BySlot[ks] = info
				tokenTypeBySlot[ks] = "fido2"
				tokenIDBySlot[ks] = id
			}
		default:
			kind := strings.TrimPrefix(tok.Type, "systemd-")
			if kind == "" {
				kind = tok.Type
			}
			for _, ksStr := range tok.Keyslots {
				ks, err := strconv.Atoi(ksStr)
				if err != nil {
					continue
				}
				if _, exists := tokenTypeBySlot[ks]; !exists {
					tokenTypeBySlot[ks] = kind
					tokenIDBySlot[ks] = id
				}
			}
		}
	}

	for i := range fido2Tokens {
		fido2Tokens[i].Label = labelsBySlot[fido2Tokens[i].Keyslot]
	}

	slotIDs := make([]int, 0, len(raw.Keyslots))
	for idStr := range raw.Keyslots {
		if id, err := strconv.Atoi(idStr); err == nil {
			slotIDs = append(slotIDs, id)
		}
	}
	sort.Ints(slotIDs)

	slots := make([]luksKeySlot, 0, len(slotIDs))
	for _, id := range slotIDs {
		slot := luksKeySlot{
			SlotID:  id,
			Type:    "password",
			TokenID: -1,
			Label:   labelsBySlot[id],
		}
		if kind, ok := tokenTypeBySlot[id]; ok {
			slot.Type = kind
			slot.TokenID = tokenIDBySlot[id]
		}
		if ft, ok := fido2BySlot[id]; ok {
			slot.CredentialPrefix = shortPrefix(ft.Credential, 10)
			slot.ClientPIN = ft.ClientPIN
			slot.UP = ft.UP
			slot.UV = ft.UV
		}
		slots = append(slots, slot)
	}

	return luksMetadata{
		Slots:       slots,
		Fido2Tokens: fido2Tokens,
		LabelTokens: labelTokens,
	}, nil
}

func shortPrefix(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func readLuksMetadata(path string) (luksMetadata, error) {
	cmd := exec.Command("cryptsetup", "luksDump", "--dump-json-metadata", path)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return luksMetadata{}, fmt.Errorf("cryptsetup luksDump --dump-json-metadata %s: %w", path, err)
	}
	return parseLuksDumpJSON(out)
}

func validateKeyLabel(label string) error {
	trimmed := strings.TrimSpace(label)
	if trimmed == "" {
		return errors.New("key label must not be empty")
	}
	if len(trimmed) > maxKeyLabelLen {
		return fmt.Errorf("key label %q exceeds %d bytes", trimmed, maxKeyLabelLen)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("key label %q contains control characters", trimmed)
		}
	}
	return nil
}

func buildLabelTokenJSON(slotID int, label string) ([]byte, error) {
	payload := struct {
		Type     string   `json:"type"`
		Keyslots []string `json:"keyslots"`
		Label    string   `json:"label"`
	}{
		Type:     vaultLabelTokenType,
		Keyslots: []string{strconv.Itoa(slotID)},
		Label:    strings.TrimSpace(label),
	}
	return json.Marshal(payload)
}

func setKeyslotLabel(path string, slotID int, label string, stderr io.Writer) error {
	if err := validateKeyLabel(label); err != nil {
		return err
	}
	meta, err := readLuksMetadata(path)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(meta.Slots, func(s luksKeySlot) bool { return s.SlotID == slotID }) {
		return fmt.Errorf("keyslot %d does not exist in %s", slotID, path)
	}

	// Remove existing label tokens for this slot before importing the replacement.
	for _, lt := range meta.LabelTokens {
		if lt.Keyslot == slotID {
			_, _ = runCommandCapture("cryptsetup", []string{
				"token", "remove", "--token-id", strconv.Itoa(lt.TokenID), path,
			}, false, stderr)
		}
	}

	payload, err := buildLabelTokenJSON(slotID, label)
	if err != nil {
		return err
	}
	cmd := exec.Command("cryptsetup", "token", "import", path)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin = bytes.NewReader(payload)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return fmt.Errorf("cryptsetup token import: %s (%w)", msg, err)
		}
		return fmt.Errorf("cryptsetup token import: %w", err)
	}
	return nil
}

func cleanupLabelTokensForSlot(path string, slotID int, stderr io.Writer) {
	meta, err := readLuksMetadata(path)
	if err != nil {
		return
	}
	for _, lt := range meta.LabelTokens {
		if lt.Keyslot == slotID {
			_, _ = runCommandCapture("cryptsetup", []string{
				"token", "remove", "--token-id", strconv.Itoa(lt.TokenID), path,
			}, false, stderr)
		}
	}
}

func parseFido2TokenList(raw string) []fido2Device {
	var devices []fido2Device
	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		devPath, desc, found := strings.Cut(trimmed, ":")
		if !found {
			continue
		}
		devPath = strings.TrimSpace(devPath)
		desc = strings.TrimSpace(desc)
		if devPath == "" {
			continue
		}
		devices = append(devices, fido2Device{
			Path:        devPath,
			Description: desc,
		})
	}
	return devices
}

func listFido2Devices() ([]fido2Device, error) {
	cmd := exec.Command("fido2-token", "-L")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("fido2-token -L failed: %w", err)
	}
	return parseFido2TokenList(string(out)), nil
}

func fido2EnrollArgs(devicePath, vaultPath string) []string {
	return fido2EnrollArgsWithUnlock(devicePath, "", vaultPath)
}

func fido2EnrollArgsWithUnlock(devicePath, unlockKeyFile, vaultPath string) []string {
	if devicePath == "" {
		devicePath = "auto"
	}
	// Always require both FIDO2 client PIN and physical user presence (touch).
	args := []string{
		"--fido2-device=" + devicePath,
		"--fido2-with-client-pin=yes",
		"--fido2-with-user-presence=yes",
	}
	if unlockKeyFile != "" {
		args = append(args, "--unlock-key-file="+unlockKeyFile)
	}
	return append(args, vaultPath)
}

func fido2AssertArgs(devicePath string, tok fido2TokenInfo) []string {
	return []string{
		"-G",
		"-h",
		"-t", fmt.Sprintf("up=%t", tok.UP),
		"-t", fmt.Sprintf("pin=%t", tok.ClientPIN),
		"-t", fmt.Sprintf("uv=%t", tok.UV),
		devicePath,
	}
}

func buildFido2AssertInput(clientDataHashB64 string, tok fido2TokenInfo, withSalt bool) string {
	rp := tok.RP
	if rp == "" {
		rp = defaultFido2RP
	}
	if withSalt {
		return fmt.Sprintf("%s\n%s\n%s\n%s\n", clientDataHashB64, rp, tok.Credential, tok.Salt)
	}
	return fmt.Sprintf("%s\n%s\n%s\n", clientDataHashB64, rp, tok.Credential)
}

func parseFido2HmacSecretOutput(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty fido2-assert output")
	}
	lines := strings.Split(trimmed, "\n")
	// Non-resident fido2-assert -G -h emits 5 lines:
	// 1: clientDataHash, 2: rp, 3: authData, 4: sig, 5: hmac-secret (base64).
	if len(lines) < 5 {
		return nil, fmt.Errorf("unexpected fido2-assert output line count: %d", len(lines))
	}
	secret := strings.TrimSpace(lines[4])
	if secret == "" {
		return nil, errors.New("empty hmac-secret in fido2-assert output")
	}
	if _, err := base64.StdEncoding.DecodeString(secret); err != nil {
		return nil, fmt.Errorf("invalid base64 hmac-secret from fido2-assert: %w", err)
	}
	return []byte(secret), nil
}

func randomClientDataHashB64() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf[:]), nil
}

// probeFido2TokenMatch runs a silent CTAP2 pre-flight check (up=false, pin=false)
// so multi-key vaults prompt for PIN/touch only on the key actually plugged in.
func probeFido2TokenMatch(devicePath string, tok fido2TokenInfo, clientDataHashB64 string) bool {
	cmd := exec.Command("fido2-assert", "-G", "-t", "up=false", "-t", "pin=false", "-t", "uv=false", devicePath)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin = strings.NewReader(buildFido2AssertInput(clientDataHashB64, tok, false))
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

func deriveFido2Passphrase(devicePath string, tok fido2TokenInfo, stderr io.Writer) ([]byte, error) {
	cdh, err := randomClientDataHashB64()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("fido2-assert", fido2AssertArgs(devicePath, tok)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin = strings.NewReader(buildFido2AssertInput(cdh, tok, true))
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("fido2-assert failed: %w", err)
	}
	return parseFido2HmacSecretOutput(outBuf.String())
}

func unlockLoopDeviceWithKeyBytes(loopDev string, key []byte, stderr io.Writer) (string, bool, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return "", false, fmt.Errorf("create key pipe: %w", err)
	}
	if _, err := w.Write(key); err != nil {
		_ = r.Close()
		_ = w.Close()
		return "", false, fmt.Errorf("write key pipe: %w", err)
	}
	if err := w.Close(); err != nil {
		_ = r.Close()
		return "", false, fmt.Errorf("close key pipe: %w", err)
	}
	defer r.Close()

	// Pass the derived base64 secret via an inherited pipe fd so it never touches disk
	// or appears in process arguments.
	cmd := exec.Command("udisksctl", "unlock", "--block-device", loopDev, "--key-file", "/dev/fd/3")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.ExtraFiles = []*os.File{r}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		if m := alreadyUnlockedRe.FindStringSubmatch(errBuf.String()); m != nil {
			return m[1], false, nil
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return "", false, fmt.Errorf("udisksctl unlock --key-file: %s (%w)", msg, err)
		}
		return "", false, fmt.Errorf("udisksctl unlock --key-file: %w", err)
	}
	dm, err := parseUnlockOutput(outBuf.String())
	return dm, true, err
}

// resolveFido2Secret probes plugged-in FIDO2 keys and derives the hmac-secret
// before udisksctl loop-setup runs, so GNOME does not pop up a passphrase
// dialog for a new encrypted loop device while waiting for PIN and touch.
func resolveFido2Secret(vaultPath string, stderr io.Writer) ([]byte, error) {
	meta, err := readLuksMetadata(vaultPath)
	if err != nil || len(meta.Fido2Tokens) == 0 {
		return nil, errNoFido2Match
	}
	devices, err := listFido2Devices()
	if err != nil || len(devices) == 0 {
		return nil, errNoFido2Match
	}
	cdh, err := randomClientDataHashB64()
	if err != nil {
		return nil, err
	}

	var matchedDev fido2Device
	var matchedTok fido2TokenInfo
	found := false
	for _, dev := range devices {
		for _, tok := range meta.Fido2Tokens {
			if probeFido2TokenMatch(dev.Path, tok, cdh) {
				matchedDev = dev
				matchedTok = tok
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return nil, errNoFido2Match
	}

	keyDesc := fmt.Sprintf("slot %d", matchedTok.Keyslot)
	if matchedTok.Label != "" {
		keyDesc = fmt.Sprintf("%q (slot %d)", matchedTok.Label, matchedTok.Keyslot)
	}
	fmt.Fprintf(stderr, "Unlocking with FIDO2 key %s on %s (enter PIN and touch key)...\n", keyDesc, matchedDev.Path)

	return deriveFido2Passphrase(matchedDev.Path, matchedTok, stderr)
}

func findAddedSlot(before, after []luksKeySlot) (int, bool) {
	seen := make(map[int]struct{}, len(before))
	for _, s := range before {
		seen[s.SlotID] = struct{}{}
	}
	for _, s := range after {
		if _, ok := seen[s.SlotID]; !ok {
			return s.SlotID, true
		}
	}
	return -1, false
}

func enrollFido2Key(vaultPath, devicePath, label string, stdout, stderr io.Writer) (int, error) {
	return enrollFido2KeyWithUnlock(vaultPath, devicePath, label, "", stdout, stderr)
}

func enrollFido2KeyWithUnlock(vaultPath, devicePath, label, unlockKeyFile string, stdout, stderr io.Writer) (int, error) {
	canon := canonicalPath(vaultPath)
	if _, err := os.Stat(canon); err != nil {
		return -1, fmt.Errorf("vault file not found: %w", err)
	}
	if !isLuksFile(canon) {
		return -1, fmt.Errorf("%s is not a valid LUKS container", canon)
	}
	if label != "" {
		if err := validateKeyLabel(label); err != nil {
			return -1, err
		}
	}

	beforeMeta, err := readLuksMetadata(canon)
	if err != nil {
		return -1, err
	}

	args := fido2EnrollArgsWithUnlock(devicePath, unlockKeyFile, canon)
	cmd := exec.Command("systemd-cryptenroll", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return -1, fmt.Errorf("systemd-cryptenroll failed: %w", err)
	}

	afterMeta, err := readLuksMetadata(canon)
	if err != nil {
		return -1, err
	}
	newSlot, ok := findAddedSlot(beforeMeta.Slots, afterMeta.Slots)
	if !ok {
		return -1, errors.New("FIDO2 enrollment finished but no new keyslot was detected")
	}

	if label != "" {
		if err := setKeyslotLabel(canon, newSlot, label, stderr); err != nil {
			fmt.Fprintf(stderr, "warning: enrolled slot %d, but failed to save label: %v\n", newSlot, err)
		} else {
			fmt.Fprintf(stdout, "Enrolled FIDO2 key on slot %d (%q)\n", newSlot, strings.TrimSpace(label))
			return newSlot, nil
		}
	}
	fmt.Fprintf(stdout, "Enrolled FIDO2 key on slot %d\n", newSlot)
	return newSlot, nil
}

func canRemoveKeySlot(slots []luksKeySlot, slotID int) error {
	if len(slots) <= 1 {
		return errors.New("refusing to remove the last remaining keyslot")
	}
	if !slices.ContainsFunc(slots, func(s luksKeySlot) bool { return s.SlotID == slotID }) {
		return fmt.Errorf("keyslot %d not found", slotID)
	}
	return nil
}

func removeKeySlot(vaultPath string, slotID int, stdout, stderr io.Writer) error {
	canon := canonicalPath(vaultPath)
	meta, err := readLuksMetadata(canon)
	if err != nil {
		return err
	}
	if err := canRemoveKeySlot(meta.Slots, slotID); err != nil {
		return err
	}

	cmd := exec.Command("systemd-cryptenroll", fmt.Sprintf("--wipe-slot=%d", slotID), canon)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("systemd-cryptenroll --wipe-slot=%d failed: %w", slotID, err)
	}
	cleanupLabelTokensForSlot(canon, slotID, stderr)
	fmt.Fprintf(stdout, "Removed keyslot %d from %s\n", slotID, filepath.Base(canon))
	return nil
}

func formatKeySlotSummary(s luksKeySlot) string {
	var parts []string
	parts = append(parts, fmt.Sprintf("slot %d", s.SlotID))
	parts = append(parts, s.Type)
	if s.Label != "" {
		parts = append(parts, fmt.Sprintf("%q", s.Label))
	}
	if s.Type == "fido2" {
		var flags []string
		if s.ClientPIN {
			flags = append(flags, "pin")
		}
		if s.UP {
			flags = append(flags, "touch")
		}
		if s.UV {
			flags = append(flags, "uv")
		}
		if len(flags) > 0 {
			parts = append(parts, "["+strings.Join(flags, "+")+"]")
		}
		if s.CredentialPrefix != "" {
			parts = append(parts, "cred:"+s.CredentialPrefix+"...")
		}
	}
	return strings.Join(parts, "  ")
}

func formatKeysOverview(meta luksMetadata) string {
	fidoCount := 0
	passCount := 0
	otherCount := 0
	for _, s := range meta.Slots {
		switch s.Type {
		case "fido2":
			fidoCount++
		case "password":
			passCount++
		default:
			otherCount++
		}
	}
	var counts []string
	if fidoCount > 0 {
		counts = append(counts, fmt.Sprintf("%d FIDO2", fidoCount))
	}
	if passCount > 0 {
		counts = append(counts, fmt.Sprintf("%d password", passCount))
	}
	if otherCount > 0 {
		counts = append(counts, fmt.Sprintf("%d other", otherCount))
	}
	if len(counts) == 0 {
		return "none"
	}
	return strings.Join(counts, ", ")
}
