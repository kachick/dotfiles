package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type recordedCmd struct {
	name string
	args []string
}

type mockRunner struct {
	cmds      []recordedCmd
	failOnCmd string
}

func (m *mockRunner) Run(name string, args ...string) error {
	m.cmds = append(m.cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
	if m.failOnCmd != "" && name == m.failOnCmd {
		return errors.New("simulated failure")
	}
	return nil
}

func writeFakeEFI(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "BOOTX64.EFI")
	if err := os.WriteFile(p, []byte("MZfake-efi-binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseSizeSpec(t *testing.T) {
	spec, bytesVal, err := ParseSizeSpec("16G")
	if err != nil || spec != "+16G" || bytesVal != 16*gibBytes {
		t.Fatalf("got (%q, %d, %v), want (+16G, %d, nil)", spec, bytesVal, err, 16*gibBytes)
	}
	spec, bytesVal, err = ParseSizeSpec("512MiB")
	if err != nil || spec != "+512M" || bytesVal != 512*mibBytes {
		t.Fatalf("got (%q, %d, %v), want (+512M, %d, nil)", spec, bytesVal, err, 512*mibBytes)
	}

	for _, bad := range []string{"0G", "100M", "-16G", "16T", "abc", "16.5G"} {
		if _, _, err := ParseSizeSpec(bad); err == nil {
			t.Errorf("ParseSizeSpec(%q) expected error, got nil", bad)
		}
	}
}

func TestInstallerInitWithSharedPartition(t *testing.T) {
	inspector, devRoot := setupFakeInspector(t, []fakeSysDisk{
		// 64 GiB removable USB disk
		{name: "sdb", usb: true, removable: "1", ro: "0", size: "134217728"},
	}, nil)
	efiFile := writeFakeEFI(t)
	runner := &mockRunner{}

	var mountDirs []string
	inst := &Installer{
		Inspector: inspector,
		Runner:    runner,
		Out:       &bytes.Buffer{},
		MkdirTemp: func(dir, pattern string) (string, error) {
			d := filepath.Join(t.TempDir(), "mnt")
			if err := os.MkdirAll(d, 0o755); err != nil {
				return "", err
			}
			mountDirs = append(mountDirs, d)
			return d, nil
		},
	}

	devPath := filepath.Join(devRoot, "sdb")
	err := inst.Init(InitOptions{
		Device:        devPath,
		FS:            fsExFAT,
		ISOSize:       "16G",
		Shared:        true,
		EFILabel:      defaultEFILabel,
		DataLabel:     defaultDataLabel,
		SharedLabel:   defaultSharedLabel,
		EFIBinaryPath: efiFile,
	})
	if err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	wantCmds := []recordedCmd{
		{name: "wipefs", args: []string{"--all", "--force", "--", devPath}},
		{name: "sgdisk", args: []string{
			"--zap-all",
			"--new=1:0:+128M", "--typecode=1:EF00", "--change-name=1:EFI System Partition",
			"--new=2:0:+16G", "--typecode=2:0700", "--change-name=2:ISO Data",
			"--new=3:0:0", "--typecode=3:0700", "--change-name=3:Shared Data",
			devPath,
		}},
		{name: "partprobe", args: []string{"--", devPath}},
		{name: "udevadm", args: []string{"settle"}},
		{name: "mkfs.fat", args: []string{"-F", "32", "-n", "LOOP_EFI", devPath + "1"}},
		{name: "mkfs.exfat", args: []string{"--volume-label", "LOOP_ISO", devPath + "2"}},
		{name: "mkfs.exfat", args: []string{"--volume-label", "SHARED_DATA", devPath + "3"}},
		{name: "mount", args: []string{"--types", "vfat", "--", devPath + "1", mountDirs[0]}},
		{name: "sync", args: nil},
		{name: "umount", args: []string{"--", mountDirs[0]}},
		{name: "mount", args: []string{"--types", "exfat", "--", devPath + "2", mountDirs[1]}},
		{name: "sync", args: nil},
		{name: "umount", args: []string{"--", mountDirs[1]}},
	}

	if !reflect.DeepEqual(runner.cmds, wantCmds) {
		t.Fatalf("command sequence mismatch:\ngot:  %#v\nwant: %#v", runner.cmds, wantCmds)
	}

	// Verify bootloader files were written before umount (in our mock, mountDir is a plain dir).
	if _, err := os.Stat(filepath.Join(mountDirs[0], "EFI", "BOOT", "BOOTX64.EFI")); err != nil {
		t.Fatalf("expected BOOTX64.EFI to be written: %v", err)
	}
	cfgBytes, err := os.ReadFile(filepath.Join(mountDirs[0], "EFI", "BOOT", "grub.cfg"))
	if err != nil {
		t.Fatalf("expected grub.cfg to be written: %v", err)
	}
	if !strings.Contains(string(cfgBytes), "LOOP_ISO") {
		t.Fatalf("grub.cfg missing expected data label")
	}
	if _, err := os.Stat(filepath.Join(mountDirs[1], "ISOs")); err != nil {
		t.Fatalf("expected ISOs directory to be created: %v", err)
	}
}

func TestInstallerInitExt4AndCapacityGuard(t *testing.T) {
	inspector, devRoot := setupFakeInspector(t, []fakeSysDisk{
		// 4 GiB disk
		{name: "sdb", usb: true, removable: "1", ro: "0", size: "8388608"},
	}, nil)
	efiFile := writeFakeEFI(t)
	runner := &mockRunner{}
	inst := &Installer{Inspector: inspector, Runner: runner, Out: &bytes.Buffer{}}
	devPath := filepath.Join(devRoot, "sdb")

	// Requesting 16G on a 4 GiB disk must fail before invoking any destructive command.
	err := inst.Init(InitOptions{
		Device:        devPath,
		FS:            fsExt4,
		ISOSize:       "16G",
		EFILabel:      defaultEFILabel,
		DataLabel:     defaultDataLabel,
		EFIBinaryPath: efiFile,
	})
	if err == nil || !strings.Contains(err.Error(), "exceed device") {
		t.Fatalf("expected capacity error, got %v", err)
	}
	if len(runner.cmds) != 0 {
		t.Fatalf("expected zero commands on capacity failure, got %#v", runner.cmds)
	}
}

func TestInstallerUpdateIsNonDestructive(t *testing.T) {
	inspector, devRoot := setupFakeInspector(t, []fakeSysDisk{
		{name: "sdb", usb: true, removable: "1", ro: "0", size: "67108864"},
	}, nil)
	efiFile := writeFakeEFI(t)
	runner := &mockRunner{}

	mountDir := filepath.Join(t.TempDir(), "efi-mnt")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatal(err)
	}

	inst := &Installer{
		Inspector: inspector,
		Runner:    runner,
		Out:       &bytes.Buffer{},
		MkdirTemp: func(dir, pattern string) (string, error) {
			return mountDir, nil
		},
	}

	devPath := filepath.Join(devRoot, "sdb")
	err := inst.Update(UpdateOptions{
		Device:        devPath,
		DataLabel:     "CUSTOM_ISO",
		EFIBinaryPath: efiFile,
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	wantCmds := []recordedCmd{
		{name: "mount", args: []string{"--types", "vfat", "--", devPath + "1", mountDir}},
		{name: "sync", args: nil},
		{name: "umount", args: []string{"--", mountDir}},
	}
	if !reflect.DeepEqual(runner.cmds, wantCmds) {
		t.Fatalf("Update must only mount/sync/umount p1:\ngot:  %#v\nwant: %#v", runner.cmds, wantCmds)
	}

	cfgBytes, err := os.ReadFile(filepath.Join(mountDir, "EFI", "BOOT", "grub.cfg"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgBytes), "CUSTOM_ISO") {
		t.Fatalf("expected updated grub.cfg with CUSTOM_ISO")
	}
}

func TestInstallerInitWithUnmountFlag(t *testing.T) {
	inspector, devRoot := setupFakeInspector(t, []fakeSysDisk{
		{name: "sdb", usb: true, removable: "1", ro: "0", size: "67108864"},
	}, func(devRoot string) string {
		return strings.Join([]string{
			filepath.Join(devRoot, "sdb1") + " /run/media/user/USB vfat rw 0 0",
			filepath.Join(devRoot, "sdb2") + " /run/media/user/USB/data exfat rw 0 0",
		}, "\n") + "\n"
	})
	efiFile := writeFakeEFI(t)
	runner := &mockRunner{}
	inst := &Installer{
		Inspector: inspector,
		Runner:    runner,
		Out:       &bytes.Buffer{},
		MkdirTemp: func(dir, pattern string) (string, error) {
			d := filepath.Join(t.TempDir(), "mnt")
			if err := os.MkdirAll(d, 0o755); err != nil {
				return "", err
			}
			return d, nil
		},
	}

	devPath := filepath.Join(devRoot, "sdb")
	err := inst.Init(InitOptions{
		Device:        devPath,
		FS:            fsExFAT,
		EFILabel:      defaultEFILabel,
		DataLabel:     defaultDataLabel,
		EFIBinaryPath: efiFile,
		Unmount:       true,
	})
	if err != nil {
		t.Fatalf("Init with --unmount failed: %v", err)
	}

	// Deeper mount target must be unmounted before parent mount and before wipefs.
	if len(runner.cmds) < 3 {
		t.Fatalf("expected unmount commands before wipefs, got %#v", runner.cmds)
	}
	wantPrefix := []recordedCmd{
		{name: "umount", args: []string{"--", "/run/media/user/USB/data"}},
		{name: "umount", args: []string{"--", "/run/media/user/USB"}},
		{name: "wipefs", args: []string{"--all", "--force", "--", devPath}},
	}
	if !reflect.DeepEqual(runner.cmds[:3], wantPrefix) {
		t.Fatalf("unexpected command prefix:\ngot:  %#v\nwant: %#v", runner.cmds[:3], wantPrefix)
	}
}

func TestInstallerUpdateIgnoresMountedDataPartition(t *testing.T) {
	inspector, devRoot := setupFakeInspector(t, []fakeSysDisk{
		{name: "sdb", usb: true, removable: "1", ro: "0", size: "67108864"},
	}, func(devRoot string) string {
		return filepath.Join(devRoot, "sdb2") + " /run/media/user/LOOP_ISO exfat rw 0 0\n"
	})
	efiFile := writeFakeEFI(t)
	runner := &mockRunner{}
	mountDir := filepath.Join(t.TempDir(), "efi-mnt")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inst := &Installer{
		Inspector: inspector,
		Runner:    runner,
		Out:       &bytes.Buffer{},
		MkdirTemp: func(dir, pattern string) (string, error) { return mountDir, nil },
	}

	devPath := filepath.Join(devRoot, "sdb")
	if err := inst.Update(UpdateOptions{
		Device:        devPath,
		DataLabel:     defaultDataLabel,
		EFIBinaryPath: efiFile,
	}); err != nil {
		t.Fatalf("Update should succeed when only p2 is mounted: %v", err)
	}
}

func TestWithTempMountPreservesDirOnUmountFailure(t *testing.T) {
	runner := &mockRunner{failOnCmd: "umount"}
	mountDir := filepath.Join(t.TempDir(), "still-mounted")
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inst := &Installer{
		Runner: runner,
		MkdirTemp: func(dir, pattern string) (string, error) {
			return mountDir, nil
		},
	}

	err := inst.withTempMount("/dev/sdb1", "vfat", false, func(string) error { return nil })
	if err == nil {
		t.Fatal("expected umount error")
	}
	if _, statErr := os.Stat(mountDir); statErr != nil {
		t.Fatalf("mount directory must not be removed when umount fails: %v", statErr)
	}
}
