package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
	"agentregistry/internal/runner"
)

// runnerSockPath returns the control socket path for the given runner
// directory (default ~/.agent-runner).
func runnerSockPath(runnerDir string) string {
	if runnerDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		runnerDir = filepath.Join(home, ".agent-runner")
	}
	return filepath.Join(runnerDir, "control.sock")
}

// parseConfigValue decodes JSON literals (numbers, booleans, arrays, objects)
// so `--config args='["--flag"]'` works; anything else stays a string.
func parseConfigValue(v string) any {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return v
	}
	switch c := trimmed[0]; {
	case c == '[' || c == '{' || c == '"':
		var out any
		if json.Unmarshal([]byte(trimmed), &out) == nil {
			return out
		}
	case c == 't' || c == 'f' || c == 'n' || c == '-' || (c >= '0' && c <= '9'):
		var out any
		if json.Unmarshal([]byte(trimmed), &out) == nil {
			return out
		}
	}
	return v
}

// register: create an agent record and ask the local runner to claim it.
func (a *app) registerCmd() *cobra.Command {
	var (
		typ, visibility, desc, mode, endpoint string
		configs                               []string
		workdir                               string
		runnerDir                             string
		maxTurns                              int
		maxDuration                           time.Duration
	)
	cmd := &cobra.Command{
		Use:   "register <name>",
		Short: "Register an agent with the registry center",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if visibility == "" {
				visibility = protocol.VisibilityPrivate
			}
			if mode == "" {
				mode = protocol.ConnModeWS
			}
			native := map[string]any{}
			for _, kv := range configs {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("--config must be key=value, got %q", kv)
				}
				native[k] = parseConfigValue(v)
			}
			if workdir != "" {
				native["workdir"] = workdir
			}

			c, err := a.resolve()
			if err != nil {
				return err
			}

			// ① Local pre-flight through the runner control socket (§7.3).
			sock := runnerSockPath(runnerDir)
			sockAvailable := false
			if sock != "" {
				if _, err := os.Stat(sock); err == nil {
					sockAvailable = true
				}
			}
			if mode == protocol.ConnModeWS {
				if sockAvailable {
					info, err := runner.ControlCheck(cmd.Context(), sock, typ, native)
					if err != nil {
						return fmt.Errorf("local check failed: %w", err)
					}
					detail := info.Detail
					if detail == "" {
						detail = "ok"
					}
					fmt.Fprintf(os.Stderr, "[local check ok: %s]\n", detail)
				} else {
					fmt.Fprintln(os.Stderr, "[runner not running; local detect skipped]")
				}
			}

			// ①b Runner binding: read or mint runner-id from the data dir
			// so only this runner instance can claim the agent.
			var runnerBinding string
			if runnerDir != "" && mode == protocol.ConnModeWS {
				id, err := runner.GetRunnerID(runnerDir)
				if err != nil {
					return fmt.Errorf("cannot read runner id: %w", err)
				}
				runnerBinding = id
				fmt.Fprintf(os.Stderr, "[bound to runner %s]\n", id)
			}

			// ② Create the record.
			agent, err := c.CreateAgent(cmd.Context(), client.CreateAgentRequest{
				Name:        name,
				Type:        typ,
				Description: desc,
				Visibility:  visibility,
				Conn: protocol.Conn{
					Mode:          mode,
					Native:        native,
					Endpoint:      endpoint,
					RunnerBinding: runnerBinding,
				},
				Policy: protocol.AgentPolicy{
					MaxTurnsPerSession: maxTurns,
					MaxDurationSeconds: int(maxDuration.Seconds()),
				},
			})
			if err != nil {
				return err
			}

			// ③ Trigger an immediate claim on the local runner.
			if sockAvailable {
				if err := runner.ControlReconcile(cmd.Context(), sock); err != nil {
					fmt.Fprintf(os.Stderr, "[warn] reconcile failed: %v\n", err)
				}
			}
			fmt.Printf("registered %s (id %s)\n", agent.OwnerName+"/"+agent.Name, agent.ID)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&typ, "type", "", "agent type: claudecode | codex | opencode | pi | omp | acp | mock | http (required)")
	f.StringVar(&visibility, "visibility", "", "private (default) or public")
	f.StringVar(&desc, "desc", "", "human description")
	f.StringVar(&mode, "mode", "", "ws-connector (default) or http-direct")
	f.StringVar(&endpoint, "endpoint", "", "endpoint URL (http-direct only)")
	f.StringArrayVar(&configs, "config", nil, "driver config as key=value (repeatable), e.g. --config binary=claude")
	f.StringVar(&workdir, "workdir", "", "per-agent working directory (existing absolute path or ~/path; overrides --config workdir)")
	f.StringVar(&runnerDir, "runner-dir", "", "runner state directory for control socket (default ~/.agent-runner)")
	f.IntVar(&maxTurns, "max-turns", 0, "hub policy: stop a session after N turns (0 = unlimited)")
	f.DurationVar(&maxDuration, "max-duration", 0, "hub policy: cap one turn's run time (0 = agent timeout only)")
	_ = cmd.MarkFlagRequired("type")
	return cmd
}

