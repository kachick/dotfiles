package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseByteSize(t *testing.T) {
	tests := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"512M", 512 * 1024 * 1024, false},
		{"1G", 1024 * 1024 * 1024, false},
		{"256MiB", 256 * 1024 * 1024, false},
		{"1024K", 1024 * 1024, false},
		{"0M", 0, true},
		{"-10M", 0, true},
		{"abc", 0, true},
	}
	for _, tc := range tests {
		got, err := parseByteSize(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseByteSize(%q): expected error, got %d", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseByteSize(%q): unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseByteSize(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseUdisksctlOutputs(t *testing.T) {
	loop, err := parseLoopSetupOutput("Mapped file /mnt/shared/vault.luks as /dev/loop3.\n")
	if err != nil || loop != "/dev/loop3" {
		t.Fatalf("parseLoopSetupOutput got (%q, %v), want (/dev/loop3, nil)", loop, err)
	}

	dm, err := parseUnlockOutput("Unlocked /dev/loop3 as /dev/dm-4.\n")
	if err != nil || dm != "/dev/dm-4" {
		t.Fatalf("parseUnlockOutput got (%q, %v), want (/dev/dm-4, nil)", dm, err)
	}

	mp, err := parseMountOutput("Mounted /dev/dm-4 at /run/media/owner/vault.\n")
	if err != nil || mp != "/run/media/owner/vault" {
		t.Fatalf("parseMountOutput got (%q, %v), want (/run/media/owner/vault, nil)", mp, err)
	}
}

func TestParseLosetupAndLsblkJSON(t *testing.T) {
	tmp := t.TempDir()
	vaultFile := filepath.Join(tmp, "vault.luks")
	if err := os.WriteFile(vaultFile, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}

	losetupRaw := `{"loopdevices":[{"name":"/dev/loop0","back-file":"` + vaultFile + `"},{"name":"/dev/loop1","back-file":"/tmp/gone.luks (deleted)"}]}`
	loops, err := parseLosetupJSON([]byte(losetupRaw))
	if err != nil {
		t.Fatalf("parseLosetupJSON error: %v", err)
	}
	if len(loops) != 1 {
		t.Fatalf("expected deleted loop backing file to be skipped, got %v", loops)
	}
	if got := loops[canonicalPath(vaultFile)]; got != "/dev/loop0" {
		t.Fatalf("loops[%s] = %q, want /dev/loop0", vaultFile, got)
	}

	lsblkRaw := `{
		"blockdevices": [
			{
				"name": "/dev/loop0",
				"type": "loop",
				"children": [
					{
						"name": "/dev/mapper/luks-1234",
						"type": "crypt",
						"label": "vault-ssh",
						"mountpoints": ["/run/media/owner/vault"]
					}
				]
			}
		]
	}`
	blocks, err := parseLsblkJSON([]byte(lsblkRaw))
	if err != nil {
		t.Fatalf("parseLsblkJSON error: %v", err)
	}
	info := inspectVaultPath(vaultFile, loops, blocks)
	if info.State != stateOpen {
		t.Fatalf("state = %q, want %q", info.State, stateOpen)
	}
	if info.Mountpoint != "/run/media/owner/vault" {
		t.Fatalf("mountpoint = %q, want /run/media/owner/vault", info.Mountpoint)
	}
	if info.Label != "vault-ssh" {
		t.Fatalf("label = %q, want vault-ssh", info.Label)
	}
}

func TestSanitizeExt4Label(t *testing.T) {
	if got := sanitizeExt4Label("/mnt/shared/vault.luks"); got != "vault" {
		t.Fatalf("got %q, want vault", got)
	}
	if got := sanitizeExt4Label("/mnt/shared/a-very-long-vault-label-name.luks"); len(got) != 16 {
		t.Fatalf("expected 16-char label, got %q (len %d)", got, len(got))
	}
}

func TestValidateExt4Label(t *testing.T) {
	tests := []struct {
		label   string
		wantErr bool
	}{
		{"vault", false},
		{"1234567890123456", false},
		{"", true},
		{"   ", true},
		{"12345678901234567", true},
		{"bad/name", true},
		{"bad\x00name", true},
	}
	for _, tc := range tests {
		err := validateExt4Label(tc.label)
		if tc.wantErr && err == nil {
			t.Errorf("validateExt4Label(%q): expected error, got nil", tc.label)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("validateExt4Label(%q): unexpected error: %v", tc.label, err)
		}
	}
}

func TestLuksFormatArgs(t *testing.T) {
	got := strings.Join(luksFormatArgs("/mnt/shared/vault.luks"), " ")
	want := "luksFormat --type luks2 --batch-mode --verify-passphrase /mnt/shared/vault.luks"
	if got != want {
		t.Fatalf("luksFormatArgs = %q, want %q", got, want)
	}
}

func TestHasEncryptedInterface(t *testing.T) {
	withEnc := "/org/freedesktop/UDisks2/block_devices/loop0:\n  org.freedesktop.UDisks2.Encrypted:\n"
	if !hasEncryptedInterface(withEnc) {
		t.Fatalf("expected encrypted interface to be detected")
	}
	withoutEnc := "/org/freedesktop/UDisks2/block_devices/loop0:\n  org.freedesktop.UDisks2.Block:\n"
	if hasEncryptedInterface(withoutEnc) {
		t.Fatalf("expected encrypted interface not to be detected")
	}
}

func TestHasFilesystemInterface(t *testing.T) {
	withFS := "/org/freedesktop/UDisks2/block_devices/dm_2d0:\n  org.freedesktop.UDisks2.Filesystem:\n"
	if !hasFilesystemInterface(withFS) {
		t.Fatalf("expected filesystem interface to be detected")
	}
	withoutFS := "/org/freedesktop/UDisks2/block_devices/dm_2d0:\n  org.freedesktop.UDisks2.Block:\n"
	if hasFilesystemInterface(withoutFS) {
		t.Fatalf("expected filesystem interface not to be detected")
	}
}

func TestParseUdisksObjectPath(t *testing.T) {
	info := "/org/freedesktop/UDisks2/block_devices/dm_2d2:\n  org.freedesktop.UDisks2.Block:\n"
	got, err := parseUdisksObjectPath(info)
	if err != nil || got != "/org/freedesktop/UDisks2/block_devices/dm_2d2" {
		t.Fatalf("parseUdisksObjectPath got (%q, %v)", got, err)
	}
}

func TestMenuLoopOpenAndQuit(t *testing.T) {
	opened := ""
	calls := 0
	ui := menuUI{
		listVaults: func() ([]vaultInfo, error) {
			return []vaultInfo{
				{
					Path:      "/mnt/shared/vault.luks",
					Name:      "vault.luks",
					SizeBytes: 512 * 1024 * 1024,
					State:     stateLocked,
				},
			}, nil
		},
		selectItem: func(_ []string, _ io.Reader, _ io.Writer) (menuChoice, error) {
			calls++
			if calls == 1 {
				return menuChoice{Path: "/mnt/shared/vault.luks"}, nil
			}
			return menuChoice{}, errMenuCanceled
		},
		openVault: func(path string, passwordOnly bool, stdout, _ io.Writer) (string, error) {
			if passwordOnly {
				t.Errorf("expected default open to allow FIDO2 (passwordOnly=false)")
			}
			opened = path
			_, _ = io.WriteString(stdout, "opened\n")
			return "/run/media/owner/vault", nil
		},
	}

	var stdout, stderr bytes.Buffer
	if err := runMenuLoop("/bin/vault", ui, &stdout, &stderr); err != nil {
		t.Fatalf("runMenuLoop failed: %v", err)
	}
	if opened != "/mnt/shared/vault.luks" {
		t.Fatalf("opened = %q, want /mnt/shared/vault.luks", opened)
	}
}

func TestMenuLoopRelabelAction(t *testing.T) {
	var gotPath, gotLabel string
	var gotPromptValue string
	calls := 0
	ui := menuUI{
		listVaults: func() ([]vaultInfo, error) {
			return []vaultInfo{
				{
					Path:      "/mnt/shared/my-vault.luks",
					Name:      "my-vault.luks",
					SizeBytes: 512 * 1024 * 1024,
					State:     stateLocked,
				},
			}, nil
		},
		selectItem: func(_ []string, _ io.Reader, _ io.Writer) (menuChoice, error) {
			calls++
			if calls == 1 {
				return menuChoice{Key: "ctrl-x", Path: "/mnt/shared/my-vault.luks"}, nil
			}
			return menuChoice{}, errMenuCanceled
		},
		chooseAction: func(_ string, options []string, _ io.Writer) (string, error) {
			if slices.Contains(options, menuActionLabel) {
				return menuActionLabel, nil
			}
			t.Fatalf("options %v missing %q", options, menuActionLabel)
			return "", nil
		},
		inputText: func(_, _, value string, _ io.Writer) (string, error) {
			gotPromptValue = value
			return "renamed", nil
		},
		relabelVault: func(path, label string, _, _ io.Writer) error {
			gotPath = path
			gotLabel = label
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	if err := runMenuLoop("/bin/vault", ui, &stdout, &stderr); err != nil {
		t.Fatalf("runMenuLoop failed: %v", err)
	}
	if gotPromptValue != "my-vault" {
		t.Fatalf("prompt default = %q, want my-vault", gotPromptValue)
	}
	if gotPath != "/mnt/shared/my-vault.luks" || gotLabel != "renamed" {
		t.Fatalf("relabelVault got (%q, %q), want (/mnt/shared/my-vault.luks, renamed)", gotPath, gotLabel)
	}
}

func TestSyncVaultFile(t *testing.T) {
	tmp := t.TempDir()
	vaultFile := filepath.Join(tmp, "vault.luks")
	if err := os.WriteFile(vaultFile, []byte("payload"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := syncVaultFile(vaultFile); err != nil {
		t.Fatalf("syncVaultFile on read-only file failed: %v", err)
	}
	if err := syncVaultFile(filepath.Join(tmp, "missing.luks")); err == nil {
		t.Fatalf("syncVaultFile on missing file: expected error, got nil")
	}
}

func TestRunHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatalf("run --help failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "vault init") || !strings.Contains(stdout.String(), "vault keys") {
		t.Fatalf("help output missing expected usage: %s", stdout.String())
	}
}

func TestParseLuksDumpJSONAndLabels(t *testing.T) {
	cred1 := base64.StdEncoding.EncodeToString([]byte("dummy-cred-1"))
	salt1 := base64.StdEncoding.EncodeToString([]byte("dummy-salt-1"))
	cred2 := base64.StdEncoding.EncodeToString([]byte("dummy-cred-2"))
	salt2 := base64.StdEncoding.EncodeToString([]byte("dummy-salt-2"))
	raw := fmt.Sprintf(`{
		"keyslots": {
			"0": {"type": "luks2"},
			"1": {"type": "luks2"},
			"2": {"type": "luks2"}
		},
		"tokens": {
			"0": {
				"type": "systemd-fido2",
				"keyslots": ["1"],
				"fido2-credential": %q,
				"fido2-salt": %q,
				"fido2-rp": "io.systemd.cryptsetup",
				"fido2-clientPin-required": true,
				"fido2-up-required": true,
				"fido2-uv-required": false
			},
			"1": {
				"type": "systemd-fido2",
				"keyslots": ["2"],
				"fido2-credential": %q,
				"fido2-salt": %q,
				"fido2-clientPin-required": true,
				"fido2-up-required": true
			},
			"2": {
				"type": "luks-vault-label",
				"keyslots": ["1"],
				"label": "fido2-main"
			},
			"3": {
				"type": "luks-vault-label",
				"keyslots": ["2"],
				"label": "fido2-backup"
			}
		}
	}`, cred1, salt1, cred2, salt2)
	meta, err := parseLuksDumpJSON([]byte(raw))
	if err != nil {
		t.Fatalf("parseLuksDumpJSON failed: %v", err)
	}
	if len(meta.Slots) != 3 {
		t.Fatalf("got %d slots, want 3", len(meta.Slots))
	}
	if meta.Slots[0].SlotID != 0 || meta.Slots[0].Type != "password" {
		t.Fatalf("slot 0 = %+v, want password", meta.Slots[0])
	}
	if meta.Slots[1].Type != "fido2" || meta.Slots[1].Label != "fido2-main" || !meta.Slots[1].ClientPIN || !meta.Slots[1].UP {
		t.Fatalf("slot 1 = %+v, want labeled fido2 with PIN+UP", meta.Slots[1])
	}
	if meta.Slots[2].Type != "fido2" || meta.Slots[2].Label != "fido2-backup" {
		t.Fatalf("slot 2 = %+v, want fido2-backup", meta.Slots[2])
	}
	if got := formatKeysOverview(meta); got != "2 FIDO2, 1 password" {
		t.Fatalf("formatKeysOverview = %q, want %q", got, "2 FIDO2, 1 password")
	}
	if len(meta.Fido2Tokens) != 2 || meta.Fido2Tokens[1].RP != defaultFido2RP {
		t.Fatalf("Fido2Tokens = %+v, want 2 tokens with default RP fallback", meta.Fido2Tokens)
	}
}

func TestParseFido2TokenList(t *testing.T) {
	raw := "/dev/hidraw3: vendor=0x1050, product=0x0407 (Yubico YubiKey OTP+FIDO+CCID)\n" +
		"/dev/hidraw5: vendor=0x1050, product=0x0407 (Yubico YubiKey FIDO+CCID)\n"
	devs := parseFido2TokenList(raw)
	if len(devs) != 2 {
		t.Fatalf("got %d devices, want 2: %+v", len(devs), devs)
	}
	if devs[0].Path != "/dev/hidraw3" || !strings.Contains(devs[0].Description, "YubiKey") {
		t.Fatalf("devs[0] = %+v", devs[0])
	}
}

func TestFido2EnrollAndAssertHelpers(t *testing.T) {
	enroll := strings.Join(fido2EnrollArgs("/dev/hidraw3", "/mnt/shared/vault.luks"), " ")
	wantEnroll := "--fido2-device=/dev/hidraw3 --fido2-with-client-pin=yes --fido2-with-user-presence=yes /mnt/shared/vault.luks"
	if enroll != wantEnroll {
		t.Fatalf("fido2EnrollArgs = %q, want %q", enroll, wantEnroll)
	}

	secretB64 := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	assertOut := strings.Join([]string{
		"Y2Ro",
		"io.systemd.cryptsetup",
		"YXV0aGRhdGE=",
		"c2ln",
		secretB64,
	}, "\n") + "\n"
	got, err := parseFido2HmacSecretOutput(assertOut)
	if err != nil {
		t.Fatalf("parseFido2HmacSecretOutput error: %v", err)
	}
	if string(got) != secretB64 {
		t.Fatalf("hmac-secret = %q, want %q", string(got), secretB64)
	}

	if err := validateKeyLabel("fido2-main"); err != nil {
		t.Fatalf("validateKeyLabel(fido2-main) failed: %v", err)
	}
	if err := validateKeyLabel("   "); err == nil {
		t.Fatalf("validateKeyLabel(blank) expected error")
	}
	if err := validateKeyLabel("bad\nlabel"); err == nil {
		t.Fatalf("validateKeyLabel(newline) expected error")
	}
}

func TestCanRemoveKeySlot(t *testing.T) {
	one := []luksKeySlot{{SlotID: 0, Type: "password"}}
	if err := canRemoveKeySlot(one, 0); err == nil {
		t.Fatalf("expected error removing last remaining keyslot")
	}

	two := []luksKeySlot{
		{SlotID: 0, Type: "password"},
		{SlotID: 1, Type: "fido2"},
	}
	if err := canRemoveKeySlot(two, 1); err != nil {
		t.Fatalf("expected removing slot 1 to be allowed, got: %v", err)
	}
	if err := canRemoveKeySlot(two, 9); err == nil {
		t.Fatalf("expected error removing missing slot 9")
	}
}

func TestMenuKeysAddTwoFido2Keys(t *testing.T) {
	var enrolled []string
	selectCalls := 0
	actionCalls := 0
	confirmCalls := 0
	inputCalls := 0

	ui := menuUI{
		listVaults: func() ([]vaultInfo, error) {
			return []vaultInfo{{
				Path:      "/mnt/shared/vault.luks",
				Name:      "vault.luks",
				SizeBytes: 512 * 1024 * 1024,
				State:     stateLocked,
			}}, nil
		},
		selectItem: func(_ []string, _ io.Reader, _ io.Writer) (menuChoice, error) {
			selectCalls++
			if selectCalls == 1 {
				return menuChoice{Key: "ctrl-k", Path: "/mnt/shared/vault.luks"}, nil
			}
			return menuChoice{}, errMenuCanceled
		},
		readMeta: func(_ string) (luksMetadata, error) {
			return luksMetadata{
				Slots: []luksKeySlot{{SlotID: 0, Type: "password"}},
			}, nil
		},
		chooseAction: func(_ string, _ []string, _ io.Writer) (string, error) {
			actionCalls++
			if actionCalls == 1 {
				return keyActionAdd, nil
			}
			return keyActionBack, nil
		},
		listFido2: func() ([]fido2Device, error) {
			return []fido2Device{{Path: "/dev/hidraw3", Description: "FIDO2 Key"}}, nil
		},
		inputOptional: func(_, _, _ string, _ io.Writer) (string, error) {
			inputCalls++
			if inputCalls == 1 {
				return "fido2-main", nil
			}
			return "fido2-backup", nil
		},
		confirm: func(_ string, _ bool, _ io.Writer) (bool, error) {
			confirmCalls++
			// Add a second FIDO2 key after the first, then stop.
			return confirmCalls == 1, nil
		},
		enrollKey: func(_, devicePath, label string, _, _ io.Writer) (int, error) {
			enrolled = append(enrolled, devicePath+":"+label)
			return len(enrolled), nil
		},
	}

	var stdout, stderr bytes.Buffer
	if err := runMenuLoop("/bin/vault", ui, &stdout, &stderr); err != nil {
		t.Fatalf("runMenuLoop failed: %v", err)
	}
	want := []string{"/dev/hidraw3:fido2-main", "/dev/hidraw3:fido2-backup"}
	if !slices.Equal(enrolled, want) {
		t.Fatalf("enrolled = %v, want %v", enrolled, want)
	}
}

func TestSetKeyslotLabelRealLUKS2(t *testing.T) {
	if _, err := exec.LookPath("cryptsetup"); err != nil {
		t.Skip("cryptsetup not in PATH")
	}
	vaultFile := filepath.Join(t.TempDir(), "label-test.luks")
	f, err := os.Create(vaultFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(32 * 1024 * 1024); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	// Use minimal PBKDF cost for fast unit tests.
	cmd := exec.Command("cryptsetup", "luksFormat", "--type", "luks2", "--batch-mode", "--pbkdf", "pbkdf2", "--pbkdf-force-iterations", "1000", "--key-file=-", vaultFile)
	cmd.Stdin = strings.NewReader("test-passphrase")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("luksFormat failed: %v (%s)", err, string(out))
	}

	var stderr bytes.Buffer
	if err := setKeyslotLabel(vaultFile, 0, "fallback-pass", &stderr); err != nil {
		t.Fatalf("setKeyslotLabel failed: %v", err)
	}
	meta, err := readLuksMetadata(vaultFile)
	if err != nil {
		t.Fatalf("readLuksMetadata failed: %v", err)
	}
	if len(meta.Slots) != 1 || meta.Slots[0].Label != "fallback-pass" {
		t.Fatalf("slots = %+v, want label fallback-pass", meta.Slots)
	}

	// Replacing a label should overwrite the old label token without leaving duplicates.
	if err := setKeyslotLabel(vaultFile, 0, "recovery-pass", &stderr); err != nil {
		t.Fatalf("setKeyslotLabel replace failed: %v", err)
	}
	meta, err = readLuksMetadata(vaultFile)
	if err != nil {
		t.Fatalf("readLuksMetadata after replace failed: %v", err)
	}
	if len(meta.LabelTokens) != 1 || meta.Slots[0].Label != "recovery-pass" {
		t.Fatalf("after replace: tokens=%+v slots=%+v", meta.LabelTokens, meta.Slots)
	}

	cleanupLabelTokensForSlot(vaultFile, 0, &stderr)
	meta, err = readLuksMetadata(vaultFile)
	if err != nil {
		t.Fatalf("readLuksMetadata after cleanup failed: %v", err)
	}
	if len(meta.LabelTokens) != 0 || meta.Slots[0].Label != "" {
		t.Fatalf("after cleanup: tokens=%+v slots=%+v", meta.LabelTokens, meta.Slots)
	}
}

func TestAttachAndUnlockVaultOrder(t *testing.T) {
	info := vaultInfo{
		Path:  "/mnt/shared/vault.luks",
		Name:  "vault.luks",
		State: stateLocked,
	}

	t.Run("fido2 derives before loop-setup", func(t *testing.T) {
		var order []string
		secretBuf := []byte("derived-secret")
		var stderr bytes.Buffer
		res, err := attachAndUnlockVault(info, false, vaultUnlockOps{
			resolveFido2: func(_ string, _ io.Writer) ([]byte, error) {
				order = append(order, "resolve-fido2")
				return secretBuf, nil
			},
			loopSetup: func(_ string, _ io.Writer) (string, error) {
				order = append(order, "loop-setup")
				return "/dev/loop3", nil
			},
			loopDelete: func(_ string) {
				order = append(order, "loop-delete")
			},
			waitEncrypted: func(_ string, _ time.Duration) error {
				order = append(order, "wait-encrypted")
				return nil
			},
			unlockWithKey: func(loopDev string, key []byte, _ io.Writer) (string, bool, error) {
				order = append(order, "unlock-key:"+loopDev)
				if string(key) != "derived-secret" {
					t.Fatalf("unexpected key %q", string(key))
				}
				return "/dev/dm-4", true, nil
			},
			unlockWithPass: func(_ string, _ io.Writer) (string, bool, error) {
				order = append(order, "unlock-pass")
				return "", false, errors.New("should not prompt for passphrase")
			},
		}, &stderr)
		if err != nil {
			t.Fatalf("attachAndUnlockVault failed: %v", err)
		}
		wantOrder := []string{"resolve-fido2", "loop-setup", "wait-encrypted", "unlock-key:/dev/loop3"}
		if !slices.Equal(order, wantOrder) {
			t.Fatalf("order = %v, want %v", order, wantOrder)
		}
		if res.LoopDev != "/dev/loop3" || res.MapperDev != "/dev/dm-4" || !res.CreatedLoop || !res.UnlockedHere {
			t.Fatalf("unexpected result: %+v", res)
		}
		for _, b := range secretBuf {
			if b != 0 {
				t.Fatalf("expected derived secret buffer to be cleared")
			}
		}
	})

	t.Run("no fido2 match falls back to passphrase without warning", func(t *testing.T) {
		var order []string
		var stderr bytes.Buffer
		_, err := attachAndUnlockVault(info, false, vaultUnlockOps{
			resolveFido2: func(_ string, _ io.Writer) ([]byte, error) {
				order = append(order, "resolve-fido2")
				return nil, errNoFido2Match
			},
			loopSetup: func(_ string, _ io.Writer) (string, error) {
				order = append(order, "loop-setup")
				return "/dev/loop4", nil
			},
			loopDelete: func(_ string) {
				order = append(order, "loop-delete")
			},
			waitEncrypted: func(_ string, _ time.Duration) error {
				order = append(order, "wait-encrypted")
				return nil
			},
			unlockWithKey: func(_ string, _ []byte, _ io.Writer) (string, bool, error) {
				order = append(order, "unlock-key")
				return "", false, nil
			},
			unlockWithPass: func(loopDev string, _ io.Writer) (string, bool, error) {
				order = append(order, "unlock-pass:"+loopDev)
				return "/dev/dm-5", true, nil
			},
		}, &stderr)
		if err != nil {
			t.Fatalf("attachAndUnlockVault failed: %v", err)
		}
		wantOrder := []string{"resolve-fido2", "loop-setup", "wait-encrypted", "unlock-pass:/dev/loop4"}
		if !slices.Equal(order, wantOrder) {
			t.Fatalf("order = %v, want %v", order, wantOrder)
		}
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr on errNoFido2Match: %q", stderr.String())
		}
	})

	t.Run("passwordOnly skips fido2 and cleans up loop on failure", func(t *testing.T) {
		var order []string
		var stderr bytes.Buffer
		_, err := attachAndUnlockVault(info, true, vaultUnlockOps{
			resolveFido2: func(_ string, _ io.Writer) ([]byte, error) {
				order = append(order, "resolve-fido2")
				return nil, nil
			},
			loopSetup: func(_ string, _ io.Writer) (string, error) {
				order = append(order, "loop-setup")
				return "/dev/loop5", nil
			},
			loopDelete: func(loopDev string) {
				order = append(order, "loop-delete:"+loopDev)
			},
			waitEncrypted: func(_ string, _ time.Duration) error {
				order = append(order, "wait-encrypted")
				return nil
			},
			unlockWithKey: func(_ string, _ []byte, _ io.Writer) (string, bool, error) {
				order = append(order, "unlock-key")
				return "", false, nil
			},
			unlockWithPass: func(_ string, _ io.Writer) (string, bool, error) {
				order = append(order, "unlock-pass")
				return "", false, errors.New("wrong passphrase")
			},
		}, &stderr)
		if err == nil {
			t.Fatalf("expected error on passphrase failure")
		}
		wantOrder := []string{"loop-setup", "wait-encrypted", "unlock-pass", "loop-delete:/dev/loop5"}
		if !slices.Equal(order, wantOrder) {
			t.Fatalf("order = %v, want %v", order, wantOrder)
		}
	})
}

func TestFido2FirstInitHelpers(t *testing.T) {
	gotFormat := luksFormatWithKeyFileArgs("/tmp/vault.luks", "/tmp/boot.key")
	wantFormat := []string{"luksFormat", "--type", "luks2", "--batch-mode", "--key-file", "/tmp/boot.key", "/tmp/vault.luks"}
	if !slices.Equal(gotFormat, wantFormat) {
		t.Fatalf("luksFormatWithKeyFileArgs = %v, want %v", gotFormat, wantFormat)
	}

	gotEnroll := fido2EnrollArgsWithUnlock("/dev/hidraw0", "/tmp/boot.key", "/tmp/vault.luks")
	wantEnroll := []string{
		"--fido2-device=/dev/hidraw0",
		"--fido2-with-client-pin=yes",
		"--fido2-with-user-presence=yes",
		"--unlock-key-file=/tmp/boot.key",
		"/tmp/vault.luks",
	}
	if !slices.Equal(gotEnroll, wantEnroll) {
		t.Fatalf("fido2EnrollArgsWithUnlock = %v, want %v", gotEnroll, wantEnroll)
	}

	key, keyPath, cleanup, err := createTempBootstrapKey()
	if err != nil {
		t.Fatalf("createTempBootstrapKey failed: %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("bootstrap key length = %d, want 32", len(key))
	}
	diskKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read bootstrap key file: %v", err)
	}
	if !bytes.Equal(diskKey, key) {
		t.Fatalf("bootstrap key file contents do not match returned bytes")
	}
	cleanup()
	if _, err := os.Stat(keyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected bootstrap key file to be removed, stat err=%v", err)
	}
}
