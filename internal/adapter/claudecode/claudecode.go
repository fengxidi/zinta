// Package claudecode drives Claude Code in headless stream-json mode
// (design §6.4). All flags and event shapes were verified against the real
// CLI on this host.
package claudecode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

// stdinThreshold: prompts longer than this go through stdin to dodge E2BIG.
const stdinThreshold = 128 << 10

func init() {
	adapter.Register("claudecode", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

type driver struct{}

func (d *driver) Name() string { return "claudecode" }

func (d *driver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true, Discussion: true}
}

// Validate checks the config statically (design §9.1).
func (d *driver) Validate(cfg adapter.Config) error {
	bin := cfg.String("binary", "claude")
	if strings.TrimSpace(bin) == "" {
		return errors.New("claudecode: binary must not be empty")
	}
	if shellMeta(bin) {
		return errors.New("claudecode: binary must not contain shell metacharacters")
	}
	args := cfg.StringSlice("args")
	if len(args) > 32 {
		return errors.New("claudecode: at most 32 extra args")
	}
	for _, a := range args {
		if shellMeta(a) {
			return fmt.Errorf("claudecode: arg %q contains shell metacharacters", a)
		}
	}
	// Guard against non-string elements smuggled into the raw array.
	if rawArgs, ok := cfg.Raw["args"].([]any); ok {
		if len(rawArgs) > 32 {
			return errors.New("claudecode: at most 32 extra args")
		}
		for _, item := range rawArgs {
			if _, ok := item.(string); !ok {
				return errors.New("claudecode: args must be strings")
			}
		}
	}
	if policy := cfg.String("approvalPolicy", ""); policy != "" {
		switch policy {
		case "ask", "ai", "never":
		default:
			return errors.New(`claudecode: approvalPolicy must be "ask", "ai", or "never"`)
		}
	}
	if thinking := cfg.String("thinking", ""); thinking != "" {
		switch thinking {
		case "low", "medium", "high", "max":
		default:
			return errors.New(`claudecode: thinking must be "low", "medium", "high", or "max"`)
		}
	}
	return nil
}

func shellMeta(s string) bool {
	return strings.ContainsAny(s, ";|&$`\n")
}

// Detect verifies the CLI exists and reports its version.
func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	bin := cfg.String("binary", "claude")
	path, err := exec.LookPath(bin)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("claudecode: %s not found on PATH", bin)
	}
	if _, err := adapter.Workdir("claudecode", cfg.String("workdir", "")); err != nil {
		return adapter.DetectInfo{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--version").Output()
	version := strings.TrimSpace(string(out))
	if err != nil {
		return adapter.DetectInfo{Detail: "claude found at " + path}, nil
	}
	return adapter.DetectInfo{Version: version, Detail: version + " at " + path}, nil
}

// Models exposes the provider models recorded by Claude-compatible settings
// writers such as CC-Switch. Claude Code has no model-list CLI, so the current
// configured aliases/models are the authoritative selectable set.
func (d *driver) Models(_ context.Context, cfg adapter.Config) ([]adapter.ModelOption, error) {
	configDir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if configDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("claudecode: resolve config dir: %w", err)
		}
		configDir = filepath.Join(home, ".claude")
	}
	raw, err := os.ReadFile(filepath.Join(configDir, "settings.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("claudecode: read settings: %w", err)
	}
	var settings struct {
		Env map[string]string `json:"env"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &settings); err != nil {
			return nil, fmt.Errorf("claudecode: decode settings: %w", err)
		}
	}
	values := []string{
		settings.Env["ANTHROPIC_MODEL"],
		settings.Env["ANTHROPIC_DEFAULT_OPUS_MODEL"],
		settings.Env["ANTHROPIC_DEFAULT_SONNET_MODEL"],
		settings.Env["ANTHROPIC_DEFAULT_HAIKU_MODEL"],
		cfg.String("model", ""),
	}
	seen := map[string]bool{}
	models := []adapter.ModelOption{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		models = append(models, adapter.ModelOption{Value: value, Label: value})
		seen[value] = true
	}
	return models, nil
}

// ChatStream runs one headless turn.
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if req.Discussion {
		if err := adapter.ValidateDiscussion("claudecode", cfg); err != nil {
			return nil, err
		}
		req.MCP = nil
		req.Approve = nil
	}
	bin := cfg.String("binary", "claude")
	workdir, err := adapter.Workdir("claudecode", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}

	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	policy := cfg.String("approvalPolicy", "")
	if req.Discussion {
		if err := checkDiscussionRuntime(ctx, bin); err != nil {
			return nil, err
		}
		args = append(args, discussionArgs()...)
		policy = ""
	}
	if policy == "ask" {
		return d.streamInteractive(ctx, cfg, req)
	}
	switch policy {
	case "ai":
		args = append(args, "--permission-mode", "auto")
	case "never":
		args = append(args, "--dangerously-skip-permissions")
	}
	args = append(args, claudeMCPArgs(req)...)
	if model := cfg.String("model", ""); model != "" {
		if req.Discussion {
			args = append(args, "--model="+model)
		} else {
			args = append(args, "--model", model)
		}
	}
	args = append(args, claudeThinkingArgs(cfg)...)
	if req.NativeSessionID != "" {
		// --resume has an optional value; join it so a session identifier
		// beginning with a dash cannot become a second CLI option.
		if req.Discussion {
			args = append(args, "--resume="+req.NativeSessionID)
		} else {
			args = append(args, "--resume", req.NativeSessionID)
		}
	}
	args = append(args, cfg.StringSlice("args")...)
	useStdin := req.Discussion || len(req.Prompt) > stdinThreshold
	if !useStdin {
		args = append(args, req.Prompt)
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	if req.Discussion {
		cmd.Env = discussionEnv(os.Environ())
	}
	if req.MCP != nil && req.MCP.Token != "" {
		cmd.Env = adapter.EnvWithValue(os.Environ(), adapter.MCPTokenEnv, req.MCP.Token)
	}
	cmd.Dir = workdir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Kill the whole process group so child tools die too (design §10).
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	if useStdin {
		cmd.Stdin = strings.NewReader(req.Prompt)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	return func(yield func(adapter.Event) bool) {
		if err := cmd.Start(); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "claudecode: start: " + err.Error()})
			return
		}

		sawTerminal := false
		sessionID := req.NativeSessionID
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 256<<10), 16<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			for _, ev := range parseLine([]byte(line)) {
				if ev.SessionID != "" {
					sessionID = ev.SessionID
				}
				if ev.SessionID == "" {
					ev.SessionID = sessionID
				}
				if ev.Type == protocol.EventResult || ev.Type == protocol.EventError {
					sawTerminal = true
				}
				if !yield(ev) {
					// Consumer stopped early (ctx cancelled): reap quietly.
					_ = cmd.Wait()
					return
				}
			}
		}
		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			return // cancellation already surfaced at a higher layer
		}
		if !sawTerminal {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" && waitErr != nil {
				msg = waitErr.Error()
			}
			if msg == "" {
				msg = "claude exited without a result"
			}
			yield(adapter.Event{Type: protocol.EventError, Text: "claudecode: " + adapter.Truncate(msg, 2000), SessionID: sessionID})
		}
	}, nil
}

func claudeThinkingArgs(cfg adapter.Config) []string {
	if thinking := cfg.String("thinking", ""); thinking != "" {
		return []string{"--effort", thinking}
	}
	return nil
}

func claudeMCPArgs(req adapter.ChatRequest) []string {
	if req.MCP == nil || req.MCP.URL == "" {
		return nil
	}
	server := map[string]any{"type": "http", "url": req.MCP.URL}
	headers := map[string]any{}
	if req.MCP.Token != "" {
		headers["Authorization"] = "Bearer ${" + adapter.MCPTokenEnv + "}"
	}
	if req.MCP.AgentID != "" {
		headers[protocol.MCPAgentIDHeader] = req.MCP.AgentID
	}
	if len(headers) > 0 {
		server["headers"] = headers
	}
	payload, err := json.Marshal(map[string]any{
		"mcpServers": map[string]any{adapter.MCPRegistryServerName: server},
	})
	if err != nil {
		return nil
	}
	// String options that accept multiple values must be joined with "=" here;
	// otherwise Claude consumes the prompt positional argument as another descriptor.
	return []string{"--mcp-config=" + string(payload)}
}

// sdkMessage is the subset of claude stream-json events we consume.
type sdkMessage struct {
	Type         string          `json:"type"`
	Subtype      string          `json:"subtype"`
	Result       string          `json:"result"`
	SessionID    string          `json:"session_id"`
	IsError      bool            `json:"is_error"`
	Attempt      int             `json:"attempt"`
	MaxRetries   int             `json:"max_retries"`
	RetryDelayMS float64         `json:"retry_delay_ms"`
	ErrorStatus  *int            `json:"error_status"`
	Error        json.RawMessage `json:"error"`
	Message      struct {
		Content []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			Thinking  string          `json:"thinking"`
			Name      string          `json:"name"`
			ID        string          `json:"id"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
		} `json:"content"`
	} `json:"message"`
}

