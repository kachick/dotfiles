package main

import "testing"

func TestStripLeadingDotSlash(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "./dir", want: "dir"},
		{in: "././dir/sub", want: "dir/sub"},
		{in: "./", want: "."},
		{in: "./-flaglike", want: "./-flaglike"},
		{in: "plain", want: "plain"},
	}

	for _, tc := range tests {
		if got := stripLeadingDotSlash(tc.in); got != tc.want {
			t.Errorf("stripLeadingDotSlash(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
