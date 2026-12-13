package main

import (
	"encoding/json/v2"
	"reflect"
	"slices"
	"testing"
)

func TestShouldSkipInject(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "no args", args: nil, want: false},
		{name: "mode flag", args: []string{"--mode=auto"}, want: false},
		{name: "explicit settings", args: []string{"--settings", "{}"}, want: true},
		{name: "explicit settings equals", args: []string{"--settings={}"}, want: true},
		{name: "help flag", args: []string{"--help"}, want: true},
		{name: "subcommand models", args: []string{"models"}, want: true},
		{name: "prompt value matching subcommand name", args: []string{"--prompt", "models"}, want: false},
		{name: "flag value before subcommand", args: []string{"--model", "flash", "mcp"}, want: true},
		{name: "double dash stops scanning", args: []string{"--", "models"}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldSkipInject(tc.args); got != tc.want {
				t.Fatalf("shouldSkipInject(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestMergeSettingsJSON(t *testing.T) {
	input := []byte(`{
		"theme": "dark",
		"permissions": {
			"allow": ["command(git)", "read_file(/nix/store)"],
			"ask": ["command(rm)"],
			"deny": ["command(sudo)"]
		}
	}`)

	merged, err := mergeSettingsJSON(input, "read_file(/repo/.git)")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var parsed struct {
		Permissions struct {
			Allow []string `json:"allow"`
			Ask   []string `json:"ask"`
			Deny  []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(merged), &parsed); err != nil {
		t.Fatalf("unmarshaling merged JSON: %v", err)
	}

	if !slices.Contains(parsed.Permissions.Allow, "read_file(/repo/.git)") {
		t.Fatalf("allow missing injected rule: %v", parsed.Permissions.Allow)
	}
	if !slices.Contains(parsed.Permissions.Allow, "read_file(/nix/store)") {
		t.Fatalf("allow missing existing rule: %v", parsed.Permissions.Allow)
	}
	if !reflect.DeepEqual(parsed.Permissions.Ask, []string{"command(rm)"}) {
		t.Fatalf("ask = %v, want [command(rm)]", parsed.Permissions.Ask)
	}
	if !reflect.DeepEqual(parsed.Permissions.Deny, []string{"command(sudo)"}) {
		t.Fatalf("deny = %v, want [command(sudo)]", parsed.Permissions.Deny)
	}
}
