package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// resolveAgentRef accepts "me/name", "owner/name" or "id:<agent-id>".
func resolveAgentRef(ctx context.Context, c *client.Client, ref string) (protocol.Agent, error) {
	if id, ok := strings.CutPrefix(ref, "id:"); ok {
		return c.GetAgent(ctx, id)
	}
	owner, name, ok := strings.Cut(ref, "/")
	if !ok || owner == "" || name == "" {
		return protocol.Agent{}, errors.New("agent reference must look like owner/name (or id:<agent-id>)")
	}
	page, err := c.ListAgents(ctx, client.AgentQuery{Owner: owner, Limit: 200})
	if err != nil {
		return protocol.Agent{}, err
	}
	for _, ag := range page.Items {
		if ag.Name == name {
			return ag, nil
		}
	}
	return protocol.Agent{}, fmt.Errorf("agent %q not found", ref)
}

func stdoutIsTTY() bool {
	st, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

// discover: list agents visible to the caller.
func (a *app) discoverCmd() *cobra.Command {
	var owner, typ, status string
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "List agents registered in the center",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			page, err := c.ListAgents(cmd.Context(), client.AgentQuery{
				Owner: owner, Type: typ, Status: status, Limit: 200,
			})
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(page)
			}
			if len(page.Items) == 0 {
				fmt.Println("no agents found")
				return nil
			}
			a.printAgentTable(page.Items)
			return nil
		},
	}
	cmd.Flags().StringVar(&owner, "owner", "", "filter by owner")
	cmd.Flags().StringVar(&typ, "type", "", "filter by agent type")
	cmd.Flags().StringVar(&status, "status", "", "filter by status (online/offline)")
	return cmd
}

// ask: single-shot message with streamed reply.
func (a *app) askCmd() *cobra.Command {
	var sessionID string
	cmd := &cobra.Command{
		Use:   "ask <owner/name> <prompt...>",
		Short: "Send one message to an agent and stream its reply",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			agent, err := resolveAgentRef(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}
			prompt := strings.Join(args[1:], " ")

			if !stdoutIsTTY() { // pipe mode: raw NDJSON, script friendly
				enc := json.NewEncoder(os.Stdout)
				end, err := c.StreamAgentMessage(cmd.Context(), agent.ID, prompt, sessionID, func(ev protocol.Event) error {
					return enc.Encode(ev)
				}, nil)
				if err != nil {
					return err
				}
				return enc.Encode(end)
			}

			var sawText bool
			end, err := c.StreamAgentMessage(cmd.Context(), agent.ID, prompt, sessionID, func(ev protocol.Event) error {
				switch ev.Type {
				case protocol.EventText:
					fmt.Print(ev.Text)
					sawText = true
				case protocol.EventResult:
					if !sawText {
						fmt.Print(ev.Text)
					}
				case protocol.EventToolCall:
					fmt.Fprintf(os.Stderr, "\n[tool: %s]\n", ev.ToolName)
				case protocol.EventError:
					fmt.Fprintf(os.Stderr, "\nerror: %s\n", ev.Text)
				case protocol.EventStatus:
					if ev.Text == "queued" {
						fmt.Fprintln(os.Stderr, "[queued…]")
					}
				}
				return nil
			}, nil)
			fmt.Println()
			if err != nil {
				return err
			}
			if end.Status != protocol.EndDone {
				return fmt.Errorf("turn ended with status %s: %s", end.Status, end.Error)
			}
			if end.SessionID != "" {
				fmt.Fprintf(os.Stderr, "[sessionId=%s]\n", end.SessionID)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "continue an existing session")
	return cmd
}

// chat: interactive REPL.
func (a *app) chatCmd() *cobra.Command {
	var sessionID string
	cmd := &cobra.Command{
		Use:   "chat <owner/name>",
		Short: "Interactive multi-turn chat with an agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !stdinIsTTY() {
				return errors.New("chat needs an interactive terminal; use 'agentctl ask' for scripts")
			}
			c, err := a.resolve()
			if err != nil {
				return err
			}
			agent, err := resolveAgentRef(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			ctx := cmd.Context()
			var (
				cancelMu sync.Mutex
				cancel   context.CancelFunc
			)
			sig := make(chan os.Signal, 1)
			signal.Notify(sig, os.Interrupt)
			defer signal.Stop(sig)
			go func() {
				for range sig {
					cancelMu.Lock()
					if cancel != nil {
						cancel()
					}
					cancelMu.Unlock()
				}
			}()

			fmt.Printf("chatting with %s (session %s)\n", agent.FQName(), orDash(sessionID))
			fmt.Println("commands: /new  /sessions  /exit  (Ctrl-C interrupts the current turn)")
			sc := bufio.NewScanner(os.Stdin)
			for {
				fmt.Print("> ")
				if !sc.Scan() {
					fmt.Println()
					return nil
				}
				line := strings.TrimSpace(sc.Text())
				if line == "" {
					continue
				}
				switch {
				case line == "/exit" || line == "/quit":
					return nil
				case line == "/new":
					sessionID = ""
					fmt.Println("(new session on next message)")
					continue
				case line == "/sessions":
					page, err := c.ListSessions(ctx, agent.ID, 10, "")
					if err != nil {
						fmt.Fprintf(os.Stderr, "error: %v\n", err)
						continue
					}
					for _, s := range page.Items {
						marker := " "
						if s.ID == sessionID {
							marker = "*"
						}
						fmt.Printf("%s %s  turns=%d  title=%q\n", marker, s.ID, s.Turns, s.Title)
					}
					continue
				case strings.HasPrefix(line, "/session "):
					sessionID = strings.TrimSpace(strings.TrimPrefix(line, "/session "))
					fmt.Println("(continuing session " + orDash(sessionID) + ")")
					continue
				}

				turnCtx, turnCancel := context.WithCancel(ctx)
				cancelMu.Lock()
				cancel = turnCancel
				cancelMu.Unlock()

				var sawText bool
				var meta client.StreamMeta
				var stream func() (protocol.EndFrame, error)
				if sessionID != "" {
					stream = func() (protocol.EndFrame, error) {
						return c.StreamSessionMessage(turnCtx, sessionID, line, a.renderEvent(&sawText), &meta)
					}
				} else {
					stream = func() (protocol.EndFrame, error) {
						return c.StreamAgentMessage(turnCtx, agent.ID, line, "", a.renderEvent(&sawText), &meta)
					}
				}
				end, err := stream()
				turnCancel()

				switch {
				case errors.Is(err, context.Canceled):
					a.cancelTurn(c, meta.TurnID)
					continue
				case err != nil:
					fmt.Fprintf(os.Stderr, "error: %v\n", err)
					continue
				}
				fmt.Println()
				if end.SessionID != "" {
					sessionID = end.SessionID
				}
				if end.Status != protocol.EndDone {
					fmt.Fprintf(os.Stderr, "[turn %s: %s]\n", end.Status, end.Error)
				}
			}
		},
	}
	cmd.Flags().StringVar(&sessionID, "session", "", "continue an existing session")
	return cmd
}

