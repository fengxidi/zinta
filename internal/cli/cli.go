// Package cli implements the agentctl command tree (design §5.4): user
// commands (discover/ask/chat/register/...) plus the hub and runner service
// roles.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// app carries process-wide CLI state.
type app struct {
	hubURL  string
	token   string
	jsonOut bool
	debug   bool
}

// Execute runs the agentctl command tree.
func Execute() {
	a := &app{}
	root := &cobra.Command{
		Use:           "agentctl",
		Short:         "Agent registry CLI: register agents, discover them, chat across machines",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			level := slog.LevelInfo
			if a.debug {
				level = slog.LevelDebug
			}
			slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
		},
	}
	pf := root.PersistentFlags()
	pf.StringVar(&a.hubURL, "hub", "", "hub URL (default: from ~/.agentctl/config.json)")
	pf.StringVar(&a.token, "token", "", "API token (default: from config or AGENTCTL_TOKEN)")
	pf.BoolVar(&a.jsonOut, "json", false, "machine-readable JSON output")
	pf.BoolVar(&a.debug, "debug", false, "debug logging")

	root.AddCommand(
		a.loginCmd(),
		a.logoutCmd(),
		a.versionCmd(),
		a.discoverCmd(),
		a.askCmd(),
		a.chatCmd(),
		a.sessionsCmd(),
		a.registerCmd(),
		a.unregisterCmd(),
		a.agentsCmd(),
		a.policyCmd(),
		a.apiKeyCmd(),
		a.hubCmd(),
		a.runnerCmd(),
		a.desktopServiceCmd(),
	)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "agentctl: "+err.Error())
		os.Exit(exitCode(err))
	}
}

// exitCode maps failures to the documented exit codes (design §5.4).
func exitCode(err error) int {
	var ae *client.APIError
	if errors.As(err, &ae) {
		switch ae.Code {
		case protocol.CodeUnauthorized, protocol.CodeForbidden:
			return 3
		case protocol.CodeNotFound:
			return 4
		case protocol.CodeConflict, protocol.CodeSessionClosed, protocol.CodeBusy:
			return 5
		case protocol.CodeAgentOffline, protocol.CodeRunnerGone:
			return 6
		case protocol.CodeTimeout:
			return 7
		case protocol.CodeTooManyRequests:
			return 8
		}
	}
	return 1
}

// ---- config (~/.agentctl/config.json, 0600; design §5.4) ----

type config struct {
	Hub   string `json:"hub"`
	Token string `json:"token"`
}

func configPath() (string, error) {
	if p := os.Getenv("AGENTCTL_CONFIG"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".agentctl", "config.json"), nil
}

func loadConfig() (config, error) {
	path, err := configPath()
	if err != nil {
		return config{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return config{}, nil
		}
		return config{}, err
	}
	var cfg config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return config{}, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return cfg, nil
}

func saveConfig(cfg config) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	return os.WriteFile(path, raw, 0o600)
}

// resolve builds a client from flags > env > config file (design §5.4).
func (a *app) resolve() (*client.Client, error) {
	cfg, _ := loadConfig()
	hub := firstNonEmpty(a.hubURL, os.Getenv("AGENTCTL_HUB"), cfg.Hub)
	token := firstNonEmpty(a.token, os.Getenv("AGENTCTL_TOKEN"), cfg.Token)
	if hub == "" {
		return nil, errors.New("no hub configured; run: agentctl login <hub-url> --token <token>")
	}
	if token == "" {
		return nil, errors.New("no token configured; run: agentctl login <hub-url> --token <token>")
	}
	return client.New(normalizeHubURL(hub), token), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// normalizeHubURL adds a scheme when the user omitted it.
func normalizeHubURL(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.Contains(raw, "://") {
		return "http://" + raw
	}
	return raw
}

// ---- login / logout / version ----

func (a *app) loginCmd() *cobra.Command {
	var token string
	cmd := &cobra.Command{
		Use:   "login <hub-url>",
		Short: "Verify a token against a hub and store the credentials",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, _ []string) error {
			hub := normalizeHubURL(cmd.Flags().Arg(0))
			if token == "" {
				token = os.Getenv("AGENTCTL_TOKEN")
			}
			if token == "" {
				return errors.New("--token is required (or set AGENTCTL_TOKEN)")
			}
			c := client.New(hub, token)
			ctx, cancel := context.WithTimeout(cmd.Context(), 15e9)
			defer cancel()
			if err := c.Health(ctx); err != nil {
				return fmt.Errorf("hub unreachable: %w", err)
			}
			if err := c.Verify(ctx); err != nil {
				return fmt.Errorf("token rejected: %w", err)
			}
			if err := saveConfig(config{Hub: hub, Token: token}); err != nil {
				return err
			}
			fmt.Printf("logged in to %s\n", hub)
			return nil
		},
	}
	cmd.Flags().StringVar(&token, "token", "", "API token (agt_...)")
	return cmd
}

func (a *app) logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove stored credentials",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			path, err := configPath()
			if err != nil {
				return err
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			fmt.Println("logged out")
			return nil
		},
	}
}

func (a *app) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the agentctl version",
		Args:  cobra.NoArgs,
		Run: func(*cobra.Command, []string) {
			fmt.Println("agentctl " + protocol.Version)
		},
	}
}

// ---- output helpers ----

func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func (a *app) table(headers []string, rows [][]string) {
	w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(headers, "\t"))
	for _, r := range rows {
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	w.Flush()
}

func (a *app) printAgentTable(agents []protocol.Agent) {
	rows := make([][]string, 0, len(agents))
	for _, ag := range agents {
		desc := ag.Description
		if len(desc) > 40 {
			desc = desc[:40] + "…"
		}
		rows = append(rows, []string{ag.FQName(), ag.Type, ag.Status, ag.Visibility, desc})
	}
	a.table([]string{"AGENT", "TYPE", "STATUS", "VISIBILITY", "DESCRIPTION"}, rows)
}
