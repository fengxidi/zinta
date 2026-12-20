package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"agentregistry/internal/chatrunner"
	"agentregistry/internal/client"
	"agentregistry/internal/hubapi"
	"agentregistry/internal/hubmcp"
	"agentregistry/internal/hubui"
	"agentregistry/internal/hubws"
	"agentregistry/internal/protocol"
	"agentregistry/internal/runner"
	"agentregistry/internal/store"
)

// hub: run the registry center.
func (a *app) hubCmd() *cobra.Command {
	var (
		addr           string
		dataDir        string
		dsn            string
		sqlitePath     string
		tlsCert        string
		tlsKey         string
		rateLimit      int
		maxAgents      int
		turnQueue      int
		ghClientID     string
		ghClientSecret string
		oidcIssuer     string
		oidcClientID   string
		oidcSecret     string
		oidcName       string
	)
	cmd := &cobra.Command{
		Use:   "hub",
		Short: "Run the registry hub service",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if dsn != "" && sqlitePath != "" {
				return errors.New("--mysql-dsn and --sqlite-path are mutually exclusive")
			}
			if dataDir == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				dataDir = filepath.Join(home, ".agent-registry")
			}
			if err := os.MkdirAll(dataDir, 0o700); err != nil {
				return err
			}
			adminToken, err := loadOrCreateAdminToken(dataDir)
			if err != nil {
				return err
			}

			ctx := cmd.Context()
			var st store.Store
			if dsn != "" {
				st, err = store.Open(ctx, dsn)
				if err != nil {
					return fmt.Errorf("open mysql store: %w", err)
				}
			} else {
				if sqlitePath == "" {
					sqlitePath = filepath.Join(dataDir, "agentregistry.db")
				}
				st, err = store.OpenSQLite(ctx, sqlitePath)
				if err != nil {
					return fmt.Errorf("open sqlite store: %w", err)
				}
			}
			defer st.Close()

			// Reset stale online statuses and settle turns a previous process
			// left running: their runner connections are gone, so they can
			// never finish (design §7.1.5).
			if err := st.ResetAllOnlineAgents(ctx); err != nil {
				return fmt.Errorf("reset online agents: %w", err)
			}
			if n, err := st.FailInterruptedTurns(ctx, protocol.Now()); err != nil {
				return fmt.Errorf("settle interrupted turns: %w", err)
			} else if n > 0 {
				slog.Default().Warn("settled turns interrupted by the previous process", "count", n)
			}

			log := slog.Default()
			hub := hubws.New(st, log, turnQueue)
			chatr := chatrunner.New(st, hub, log)

			// One limiter is shared by REST turns and MCP chat calls (§17).
			rateLimiter := hubapi.NewRateLimiter(rateLimit)
			mcpServer := hubmcp.New(st, chatr, log, rateLimiter.Allow)
			mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, nil)

			api := hubapi.New(st, hub, chatr, hubapi.Options{
				AdminToken:       adminToken,
				MaxAgentsPerUser: maxAgents,
				RateLimiter:      rateLimiter,
				Debug:            a.debug,
				Logger:           log,
				WorkspaceRoot:    filepath.Join(dataDir, "projects"),
				MCPHandler:       mcpHandler,
				UIHandler:        hubui.Handler(),
				GitHubOAuth:      githubOAuthConfig(ghClientID, ghClientSecret),
				OIDCOAuth:        oidcOAuthConfig(oidcIssuer, oidcClientID, oidcSecret, oidcName),
			})

			defer api.Close()
			if err := api.RecoverDiscussions(ctx); err != nil {
				return fmt.Errorf("recover discussions: %w", err)
			}
			if err := api.RecoverProjects(ctx); err != nil {
				return fmt.Errorf("recover project groups: %w", err)
			}

			srv := &http.Server{
				Addr:              addr,
				Handler:           api.Handler(),
				ReadHeaderTimeout: 10 * time.Second,
			}
			ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
			defer stop()

			hub.Start(ctx) // periodic agent status reconciliation

			errCh := make(chan error, 1)
			go func() {
				log.Info("hub: listening", "addr", addr, "tls", tlsCert != "", "version", protocol.Version)
				if tlsCert != "" && tlsKey != "" {
					errCh <- srv.ListenAndServeTLS(tlsCert, tlsKey)
				} else {
					errCh <- srv.ListenAndServe()
				}
			}()

			select {
			case <-ctx.Done():
				api.Close() // settle discussions so attached event streams can drain
				shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = srv.Shutdown(shutCtx)
				fmt.Println("hub stopped")
				return nil
			case err := <-errCh:
				if errors.Is(err, http.ErrServerClosed) {
					return nil
				}
				return err
			}
		},
	}
	f := cmd.Flags()
	f.StringVar(&addr, "addr", ":7788", "listen address")
	f.StringVar(&dataDir, "data-dir", "", "data directory for SQLite, logs and the admin token (default ~/.agent-registry)")
	f.StringVar(&dsn, "mysql-dsn", "", "MySQL DSN (when omitted, Hub uses SQLite)")
	f.StringVar(&sqlitePath, "sqlite-path", "", "SQLite database path (default <data-dir>/agentregistry.db; ~/.agent-registry/agentregistry.db by default)")
	f.StringVar(&tlsCert, "tls-cert", "", "TLS certificate (enables HTTPS together with --tls-key)")
	f.StringVar(&tlsKey, "tls-key", "", "TLS private key")
	f.IntVar(&rateLimit, "rate-limit", 60, "per-user turns per minute")
	f.IntVar(&maxAgents, "max-agents-per-user", 50, "agent quota per user")
	f.IntVar(&turnQueue, "turn-queue", 8, "per-agent execute queue depth")
	f.StringVar(&ghClientID, "github-client-id", "", "GitHub OAuth App client ID (enables GitHub login when set)")
	f.StringVar(&ghClientSecret, "github-client-secret", "", "GitHub OAuth App client secret")
	f.StringVar(&oidcIssuer, "oidc-issuer", "", "OIDC issuer URL, e.g. https://sso.corp/realms/pony (enables OIDC login with client ID)")
	f.StringVar(&oidcClientID, "oidc-client-id", "", "OIDC client ID")
	f.StringVar(&oidcSecret, "oidc-client-secret", "", "OIDC client secret")
	f.StringVar(&oidcName, "oidc-name", "", "OIDC login button label (default: SSO)")
	cmd.AddCommand(a.hubAdminCmd())
	return cmd
}

