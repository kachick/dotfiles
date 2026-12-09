package dprintcfg

import "testing"

func TestNpmTarballURL(t *testing.T) {
	cases := []struct {
		spec    string
		want    string
		wantErr bool
	}{
		{
			spec: "npm:@dprint/json@0.26.0",
			want: "https://registry.npmjs.org/@dprint/json/-/json-0.26.0.tgz",
		},
		{
			spec: "npm:dprint-plugin-yaml@0.6.0",
			want: "https://registry.npmjs.org/dprint-plugin-yaml/-/dprint-plugin-yaml-0.6.0.tgz",
		},
		{
			spec:    "https://plugins.dprint.dev/json-0.19.3.wasm",
			wantErr: true,
		},
		{
			spec:    "npm:@dprint/json",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		got, err := NpmTarballURL(tc.spec)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("NpmTarballURL(%q): expected error, got %q", tc.spec, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("NpmTarballURL(%q): unexpected error: %v", tc.spec, err)
		}
		if got != tc.want {
			t.Fatalf("NpmTarballURL(%q) = %q, want %q", tc.spec, got, tc.want)
		}
	}
}
