package cli

import (
	"reflect"
	"testing"
)

// TestParseConfigValue locks in the JSON-literal handling of --config values
// documented in usage.md (§3.4/§5).
func TestParseConfigValue(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want any
	}{
		{"claude", "claude"},
		{"~/proj", "~/proj"},
		{"5", float64(5)},
		{"-1", float64(-1)},
		{"true", true},
		{"false", false},
		{"10m", "10m"},
		{`["--a","--b"]`, []any{"--a", "--b"}},
		{`{"k":"v"}`, map[string]any{"k": "v"}},
		{`"quoted"`, "quoted"},
		{"broken[", "broken["},
	}
	for _, tc := range cases {
		got := parseConfigValue(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("parseConfigValue(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
	}
}
