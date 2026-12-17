package main

import (
	"strings"
	"testing"
)

func TestParseConfig(t *testing.T) {
	input := `
engines {
  name : "mozc-jp-ansi"
  longname : "ANSI"
}
engines {
  name : "mozc-jp-jis"
  longname : "JIS"
}
# Below engines are defined by default
engines {
  name : "mozc-jp"
  longname : "Mozc"
}
engines {
  name : "mozc-on"
  longname : "Mozc:あ"
}
engines {
  name : "xkb:us::eng"
  longname : "English: US"
}
`
	engines, err := parseConfig(strings.NewReader(input))
	if err != nil {
		t.Fatalf("parseConfig failed: %v", err)
	}

	// Should extract ALL engines now
	if len(engines) != 5 {
		t.Fatalf("expected 5 engines, got %d", len(engines))
	}

	expected := []struct {
		name     string
		longname string
	}{
		{"mozc-jp-ansi", "ANSI"},
		{"mozc-jp-jis", "JIS"},
		{"mozc-jp", "Mozc"},
		{"mozc-on", "Mozc:あ"},
		{"xkb:us::eng", "English: US"},
	}

	for i, exp := range expected {
		if engines[i].name != exp.name || engines[i].longname != exp.longname {
			t.Errorf("engine %d: expected %+v, got %+v", i, exp, engines[i])
		}
	}
}

func TestExtractEngineName(t *testing.T) {
	tests := []struct {
		name     string
		selected string
		want     string
		wantOK   bool
	}{
		{
			name:     "standard option",
			selected: "mozc-jp-ansi         # Mozc (ANSI)",
			want:     "mozc-jp-ansi",
			wantOK:   true,
		},
		{
			name:     "colon in engine name",
			selected: "xkb:us::eng           # Typically disable Mozc (ANSI)",
			want:     "xkb:us::eng",
			wantOK:   true,
		},
		{
			name:     "empty selection",
			selected: "",
			want:     "",
			wantOK:   false,
		},
		{
			name:     "whitespace only selection",
			selected: "   \t\n",
			want:     "",
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := extractEngineName(tt.selected)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("extractEngineName(%q) = (%q, %v), want (%q, %v)", tt.selected, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
