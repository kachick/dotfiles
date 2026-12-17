package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const sampleHardwareConfig = `{ ... }: {
  fileSystems."/" = { device = "/dev/sda1"; fsType = "ext4"; };
  fileSystems."/boot" = { device = "/dev/sda2"; fsType = "vfat"; };
  nixpkgs.hostPlatform = "x86_64-linux";
}
`

func runCheckSampleNixos(args []string, e env) error {
	if len(args) > 0 {
		return fmt.Errorf("usage: dot-task check-sample-nixos")
	}

	repoRoot, err := e.getwd()
	if err != nil {
		return fmt.Errorf("getting working directory: %w", err)
	}

	sampleFlakePath := filepath.Join(repoRoot, "nixos", "hosts", "sample", "flake.nix")
	flakeData, err := os.ReadFile(sampleFlakePath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", sampleFlakePath, err)
	}

	tmpDir, err := os.MkdirTemp("", "sample-nixos-*")
	if err != nil {
		return fmt.Errorf("creating temporary directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	patchedFlake := strings.ReplaceAll(string(flakeData), "github:kachick/dotfiles", "path:"+repoRoot)
	if err := os.WriteFile(filepath.Join(tmpDir, "flake.nix"), []byte(patchedFlake), 0o644); err != nil {
		return fmt.Errorf("writing patched flake.nix: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "hardware-configuration.nix"), []byte(sampleHardwareConfig), 0o644); err != nil {
		return fmt.Errorf("writing hardware-configuration.nix: %w", err)
	}

	if e.stdout != nil {
		fmt.Fprintln(e.stdout, "Checking sample flake evaluation against local repository state...")
	}
	if err := e.runCmdInDir(tmpDir, "nix", "build", ".#nixosConfigurations.sample.config.system.build.toplevel", "--dry-run", "--show-trace"); err != nil {
		return err
	}
	if e.stdout != nil {
		fmt.Fprintln(e.stdout, "Sample flake evaluation succeeded.")
	}
	return nil
}

func runNixosISO(args []string, e env) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: dot-task nixos-iso [destination-dir]")
	}

	destDir := filepath.Join("/run/media", e.getenv("USER"), "MultiOS-USB", "ISOs")
	if len(args) == 1 {
		destDir = args[0]
	}

	// Check the USB mount before spending minutes building the ISO.
	if err := ensureWritableDir(destDir); err != nil {
		return fmt.Errorf("destination directory is missing or not writable (%s): %w", destDir, err)
	}

	totalStart := nowTime(e)

	// Build on local storage with --no-link instead of targeting USB directly, so
	// USB flash only takes one sequential copy and the ISO path can be deleted right away.
	stepStart := nowTime(e)
	logLine(e, "[1/4] Building installer ISO...")
	out, err := e.cmdOutput(
		"nix", "build",
		".#nixosConfigurations.installer.config.system.build.isoImage",
		"--no-link", "--print-out-paths", "--show-trace",
	)
	if err != nil {
		return fmt.Errorf("building installer ISO: %w", err)
	}
	logLine(e, "[1/4] Done (%s)", formatDuration(nowTime(e).Sub(stepStart)))

	isoDir := strings.TrimSpace(string(out))
	if isoDir == "" {
		return fmt.Errorf("nix build returned empty output path")
	}

	isoFiles, err := filepath.Glob(filepath.Join(isoDir, "iso", "*.iso"))
	if err != nil {
		return fmt.Errorf("searching ISO files under %s: %w", isoDir, err)
	}
	if len(isoFiles) != 1 {
		return fmt.Errorf("expected 1 ISO under %s/iso, found %d", isoDir, len(isoFiles))
	}

	isoSize := "unknown size"
	if info, err := os.Stat(isoFiles[0]); err == nil {
		isoSize = formatByteSize(info.Size())
	}

	stepStart = nowTime(e)
	logLine(e, "[2/4] Copying ISO (%s) to %s...", isoSize, destDir)
	if err := e.runCmd("cp", "--verbose", isoFiles[0], destDir+string(filepath.Separator)); err != nil {
		return err
	}
	logLine(e, "[2/4] Done (%s)", formatDuration(nowTime(e).Sub(stepStart)))

	stepStart = nowTime(e)
	logLine(e, "[3/4] Syncing destination filesystem...")
	// Limit sync to the destination filesystem so unrelated mounts (e.g. encrypted vaults) do not stall USB writes.
	if err := e.runCmd("sync", "--file-system", destDir); err != nil {
		return err
	}
	logLine(e, "[3/4] Done (%s)", formatDuration(nowTime(e).Sub(stepStart)))

	stepStart = nowTime(e)
	logLine(e, "[4/4] Deleting ISO store path...")
	if err := e.runCmd("nix", "store", "delete", isoDir); err != nil {
		return err
	}
	logLine(e, "[4/4] Done (%s)", formatDuration(nowTime(e).Sub(stepStart)))

	logLine(e, "Total: %s", formatDuration(nowTime(e).Sub(totalStart)))
	return nil
}

func logLine(e env, format string, args ...any) {
	if e.stdout != nil {
		fmt.Fprintf(e.stdout, format+"\n", args...)
	}
}

func nowTime(e env) time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

func formatDuration(d time.Duration) string {
	return d.Round(100 * time.Millisecond).String()
}

func formatByteSize(bytes int64) string {
	const (
		mib = 1024 * 1024
		gib = 1024 * mib
	)
	switch {
	case bytes >= gib:
		return fmt.Sprintf("%.2f GiB", float64(bytes)/float64(gib))
	case bytes >= mib:
		return fmt.Sprintf("%.1f MiB", float64(bytes)/float64(mib))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

func ensureWritableDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory")
	}
	probe, err := os.CreateTemp(dir, ".dot-task-write-check-*")
	if err != nil {
		return err
	}
	probePath := probe.Name()
	_ = probe.Close()
	_ = os.Remove(probePath)
	return nil
}
