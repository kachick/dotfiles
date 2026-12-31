package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParsePackagesArgs(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		t.Setenv("CI_BUILD_OUT_PATHS_DIR", "/tmp/from-env")
		opts, err := parsePackagesArgs(nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if opts.maxJobs != 1 || opts.cores != 0 || opts.outPathsDir != "/tmp/from-env" || opts.arch != "" {
			t.Errorf("unexpected options: %+v", opts)
		}
	})

	t.Run("explicit flags override env", func(t *testing.T) {
		t.Setenv("CI_BUILD_OUT_PATHS_DIR", "/tmp/from-env")
		opts, err := parsePackagesArgs([]string{"--arch", "x86_64-linux", "--max-jobs", "2", "--cores", "2", "--out-paths-dir", "/tmp/explicit"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if opts.arch != "x86_64-linux" || opts.maxJobs != 2 || opts.cores != 2 || opts.outPathsDir != "/tmp/explicit" {
			t.Errorf("unexpected options: %+v", opts)
		}
	})

	t.Run("rejects invalid values", func(t *testing.T) {
		cases := [][]string{
			{"--max-jobs", "0"},
			{"--cores", "-1"},
			{"unexpected-pos"},
		}
		for _, args := range cases {
			if _, err := parsePackagesArgs(args); err == nil {
				t.Errorf("expected error for args %v, got nil", args)
			}
		}
	})
}

func TestBuildBatchNixArgs(t *testing.T) {
	got := buildBatchNixArgs([]string{".#foo", ".#bar"}, 1, 0, true)
	want := []string{
		"build",
		"--no-update-lock-file",
		"--max-jobs", "1",
		"--cores", "0",
		"--no-link",
		"--no-keep-build-log",
		"--show-trace",
		"--print-out-paths",
		"--",
		".#foo",
		".#bar",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestListFreeTestablePackages(t *testing.T) {
	pf := &PackagesFile{
		Packages: map[string]PackageConfig{
			"alpha":  {Build: true, Test: true},
			"beta":   {Build: true, Test: false},
			"gamma":  {Build: false, Test: true},
			"unfree": {Build: true, Test: true, Unfree: true},
			"hidden": {Build: true, Test: true},
		},
	}
	meta := map[string]packageMeta{
		"alpha":  {isFree: true},
		"beta":   {isFree: true},
		"hidden": {isFree: false},
	}

	got := listFreeTestablePackages(pf, meta)
	want := []string{"alpha"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestFormatPackagesSummary(t *testing.T) {
	opts := packagesOptions{maxJobs: 1, cores: 0}
	got := formatPackagesSummary(opts, 33, 5, 12*time.Minute+30*time.Second, 45*time.Second)
	for _, want := range []string{"`1`", "`0`", "`33`", "`12m30s`", "`5`", "`45s`"} {
		if !strings.Contains(got, want) {
			t.Errorf("summary missing %s:\n%s", want, got)
		}
	}
}
