package main

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const sectorSizeBytes = 512

// MountEntry represents an active mount from /proc/mounts.
type MountEntry struct {
	Source string
	Target string
}

// BlockDevice describes a candidate removable USB disk inspected via sysfs and /proc/mounts.
type BlockDevice struct {
	Name       string
	Path       string
	SizeBytes  uint64
	Vendor     string
	Model      string
	Removable  bool
	ReadOnly   bool
	USB        bool
	MountPoint []string
	Mounts     []MountEntry
}

// DeviceInspector inspects block devices using sysfs and /proc/mounts without
// shelling out to external tools.
type DeviceInspector struct {
	SysBlockRoot   string
	DevRoot        string
	ProcMountsPath string
	EvalSymlinks   func(string) (string, error)
}

func newDefaultDeviceInspector() *DeviceInspector {
	return &DeviceInspector{
		SysBlockRoot:   "/sys/class/block",
		DevRoot:        "/dev",
		ProcMountsPath: "/proc/mounts",
		EvalSymlinks:   filepath.EvalSymlinks,
	}
}

func (d *DeviceInspector) evalSymlinks(path string) (string, error) {
	if d.EvalSymlinks != nil {
		return d.EvalSymlinks(path)
	}
	return filepath.EvalSymlinks(path)
}

// ListUSBDevices returns all removable, writable USB whole-disk block devices.
func (d *DeviceInspector) ListUSBDevices() ([]BlockDevice, error) {
	entries, err := os.ReadDir(d.SysBlockRoot)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", d.SysBlockRoot, err)
	}

	mounts, err := d.readMountSources()
	if err != nil {
		return nil, err
	}

	var devices []BlockDevice
	for _, entry := range entries {
		name := entry.Name()
		if isIgnoredBlockName(name) {
			continue
		}
		dev, ok, err := d.inspectWholeDisk(name, mounts)
		if err != nil {
			continue
		}
		if !ok || !dev.Removable || !dev.USB || dev.ReadOnly || dev.SizeBytes == 0 {
			continue
		}
		devices = append(devices, dev)
	}

	sort.Slice(devices, func(i, j int) bool {
		return devices[i].Name < devices[j].Name
	})
	return devices, nil
}

// ValidateTargetDisk verifies that rawPath resolves to an unmounted, writable,
// removable USB whole disk.
func (d *DeviceInspector) ValidateTargetDisk(rawPath string) (BlockDevice, error) {
	return d.ValidateTargetDiskWithOptions(rawPath, false)
}

// ValidateTargetDiskWithOptions verifies that rawPath resolves to a writable,
// removable USB whole disk. When allowMounted is true, mounted partitions are
// permitted only if none of their mount targets are protected system paths.
func (d *DeviceInspector) ValidateTargetDiskWithOptions(rawPath string, allowMounted bool) (BlockDevice, error) {
	if rawPath == "" {
		return BlockDevice{}, fmt.Errorf("device path must not be empty")
	}
	if strings.HasPrefix(rawPath, "-") {
		return BlockDevice{}, fmt.Errorf("device path %q must not start with '-'", rawPath)
	}

	resolved, err := d.evalSymlinks(rawPath)
	if err != nil {
		return BlockDevice{}, fmt.Errorf("resolving device %q: %w", rawPath, err)
	}
	cleanDevRoot := filepath.Clean(d.DevRoot)
	if filepath.Dir(resolved) != cleanDevRoot {
		return BlockDevice{}, fmt.Errorf("device %q resolves to %q, outside %s", rawPath, resolved, cleanDevRoot)
	}

	name := filepath.Base(resolved)
	if isIgnoredBlockName(name) {
		return BlockDevice{}, fmt.Errorf("refusing unsupported block device %q", resolved)
	}

	mounts, err := d.readMountSources()
	if err != nil {
		return BlockDevice{}, err
	}

	dev, ok, err := d.inspectWholeDisk(name, mounts)
	if err != nil {
		return BlockDevice{}, fmt.Errorf("inspecting %s: %w", resolved, err)
	}
	if !ok {
		return BlockDevice{}, fmt.Errorf("refusing partition or non-disk device %q", resolved)
	}
	if !dev.Removable {
		return BlockDevice{}, fmt.Errorf("refusing non-removable device %q", resolved)
	}
	if !dev.USB {
		return BlockDevice{}, fmt.Errorf("refusing non-USB device %q", resolved)
	}
	if dev.ReadOnly {
		return BlockDevice{}, fmt.Errorf("refusing read-only device %q", resolved)
	}
	if dev.SizeBytes == 0 {
		return BlockDevice{}, fmt.Errorf("refusing zero-size device %q", resolved)
	}
	for _, m := range dev.Mounts {
		if isProtectedSystemMount(m.Target) {
			return BlockDevice{}, fmt.Errorf("refusing device %q mounted on protected system path %q", resolved, m.Target)
		}
	}
	if !allowMounted && len(dev.MountPoint) > 0 {
		return BlockDevice{}, fmt.Errorf("refusing mounted device %q (mounted at: %s); unmount partitions first or pass --unmount", resolved, strings.Join(dev.MountPoint, ", "))
	}

	return dev, nil
}