// parseLine maps one stream-json line to zero or more events. Pure function,
// covered by golden tests.
func parseLine(line []byte) []adapter.Event {
	var m sdkMessage
	if err := json.Unmarshal(line, &m); err != nil {
		return nil
	}
	switch m.Type {
	case "assistant":
		var out []adapter.Event
		for _, block := range m.Message.Content {
			switch block.Type {
			case "text":
				if block.Text != "" {
					out = append(out, adapter.Event{Type: protocol.EventText, Text: block.Text, SessionID: m.SessionID})
				}
			case "tool_use":
				if block.Name != "" {
					out = append(out, adapter.Event{
						Type:       protocol.EventToolCall,
						ToolCallID: block.ID,
						ToolName:   block.Name,
						Text:       adapter.Truncate(adapter.JSONText(block.Input), adapter.MaxToolInputBytes),
						ToolStatus: "running",
						SessionID:  m.SessionID,
					})
				}
			case "thinking":
				if block.Thinking != "" {
					out = append(out, adapter.Event{Type: protocol.EventThinking, Text: block.Thinking, SessionID: m.SessionID})
				}
			}
		}
		return out
	case "user":
		var out []adapter.Event
		for _, block := range m.Message.Content {
			if block.Type != "tool_result" || block.ToolUseID == "" {
				continue
			}
			status := "completed"
			if block.IsError {
				status = "failed"
			}
			out = append(out, adapter.Event{
				Type:       protocol.EventToolResult,
				ToolCallID: block.ToolUseID,
				Text:       adapter.Truncate(adapter.JSONText(block.Content), adapter.MaxToolOutputBytes),
				ToolStatus: status,
				SessionID:  m.SessionID,
			})
		}
		return out
	case "result":
		if m.IsError || m.Subtype == "error_during_execution" || m.Subtype == "error_max_turns" {
			text := m.Result
			if text == "" {
				text = "claude reported an error"
			}
			return []adapter.Event{{Type: protocol.EventError, Text: text, SessionID: m.SessionID}}
		}
		return []adapter.Event{{Type: protocol.EventResult, Text: m.Result, SessionID: m.SessionID}}
	case "system":
		if m.Subtype != "api_retry" {
			return nil
		}
		return []adapter.Event{{Type: protocol.EventStatus, Text: apiRetryText(m), SessionID: m.SessionID}}
	default:
		return nil // system / user / stream_event frames are irrelevant here
	}
}

func apiRetryText(m sdkMessage) string {
	attempt := strconv.Itoa(m.Attempt)
	if m.MaxRetries > 0 {
		attempt += "/" + strconv.Itoa(m.MaxRetries)
	}
	text := "模型请求失败，正在重试（" + attempt
	if m.RetryDelayMS > 0 {
		text += "，约 " + strconv.FormatFloat(m.RetryDelayMS/1000, 'f', 1, 64) + " 秒后"
	}
	text += "）"

	reason := ""
	if len(m.Error) > 0 {
		var message string
		if err := json.Unmarshal(m.Error, &message); err == nil {
			reason = strings.TrimSpace(message)
		} else {
			reason = strings.TrimSpace(adapter.JSONText(m.Error))
		}
	}
	if reason == "unknown" {
		reason = ""
	}
	if m.ErrorStatus != nil {
		status := "HTTP " + strconv.Itoa(*m.ErrorStatus)
		if reason != "" {
			status += "：" + reason
		}
		reason = status
	}
	if reason != "" {
		text += "：" + reason
	}
	return adapter.Truncate(text, 500)
}
