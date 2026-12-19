package omp

import (
	"os"
	"path/filepath"
	"strings"

	"agentregistry/internal/adapter"
)

// ompNativeSessionRoots mirrors OMP's agent directory layout. JSONL is the
// provider's source of truth and, unlike ACP session/load, carries timestamps
// and tool-call duration data. ACP remains a fallback for custom layouts.
func ompNativeSessionRoots(cfg adapter.Config) []string {
	roots := make([]string, 0, 6)
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		clean := filepath.Clean(path)
		if filepath.Base(clean) != "sessions" {
			if filepath.Base(clean) == "agent" {
				path = filepath.Join(clean, "sessions")
			} else {
				path = filepath.Join(clean, "sessions")
			}
		}
		for _, existing := range roots {
			if filepath.Clean(existing) == filepath.Clean(path) {
				return
			}
		}
		roots = append(roots, path)
	}
	if explicit := cfg.String("sessionsDir", ""); explicit != "" {
		add(explicit)
	}
	env := cfg.StringMap("env")
	agentDir := env["OMP_CODING_AGENT_DIR"]
	if agentDir == "" {
		agentDir = env["PI_CODING_AGENT_DIR"]
	}
	if agentDir == "" {
		agentDir = os.Getenv("OMP_CODING_AGENT_DIR")
	}
	if agentDir == "" {
		agentDir = os.Getenv("PI_CODING_AGENT_DIR")
	}
	add(agentDir)
	home, _ := os.UserHomeDir()
	if home != "" {
		add(filepath.Join(home, ".omp", "agent", "sessions"))
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			add(filepath.Join(xdg, "omp", "sessions"))
		}
		// Named profiles keep independent agent directories.
		matches, _ := filepath.Glob(filepath.Join(home, ".omp", "profiles", "*", "agent", "sessions"))
		for _, match := range matches {
			add(match)
		}
	}
	return roots
}