func (d *DeviceInspector) inspectWholeDisk(name string, mounts map[string][]string) (BlockDevice, bool, error) {
	sysPath := filepath.Join(d.SysBlockRoot, name)
	// Partitions expose a "partition" attribute in sysfs; only whole disks are allowed.
	if _, err := os.Stat(filepath.Join(sysPath, "partition")); err == nil {
		return BlockDevice{}, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return BlockDevice{}, false, err
	}

	resolvedSys, err := d.evalSymlinks(sysPath)
	if err != nil {
		return BlockDevice{}, false, err
	}

	removableText, err := readTrimmedFile(filepath.Join(sysPath, "removable"))
	if err != nil {
		return BlockDevice{}, false, err
	}
	roText, err := readTrimmedFile(filepath.Join(sysPath, "ro"))
	if err != nil {
		return BlockDevice{}, false, err
	}
	sizeText, err := readTrimmedFile(filepath.Join(sysPath, "size"))
	if err != nil {
		return BlockDevice{}, false, err
	}
	sectors, err := strconv.ParseUint(sizeText, 10, 64)
	if err != nil {
		return BlockDevice{}, false, fmt.Errorf("parsing size %q: %w", sizeText, err)
	}

	vendor, _ := readTrimmedFile(filepath.Join(sysPath, "device", "vendor"))
	model, _ := readTrimmedFile(filepath.Join(sysPath, "device", "model"))

	devPath := filepath.Join(d.DevRoot, name)
	mountEntries := collectMountsForDisk(name, d.DevRoot, mounts)
	mountPoints := make([]string, 0, len(mountEntries))
	for _, m := range mountEntries {
		mountPoints = append(mountPoints, m.Target)
	}
	dev := BlockDevice{
		Name:       name,
		Path:       devPath,
		SizeBytes:  sectors * sectorSizeBytes,
		Vendor:     vendor,
		Model:      model,
		Removable:  removableText == "1",
		ReadOnly:   roText == "1",
		USB:        isUSBSysfsPath(resolvedSys),
		MountPoint: mountPoints,
		Mounts:     mountEntries,
	}
	return dev, true, nil
}

func (d *DeviceInspector) readMountSources() (map[string][]string, error) {
	f, err := os.Open(d.ProcMountsPath)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", d.ProcMountsPath, err)
	}
	defer f.Close()

	mounts := make(map[string][]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		source := unescapeProcMountField(fields[0])
		target := unescapeProcMountField(fields[1])
		if !strings.HasPrefix(source, "/") {
			continue
		}
		if resolved, err := d.evalSymlinks(source); err == nil {
			source = resolved
		}
		mounts[source] = append(mounts[source], target)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", d.ProcMountsPath, err)
	}
	return mounts, nil
}

func collectMountsForDisk(diskName, devRoot string, mounts map[string][]string) []MountEntry {
	diskPath := filepath.Join(devRoot, diskName)
	var found []MountEntry
	for src, targets := range mounts {
		if src == diskPath || isPartitionPathOfDisk(src, diskPath) {
			for _, target := range targets {
				found = append(found, MountEntry{Source: src, Target: target})
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Target != found[j].Target {
			return found[i].Target < found[j].Target
		}
		return found[i].Source < found[j].Source
	})
	return found
}

func isProtectedSystemMount(target string) bool {
	clean := filepath.Clean(target)
	switch clean {
	case "/", "/boot", "/boot/efi", "/nix", "/nix/store", "/home", "/var", "/usr", "/etc":
		return true
	default:
		return false
	}
}

// isPartitionPathOfDisk checks whether candidate is a Linux partition node of diskPath
// (e.g. /dev/sdb1 for /dev/sdb, or /dev/nvme0n1p1 for /dev/nvme0n1) without matching
// unrelated disks like /dev/sdb2 vs /dev/sdba.
func isPartitionPathOfDisk(candidate, diskPath string) bool {
	if !strings.HasPrefix(candidate, diskPath) || len(candidate) <= len(diskPath) {
		return false
	}
	rest := candidate[len(diskPath):]
	if endsWithDigit(diskPath) {
		if !strings.HasPrefix(rest, "p") {
			return false
		}
		rest = rest[1:]
	}
	if rest == "" {
		return false
	}
	for i := range len(rest) {
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
	}
	return true
}

// PartitionPath returns the Linux partition device node for a 1-based partition number.
func PartitionPath(diskPath string, partNum int) string {
	if endsWithDigit(diskPath) {
		return fmt.Sprintf("%sp%d", diskPath, partNum)
	}
	return fmt.Sprintf("%s%d", diskPath, partNum)
}

func endsWithDigit(s string) bool {
	if s == "" {
		return false
	}
	last := s[len(s)-1]
	return last >= '0' && last <= '9'
}

func isUSBSysfsPath(sysPath string) bool {
	return strings.Contains(sysPath, "/usb")
}

func isIgnoredBlockName(name string) bool {
	prefixes := []string{"loop", "ram", "dm-", "zram", "sr", "fd", "md"}
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func readTrimmedFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// unescapeProcMountField decodes octal escape sequences used by /proc/mounts
// (e.g. \040 for space, \011 for tab).
func unescapeProcMountField(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			v, err := strconv.ParseUint(s[i+1:i+4], 8, 8)
			if err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func formatBytes(n uint64) string {
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case n >= gib:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(gib))
	case n >= mib:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(mib))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
