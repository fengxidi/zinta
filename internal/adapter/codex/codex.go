// Package codex drives the Codex CLI in non-interactive JSONL mode
// (design §6.7). Event shapes verified against `codex exec --json`:
// thread.started, item.started, item.completed, turn.completed,
// turn.failed and error.
package codex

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
	"agentregistry/internal/adapter/nativehistory"
	"agentregistry/internal/protocol"
)

func init() {
	adapter.Register("codex", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

func (d *driver) Name() string { return "codex" }

func (d *driver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true}
}

func (d *driver) Validate(cfg adapter.Config) error {
	bin := cfg.String("binary", "codex")
	if strings.TrimSpace(bin) == "" {
		return errors.New("codex: binary must not be empty")
	}
	if strings.ContainsAny(bin, ";|&$`\n") {
		return errors.New("codex: binary must not contain shell metacharacters")
	}
	args := cfg.StringSlice("args")
	if len(args) > 32 {
		return errors.New("codex: at most 32 extra args")
	}
	for _, a := range args {
		if strings.ContainsAny(a, ";|&$`\n") {
			return fmt.Errorf("codex: arg %q contains shell metacharacters", a)
		}
	}
	// Guard against non-string elements smuggled into the raw array.
	if rawArgs, ok := cfg.Raw["args"].([]any); ok {
		if len(rawArgs) > 32 {
			return errors.New("codex: at most 32 extra args")
		}
		for _, item := range rawArgs {
			if _, ok := item.(string); !ok {
				return errors.New("codex: args must be strings")
			}
		}
	}
	if policy := cfg.String("approvalPolicy", ""); policy != "" {
		switch policy {
		case "ask", "ai", "never":
		default:
			return errors.New(`codex: approvalPolicy must be "ask", "ai", or "never"`)
		}
	}
	if thinking := cfg.String("thinking", ""); thinking != "" {
		switch thinking {
		case "minimal", "low", "medium", "high", "xhigh":
		default:
			return errors.New(`codex: thinking must be "minimal", "low", "medium", "high", or "xhigh"`)
		}
	}
	return nil
}

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	bin := cfg.String("binary", "codex")
	path, err := exec.LookPath(bin)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("codex: %s not found on PATH", bin)
	}
	if _, err := adapter.Workdir("codex", cfg.String("workdir", "")); err != nil {
		return adapter.DetectInfo{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "--version").Output()
	if err != nil {
		return adapter.DetectInfo{Detail: "codex found at " + path + " (version probe failed)"}, nil
	}
	version := strings.TrimSpace(string(out))
	return adapter.DetectInfo{Version: version, Detail: version + " at " + path}, nil
}

// Models reads Codex's effective model catalog, including profiles and the
// model_catalog_json configured by provider-switching tools.
func (d *driver) Models(ctx context.Context, cfg adapter.Config) ([]adapter.ModelOption, error) {
	bin := cfg.String("binary", "codex")
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("codex: %s not found on PATH", bin)
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, "debug", "models").Output()
	if err != nil {
		return nil, fmt.Errorf("codex: list models: %w", err)
	}
	return parseModelsCatalog(out)
}

func parseModelsCatalog(out []byte) ([]adapter.ModelOption, error) {
	var payload struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, fmt.Errorf("decode model catalog: %w", err)
	}
	seen := map[string]bool{}
	models := make([]adapter.ModelOption, 0, len(payload.Models))
	for _, item := range payload.Models {
		value := strings.TrimSpace(item.Slug)
		if value == "" || seen[value] {
			continue
		}
		label := strings.TrimSpace(item.DisplayName)
		if label == "" {
			label = value
		}
		models = append(models, adapter.ModelOption{Value: value, Label: label})
		seen[value] = true
	}
	return models, nil
}

// ChatStream runs one non-interactive turn. The prompt is passed through stdin
// so leading dashes and large prompts are safe. Cancelling ctx kills the whole
// process group so child tools die too.
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if req.Discussion {
		if err := adapter.ValidateDiscussion("codex", cfg); err != nil {
			return nil, err
		}
		req.MCP = nil
		req.Approve = nil
	}
	// app-server is required for real bidirectional approval. Keep the
	// non-interactive exec path for agents created before approval policies.
	if cfg.String("approvalPolicy", "") != "" {
		return d.appServerStream(ctx, cfg, req)
	}
	bin := cfg.String("binary", "codex")
	workdir, err := adapter.Workdir("codex", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, bin, d.buildArgs(cfg, req)...)
	if req.MCP != nil && req.MCP.Token != "" {
		cmd.Env = adapter.EnvWithValue(os.Environ(), adapter.MCPTokenEnv, req.MCP.Token)
	}
	cmd.Dir = workdir
	cmd.Stdin = strings.NewReader(req.Prompt)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	return d.streamJSON(ctx, cmd, stdout, &stderr), nil
}

