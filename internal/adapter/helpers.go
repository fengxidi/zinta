package adapter

import (
	"os"
	"strings"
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

// Truncate returns s cut to at most n bytes, appending an ellipsis if trimmed.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
