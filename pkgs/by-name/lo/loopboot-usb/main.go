package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// Populated at Nix build time via -ldflags.
var (
	version        = "dev"
	defaultEFIPath = ""
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}

	switch args[0] {
	case "devices":
		return runDevices(args[1:], stdout, stderr)
	case "init":
		return runInit(args[1:], stdin, stdout, stderr)
	case "update":
		return runUpdate(args[1:], stdout, stderr)
	case "render-grub-cfg":
		return runRenderGrubCfg(args[1:], stdout, stderr)
	case "generate-themes":
		return runGenerateThemes(args[1:], stderr)
	case "help", "--help":
		printUsage(stdout)
		return 0
	case "--version":
		_, _ = fmt.Fprintln(stdout, version)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "unknown subcommand %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage: loopboot-usb <command> [options]

Commands:
  devices          List removable USB whole-disk devices
  init             Wipe and initialize a USB drive for UEFI loopback.cfg ISO boot
  update           Update BOOTX64.EFI and grub.cfg on p1 without touching data partitions
  render-grub-cfg  Print the generated grub.cfg to stdout
  generate-themes  Write GRUB theme.txt and PNG slice assets to an output directory
  help             Show this help message
`)
}

func runDevices(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("devices", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	devices, err := newDefaultDeviceInspector().ListUSBDevices()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if len(devices) == 0 {
		_, _ = fmt.Fprintln(stdout, "No removable USB disks found.")
		return 0
	}
	for _, dev := range devices {
		desc := strings.TrimSpace(strings.Join([]string{dev.Vendor, dev.Model}, " "))
		if desc == "" {
			desc = "USB Disk"
		}
		mountStatus := "unmounted"
		if len(dev.MountPoint) > 0 {
			mountStatus = "mounted: " + strings.Join(dev.MountPoint, ",")
		}
		_, _ = fmt.Fprintf(stdout, "%s\t%s\t%s\t[%s]\n", dev.Path, formatBytes(dev.SizeBytes), desc, mountStatus)
	}
	return 0
}

func runInit(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		opts InitOptions
		yes  bool
	)
	fs.StringVar(&opts.Device, "device", "", "Target removable USB whole-disk device (e.g. /dev/sdX)")
	fs.StringVar(&opts.FS, "fs", fsExFAT, "Data partition filesystem (exfat or ext4)")
	fs.StringVar(&opts.ISOSize, "iso-size", "", "Size of p2 ISO data partition (e.g. 16G); required with --shared")
	fs.BoolVar(&opts.Shared, "shared", false, "Create a p3 exFAT partition from remaining space")
	fs.StringVar(&opts.EFILabel, "efi-label", defaultEFILabel, "Volume label for p1 EFI partition")
	fs.StringVar(&opts.DataLabel, "data-label", defaultDataLabel, "Volume label for p2 ISO data partition")
	fs.StringVar(&opts.SharedLabel, "shared-label", defaultSharedLabel, "Volume label for p3 shared data partition")
	fs.StringVar(&opts.Theme, "theme", defaultThemeName, "Default GRUB theme (one-light, github-light, iceberg-dark)")
	fs.StringVar(&opts.EFIBinaryPath, "efi-binary", defaultEFIPath, "Path to standalone BOOTX64.EFI binary")
	fs.BoolVar(&opts.Unmount, "unmount", false, "Unmount mounted partitions on the target USB disk before wiping")
	fs.BoolVar(&opts.DryRun, "dry-run", false, "Print commands without modifying the device")
	fs.BoolVar(&yes, "yes", false, "Skip interactive wipe confirmation")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	if opts.Device == "" {
		_, _ = fmt.Fprintln(stderr, "error: --device is required")
		return 2
	}

	if !opts.DryRun && !yes {
		if !confirmWipe(opts.Device, stdin, stderr) {
			_, _ = fmt.Fprintln(stderr, "aborted")
			return 1
		}
	}

	var runner Runner = execRunner{}
	if opts.DryRun {
		runner = dryRunRunner{w: stdout}
	}
	inst := newInstaller(runner, stdout)
	if err := inst.Init(opts); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if !opts.DryRun {
		_, _ = fmt.Fprintf(stdout, "Initialized %s successfully.\n", opts.Device)
	}
	return 0
}

func runUpdate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var opts UpdateOptions
	fs.StringVar(&opts.Device, "device", "", "Target removable USB whole-disk device (e.g. /dev/sdX)")
	fs.StringVar(&opts.DataLabel, "data-label", defaultDataLabel, "Volume label for p2 ISO data partition")
	fs.StringVar(&opts.Theme, "theme", defaultThemeName, "Default GRUB theme (one-light, github-light, iceberg-dark)")
	fs.StringVar(&opts.EFIBinaryPath, "efi-binary", defaultEFIPath, "Path to standalone BOOTX64.EFI binary")
	fs.BoolVar(&opts.Unmount, "unmount", false, "Unmount p1 if mounted before updating bootloader files")
	fs.BoolVar(&opts.DryRun, "dry-run", false, "Print commands without modifying the device")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	if opts.Device == "" {
		_, _ = fmt.Fprintln(stderr, "error: --device is required")
		return 2
	}

	var runner Runner = execRunner{}
	if opts.DryRun {
		runner = dryRunRunner{w: stdout}
	}
	inst := newInstaller(runner, stdout)
	if err := inst.Update(opts); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if !opts.DryRun {
		_, _ = fmt.Fprintf(stdout, "Updated bootloader on %s successfully.\n", opts.Device)
	}
	return 0
}

func runRenderGrubCfg(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("render-grub-cfg", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		dataLabel string
		theme     string
	)
	fs.StringVar(&dataLabel, "data-label", defaultDataLabel, "Volume label for p2 ISO data partition")
	fs.StringVar(&theme, "theme", defaultThemeName, "Default GRUB theme (one-light, github-light, iceberg-dark)")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}

	cfg, err := RenderGrubCfg(dataLabel, theme)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	_, _ = io.WriteString(stdout, cfg)
	return 0
}

func runGenerateThemes(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("generate-themes", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var outputDir string
	fs.StringVar(&outputDir, "output-dir", "", "Directory to write generated GRUB theme subdirectories")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	if outputDir == "" {
		_, _ = fmt.Fprintln(stderr, "error: --output-dir is required")
		return 2
	}
	if err := GenerateThemeAssets(outputDir); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func confirmWipe(device string, stdin io.Reader, stderr io.Writer) bool {
	_, _ = fmt.Fprintf(stderr, "WARNING: This will erase ALL data on %s.\nType %q to continue: ", device, device)
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	return strings.TrimSpace(line) == device
}
