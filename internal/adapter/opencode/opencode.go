// Package opencode drives the opencode CLI in JSON mode (design §6.6).
// Event shapes verified against `opencode run --format json`: text,
// tool_use, step_finish (reason stop/tool-calls) and error.
package opencode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/adapter/acp"
	"agentregistry/internal/protocol"
)

func init() {
	adapter.Register("opencode", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

type driver struct{}

func (d *driver) Name() string { return "opencode" }

func (d *driver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true}
}

func (d *driver) Validate(cfg adapter.Config) error {
	bin := cfg.String("binary", "opencode")
	if strings.TrimSpace(bin) == "" {
		return errors.New("opencode: binary must not be empty")
	}
	if strings.ContainsAny(bin, ";|&$`\n") {
		return errors.New("opencode: binary must not contain shell metacharacters")
	}
	args := cfg.StringSlice("args")
	if len(args) > 32 {
		return errors.New("opencode: at most 32 extra args")
	}
	for _, a := range args {
		if strings.ContainsAny(a, ";|&$`\n") {
			return fmt.Errorf("opencode: arg %q contains shell metacharacters", a)
		}
	}
	// Guard against non-string elements smuggled into the raw array.
	if rawArgs, ok := cfg.Raw["args"].([]any); ok {
		if len(rawArgs) > 32 {
			return errors.New("opencode: at most 32 extra args")
		}
		for _, item := range rawArgs {
			if _, ok := item.(string); !ok {
				return errors.New("opencode: args must be strings")
			}
		}
	}
	if policy := cfg.String("approvalPolicy", ""); policy != "" {
		switch policy {
		case "ask", "never":
		default:
			return errors.New(`opencode: approvalPolicy must be "ask" or "never" (no native AI reviewer)`)
		}
	}
	if thinking := cfg.String("thinking", ""); thinking != "" {
		switch thinking {
		case "minimal", "low", "medium", "high", "max":
		default:
			return errors.New(`opencode: thinking must be "minimal", "low", "medium", "high", or "max"`)
		}
	}
	return nil
}

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	bin := cfg.String("binary", "opencode")
	path, err := exec.LookPath(bin)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("opencode: %s not found on PATH", bin)
	}
	if _, err := adapter.Workdir("opencode", cfg.String("workdir", "")); err != nil {
		return adapter.DetectInfo{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--version").Output()
	if err != nil {
		return adapter.DetectInfo{Detail: "opencode found at " + path + " (version probe failed)"}, nil
	}
	version := strings.TrimSpace(string(out))
	return adapter.DetectInfo{Version: version, Detail: version + " at " + path}, nil
}

// Models lists the models currently configured in OpenCode. OpenCode expects
// provider/model for CLI and ACP selection, so the returned values are kept in
// that exact form.
func (d *driver) Models(ctx context.Context, cfg adapter.Config) ([]adapter.ModelOption, error) {
	bin := cfg.String("binary", "opencode")
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("opencode: %s not found on PATH", bin)
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "models", "--pure").Output()
	if err != nil {
		return nil, fmt.Errorf("opencode: list models: %w", err)
	}
	return parseModelsOutput(string(out)), nil
}

func parseModelsOutput(output string) []adapter.ModelOption {
	seen := map[string]bool{}
	models := []adapter.ModelOption{}
	for _, line := range strings.Split(output, "\n") {
		value := strings.TrimSpace(line)
		if value == "" || strings.ContainsAny(value, " \t") || !strings.Contains(value, "/") {
			continue
		}
		if seen[value] {
			continue
		}
		provider, model, _ := strings.Cut(value, "/")
		label := provider + " / " + model
		models = append(models, adapter.ModelOption{Value: value, Label: label, Provider: provider})
		seen[value] = true
	}
	return models
}

// ChatStream runs the configured binary in streaming mode.
// When binary is "opencode" (default), uses `--format json` for structured output.
// Otherwise falls back to plain text mode (stdout capture).
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if req.Discussion {
		if err := adapter.ValidateDiscussion("opencode", cfg); err != nil {
			return nil, err
		}
		req.MCP = nil
		req.Approve = nil
	}
	bin := cfg.String("binary", "opencode")
	if cfg.String("approvalPolicy", "") == "ask" && bin == "opencode" {
		// `opencode run` has no bidirectional permission channel. Its ACP
		// entrypoint does, so interactive mode uses the same real ACP prompt
		// path as editors.
		raw := cloneConfig(cfg.Raw)
		raw["binary"] = bin
		args := []any{"acp"}
		for _, a := range cfg.StringSlice("args") {
			args = append(args, a)
		}
		raw["args"] = args
		raw["approvalPolicy"] = "ask"
		return acp.NewDriver().ChatStream(ctx, adapter.Config{Raw: raw}, req)
	}
	workdir, err := adapter.Workdir("opencode", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}

	isOpencode := bin == "opencode"
	args := d.buildArgs(cfg, req, isOpencode)

	cmd := exec.CommandContext(ctx, bin, args...)
	if req.MCP != nil && req.MCP.URL != "" {
		cmd.Env = opencodeMCPEnv(req.MCP)
	}
	cmd.Dir = workdir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Kill the whole process group so child tools die too.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	if isOpencode {
		return d.streamJSON(ctx, cmd, stdout, &stderr), nil
	}
	return d.streamPlain(ctx, cmd, stdout, &stderr), nil
}

