package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateLabel(t *testing.T) {
	valid := []struct {
		label  string
		maxLen int
	}{
		{"LOOP_EFI", maxFATLabelLen},
		{"LOOP_ISO", maxFATLabelLen},
		{"SHARED_DATA", maxFATLabelLen},
		{"loop-data-16char", maxExt4LabelLen},
	}
	for _, tc := range valid {
		if err := ValidateLabel(tc.label, tc.maxLen); err != nil {
			t.Errorf("ValidateLabel(%q, %d) unexpected error: %v", tc.label, tc.maxLen, err)
		}
	}

	invalid := []struct {
		label  string
		maxLen int
	}{
		{"", maxFATLabelLen},
		{"TWELVE_CHARS", maxFATLabelLen},
		{"-bad", maxFATLabelLen},
		{"has space", maxFATLabelLen},
		{"bad;quote", maxFATLabelLen},
	}
	for _, tc := range invalid {
		if err := ValidateLabel(tc.label, tc.maxLen); err == nil {
			t.Errorf("ValidateLabel(%q, %d) expected error, got nil", tc.label, tc.maxLen)
		}
	}
}

func TestRenderGrubCfg(t *testing.T) {
	cfg, err := RenderGrubCfg("LOOP_ISO", "")
	if err != nil {
		t.Fatalf("RenderGrubCfg failed: %v", err)
	}
	required := []string{
		"insmod exfat",
		"insmod ext2",
		"insmod iso9660",
		"insmod loopback",
		"insmod gfxmenu",
		"insmod png",
		"set gfxmode=1920x1080,auto",
		"loadfont (memdisk)/boot/grub/fonts/plemoljp-22.pf2",
		"loadfont (memdisk)/boot/grub/fonts/plemoljp-bold-36.pf2",
		"loadfont (memdisk)/boot/grub/fonts/plemoljp-20.pf2",
		"terminal_output gfxterm",
		`set loopboot_theme="one-light"`,
		`set theme="(memdisk)/boot/grub/themes/${loopboot_theme}/theme.txt"`,
		`menuentry "Cycle Theme" --hotkey=t`,
		`configfile ($loopboot_root)/EFI/BOOT/grub.cfg`,
		"search --no-floppy --label --set=iso_part LOOP_ISO",
		"/boot/grub/loopback.cfg",
		"/boot/grub2/loopback.cfg",
		"export iso_path",
		"fwsetup",
		"reboot",
		"halt",
	}
	for _, needle := range required {
		if !strings.Contains(cfg, needle) {
			t.Errorf("rendered grub.cfg missing %q", needle)
		}
	}

	if _, err := RenderGrubCfg("bad label", "one-light"); err == nil {
		t.Fatalf("expected error for invalid label")
	}
	if _, err := RenderGrubCfg("LOOP_ISO", "unknown-theme"); err == nil {
		t.Fatalf("expected error for invalid theme")
	}
}

func TestGenerateThemeAssets(t *testing.T) {
	outDir := t.TempDir()
	if err := GenerateThemeAssets(outDir); err != nil {
		t.Fatalf("GenerateThemeAssets failed: %v", err)
	}

	sliceNames := []string{
		"menu_c.png", "menu_n.png", "menu_s.png", "menu_w.png", "menu_e.png",
		"menu_nw.png", "menu_ne.png", "menu_sw.png", "menu_se.png",
		"select_c.png", "select_n.png", "select_s.png", "select_w.png", "select_e.png",
		"select_nw.png", "select_ne.png", "select_sw.png", "select_se.png",
	}

	for _, spec := range builtinThemes {
		themeDir := filepath.Join(outDir, spec.Name)
		txtBytes, err := os.ReadFile(filepath.Join(themeDir, "theme.txt"))
		if err != nil {
			t.Fatalf("missing theme.txt for %s: %v", spec.Name, err)
		}
		txt := string(txtBytes)
		for _, want := range []string{
			spec.DesktopColor,
			spec.DisplayName,
			grubFontBody,
			grubFontTitle,
			grubFontHint,
			`selected_item_pixmap_style = "select_*.png"`,
		} {
			if !strings.Contains(txt, want) {
				t.Errorf("theme %s theme.txt missing %q", spec.Name, want)
			}
		}

		for _, name := range sliceNames {
			raw, err := os.ReadFile(filepath.Join(themeDir, name))
			if err != nil {
				t.Fatalf("missing slice %s for %s: %v", name, spec.Name, err)
			}
			img, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("invalid PNG %s for %s: %v", name, spec.Name, err)
			}
			if name == "select_w.png" && img.Bounds().Dx() != 18 {
				t.Errorf("theme %s select_w.png width = %d, want 18", spec.Name, img.Bounds().Dx())
			}
		}
	}
}