// githubOAuthConfig returns nil when GitHub login is not configured, keeping
// the OAuth endpoints unmounted (404) in that case.
func githubOAuthConfig(clientID, clientSecret string) *hubapi.GitHubOAuth {
	if clientID == "" {
		return nil
	}
	return &hubapi.GitHubOAuth{ClientID: clientID, ClientSecret: clientSecret}
}

// oidcOAuthConfig returns nil unless both issuer and client ID are set.
func oidcOAuthConfig(issuer, clientID, clientSecret, name string) *hubapi.OIDCOAuth {
	if issuer == "" || clientID == "" {
		return nil
	}
	return &hubapi.OIDCOAuth{
		Issuer:       issuer,
		ClientID:     clientID,
		ClientSecret: clientSecret,
		DisplayName:  name,
	}
}

// loadOrCreateAdminToken reads the bootstrap admin token, minting one on
// first start (design §9.3).
func loadOrCreateAdminToken(dataDir string) (string, error) {
	path := filepath.Join(dataDir, "admin-token")
	raw, err := os.ReadFile(path)
	if err == nil {
		if token := string(raw); token != "" {
			return trimToken(token), nil
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := protocol.TokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
	if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
		return "", err
	}
	fmt.Fprintf(os.Stderr, "[admin token written to %s]\n", path)
	return token, nil
}

func trimToken(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}

// hubAdmin: administration subcommands executed over the hub's admin API.
func (a *app) hubAdminCmd() *cobra.Command {
	var dataDir string
	admin := &cobra.Command{Use: "admin", Short: "Hub administration commands"}

	adminURL := func() (string, error) {
		cfg, _ := loadConfig()
		hub := firstNonEmpty(a.hubURL, os.Getenv("AGENTCTL_HUB"), cfg.Hub)
		if hub == "" {
			return "", errors.New("hub URL required: pass --hub or run 'agentctl login'")
		}
		return normalizeHubURL(hub), nil
	}
	adminToken := func() (string, error) {
		if dataDir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			dataDir = filepath.Join(home, ".agent-registry")
		}
		raw, err := os.ReadFile(filepath.Join(dataDir, "admin-token"))
		if err != nil {
			return "", fmt.Errorf("cannot read admin token (%v); is this the hub host?", err)
		}
		return trimToken(string(raw)), nil
	}
	adminClient := func() (*client.Client, error) {
		hub, err := adminURL()
		if err != nil {
			return nil, err
		}
		token, err := adminToken()
		if err != nil {
			return nil, err
		}
		return client.New(hub, token), nil
	}

	createUser := &cobra.Command{
		Use:   "create-user <name>",
		Short: "Create a user and print its one-time token",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := adminClient()
			if err != nil {
				return err
			}
			out, err := c.AdminCreateUser(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(out)
			}
			fmt.Printf("user %s created (id %s)\ntoken: %s\n", out.User.Name, out.User.ID, out.Token)
			fmt.Println("(share the token with the user; it is not retrievable later)")
			return nil
		},
	}

	runnerKey := &cobra.Command{
		Use:   "runner-key <user>",
		Short: "Mint a runner-scoped key for a user",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := adminClient()
			if err != nil {
				return err
			}
			out, err := c.AdminCreateRunnerKey(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(out)
			}
			fmt.Printf("runner key for %s:\n%s\n", args[0], out.Token)
			fmt.Println("(store it as ~/.agent-runner/key on the agent host, mode 0600)")
			return nil
		},
	}

	admin.PersistentFlags().StringVar(&dataDir, "data-dir", "", "hub data dir (default ~/.agent-registry)")
	admin.AddCommand(createUser, runnerKey)
	return admin
}