func opencodeMCPEnv(binding *protocol.MCPBinding) []string {
	content := map[string]any{}
	if raw := os.Getenv("OPENCODE_CONFIG_CONTENT"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &content)
	}
	mcp, _ := content["mcp"].(map[string]any)
	if mcp == nil {
		mcp = map[string]any{}
	}
	server := map[string]any{"type": "remote", "url": binding.URL, "enabled": true}
	headers := map[string]any{}
	if binding.Token != "" {
		headers["Authorization"] = "Bearer " + binding.Token
	}
	if binding.AgentID != "" {
		headers[protocol.MCPAgentIDHeader] = binding.AgentID
	}
	if len(headers) > 0 {
		server["headers"] = headers
	}
	mcp[adapter.MCPRegistryServerName] = server
	content["mcp"] = mcp
	raw, err := json.Marshal(content)
	if err != nil {
		return os.Environ()
	}
	return adapter.EnvWithValue(os.Environ(), "OPENCODE_CONFIG_CONTENT", string(raw))
}

// buildArgs constructs CLI arguments based on whether we're running
// the native opencode binary or a generic CLI in plain-text mode.
func (d *driver) buildArgs(cfg adapter.Config, req adapter.ChatRequest, isOpencode bool) []string {
	var args []string
	if isOpencode {
		args = []string{"run", "--format", "json"}
	} else {
		args = []string{"-p"}
	}
	if model := cfg.String("model", ""); model != "" {
		args = append(args, "--model", model)
	}
	if thinking := cfg.String("thinking", ""); thinking != "" && isOpencode {
		args = append(args, "--variant", thinking)
	}
	if req.NativeSessionID != "" && isOpencode {
		args = append(args, "--session", req.NativeSessionID)
	}
	if isOpencode {
		switch cfg.String("approvalPolicy", "") {
		case "never":
			args = append(args, "--auto")
		}
	}
	args = append(args, cfg.StringSlice("args")...)
	args = append(args, req.Prompt)
	return args
}

func cloneConfig(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// streamJSON parses opencode's native JSON streaming output.
func (d *driver) streamJSON(ctx context.Context, cmd *exec.Cmd, stdout io.Reader, stderr *strings.Builder) iter.Seq[adapter.Event] {
	return func(yield func(adapter.Event) bool) {
		if err := cmd.Start(); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "opencode: start: " + err.Error()})
			return
		}

		var (
			full        strings.Builder
			sessionID   string
			sawTerminal bool
		)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 256<<10), 16<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || line[0] != '{' {
				continue
			}
			for _, ev := range parseLine([]byte(line)) {
				if ev.SessionID != "" {
					sessionID = ev.SessionID
				}
				if ev.SessionID == "" {
					ev.SessionID = sessionID
				}
				switch ev.Type {
				case protocol.EventText:
					full.WriteString(ev.Text)
				case protocol.EventResult, protocol.EventError:
					sawTerminal = true
					if ev.Type == protocol.EventResult && ev.Text != "" {
						full.Reset()
						full.WriteString(ev.Text)
					}
				}
				if !yield(ev) {
					_ = cmd.Wait()
					return
				}
			}
		}
		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			return
		}
		if !sawTerminal {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" && waitErr != nil {
				msg = waitErr.Error()
			}
			if msg != "" {
				yield(adapter.Event{Type: protocol.EventError, Text: "opencode: " + adapter.Truncate(msg, 2000), SessionID: sessionID})
				return
			}
			yield(adapter.Event{Type: protocol.EventResult, Text: full.String(), SessionID: sessionID})
		}
	}
}

