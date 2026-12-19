// Package pi drives the pi CLI coding agent in JSON event-stream mode
// (design §6.6). Event shapes verified against `pi -p --mode json`
// (pi 0.87.0, docs/json.md): session, agent_start, turn_start,
// message_update (text_delta / toolcall_start), message_end, turn_end,
// tool_execution_start and agent_end.
package pi

import (
	"bufio"
	"context"
	_ "embed"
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
	"agentregistry/internal/protocol"
)

//go:embed mcp_extension.js
var mcpExtensionSource []byte

func init() {
	adapter.Register("pi", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

type driver struct{}

func (d *driver) Name() string { return "pi" }

func (d *driver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true}
}

func (d *driver) Validate(cfg adapter.Config) error {
	bin := cfg.String("binary", "pi")
	if strings.TrimSpace(bin) == "" {
		return errors.New("pi: binary must not be empty")
	}
	if strings.ContainsAny(bin, ";|&$`\n") {
		return errors.New("pi: binary must not contain shell metacharacters")
	}
	args := cfg.StringSlice("args")
	if len(args) > 32 {
		return errors.New("pi: at most 32 extra args")
	}
	for _, a := range args {
		if strings.ContainsAny(a, ";|&$`\n") {
			return fmt.Errorf("pi: arg %q contains shell metacharacters", a)
		}
	}
	// Guard against non-string elements smuggled into the raw array.
	if rawArgs, ok := cfg.Raw["args"].([]any); ok {
		if len(rawArgs) > 32 {
			return errors.New("pi: at most 32 extra args")
		}
		for _, item := range rawArgs {
			if _, ok := item.(string); !ok {
				return errors.New("pi: args must be strings")
			}
		}
	}
	switch cfg.String("approvalPolicy", "") {
	case "", "never":
	case "ask", "ai":
		return errors.New("pi: interactive approval is not supported by the pi CLI; choose the no-approval policy")
	default:
		return errors.New(`pi: approvalPolicy must be "never"`)
	}
	return nil
}

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	bin := cfg.String("binary", "pi")
	path, err := exec.LookPath(bin)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("pi: %s not found on PATH", bin)
	}
	if _, err := adapter.Workdir("pi", cfg.String("workdir", "")); err != nil {
		return adapter.DetectInfo{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--version").Output()
	if err != nil {
		return adapter.DetectInfo{Detail: "pi found at " + path + " (version probe failed)"}, nil
	}
	version := strings.TrimSpace(string(out))
	return adapter.DetectInfo{Version: version, Detail: version + " at " + path}, nil
}

// Models reads Pi's own configured provider/model table. Values use Pi's
// provider/model form, which can be passed directly through --model.
func (d *driver) Models(ctx context.Context, cfg adapter.Config) ([]adapter.ModelOption, error) {
	bin := cfg.String("binary", "pi")
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("pi: %s not found on PATH", bin)
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--no-extensions", "--list-models").Output()
	if err != nil {
		return nil, fmt.Errorf("pi: list models: %w", err)
	}
	return parseModelsOutput(string(out)), nil
}

func parseModelsOutput(output string) []adapter.ModelOption {
	seen := map[string]bool{}
	models := []adapter.ModelOption{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] == "provider" || strings.HasPrefix(fields[0], "-") {
			continue
		}
		provider, model := fields[0], fields[1]
		value := provider + "/" + model
		if seen[value] {
			continue
		}
		models = append(models, adapter.ModelOption{Value: value, Label: provider + " / " + model, Provider: provider})
		seen[value] = true
	}
	return models
}

