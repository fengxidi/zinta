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
	"agentregistry/internal/protocol"
)

func init() {
	adapter.Register("codex", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

type driver struct{}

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
	return nil
}

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	bin := cfg.String("binary", "codex")
	path, err := exec.LookPath(bin)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("codex: %s not found on PATH", bin)
	}
	if wd := cfg.String("workdir", ""); wd != "" {
		if st, err := os.Stat(adapter.ExpandHome(wd)); err != nil || !st.IsDir() {
			return adapter.DetectInfo{}, fmt.Errorf("codex: workdir %s is not a directory", wd)
		}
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

// ChatStream runs one non-interactive turn. The prompt is passed through stdin
// so leading dashes and large prompts are safe. Cancelling ctx kills the whole
// process group so child tools die too.
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	bin := cfg.String("binary", "codex")
	workdir := adapter.ExpandHome(cfg.String("workdir", ""))
	if workdir != "" {
		if st, err := os.Stat(workdir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("codex: workdir %s is not a directory", workdir)
		}
	}

	cmd := exec.CommandContext(ctx, bin, d.buildArgs(cfg, req)...)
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
	args := []string{"exec"}
	if req.NativeSessionID != "" {
		args = append(args, "resume")
	}
	args = append(args, "--json")
	if model := cfg.String("model", ""); model != "" {
		args = append(args, "--model", model)
	}
	args = append(args, cfg.StringSlice("args")...)
	if req.NativeSessionID != "" {
		args = append(args, req.NativeSessionID)
	}
	return append(args, "-")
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
	Type    string `json:"type"`
	Text    string `json:"text"`
	Command string `json:"command"`
	Server  string `json:"server"`
	Tool    string `json:"tool"`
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
			return []adapter.Event{{Type: protocol.EventToolCall, ToolName: name}}
		}
	case "item.completed":
		if m.Item.Type == "agent_message" && m.Item.Text != "" {
			return []adapter.Event{{Type: protocol.EventText, Text: m.Item.Text}}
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
	// turn.started, turn.completed, reasoning and progress items are ignored;
	// streamJSON emits the result after the process exits successfully.
	return nil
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
