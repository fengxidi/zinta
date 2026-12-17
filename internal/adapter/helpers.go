package adapter

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// ExpandHome replaces a leading ~ with the user's home directory.
func ExpandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	}
	return p
}

// Workdir expands a configured working directory and verifies that it names
// an existing directory on the Runner host. Empty means the driver default.
func Workdir(driver, raw string) (string, error) {
	workdir := ExpandHome(raw)
	if workdir == "" {
		return "", nil
	}
	if st, err := os.Stat(workdir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s: workdir %s is not a directory", driver, workdir)
	}
	return workdir, nil
}

// Truncate returns s cut to at most n bytes, appending an ellipsis if trimmed.
// It ensures the cut happens at a valid UTF-8 rune boundary.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := s[:n]
	// Roll back to a valid rune boundary if we split a multi-byte character.
	for len(cut) > 0 {
		r, size := utf8.DecodeLastRuneInString(cut)
		if r != utf8.RuneError || size > 1 {
			break // valid rune (including literal U+FFFD which is 3 bytes)
		}
		// RuneError with size 1 = incomplete/invalid byte sequence, trim it
		cut = cut[:len(cut)-1]
	}
	return cut + "\u2026"
}
