package artifacts

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestScanReturnsSortedRegularFiles(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"z.txt":        "z",
		"nested/b.csv": "b",
		"a.txt":        "a",
		"nested/a.md":  "a",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a.txt", "nested/a.md", "nested/b.csv", "z.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Scan() = %v, want %v", got, want)
	}
}

func TestScanIgnoresSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "secret-link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"real.txt"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Scan() = %v, want %v", got, want)
	}
}

func TestScanMissingRoot(t *testing.T) {
	if _, err := Scan(filepath.Join(t.TempDir(), "missing")); err == nil || !strings.Contains(err.Error(), "output directory") {
		t.Fatalf("Scan() error = %v", err)
	}
}

func TestScanRejectsTooManyFiles(t *testing.T) {
	root := t.TempDir()
	for i := 0; i <= MaxFiles; i++ {
		name := filepath.Join(root, "file-"+strconv.Itoa(i)+".txt")
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Scan(root); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("Scan() error = %v", err)
	}
}
