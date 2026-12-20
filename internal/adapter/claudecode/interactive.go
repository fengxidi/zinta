package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

// streamInteractive uses Claude Code's bidirectional stream-json mode. In this
// mode the CLI emits control_request frames for can_use_tool and waits for a
// control_response before running the tool, which is the real approval path
// used by the official Agent SDK.
func (d *driver) streamInteractive(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	bin := cfg.String("binary", "claude")
	workdir, err := adapter.Workdir("claudecode", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}
	if workdir == "" {
		workdir, _ = os.Getwd()
	}

	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-mode", "default",
	}
	if model := cfg.String("model", ""); model != "" {
		args = append(args, "--model", model)
	}
	args = append(args, claudeThinkingArgs(cfg)...)
	args = append(args, claudeMCPArgs(req)...)
	if req.NativeSessionID != "" {
		args = append(args, "--resume", req.NativeSessionID)
	}
	args = append(args, cfg.StringSlice("args")...)

	cmd := exec.CommandContext(ctx, bin, args...)
	if req.MCP != nil && req.MCP.Token != "" {
		cmd.Env = adapter.EnvWithValue(os.Environ(), adapter.MCPTokenEnv, req.MCP.Token)
	}
	cmd.Dir = workdir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("claudecode stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("claudecode stdout: %w", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	return func(yield func(adapter.Event) bool) {
		if err := cmd.Start(); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "claudecode: start: " + err.Error()})
			return
		}
		var sendMu sync.Mutex
		send := func(v any) error {
			data, err := json.Marshal(v)
			if err != nil {
				return err
			}
			sendMu.Lock()
			defer sendMu.Unlock()
			_, err = stdin.Write(append(data, '\n'))
			return err
		}
		waited := false
		defer func() {
			_ = stdin.Close()
			if !waited {
				if cmd.Process != nil {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				}
				_ = cmd.Wait()
			}
		}()

		sessionID := req.NativeSessionID
		// Claude Code's stream-json input expects an SDK user message. The
		// empty session_id lets the CLI assign one for a new conversation.
		if err := send(map[string]any{
			"type": "user",
			"message": map[string]any{
				"role":    "user",
				"content": []any{map[string]any{"type": "text", "text": req.Prompt}},
			},
			"parent_tool_use_id": nil,
			"session_id":         req.NativeSessionID,
		}); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "claudecode: write prompt: " + err.Error(), SessionID: sessionID})
			return
		}

		sawTerminal := false
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 256<<10), 16<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || line[0] != '{' {
				continue
			}
			if handled, control := parseControlRequest([]byte(line)); handled {
				if control.sessionID != "" {
					sessionID = control.sessionID
				}
				decision := protocol.ApprovalDecline
				if req.Approve != nil {
					if got, err := req.Approve(ctx, control.approval); err == nil {
						decision = got
					} else {
						decision = protocol.ApprovalCancel
					}
				} else if cfg.String("approvalPolicy", "ask") != "ask" {
					decision = protocol.ApprovalAccept
				}
				response := control.response(decision)
				if err := send(response); err != nil {
					yield(adapter.Event{Type: protocol.EventError, Text: "claudecode: approval response: " + err.Error(), SessionID: sessionID})
					return
				}
				continue
			}
			for _, ev := range parseLine([]byte(line)) {
				if ev.SessionID != "" {
					sessionID = ev.SessionID
				}
				if ev.SessionID == "" {
					ev.SessionID = sessionID
				}
				terminal := ev.Type == protocol.EventResult || ev.Type == protocol.EventError
				if terminal {
					sawTerminal = true
				}
				if !yield(ev) {
					return
				}
				if terminal {
					// In bidirectional stream-json mode the CLI can stay alive
					// waiting for another user message after emitting result.
					// Return now; the deferred cleanup closes stdin and reaps
					// the process instead of hanging the turn forever.
					return
				}
			}
		}
		waitErr := cmd.Wait()
		waited = true
		if ctx.Err() != nil {
			return
		}
		if sawTerminal {
			return
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" && waitErr != nil {
			msg = waitErr.Error()
		}
		if msg == "" {
			msg = "claude exited without a result"
		}
		yield(adapter.Event{Type: protocol.EventError, Text: "claudecode: " + adapter.Truncate(msg, 2000), SessionID: sessionID})
	}, nil
}

