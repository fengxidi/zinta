package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	MaxToolInputBytes  = 32 << 10
	MaxToolOutputBytes = 64 << 10
	// MCPRegistryServerName is the standard server key injected into agent
	// runtimes. MCPTokenEnv is used by adapters that keep secrets out of argv.
	MCPRegistryServerName = "agent-registry"
	MCPTokenEnv           = "AGENT_REGISTRY_MCP_TOKEN"
	MCPAgentIDEnv         = "AGENT_REGISTRY_AGENT_ID"
)

// EnvWithValue replaces (or adds) one environment variable in base.
func EnvWithValue(base []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}

// JSONText renders a protocol JSON value for human-readable tool arguments or
// output. Strings are returned directly, content-block arrays are concatenated,
// and structured values are pretty-printed.
func JSONText(raw []byte) string {
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return string(raw)
	}
	if s, ok := value.(string); ok {
		return s
	}
	if m, ok := value.(map[string]any); ok {
		if text, ok := m["text"].(string); ok && text != "" {
			return text
		}
		if content, ok := m["content"]; ok {
			nested, err := json.Marshal(content)
			if err == nil {
				if text := JSONText(nested); text != "" && text != string(nested) {
					return text
				}
			}
		}
	}
	if items, ok := value.([]any); ok {
		var parts []string
		for _, item := range items {
			rawItem, err := json.Marshal(item)
			if err != nil {
				continue
			}
			if text := JSONText(rawItem); text != "" && text != string(rawItem) {
				parts = append(parts, text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	pretty, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return string(raw)
	}
	return string(pretty)
}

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
