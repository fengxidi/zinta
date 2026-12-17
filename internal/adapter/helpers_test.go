package adapter

import (
	"os"
	"strings"
	"testing"
)

func TestExpandHome(t *testing.T) {
	t.Parallel()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir:", err)
	}

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"tilde slash", "~/foo", home + "/foo"},
		{"tilde only", "~", "~"},           // no slash → unchanged
		{"absolute", "/tmp/x", "/tmp/x"},   // no tilde
		{"relative", "foo/bar", "foo/bar"}, // no tilde
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ExpandHome(tc.in)
			if got != tc.want {
				t.Fatalf("ExpandHome(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		s    string
		n    int
		want string
	}{
		{"short", "hello", 10, "hello"},
		{"exact", "hello", 5, "hello"},
		{"truncated", "hello world", 5, "hello\u2026"},
		{"empty", "", 5, ""},
		{"zero limit", "abc", 0, "\u2026"},
		{"unicode boundary", "h\u00e9llo", 3, "h\u00e9\u2026"},      // h(1)+é(2)=3 bytes, clean boundary
		{"unicode split", "a\u00e9bc", 2, "a\u2026"},                // s[:2] splits é mid-byte, rolls back to "a"
		{"3-byte char boundary", "\u4e16\u754c", 3, "\u4e16\u2026"}, // 世(3 bytes), clean boundary
		{"3-byte char mid", "\u4e16\u754c", 4, "\u4e16\u2026"},      // s[:4]=世+1byte, rolls back to "世"
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Truncate(tc.s, tc.n)
			if got != tc.want {
				t.Fatalf("Truncate(%q, %d) = %q, want %q", tc.s, tc.n, got, tc.want)
			}
		})
	}
}

func TestTruncateNoEllipsisWhenShort(t *testing.T) {
	t.Parallel()
	got := Truncate("ab", 5)
	if strings.Contains(got, "…") {
		t.Fatalf("short string should not have ellipsis: %q", got)
	}
}

func TestWorkdir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := dir + "/file"
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Workdir("test", dir); err != nil || got != dir {
		t.Fatalf("Workdir(dir) = %q, %v", got, err)
	}
	if got, err := Workdir("test", ""); err != nil || got != "" {
		t.Fatalf("Workdir(empty) = %q, %v", got, err)
	}
	if _, err := Workdir("test", file); err == nil {
		t.Fatal("Workdir(file) unexpectedly succeeded")
	}
	if _, err := Workdir("test", dir+"/missing"); err == nil {
		t.Fatal("Workdir(missing) unexpectedly succeeded")
	}
}
