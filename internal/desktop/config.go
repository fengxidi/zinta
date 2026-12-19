// Package desktop implements the Go sidecar used by the Agent Registry desktop
// application. It starts either a complete local Hub+Runner service or a
// Runner connected to a remote Hub.
package desktop

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	ModeLocal        = "local"
	ModeRemoteRunner = "remote-runner"

	HistoryStorageSQLite = "sqlite"
	HistoryStorageMemory = "memory"
)

// Config is the sidecar configuration written by the desktop supervisor. The
// file is private (0600) because remote-runner mode contains a Runner Key.
type Config struct {
	Mode        string `json:"mode"`
	DataDir     string `json:"dataDir"`
	Listen      string `json:"listen,omitempty"`
	HubURL      string `json:"hubUrl,omitempty"`
	RunnerKey   string `json:"runnerKey,omitempty"`
	ClaimFilter string `json:"claimFilter,omitempty"`
	// HistoryStorage controls whether private conversations are written to the
	// local SQLite database. Registry records and agent configuration remain
	// durable; "memory" keeps chats ephemeral and relies on native agent
	// history for recovery.
	HistoryStorage string `json:"historyStorage,omitempty"`
}

// LoadConfig reads and validates a sidecar JSON configuration file.
func LoadConfig(path string) (Config, error) {
	if strings.TrimSpace(path) == "" {
		return Config{}, fmt.Errorf("desktop: config path is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("desktop: read config: %w", err)
	}
	if len(raw) > 1<<20 {
		return Config{}, fmt.Errorf("desktop: config exceeds 1 MB")
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("desktop: decode config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate applies static safety checks. Local mode is deliberately restricted
// to loopback listeners; remote-runner mode requires an HTTP(S) Hub URL and a
// Runner-scoped credential supplied by the desktop supervisor.
func (c *Config) Validate() error {
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	c.DataDir = strings.TrimSpace(c.DataDir)
	c.Listen = strings.TrimSpace(c.Listen)
	c.HubURL = strings.TrimRight(strings.TrimSpace(c.HubURL), "/")
	switch c.Mode {
	case ModeLocal:
		if c.DataDir == "" {
			return fmt.Errorf("desktop: dataDir is required")
		}
		if c.Listen == "" {
			c.Listen = "127.0.0.1:0"
		}
		host, port, err := net.SplitHostPort(c.Listen)
		if err != nil || port == "" {
			return fmt.Errorf("desktop: listen must be host:port")
		}
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return fmt.Errorf("desktop: local mode must listen on a loopback address")
		}
		abs, err := filepath.Abs(c.DataDir)
		if err != nil {
			return fmt.Errorf("desktop: dataDir: %w", err)
		}
		c.DataDir = abs
		if c.HistoryStorage == "" {
			c.HistoryStorage = HistoryStorageSQLite
		}
		switch c.HistoryStorage {
		case HistoryStorageSQLite, HistoryStorageMemory:
		default:
			return fmt.Errorf("desktop: historyStorage must be %q or %q", HistoryStorageSQLite, HistoryStorageMemory)
		}
		return nil
	case ModeRemoteRunner:
		if c.DataDir == "" {
			return fmt.Errorf("desktop: dataDir is required")
		}
		abs, err := filepath.Abs(c.DataDir)
		if err != nil {
			return fmt.Errorf("desktop: dataDir: %w", err)
		}
		c.DataDir = abs
		u, err := url.Parse(c.HubURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("desktop: hubUrl must be an http(s) URL")
		}
		if strings.TrimSpace(c.RunnerKey) == "" {
			return fmt.Errorf("desktop: runnerKey is required for remote-runner mode")
		}
		return nil
	default:
		return fmt.Errorf("desktop: mode must be %q or %q", ModeLocal, ModeRemoteRunner)
	}
}
