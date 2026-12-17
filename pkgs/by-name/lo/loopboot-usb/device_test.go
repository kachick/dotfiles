package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeSysDisk struct {
	name      string
	usb       bool
	removable string
	ro        string
	size      string
	vendor    string
	model     string
	partition bool
}

func setupFakeInspector(t *testing.T, disks []fakeSysDisk, buildMounts func(devRoot string) string) (*DeviceInspector, string) {
	t.Helper()
	root := t.TempDir()
	sysBlock := filepath.Join(root, "sys", "class", "block")
	devRoot := filepath.Join(root, "dev")
	if err := os.MkdirAll(sysBlock, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(devRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, disk := range disks {
		bus := "pci0000:00/ata1"
		if disk.usb {
			bus = "pci0000:00/usb1/1-1/host0"
		}
		realSys := filepath.Join(root, "sys", "devices", bus, "block", disk.name)
		if err := os.MkdirAll(filepath.Join(realSys, "device"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(realSys, "removable"), disk.removable+"\n")
		writeTestFile(t, filepath.Join(realSys, "ro"), disk.ro+"\n")
		writeTestFile(t, filepath.Join(realSys, "size"), disk.size+"\n")
		if disk.vendor != "" {
			writeTestFile(t, filepath.Join(realSys, "device", "vendor"), disk.vendor+"\n")
		}
		if disk.model != "" {
			writeTestFile(t, filepath.Join(realSys, "device", "model"), disk.model+"\n")
		}
		if disk.partition {
			writeTestFile(t, filepath.Join(realSys, "partition"), "1\n")
		}
		if err := os.Symlink(realSys, filepath.Join(sysBlock, disk.name)); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(devRoot, disk.name), "")
	}

	mountsPath := filepath.Join(root, "mounts")
	procMounts := ""
	if buildMounts != nil {
		procMounts = buildMounts(devRoot)
	}
	writeTestFile(t, mountsPath, procMounts)

	inspector := &DeviceInspector{
		SysBlockRoot:   sysBlock,
		DevRoot:        devRoot,
		ProcMountsPath: mountsPath,
		EvalSymlinks:   filepath.EvalSymlinks,
	}
	return inspector, devRoot
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListUSBDevicesFiltersNonUSBDisks(t *testing.T) {
	inspector, devRoot := setupFakeInspector(t, []fakeSysDisk{
		{name: "sda", usb: false, removable: "0", ro: "0", size: "100000000", vendor: "ATA", model: "SSD"},
		{name: "sdb", usb: true, removable: "1", ro: "0", size: "62500000", vendor: "Generic", model: "Flash"},
		{name: "sdb1", usb: true, removable: "1", ro: "0", size: "62490000", partition: true},
		{name: "sdc", usb: true, removable: "1", ro: "1", size: "62500000"},
		{name: "sdd", usb: true, removable: "1", ro: "0", size: "0"},
		{name: "loop0", usb: true, removable: "1", ro: "0", size: "1024"},
	}, func(devRoot string) string {
		return filepath.Join(devRoot, "sda1") + " / ext4 rw 0 0\n"
	})

	got, err := inspector.ListUSBDevices()
	if err != nil {
		t.Fatalf("ListUSBDevices failed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 USB disk, got %d: %+v", len(got), got)
	}
	if got[0].Name != "sdb" || got[0].Path != filepath.Join(devRoot, "sdb") {
		t.Fatalf("unexpected device: %+v", got[0])
	}
}

func TestValidateTargetDiskSafetyGuards(t *testing.T) {
	inspector, devRoot := setupFakeInspector(t, []fakeSysDisk{
		{name: "sda", usb: false, removable: "0", ro: "0", size: "100000000"},
		{name: "sdb", usb: true, removable: "1", ro: "0", size: "67108864"},
		{name: "sdb1", usb: true, removable: "1", ro: "0", size: "1000000", partition: true},
		{name: "sdc", usb: true, removable: "1", ro: "0", size: "67108864"},
		{name: "sdba", usb: true, removable: "1", ro: "0", size: "67108864"},
	}, func(devRoot string) string {
		return strings.Join([]string{
			filepath.Join(devRoot, "sda1") + " / ext4 rw 0 0",
			filepath.Join(devRoot, "sdc2") + ` /run/media/user/My\040USB exfat rw 0 0`,
			filepath.Join(devRoot, "sdba1") + " /mnt/other ext4 rw 0 0",
		}, "\n") + "\n"
	})

	// /dev/sdb must NOT be treated as mounted just because /dev/sdba1 is mounted.
	dev, err := inspector.ValidateTargetDisk(filepath.Join(devRoot, "sdb"))
	if err != nil {
		t.Fatalf("expected sdb to be valid, got error: %v", err)
	}
	if dev.Name != "sdb" {
		t.Fatalf("expected sdb, got %s", dev.Name)
	}

	cases := []struct {
		name    string
		target  string
		wantErr string
	}{
		{name: "internal disk", target: filepath.Join(devRoot, "sda"), wantErr: "non-removable"},
		{name: "partition", target: filepath.Join(devRoot, "sdb1"), wantErr: "partition"},
		{name: "mounted usb", target: filepath.Join(devRoot, "sdc"), wantErr: "My USB"},
		{name: "leading dash", target: "-sdb", wantErr: "must not start with '-'"},
		{name: "empty path", target: "", wantErr: "must not be empty"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := inspector.ValidateTargetDisk(tc.target)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestValidateTargetDiskAllowsMountedOnlyWhenSafe(t *testing.T) {
	inspector, devRoot := setupFakeInspector(t, []fakeSysDisk{
		{name: "sdb", usb: true, removable: "1", ro: "0", size: "67108864"},
		{name: "sdc", usb: true, removable: "1", ro: "0", size: "67108864"},
	}, func(devRoot string) string {
		return strings.Join([]string{
			filepath.Join(devRoot, "sdb1") + " /run/media/user/USB exfat rw 0 0",
			filepath.Join(devRoot, "sdc1") + " /boot ext4 rw 0 0",
		}, "\n") + "\n"
	})

	dev, err := inspector.ValidateTargetDiskWithOptions(filepath.Join(devRoot, "sdb"), true)
	if err != nil {
		t.Fatalf("expected mounted non-system USB to be allowed with allowMounted=true: %v", err)
	}
	if len(dev.Mounts) != 1 || dev.Mounts[0].Target != "/run/media/user/USB" {
		t.Fatalf("unexpected mounts: %+v", dev.Mounts)
	}

	if _, err := inspector.ValidateTargetDiskWithOptions(filepath.Join(devRoot, "sdc"), true); err == nil || !strings.Contains(err.Error(), "protected system path") {
		t.Fatalf("expected protected system mount error, got %v", err)
	}
}

func TestPartitionPath(t *testing.T) {
	if got := PartitionPath("/dev/sdb", 1); got != "/dev/sdb1" {
		t.Fatalf("got %q, want /dev/sdb1", got)
	}
	if got := PartitionPath("/dev/nvme0n1", 2); got != "/dev/nvme0n1p2" {
		t.Fatalf("got %q, want /dev/nvme0n1p2", got)
	}
	if got := PartitionPath("/dev/mmcblk0", 3); got != "/dev/mmcblk0p3" {
		t.Fatalf("got %q, want /dev/mmcblk0p3", got)
	}
}