// ChatStream runs pi in non-interactive JSON mode (`-p --mode json`) and
// maps the event stream onto adapter events. Cancelling ctx kills the whole
// process group so child tools die too.
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if req.Discussion {
		if err := adapter.ValidateDiscussion("pi", cfg); err != nil {
			return nil, err
		}
		req.MCP = nil
		req.Approve = nil
	}
	bin := cfg.String("binary", "pi")
	workdir, err := adapter.Workdir("pi", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}

	extensionPath := ""
	if req.MCP != nil && req.MCP.URL != "" {
		extensionPath, err = writeMCPExtension()
		if err != nil {
			return nil, err
		}
	}

	cmd := exec.CommandContext(ctx, bin, d.buildArgsWithExtension(cfg, req, extensionPath)...)
	if extensionPath != "" {
		cmd.Env = adapter.EnvWithValue(os.Environ(), "AGENT_REGISTRY_MCP_URL", req.MCP.URL)
		cmd.Env = adapter.EnvWithValue(cmd.Env, adapter.MCPTokenEnv, req.MCP.Token)
		cmd.Env = adapter.EnvWithValue(cmd.Env, adapter.MCPAgentIDEnv, req.MCP.AgentID)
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
		if extensionPath != "" {
			_ = os.Remove(extensionPath)
		}
		return nil, err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	seq := d.streamJSON(ctx, cmd, stdout, &stderr)
	return func(yield func(adapter.Event) bool) {
		defer func() {
			if extensionPath != "" {
				_ = os.Remove(extensionPath)
			}
		}()
		seq(yield)
	}, nil
}

// buildArgs constructs the pi invocation. Prompt is separated by "--" so a
// leading dash is never parsed as a flag.
func (d *driver) buildArgs(cfg adapter.Config, req adapter.ChatRequest) []string {
	return d.buildArgsWithExtension(cfg, req, "")
}

func writeMCPExtension() (string, error) {
	f, err := os.CreateTemp("", "agent-registry-pi-mcp-*.js")
	if err != nil {
		return "", fmt.Errorf("pi: create MCP extension: %w", err)
	}
	path := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(path)
	}
	if _, err := f.Write(mcpExtensionSource); err != nil {
		cleanup()
		return "", fmt.Errorf("pi: write MCP extension: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		cleanup()
		return "", fmt.Errorf("pi: secure MCP extension: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("pi: close MCP extension: %w", err)
	}
	return path, nil
}

func (d *driver) buildArgsWithExtension(cfg adapter.Config, req adapter.ChatRequest, extensionPath string) []string {
	args := []string{"-p", "--mode", "json"}
	if provider := cfg.String("provider", ""); provider != "" {
		args = append(args, "--provider", provider)
	}
	if model := cfg.String("model", ""); model != "" {
		args = append(args, "--model", model)
	}
	if thinking := cfg.String("thinking", ""); thinking != "" {
		args = append(args, "--thinking", thinking)
	}
	if req.NativeSessionID != "" {
		args = append(args, "--session-id", req.NativeSessionID)
	}
	if extensionPath != "" {
		args = append(args, "--extension", extensionPath)
	}
	args = append(args, cfg.StringSlice("args")...)
	args = append(args, "--", req.Prompt)
	return args
}

// streamJSON parses pi's JSON event-stream output.
func (d *driver) streamJSON(ctx context.Context, cmd *exec.Cmd, stdout io.Reader, stderr *strings.Builder) iter.Seq[adapter.Event] {
	return func(yield func(adapter.Event) bool) {
		if err := cmd.Start(); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "pi: start: " + err.Error()})
			return
		}

		var (
			full      strings.Builder
			sessionID string
			sawError  bool
		)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 256<<10), 16<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || line[0] != '{' {
				continue
			}
			if sid := parseSessionID(line); sid != "" {
				sessionID = sid
				continue
			}
			for _, ev := range parseLine(line) {
				if ev.SessionID == "" {
					ev.SessionID = sessionID
				}
				switch ev.Type {
				case protocol.EventText:
					full.WriteString(ev.Text)
				case protocol.EventError:
					sawError = true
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
		if sawError {
			return // already emitted the terminal error event
		}
		if waitErr != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = waitErr.Error()
			}
			if msg != "" {
				yield(adapter.Event{Type: protocol.EventError, Text: "pi: " + adapter.Truncate(msg, 2000), SessionID: sessionID})
				return
			}
		}
		yield(adapter.Event{Type: protocol.EventResult, Text: full.String(), SessionID: sessionID})
	}
}