type claudeControlRequest struct {
	RequestID   string          `json:"request_id"`
	Input       json.RawMessage `json:"input"`
	suggestions []json.RawMessage
	toolUseID   string
	sessionID   string
	approval    protocol.Approval
}

func parseControlRequest(line []byte) (bool, claudeControlRequest) {
	var raw struct {
		Type      string          `json:"type"`
		RequestID string          `json:"request_id"`
		SessionID string          `json:"session_id"`
		Request   json.RawMessage `json:"request"`
	}
	if json.Unmarshal(line, &raw) != nil || raw.Type != "control_request" {
		return false, claudeControlRequest{}
	}
	var req struct {
		Subtype     string            `json:"subtype"`
		ToolName    string            `json:"tool_name"`
		Input       json.RawMessage   `json:"input"`
		ToolUseID   string            `json:"tool_use_id"`
		Suggestions []json.RawMessage `json:"permission_suggestions"`
	}
	if json.Unmarshal(raw.Request, &req) != nil || req.Subtype != "can_use_tool" {
		return false, claudeControlRequest{}
	}
	var input map[string]any
	_ = json.Unmarshal(req.Input, &input)
	command, _ := input["command"].(string)
	cwd, _ := input["cwd"].(string)
	detail := command
	if detail == "" {
		b, _ := json.MarshalIndent(input, "", "  ")
		detail = string(b)
	}
	kind := "tool"
	switch req.ToolName {
	case "Bash":
		kind = "command"
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		kind = "file_change"
	}
	approval := protocol.Approval{
		ID:       protocol.NewID("ap"),
		Kind:     kind,
		Title:    "Claude Code 请求使用 " + req.ToolName,
		Command:  detail,
		Cwd:      cwd,
		ToolName: req.ToolName,
		Reason:   "Claude Code requested permission to use a tool",
	}
	if len(req.Suggestions) > 0 {
		approval.Options = []protocol.ApprovalOption{
			{ID: "acceptForSession", Label: "本会话允许", Kind: "allow_always"},
		}
	}
	return true, claudeControlRequest{
		RequestID:   raw.RequestID,
		Input:       req.Input,
		suggestions: req.Suggestions,
		toolUseID:   req.ToolUseID,
		sessionID:   raw.SessionID,
		approval:    approval,
	}
}

func (c claudeControlRequest) response(decision protocol.ApprovalDecision) map[string]any {
	var result map[string]any
	switch decision {
	case protocol.ApprovalAccept, protocol.ApprovalAcceptForSession:
		var input any = map[string]any{}
		if len(c.Input) > 0 {
			_ = json.Unmarshal(c.Input, &input)
		}
		result = map[string]any{"behavior": "allow", "updatedInput": input}
		if decision == protocol.ApprovalAcceptForSession {
			if updates := sessionPermissionUpdates(c.suggestions); len(updates) > 0 {
				result["updatedPermissions"] = updates
			}
		}
	default:
		result = map[string]any{"behavior": "deny", "message": "Denied by user"}
	}
	if c.toolUseID != "" {
		result["toolUseID"] = c.toolUseID
	}
	return map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": c.RequestID,
			"response":   result,
		},
	}
}

// sessionPermissionUpdates turns Claude's suggested settings changes into
// session-only permission updates. It never writes user or project settings.
func sessionPermissionUpdates(raw []json.RawMessage) []any {
	updates := make([]any, 0, len(raw))
	for _, item := range raw {
		var suggestion map[string]any
		if json.Unmarshal(item, &suggestion) != nil || suggestion == nil {
			continue
		}
		suggestion["destination"] = "session"
		updates = append(updates, suggestion)
	}
	return updates
}