// buildArgs constructs a new exec session or resumes an existing Codex thread.
// The final "-" tells Codex to read the prompt from stdin.
func (d *driver) buildArgs(cfg adapter.Config, req adapter.ChatRequest) []string {
	args := append(codexMCPArgs(req), codexThinkingArgs(cfg)...)
	args = append(args, "exec")
	if req.NativeSessionID != "" {
		args = append(args, "resume")
	}
	args = append(args, "--json")
	if model := cfg.String("model", ""); model != "" {
		args = append(args, "--model", model)
	}
	args = append(args, cfg.StringSlice("args")...)
	for _, attachment := range req.Attachments {
		if attachment.Kind == "image" && strings.TrimSpace(attachment.Path) != "" {
			args = append(args, "--image", attachment.Path)
		}
	}
	if req.NativeSessionID != "" {
		args = append(args, req.NativeSessionID)
	}
	return append(args, "-")
}

func codexThinkingArgs(cfg adapter.Config) []string {
	if thinking := cfg.String("thinking", ""); thinking != "" {
		return []string{"-c", fmt.Sprintf("model_reasoning_effort=%q", thinking)}
	}
	return nil
}

func codexMCPArgs(req adapter.ChatRequest) []string {
	if req.MCP == nil || req.MCP.URL == "" {
		return nil
	}
	args := []string{
		"-c", fmt.Sprintf("mcp_servers.%s.url=%q", adapter.MCPRegistryServerName, req.MCP.URL),
	}
	if req.MCP.Token != "" {
		args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.bearer_token_env_var=%q", adapter.MCPRegistryServerName, adapter.MCPTokenEnv))
	}
	if req.MCP.AgentID != "" {
		args = append(args, "-c", fmt.Sprintf(
			"mcp_servers.%s.http_headers={\"%s\"=%q}",
			adapter.MCPRegistryServerName, protocol.MCPAgentIDHeader, req.MCP.AgentID,
		))
	}
	return args
}

// streamJSON parses Codex's JSONL output and emits exactly one terminal event.
func (d *driver) streamJSON(ctx context.Context, cmd *exec.Cmd, stdout io.Reader, stderr *strings.Builder) iter.Seq[adapter.Event] {
	return func(yield func(adapter.Event) bool) {
		if err := cmd.Start(); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "codex: start: " + err.Error()})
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
		scanErr := sc.Err()
		waitErr := cmd.Wait()
		if ctx.Err() != nil || sawError {
			return
		}
		if scanErr != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "codex: stream read: " + scanErr.Error()})
			return
		}
		if waitErr != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = waitErr.Error()
			}
			yield(adapter.Event{Type: protocol.EventError, Text: "codex: " + adapter.Truncate(msg, 2000)})
			return
		}
		yield(adapter.Event{Type: protocol.EventResult, Text: full.String(), SessionID: sessionID})
	}
}

type codexItem struct {
	ID                  string          `json:"id"`
	Type                string          `json:"type"`
	Text                string          `json:"text"`
	Command             string          `json:"command"`
	Server              string          `json:"server"`
	Tool                string          `json:"tool"`
	Arguments           json.RawMessage `json:"arguments"`
	Result              json.RawMessage `json:"result"`
	ContentItems        json.RawMessage `json:"contentItems"`
	Output              string          `json:"output"`
	AggregatedOutput    string          `json:"aggregated_output"`
	AppAggregatedOutput string          `json:"aggregatedOutput"`
	ExitCode            *int            `json:"exit_code"`
	AppExitCode         *int            `json:"exitCode"`
	Status              string          `json:"status"`
	Error               *struct {
		Message string `json:"message"`
	} `json:"error"`
	Summary []string          `json:"summary"`
	Content json.RawMessage   `json:"content"`
	Changes []json.RawMessage `json:"changes"`
}

// sdkMessage is the subset of Codex JSONL events we consume.
type sdkMessage struct {
	Type     string    `json:"type"`
	ThreadID string    `json:"thread_id"`
	Item     codexItem `json:"item"`
	Message  string    `json:"message"`
	Error    struct {
		Message string `json:"message"`
	} `json:"error"`
}