// sdkMessage is the subset of pi JSON events we consume. Field shapes
// verified against `pi -p --mode json` (pi 0.87.0, docs/json.md).
type sdkMessage struct {
	Type    string `json:"type"`
	ID      string `json:"id"` // session header
	Message struct {
		StopReason   string `json:"stopReason"`
		ErrorMessage string `json:"errorMessage"`
	} `json:"message"`
	AssistantMessageEvent struct {
		Type     string `json:"type"`
		Delta    string `json:"delta"`
		ToolName string `json:"toolName"`
		ID       string `json:"id"`
	} `json:"assistantMessageEvent"`
	ToolCallID    string          `json:"toolCallId"`
	ToolName      string          `json:"toolName"` // tool_execution_start/update/end
	Args          json.RawMessage `json:"args"`
	PartialResult json.RawMessage `json:"partialResult"`
	Result        json.RawMessage `json:"result"`
	IsError       bool            `json:"isError"`
}

// parseSessionID extracts the native session id from a session header line.
func parseSessionID(line string) string {
	var m struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal([]byte(line), &m); err != nil || m.Type != "session" {
		return ""
	}
	return m.ID
}

// parseLine maps one pi JSON line to zero or more events.
// Pure function, covered by tests.
func parseLine(line string) []adapter.Event {
	var m sdkMessage
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return nil
	}
	switch m.Type {
	case "message_update":
		switch m.AssistantMessageEvent.Type {
		case "text_delta":
			if m.AssistantMessageEvent.Delta != "" {
				return []adapter.Event{{Type: protocol.EventText, Text: m.AssistantMessageEvent.Delta}}
			}
		case "thinking_delta":
			if m.AssistantMessageEvent.Delta != "" {
				return []adapter.Event{{Type: protocol.EventThinking, Text: m.AssistantMessageEvent.Delta}}
			}
		case "toolcall_start":
			if m.AssistantMessageEvent.ToolName != "" {
				return []adapter.Event{{
					Type:       protocol.EventToolCall,
					ToolCallID: m.AssistantMessageEvent.ID,
					ToolName:   m.AssistantMessageEvent.ToolName,
					ToolStatus: "running",
				}}
			}
		}
	case "tool_execution_start":
		if m.ToolName != "" {
			return []adapter.Event{{
				Type:       protocol.EventToolCall,
				ToolCallID: m.ToolCallID,
				ToolName:   m.ToolName,
				Text:       adapter.Truncate(adapter.JSONText(m.Args), adapter.MaxToolInputBytes),
				ToolStatus: "running",
			}}
		}
	case "tool_execution_update":
		if m.ToolCallID != "" {
			return []adapter.Event{{
				Type:       protocol.EventToolResult,
				ToolCallID: m.ToolCallID,
				ToolName:   m.ToolName,
				Text:       adapter.Truncate(adapter.JSONText(m.PartialResult), adapter.MaxToolOutputBytes),
				ToolStatus: "running",
			}}
		}
	case "tool_execution_end":
		if m.ToolCallID != "" {
			status := "completed"
			if m.IsError {
				status = "failed"
			}
			return []adapter.Event{{
				Type:       protocol.EventToolResult,
				ToolCallID: m.ToolCallID,
				ToolName:   m.ToolName,
				Text:       adapter.Truncate(adapter.JSONText(m.Result), adapter.MaxToolOutputBytes),
				ToolStatus: status,
			}}
		}
	case "turn_end":
		// stopReason=="error" or a non-empty errorMessage marks a failed turn.
		if m.Message.StopReason == "error" || m.Message.ErrorMessage != "" {
			msg := strings.TrimSpace(m.Message.ErrorMessage)
			if msg == "" {
				msg = "pi reported an error"
			}
			return []adapter.Event{{Type: protocol.EventError, Text: adapter.Truncate(msg, 2000)}}
		}
	}
	// session, agent_start, message_start, message_end, turn_start and
	// agent_end are transport/rollup frames handled elsewhere or ignored.
	return nil
}