// unregister: delete one of your agents.
func (a *app) unregisterCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "unregister <name>",
		Short: "Remove one of your agents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			ref := args[0]
			if !strings.Contains(ref, "/") {
				ref = "me/" + ref
			}
			agent, err := resolveAgentRef(cmd.Context(), c, ref)
			if err != nil {
				return err
			}
			if err := c.DeleteAgent(cmd.Context(), agent.ID, force); err != nil {
				return err
			}
			fmt.Println("unregistered " + agent.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "close active sessions and delete")
	return cmd
}

// agents: owner view including connection details.
func (a *app) agentsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "List your agents with full details",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			page, err := c.ListAgents(cmd.Context(), client.AgentQuery{Owner: "me", Limit: 200})
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(page)
			}
			rows := make([][]string, 0, len(page.Items))
			for _, ag := range page.Items {
				check := "-"
				if ag.LastCheck != nil {
					if ag.LastCheck.OK {
						check = "ok"
					} else {
						check = "fail"
					}
				}
				rows = append(rows, []string{
					ag.Name, ag.Type, ag.Status, ag.Visibility, check, ag.ID,
				})
			}
			a.table([]string{"NAME", "TYPE", "STATUS", "VISIBILITY", "LAST-CHECK", "ID"}, rows)
			return nil
		},
	}
	return cmd
}

// api-key: manage personal credentials.
func (a *app) apiKeyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "api-key", Short: "Manage your API keys"}

	var createScopes []string
	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a new API key (the token is shown once)",
		Long: "Create a new API key. --scope narrows the key's MCP tool access: " +
			"mcp:read (list_agents, get_agent) or mcp:chat (chat). " +
			"No --scope keeps full access.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			for _, s := range createScopes {
				if !protocol.ValidMCPToolScope(s) {
					return fmt.Errorf("unknown scope %q (allowed: mcp:read, mcp:chat)", s)
				}
			}
			out, err := c.CreateKey(cmd.Context(), args[0], createScopes...)
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(out)
			}
			fmt.Printf("key %s created\ntoken: %s\n", out.Key.ID, out.Token)
			fmt.Println("(store the token now; it will not be shown again)")
			return nil
		},
	}

	create.Flags().StringSliceVar(&createScopes, "scope", nil,
		"MCP tool scope to grant (repeatable): mcp:read, mcp:chat; omit for full access")

	list := &cobra.Command{
		Use:   "list",
		Short: "List your API keys",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			keys, err := c.ListKeys(cmd.Context())
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(keys)
			}
			rows := make([][]string, 0, len(keys))
			for _, k := range keys {
				last := "-"
				if k.LastUsedAt != nil {
					last = k.LastUsedAt.Format("2006-01-02 15:04")
				}
				scopes := "full"
				if len(k.Scopes) > 0 {
					scopes = strings.Join(k.Scopes, ",")
				} else if k.Scope == protocol.ScopeRunner {
					scopes = "-"
				}
				rows = append(rows, []string{k.ID, k.Name, k.Scope, scopes, k.CreatedAt.Format("2006-01-02"), last})
			}
			a.table([]string{"ID", "NAME", "SCOPE", "MCP TOOLS", "CREATED", "LAST USED"}, rows)
			return nil
		},
	}

	del := &cobra.Command{
		Use:   "delete <key-id>",
		Short: "Delete an API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			if err := c.DeleteKey(cmd.Context(), args[0]); err != nil {
				return err
			}
			fmt.Println("deleted " + args[0])
			return nil
		},
	}

	cmd.AddCommand(create, list, del)
	return cmd
}

// policy: set or clear an agent's hub-enforced execution policy.
func (a *app) policyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Manage hub-enforced agent execution limits",
	}

	var maxTurns int
	var maxDuration time.Duration
	set := &cobra.Command{
		Use:   "set <owner/name> [--max-turns N] [--max-duration 30m]",
		Short: "Set an agent's turn/duration limits (0 clears a limit)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			ref := args[0]
			if !strings.Contains(ref, "/") {
				ref = "me/" + ref
			}
			agent, err := resolveAgentRef(cmd.Context(), c, ref)
			if err != nil {
				return err
			}
			policy := protocol.AgentPolicy{
				MaxTurnsPerSession: maxTurns,
				MaxDurationSeconds: int(maxDuration.Seconds()),
			}
			updated, err := c.PatchAgent(cmd.Context(), agent.ID, map[string]any{"policy": policy})
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(updated)
			}
			fmt.Printf("policy of %s: maxTurns=%d maxDuration=%s\n",
				updated.FQName(), updated.Policy.MaxTurnsPerSession,
				time.Duration(updated.Policy.MaxDurationSeconds)*time.Second)
			return nil
		},
	}
	set.Flags().IntVar(&maxTurns, "max-turns", 0, "stop a session after N turns (0 = unlimited)")
	set.Flags().DurationVar(&maxDuration, "max-duration", 0, "cap one turn's run time (0 = agent timeout only)")

	clear := &cobra.Command{
		Use:   "clear <owner/name>",
		Short: "Remove all limits from an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			ref := args[0]
			if !strings.Contains(ref, "/") {
				ref = "me/" + ref
			}
			agent, err := resolveAgentRef(cmd.Context(), c, ref)
			if err != nil {
				return err
			}
			if _, err := c.PatchAgent(cmd.Context(), agent.ID, map[string]any{"policy": protocol.AgentPolicy{}}); err != nil {
				return err
			}
			fmt.Println("policy cleared for " + agent.FQName())
			return nil
		},
	}
	cmd.AddCommand(set, clear)
	return cmd
}