// parseSessionID extracts the native thread id from a thread.started event.
func parseSessionID(line string) string {
	var m sdkMessage
	if err := json.Unmarshal([]byte(line), &m); err != nil || m.Type != "thread.started" {
		return ""
	}
	return m.ThreadID
}

// parseLine maps one Codex JSONL line to zero or more adapter events.
func parseLine(line string) []adapter.Event {
	var m sdkMessage
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return nil
	}
	switch m.Type {
	case "item.started":
		if name := toolName(m.Item); name != "" {
			return []adapter.Event{{
				Type:       protocol.EventToolCall,
				ToolCallID: m.Item.ID,
				ToolName:   name,
				Text:       codexToolInput(m.Item),
				ToolStatus: codexToolStatus(m.Item.Status),
			}}
		}
	case "item.completed":
		if m.Item.Type == "agent_message" && m.Item.Text != "" {
			return []adapter.Event{{Type: protocol.EventText, Text: m.Item.Text}}
		}
		if m.Item.Type == "reasoning" {
			if m.Item.Text != "" {
				return []adapter.Event{{Type: protocol.EventThinking, Text: m.Item.Text}}
			}
			return nil
		}
		if name := toolName(m.Item); name != "" {
			return []adapter.Event{{
				Type:       protocol.EventToolResult,
				ToolCallID: m.Item.ID,
				ToolName:   name,
				Text:       codexToolOutput(m.Item),
				ToolStatus: codexToolStatus(m.Item.Status),
			}}
		}
	case "turn.failed", "error":
		msg := m.Error.Message
		if msg == "" {
			msg = m.Message
		}
		if msg == "" {
			msg = "codex reported an error"
		}
		return []adapter.Event{{Type: protocol.EventError, Text: adapter.Truncate(msg, 2000)}}
	}
	// turn.started, turn.completed and progress-only items are ignored;
	// streamJSON emits the result after the process exits successfully.
	return nil
}

func codexToolInput(item codexItem) string {
	if item.Command != "" {
		return adapter.Truncate(item.Command, adapter.MaxToolInputBytes)
	}
	if len(item.Arguments) > 0 {
		return adapter.Truncate(adapter.JSONText(item.Arguments), adapter.MaxToolInputBytes)
	}
	return ""
}

func codexContentText(raw json.RawMessage) string {
	var content any
	if json.Unmarshal(raw, &content) != nil {
		return ""
	}
	return nativehistory.TextFromContent(content)
}

func codexContentMarkdown(raw json.RawMessage) string {
	var content any
	if json.Unmarshal(raw, &content) != nil {
		return ""
	}
	return nativehistory.MarkdownFromContent(content)
}

func codexToolOutput(item codexItem) string {
	output := item.AppAggregatedOutput
	if output == "" {
		output = item.AggregatedOutput
	}
	if output == "" {
		output = item.Output
	}
	if output == "" && len(item.Result) > 0 {
		output = codexContentMarkdown(item.Result)
		if output == "" {
			output = adapter.JSONText(item.Result)
		}
	}
	if output == "" && len(item.ContentItems) > 0 {
		output = codexContentMarkdown(item.ContentItems)
		if output == "" {
			output = adapter.JSONText(item.ContentItems)
		}
	}
	if output == "" && item.Error != nil {
		output = item.Error.Message
	}
	if output == "" && len(item.Changes) > 0 {
		raw, _ := json.Marshal(item.Changes)
		output = adapter.JSONText(raw)
	}
	exitCode := item.AppExitCode
	if exitCode == nil {
		exitCode = item.ExitCode
	}
	if exitCode != nil && *exitCode != 0 {
		if output != "" {
			output += "\n\n"
		}
		output += fmt.Sprintf("[exit code: %d]", *exitCode)
	}
	if strings.Contains(output, "![image](") {
		return output
	}
	return adapter.Truncate(output, adapter.MaxToolOutputBytes)
}

func codexToolStatus(status string) string {
	switch strings.ToLower(status) {
	case "failed", "declined", "error":
		return "failed"
	case "completed", "complete", "success", "succeeded":
		return "completed"
	default:
		if status == "" {
			return "completed"
		}
		return "running"
	}
}

func toolName(item codexItem) string {
	switch item.Type {
	case "command_execution":
		if item.Command != "" {
			return item.Command
		}
		return "command_execution"
	case "mcp_tool_call":
		if item.Server != "" && item.Tool != "" {
			return item.Server + "/" + item.Tool
		}
		if item.Tool != "" {
			return item.Tool
		}
		return "mcp_tool_call"
	case "web_search", "file_change":
		return item.Type
	default:
		return ""
	}
}