// streamPlain captures plain-text stdout from a non-opencode binary.
// It reads all output and emits it as a single result on exit.
func (d *driver) streamPlain(ctx context.Context, cmd *exec.Cmd, stdout io.Reader, stderr *strings.Builder) iter.Seq[adapter.Event] {
	return func(yield func(adapter.Event) bool) {
		if err := cmd.Start(); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "opencode: start: " + err.Error()})
			return
		}

		var full strings.Builder
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 256<<10), 16<<20)
		for sc.Scan() {
			line := sc.Text()
			if line != "" {
				full.WriteString(line)
				full.WriteByte('\n')
				if !yield(adapter.Event{Type: protocol.EventText, Text: line + "\n"}) {
					_ = cmd.Wait()
					return
				}
			}
		}
		waitErr := cmd.Wait()
		if ctx.Err() != nil {
			return
		}
		if waitErr != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = waitErr.Error()
			}
			yield(adapter.Event{Type: protocol.EventError, Text: adapter.Truncate(msg, 2000)})
			return
		}
		yield(adapter.Event{Type: protocol.EventResult, Text: full.String()})
	}
}

// sdkMessage is the subset of opencode stream-json events we consume.
// Verified against `opencode run --format json` (2025-06).
type sdkMessage struct {
	Type      string `json:"type"`
	Timestamp int64  `json:"timestamp"`
	SessionID string `json:"sessionID"`
	Part      struct {
		ID     string `json:"id"`
		CallID string `json:"callID"`
		Type   string `json:"type"`   // "step-start", "text", "tool", "step-finish"
		Tool   string `json:"tool"`   // tool_use: e.g. "bash", "read", "write"
		Text   string `json:"text"`   // text: the actual text content
		Reason string `json:"reason"` // step_finish: "stop" (final) or "tool-calls" (continuing)
		State  struct {
			Status string          `json:"status"` // pending | running | completed | error
			Input  json.RawMessage `json:"input"`
			Output json.RawMessage `json:"output"`
			Error  json.RawMessage `json:"error"`
			Title  string          `json:"title"`
		} `json:"state"`
	} `json:"part"`
	Error struct {
		Name string `json:"name"`
		Data struct {
			Message string `json:"message"`
		} `json:"data"`
	} `json:"error"`
}

// parseLine maps one opencode stream-json line to zero or more events.
// Pure function, covered by tests.
func parseLine(line []byte) []adapter.Event {
	var m sdkMessage
	if err := json.Unmarshal(line, &m); err != nil {
		return nil
	}
	sid := m.SessionID
	if m.Part.Type == "reasoning" && m.Part.Text != "" {
		return []adapter.Event{{Type: protocol.EventThinking, Text: m.Part.Text, SessionID: sid}}
	}
	switch m.Type {
	case "text":
		if m.Part.Text != "" {
			return []adapter.Event{{Type: protocol.EventText, Text: m.Part.Text, SessionID: sid}}
		}
	case "reasoning":
		if m.Part.Text != "" {
			return []adapter.Event{{Type: protocol.EventThinking, Text: m.Part.Text, SessionID: sid}}
		}
	case "tool_use":
		name := m.Part.Tool
		if name != "" {
			callID := m.Part.CallID
			if callID == "" {
				callID = m.Part.ID
			}
			status := opencodeToolStatus(m.Part.State.Status)
			events := []adapter.Event{{
				Type:       protocol.EventToolCall,
				ToolCallID: callID,
				ToolName:   name,
				Text:       adapter.Truncate(adapter.JSONText(m.Part.State.Input), adapter.MaxToolInputBytes),
				ToolStatus: status,
				SessionID:  sid,
			}}
			output := m.Part.State.Output
			if len(output) == 0 || string(output) == "null" {
				output = m.Part.State.Error
			}
			if out := adapter.JSONText(output); out != "" {
				events = append(events, adapter.Event{
					Type:       protocol.EventToolResult,
					ToolCallID: callID,
					ToolName:   name,
					Text:       adapter.Truncate(out, adapter.MaxToolOutputBytes),
					ToolStatus: status,
					SessionID:  sid,
				})
			}
			return events
		}
	case "step_finish":
		// Only reason=="stop" is a terminal event; "tool-calls" means
		// the agent is continuing with tool invocations.
		if m.Part.Reason == "stop" {
			return []adapter.Event{{Type: protocol.EventResult, SessionID: sid}}
		}
	case "error":
		msg := m.Error.Data.Message
		if msg == "" {
			msg = m.Error.Name
		}
		if msg == "" {
			msg = "opencode reported an error"
		}
		return []adapter.Event{{Type: protocol.EventError, Text: msg, SessionID: sid}}
	}
	// step_start, step_finish(reason:"tool-calls"), unknown → ignored.
	return nil
}

func opencodeToolStatus(status string) string {
	switch strings.ToLower(status) {
	case "completed", "complete", "success":
		return "completed"
	case "error", "failed", "cancelled", "canceled":
		return "failed"
	default:
		return "running"
	}
}