// cancelTurn tells the hub to stop a turn the user interrupted. The turn
// keeps running server-side after the client disconnects (design §7.1.4), so
// Ctrl-C must cancel it explicitly (design §7.1.5).
func (a *app) cancelTurn(c *client.Client, turnID string) {
	if turnID == "" {
		fmt.Fprintln(os.Stderr, "\n[turn interrupted]")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.CancelTurn(ctx, turnID); err != nil {
		fmt.Fprintf(os.Stderr, "\n[turn interrupted: cancel failed: %v]\n", err)
		return
	}
	fmt.Fprintln(os.Stderr, "\n[turn canceled]")
}

// renderEvent returns the human-mode stream handler.
func (a *app) renderEvent(sawText *bool) client.StreamHandler {
	return func(ev protocol.Event) error {
		switch ev.Type {
		case protocol.EventText:
			fmt.Print(ev.Text)
			*sawText = true
		case protocol.EventResult:
			if !*sawText {
				fmt.Print(ev.Text)
			}
		case protocol.EventToolCall:
			fmt.Fprintf(os.Stderr, "\n[tool: %s]\n", ev.ToolName)
		case protocol.EventError:
			fmt.Fprintf(os.Stderr, "\nerror: %s\n", ev.Text)
		case protocol.EventStatus:
			if ev.Text == "queued" {
				fmt.Fprintln(os.Stderr, "[queued…]")
			}
		}
		return nil
	}
}

func stdinIsTTY() bool {
	st, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// sessions: manage stored conversations.
func (a *app) sessionsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "sessions", Short: "Manage chat sessions"}
	var agentFilter string

	list := &cobra.Command{
		Use:   "list [--agent owner/name]",
		Short: "List your sessions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			agentID := ""
			if agentFilter != "" {
				ag, err := resolveAgentRef(cmd.Context(), c, agentFilter)
				if err != nil {
					return err
				}
				agentID = ag.ID
			}
			page, err := c.ListSessions(cmd.Context(), agentID, 50, "")
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(page)
			}
			rows := make([][]string, 0, len(page.Items))
			for _, s := range page.Items {
				rows = append(rows, []string{s.ID, s.AgentID, s.Status, fmt.Sprint(s.Turns), s.Title})
			}
			a.table([]string{"SESSION", "AGENT", "STATUS", "TURNS", "TITLE"}, rows)
			return nil
		},
	}
	list.Flags().StringVar(&agentFilter, "agent", "", "filter by agent (owner/name)")

	show := &cobra.Command{
		Use:   "show <session-id>",
		Short: "Show one session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			s, err := c.GetSession(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printJSON(s)
		},
	}

	closeCmd := &cobra.Command{
		Use:   "close <session-id>",
		Short: "Pause a session (keeps the transcript)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			if err := c.CloseSession(cmd.Context(), args[0]); err != nil {
				return err
			}
			fmt.Println("closed " + args[0])
			return nil
		},
	}

	deleteCmd := &cobra.Command{
		Use:   "delete <session-id>",
		Short: "Permanently delete a session and its transcript",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			if err := c.DeleteSession(cmd.Context(), args[0]); err != nil {
				return err
			}
			fmt.Println("deleted " + args[0])
			return nil
		},
	}

	var shareTTL time.Duration
	share := &cobra.Command{
		Use:   "share <session-id> [--ttl 24h]",
		Short: "Create an expiring read-only transcript link",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			share, err := c.ShareSession(cmd.Context(), args[0], shareTTL)
			if err != nil {
				return err
			}
			if a.jsonOut {
				return a.printJSON(share)
			}
			fmt.Fprintf(os.Stderr, "expires: %s\n", share.ExpiresAt.Format(time.RFC3339))
			fmt.Println(share.Path)
			return nil
		},
	}
	share.Flags().DurationVar(&shareTTL, "ttl", 24*time.Hour, "link lifetime (max 720h)")

	unshare := &cobra.Command{
		Use:   "unshare <session-id>",
		Short: "Revoke a session's transcript link",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.resolve()
			if err != nil {
				return err
			}
			if err := c.UnshareSession(cmd.Context(), args[0]); err != nil {
				return err
			}
			fmt.Println("unshared " + args[0])
			return nil
		},
	}

	cmd.AddCommand(list, show, closeCmd, deleteCmd, share, unshare)
	return cmd
}
