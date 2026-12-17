package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/kachick/dotfiles/internal/safeguard"
)

const (
	fsExFAT          = "exfat"
	fsExt4           = "ext4"
	minISOSizeMiB    = 512
	minSharedSizeMiB = 64
	mibBytes         = 1024 * 1024
	gibBytes         = 1024 * mibBytes
)

// Runner executes external commands without invoking a shell.
type Runner interface {
	Run(name string, args ...string) error
}

type execRunner struct{}

func (execRunner) Run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		trimmed := strings.TrimSpace(string(out))
		if trimmed != "" {
			return fmt.Errorf("%s %s failed: %w\n%s", name, strings.Join(args, " "), err, trimmed)
		}
		return fmt.Errorf("%s %s failed: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

type dryRunRunner struct {
	w io.Writer
}

func (r dryRunRunner) Run(name string, args ...string) error {
	_, err := fmt.Fprintf(r.w, "[dry-run] %s %s\n", name, strings.Join(args, " "))
	return err
}

// InitOptions configures a full USB drive initialization.
type InitOptions struct {
	Device        string
	FS            string
	ISOSize       string
	Shared        bool
	EFILabel      string
	DataLabel     string
	SharedLabel   string
	Theme         string
	EFIBinaryPath string
	Unmount       bool
	DryRun        bool
}

// UpdateOptions configures a non-destructive bootloader and grub.cfg update.
type UpdateOptions struct {
	Device        string
	DataLabel     string
	Theme         string
	EFIBinaryPath string
	Unmount       bool
	DryRun        bool
}

// Installer orchestrates disk validation, partitioning, formatting, and bootloader installation.
type Installer struct {
	Inspector *DeviceInspector
	Runner    Runner
	Out       io.Writer
	MkdirTemp func(dir, pattern string) (string, error)
}

func newInstaller(runner Runner, out io.Writer) *Installer {
	return &Installer{
		Inspector: newDefaultDeviceInspector(),
		Runner:    runner,
		Out:       out,
		MkdirTemp: os.MkdirTemp,
	}
}

// ParseSizeSpec validates a partition size string (e.g. "16G", "16GiB", "2048M", "2048MiB")
// and returns the normalized sgdisk suffix ("+16G", "+2048M") and size in bytes.
func ParseSizeSpec(raw string) (string, uint64, error) {
	if raw == "" {
		return "", 0, nil
	}
	s := strings.TrimSpace(raw)
	var (
		numStr string
		unit   string
		mult   uint64
	)
	switch {
	case strings.HasSuffix(s, "GiB"):
		numStr = strings.TrimSuffix(s, "GiB")
		unit = "G"
		mult = gibBytes
	case strings.HasSuffix(s, "G"):
		numStr = strings.TrimSuffix(s, "G")
		unit = "G"
		mult = gibBytes
	case strings.HasSuffix(s, "MiB"):
		numStr = strings.TrimSuffix(s, "MiB")
		unit = "M"
		mult = mibBytes
	case strings.HasSuffix(s, "M"):
		numStr = strings.TrimSuffix(s, "M")
		unit = "M"
		mult = mibBytes
	default:
		return "", 0, fmt.Errorf("invalid size %q: expected positive integer with M, MiB, G, or GiB suffix", raw)
	}

	if numStr == "" {
		return "", 0, fmt.Errorf("invalid size %q: missing numeric value", raw)
	}
	for i := range len(numStr) {
		if numStr[i] < '0' || numStr[i] > '9' {
			return "", 0, fmt.Errorf("invalid size %q: size must be a positive integer", raw)
		}
	}
	val, err := strconv.ParseUint(numStr, 10, 64)
	if err != nil || val == 0 {
		return "", 0, fmt.Errorf("invalid size %q: size must be positive", raw)
	}
	if val > (^uint64(0))/mult {
		return "", 0, fmt.Errorf("invalid size %q: value overflows uint64", raw)
	}
	sizeBytes := val * mult
	if sizeBytes < minISOSizeMiB*mibBytes {
		return "", 0, fmt.Errorf("invalid size %q: must be at least %dM", raw, minISOSizeMiB)
	}
	return fmt.Sprintf("+%d%s", val, unit), sizeBytes, nil
}

func validateInitOptions(opts InitOptions) (string, uint64, error) {
	if opts.FS != fsExFAT && opts.FS != fsExt4 {
		return "", 0, fmt.Errorf("unsupported filesystem %q: must be %q or %q", opts.FS, fsExFAT, fsExt4)
	}
	if err := ValidateLabel(opts.EFILabel, maxFATLabelLen); err != nil {
		return "", 0, fmt.Errorf("invalid EFI label: %w", err)
	}
	dataMaxLen := maxFATLabelLen
	if opts.FS == fsExt4 {
		dataMaxLen = maxExt4LabelLen
	}
	if err := ValidateLabel(opts.DataLabel, dataMaxLen); err != nil {
		return "", 0, fmt.Errorf("invalid data label: %w", err)
	}
	if opts.Shared {
		if err := ValidateLabel(opts.SharedLabel, maxFATLabelLen); err != nil {
			return "", 0, fmt.Errorf("invalid shared label: %w", err)
		}
		if opts.ISOSize == "" {
			return "", 0, fmt.Errorf("--iso-size is required when --shared is set")
		}
	}
	sizeSpec, sizeBytes, err := ParseSizeSpec(opts.ISOSize)
	if err != nil {
		return "", 0, err
	}
	if opts.EFIBinaryPath == "" {
		return "", 0, fmt.Errorf("EFI binary path is not configured; pass --efi-binary")
	}
	return sizeSpec, sizeBytes, nil
}

// Init wipes the validated target USB device, creates GPT partitions, formats them,
// installs BOOTX64.EFI and grub.cfg on p1, and creates /ISOs on p2.
func (inst *Installer) Init(opts InitOptions) error {
	isoSizeSpec, isoSizeBytes, err := validateInitOptions(opts)
	if err != nil {
		return err
	}

	efiData, err := readEFIBinary(opts.EFIBinaryPath)
	if err != nil {
		return err
	}
	grubCfg, err := RenderGrubCfg(opts.DataLabel, opts.Theme)
	if err != nil {
		return err
	}

	dev, err := inst.Inspector.ValidateTargetDiskWithOptions(opts.Device, opts.Unmount)
	if err != nil {
		return err
	}

	efiBytes := uint64(defaultEFISizeMiB) * mibBytes
	if isoSizeBytes > 0 {
		required := efiBytes + isoSizeBytes
		if opts.Shared {
			required += minSharedSizeMiB * mibBytes
		}
		if required > dev.SizeBytes {
			return fmt.Errorf("requested partitions (%s) exceed device %s size (%s)",
				formatBytes(required), dev.Path, formatBytes(dev.SizeBytes))
		}
	} else if dev.SizeBytes < efiBytes+minISOSizeMiB*mibBytes {
		return fmt.Errorf("device %s (%s) is too small; need at least %s",
			dev.Path, formatBytes(dev.SizeBytes), formatBytes(efiBytes+minISOSizeMiB*mibBytes))
	}

	if opts.Unmount && len(dev.Mounts) > 0 {
		if err := inst.unmountTargets(dev.Mounts); err != nil {
			return err
		}
	}

	if err := inst.Runner.Run("wipefs", "--all", "--force", "--", dev.Path); err != nil {
		return err
	}

	p2Size := "0"
	if isoSizeSpec != "" {
		p2Size = isoSizeSpec
	}
	p2Type := "0700"
	if opts.FS == fsExt4 {
		p2Type = "8300"
	}

	sgdiskArgs := []string{
		"--zap-all",
		fmt.Sprintf("--new=1:0:+%dM", defaultEFISizeMiB),
		"--typecode=1:EF00",
		"--change-name=1:EFI System Partition",
		fmt.Sprintf("--new=2:0:%s", p2Size),
		fmt.Sprintf("--typecode=2:%s", p2Type),
		"--change-name=2:ISO Data",
	}
	if opts.Shared {
		sgdiskArgs = append(sgdiskArgs,
			"--new=3:0:0",
			"--typecode=3:0700",
			"--change-name=3:Shared Data",
		)
	}
	sgdiskArgs = append(sgdiskArgs, dev.Path)
	if err := inst.Runner.Run("sgdisk", sgdiskArgs...); err != nil {
		return err
	}

	if err := inst.Runner.Run("partprobe", "--", dev.Path); err != nil {
		return err
	}
	if err := inst.Runner.Run("udevadm", "settle"); err != nil {
		return err
	}

	p1 := PartitionPath(dev.Path, 1)
	p2 := PartitionPath(dev.Path, 2)

	if err := inst.Runner.Run("mkfs.fat", "-F", "32", "-n", opts.EFILabel, p1); err != nil {
		return err
	}
	switch opts.FS {
	case fsExFAT:
		if err := inst.Runner.Run("mkfs.exfat", "--volume-label", opts.DataLabel, p2); err != nil {
			return err
		}
	case fsExt4:
		if err := inst.Runner.Run("mkfs.ext4", "-F", "-L", opts.DataLabel, p2); err != nil {
			return err
		}
	}
	if opts.Shared {
		p3 := PartitionPath(dev.Path, 3)
		if err := inst.Runner.Run("mkfs.exfat", "--volume-label", opts.SharedLabel, p3); err != nil {
			return err
		}
	}

	if err := inst.installBootloaderFiles(p1, efiData, grubCfg, opts.DryRun); err != nil {
		return err
	}
	if err := inst.createISODir(p2, opts.FS, opts.DryRun); err != nil {
		return err
	}

	return nil
}

// Update replaces BOOTX64.EFI and grub.cfg on p1 without touching p2 (/ISOs, /models)
// or any optional p3 partition.
func (inst *Installer) Update(opts UpdateOptions) error {
	if opts.EFIBinaryPath == "" {
		return fmt.Errorf("EFI binary path is not configured; pass --efi-binary")
	}
	efiData, err := readEFIBinary(opts.EFIBinaryPath)
	if err != nil {
		return err
	}
	grubCfg, err := RenderGrubCfg(opts.DataLabel, opts.Theme)
	if err != nil {
		return err
	}

	dev, err := inst.Inspector.ValidateTargetDiskWithOptions(opts.Device, true)
	if err != nil {
		return err
	}

	p1 := PartitionPath(dev.Path, 1)
	var p1Mounts []MountEntry
	for _, m := range dev.Mounts {
		if m.Source == p1 || m.Source == dev.Path {
			p1Mounts = append(p1Mounts, m)
		}
	}
	if len(p1Mounts) > 0 {
		if !opts.Unmount {
			targets := make([]string, 0, len(p1Mounts))
			for _, m := range p1Mounts {
				targets = append(targets, m.Target)
			}
			return fmt.Errorf("refusing mounted EFI partition %q (mounted at: %s); unmount it first or pass --unmount", p1, strings.Join(targets, ", "))
		}
		if err := inst.unmountTargets(p1Mounts); err != nil {
			return err
		}
	}

	return inst.installBootloaderFiles(p1, efiData, grubCfg, opts.DryRun)
}

func (inst *Installer) unmountTargets(mounts []MountEntry) error {
	targets := make([]string, 0, len(mounts))
	seen := make(map[string]struct{}, len(mounts))
	for _, m := range mounts {
		if _, ok := seen[m.Target]; ok {
			continue
		}
		seen[m.Target] = struct{}{}
		targets = append(targets, m.Target)
	}
	// Unmount deeper paths first so nested mounts release cleanly.
	sort.Slice(targets, func(i, j int) bool {
		if len(targets[i]) != len(targets[j]) {
			return len(targets[i]) > len(targets[j])
		}
		return targets[i] > targets[j]
	})
	for _, target := range targets {
		if err := inst.Runner.Run("umount", "--", target); err != nil {
			return err
		}
	}
	return nil
}

func (inst *Installer) installBootloaderFiles(efiPart string, efiData []byte, grubCfg string, dryRun bool) error {
	return inst.withTempMount(efiPart, "vfat", dryRun, func(mountDir string) error {
		if dryRun {
			_, _ = fmt.Fprintf(inst.Out, "[dry-run] write %s/EFI/BOOT/BOOTX64.EFI (%d bytes)\n", mountDir, len(efiData))
			_, _ = fmt.Fprintf(inst.Out, "[dry-run] write %s/EFI/BOOT/grub.cfg (%d bytes)\n", mountDir, len(grubCfg))
			return nil
		}
		bootDir := filepath.Join(mountDir, "EFI", "BOOT")
		if err := safeguard.WriteFileAtomic(filepath.Join(bootDir, "BOOTX64.EFI"), efiData, 0o644, 0o755); err != nil {
			return err
		}
		if err := safeguard.WriteFileAtomic(filepath.Join(bootDir, "grub.cfg"), []byte(grubCfg), 0o644, 0o755); err != nil {
			return err
		}
		return nil
	})
}

func (inst *Installer) createISODir(dataPart, fsType string, dryRun bool) error {
	return inst.withTempMount(dataPart, fsType, dryRun, func(mountDir string) error {
		if dryRun {
			_, _ = fmt.Fprintf(inst.Out, "[dry-run] mkdir %s/ISOs\n", mountDir)
			return nil
		}
		return os.MkdirAll(filepath.Join(mountDir, "ISOs"), 0o755)
	})
}

func (inst *Installer) withTempMount(partPath, fsType string, dryRun bool, fn func(mountDir string) error) (retErr error) {
	var mountDir string
	if dryRun {
		mountDir = "<tmp-mount>"
	} else {
		mkdirTemp := inst.MkdirTemp
		if mkdirTemp == nil {
			mkdirTemp = os.MkdirTemp
		}
		var err error
		mountDir, err = mkdirTemp("", "loopboot-usb-*")
		if err != nil {
			return fmt.Errorf("creating temp mount dir: %w", err)
		}
	}

	if err := inst.Runner.Run("mount", "--types", fsType, "--", partPath, mountDir); err != nil {
		if !dryRun {
			_ = os.Remove(mountDir)
		}
		return err
	}

	defer func() {
		syncErr := inst.Runner.Run("sync")
		umountErr := inst.Runner.Run("umount", "--", mountDir)
		// Only remove the mount directory after umount succeeds so we never remove
		// files inside a still-mounted USB partition.
		if !dryRun && umountErr == nil {
			_ = os.Remove(mountDir)
		}
		retErr = errors.Join(retErr, syncErr, umountErr)
	}()

	return fn(mountDir)
}

func readEFIBinary(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading EFI binary %q: %w", path, err)
	}
	if len(data) < 2 || data[0] != 'M' || data[1] != 'Z' {
		return nil, fmt.Errorf("file %q does not look like a PE/COFF EFI binary", path)
	}
	return data, nil
}
