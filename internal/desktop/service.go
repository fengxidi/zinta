package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agentregistry/internal/chatrunner"
	"agentregistry/internal/hubapi"
	"agentregistry/internal/hubmcp"
	"agentregistry/internal/hubws"
	"agentregistry/internal/protocol"
	"agentregistry/internal/runner"
	"agentregistry/internal/store"
)

// Ready is the machine-readable first line written to stdout after the sidecar
// has initialized. The desktop supervisor parses it and forwards it to the UI.
type Ready struct {
	Event          string `json:"event"`
	Mode           string `json:"mode"`
	URL            string `json:"url,omitempty"`
	Token          string `json:"token,omitempty"`
	ControlSocket  string `json:"controlSocket,omitempty"`
	PID            int    `json:"pid"`
	HistoryStorage string `json:"historyStorage,omitempty"`
}

// Run executes the sidecar until ctx is cancelled or its HTTP server fails.
func Run(ctx context.Context, cfg Config, out io.Writer, log *slog.Logger) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if log == nil {
		log = slog.Default()
	}
	if out == nil {
		out = io.Discard
	}
	switch cfg.Mode {
	case ModeLocal:
		return runLocal(ctx, cfg, out, log)
	case ModeRemoteRunner:
		return runRemoteRunner(ctx, cfg, out, log)
	default:
		return fmt.Errorf("desktop: unsupported mode %q", cfg.Mode)
	}
}

func runLocal(parent context.Context, cfg Config, out io.Writer, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	if err := ensurePrivateDir(cfg.DataDir); err != nil {
		return err
	}
	base, err := store.OpenSQLite(ctx, filepath.Join(cfg.DataDir, "agentregistry.db"))
	if err != nil {
		return fmt.Errorf("desktop: open local store: %w", err)
	}
	var st store.Store = base
	if cfg.HistoryStorage == HistoryStorageMemory {
		st = store.WithEphemeralConversations(base)
	}
	defer st.Close()

	if err := st.ResetAllOnlineAgents(ctx); err != nil {
		return fmt.Errorf("desktop: reset online agents: %w", err)
	}
	if n, err := st.FailInterruptedTurns(ctx, protocol.Now()); err != nil {
		return fmt.Errorf("desktop: settle interrupted turns: %w", err)
	} else if n > 0 {
		log.Warn("desktop: settled interrupted turns", "count", n)
	}

	creds, err := bootstrapLocalCredentials(ctx, st, cfg.DataDir)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("desktop: listen %s: %w", cfg.Listen, err)
	}
	baseURL := "http://" + ln.Addr().String()

	hws := hubws.New(st, log, 8)
	chat := chatrunner.New(st, hws, log)
	rateLimiter := hubapi.NewRateLimiter(60)
	mcpServer := hubmcp.New(st, chat, log, rateLimiter.Allow)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, nil)
	api := hubapi.New(st, hws, chat, hubapi.Options{
		AdminToken:       creds.AdminToken,
		MaxAgentsPerUser: 50,
		RateLimiter:      rateLimiter,
		Logger:           log,
		WorkspaceRoot:    filepath.Join(cfg.DataDir, "projects"),
		MCPHandler:       mcpHandler,
	})
	defer api.Close()
	if err := api.RecoverDiscussions(ctx); err != nil {
		_ = ln.Close()
		return fmt.Errorf("recover discussions: %w", err)
	}
	if err := api.RecoverProjects(ctx); err != nil {
		_ = ln.Close()
		return fmt.Errorf("recover project groups: %w", err)
	}

	srv := &http.Server{Handler: api.Handler(), ReadHeaderTimeout: 10 * time.Second}

	runnerDir := filepath.Join(cfg.DataDir, "runner")
	controlSocket := filepath.Join(runnerDir, "control.sock")
	r, err := runner.New(runner.Config{
		HubURL:   baseURL,
		Key:      creds.RunnerKey,
		Name:     "desktop-local",
		StateDir: runnerDir,
		Logger:   log,
	})
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("desktop: create local runner: %w", err)
	}

	hws.Start(ctx)
	runnerDone := make(chan error, 1)
	go func() { runnerDone <- r.Run(ctx) }()
	if err := waitForPath(ctx, controlSocket, 3*time.Second); err != nil {
		_ = srv.Close()
		cancel()
		return fmt.Errorf("desktop: local runner did not expose its control socket: %w", err)
	}

	serveDone := make(chan error, 1)
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveDone <- err
	}()

	ready := Ready{
		Event:          "ready",
		Mode:           ModeLocal,
		URL:            baseURL,
		Token:          creds.UserToken,
		ControlSocket:  controlSocket,
		PID:            os.Getpid(),
		HistoryStorage: cfg.HistoryStorage,
	}
	if err := json.NewEncoder(out).Encode(ready); err != nil {
		_ = srv.Close()
		cancel()
		return fmt.Errorf("desktop: write ready event: %w", err)
	}
	log.Info("desktop: local service ready", "url", baseURL, "pid", ready.PID)

	select {
	case <-ctx.Done():
		api.Close() // settle discussions so attached event streams can drain
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = srv.Shutdown(shutCtx)
		shutCancel()
		cancel()
		select {
		case <-runnerDone:
		case <-time.After(2 * time.Second):
		}
		return nil
	case err := <-serveDone:
		cancel()
		if err != nil {
			return fmt.Errorf("desktop: local server: %w", err)
		}
		return nil
	}
}

func runRemoteRunner(parent context.Context, cfg Config, out io.Writer, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if err := ensurePrivateDir(cfg.DataDir); err != nil {
		return err
	}
	r, err := runner.New(runner.Config{
		HubURL:      cfg.HubURL,
		Key:         cfg.RunnerKey,
		Name:        "desktop-remote",
		StateDir:    cfg.DataDir,
		ClaimFilter: cfg.ClaimFilter,
		Logger:      log,
	})
	if err != nil {
		return fmt.Errorf("desktop: create remote runner: %w", err)
	}
	controlSocket := filepath.Join(cfg.DataDir, "control.sock")
	runnerDone := make(chan error, 1)
	go func() { runnerDone <- r.Run(ctx) }()
	if err := waitForPath(ctx, controlSocket, 3*time.Second); err != nil {
		cancel()
		return fmt.Errorf("desktop: remote runner did not expose its control socket: %w", err)
	}
	ready := Ready{
		Event:         "ready",
		Mode:          ModeRemoteRunner,
		ControlSocket: controlSocket,
		PID:           os.Getpid(),
	}
	if err := json.NewEncoder(out).Encode(ready); err != nil {
		cancel()
		return fmt.Errorf("desktop: write ready event: %w", err)
	}
	log.Info("desktop: remote runner sidecar ready", "hub", cfg.HubURL, "pid", ready.PID)
	return <-runnerDone
}

func waitForPath(ctx context.Context, path string, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("timeout waiting for %s", path)
		case <-ticker.C:
		}
	}
}