// runner: run the agent-host side.
func (a *app) runnerCmd() *cobra.Command {
	var (
		hubURL      string
		dataDir     string
		keyFile     string
		name        string
		sock        string
		claimFilter string
	)
	cmd := &cobra.Command{
		Use:   "runner",
		Short: "Run the agent-host runner (connect agents to a hub)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Resolve data directory: --data-dir > ~/.agent-runner.
			// key-file and sock default to paths inside it.
			stateDir := dataDir
			if stateDir == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				stateDir = filepath.Join(home, ".agent-runner")
			}
			if keyFile == "" {
				keyFile = filepath.Join(stateDir, "key")
			}
			if sock == "" {
				sock = filepath.Join(stateDir, "control.sock")
			}

			key := os.Getenv("AGENTCTL_RUNNER_KEY")
			if key == "" {
				raw, err := os.ReadFile(keyFile)
				if err != nil {
					return fmt.Errorf("cannot read runner key (set --key-file or AGENTCTL_RUNNER_KEY): %w", err)
				}
				key = trimToken(string(raw))
			}
			if hubURL == "" {
				cfg, _ := loadConfig()
				hubURL = firstNonEmpty(os.Getenv("AGENTCTL_HUB"), cfg.Hub)
			}
			if hubURL == "" {
				return errors.New("--hub is required")
			}
			r, err := runner.New(runner.Config{
				HubURL:      normalizeHubURL(hubURL),
				Key:         key,
				Name:        name,
				StateDir:    stateDir,
				SockPath:    sock,
				ClaimFilter: claimFilter,
				Logger:      slog.Default(),
			})
			if err != nil {
				return err
			}
			return r.Run(cmd.Context())
		},
	}
	f := cmd.Flags()
	f.StringVar(&hubURL, "hub", "", "hub URL")
	f.StringVar(&dataDir, "data-dir", "", "state directory for key, socket and runner ID (default ~/.agent-runner)")
	f.StringVar(&keyFile, "key-file", "", "runner key file (default <data-dir>/key)")
	f.StringVar(&name, "name", "", "runner display name (default: hostname)")
	f.StringVar(&sock, "sock", "", "local control socket (default <data-dir>/control.sock)")
	f.StringVar(&claimFilter, "claim-filter", "", "regex filter over agent names to claim")
	return cmd
}
