package pi

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"zinta/internal/adapter"
	"zinta/internal/adapter/nativehistory"
	"zinta/internal/protocol"
)

func (d *driver) Sessions(ctx context.Context, cfg adapter.Config) ([]adapter.SessionInfo, error) {
	return nativehistory.ListPiStyleSessionsContext(ctx, piSessionRoots(cfg), cfg.String("workdir", ""), 100)
}

func (d *driver) SessionHistory(ctx context.Context, cfg adapter.Config, sessionID string) ([]protocol.Event, error) {
	return nativehistory.LoadPiStyleHistoryContext(ctx, piSessionRoots(cfg), sessionID)
}

func (d *driver) DeleteSession(_ context.Context, cfg adapter.Config, sessionID string) error {
	return nativehistory.DeletePiStyleSession(piSessionRoots(cfg), sessionID)
}

func piSessionRoots(cfg adapter.Config) []string {
	env := cfg.StringMap("env")
	roots := make([]string, 0, 4)
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" {
			return
		}
		if base := filepath.Base(filepath.Clean(path)); base != "sessions" {
			if base == "agent" || base == ".pi" || base == ".omp" {
				path = filepath.Join(path, "sessions")
			} else {
				path = filepath.Join(path, "sessions")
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
	agentDir := env["PI_CODING_AGENT_DIR"]
	if agentDir == "" {
		agentDir = os.Getenv("PI_CODING_AGENT_DIR")
	}
	add(agentDir)
	home, _ := os.UserHomeDir()
	if home != "" {
		configDir := env["PI_CONFIG_DIR"]
		if configDir == "" {
			configDir = os.Getenv("PI_CONFIG_DIR")
		}
		if configDir == "" {
			configDir = ".pi"
		}
		if filepath.IsAbs(configDir) {
			add(filepath.Join(configDir, "agent", "sessions"))
		} else {
			add(filepath.Join(home, configDir, "agent", "sessions"))
		}
		add(filepath.Join(home, ".pi", "agent", "sessions"))
	}
	return roots
}
