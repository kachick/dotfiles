package main

import (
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
	cfg, err := RenderGrubCfg("LOOP_ISO")
	if err != nil {
		t.Fatalf("RenderGrubCfg failed: %v", err)
	}
	required := []string{
		"insmod exfat",
		"insmod ext2",
		"insmod iso9660",
		"insmod loopback",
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

	if _, err := RenderGrubCfg("bad label"); err == nil {
		t.Fatalf("expected error for invalid label")
	}
}
