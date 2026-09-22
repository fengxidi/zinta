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
	return nil
}

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	bin := cfg.String("binary", "opencode")
	path, err := exec.LookPath(bin)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("opencode: %s not found on PATH", bin)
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

// ChatStream runs the configured binary in streaming mode.
// When binary is "opencode" (default), uses `--format json` for structured output.
// Otherwise falls back to plain text mode (stdout capture).
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	bin := cfg.String("binary", "opencode")
	workdir := adapter.ExpandHome(cfg.String("workdir", ""))
	if workdir != "" {
		if st, err := os.Stat(workdir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("opencode: workdir %s is not a directory", workdir)
		}
	}

	isOpencode := bin == "opencode"
	args := d.buildArgs(cfg, req, isOpencode)

	cmd := exec.CommandContext(ctx, bin, args...)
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
	if req.NativeSessionID != "" && isOpencode {
		args = append(args, "--session", req.NativeSessionID)
	}
	args = append(args, cfg.StringSlice("args")...)
	args = append(args, req.Prompt)
	return args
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
				yield(adapter.Event{Type: protocol.EventError, Text: "opencode: " + adapter.Truncate(msg, 2000)})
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
		Type   string `json:"type"`   // "step-start", "text", "tool", "step-finish"
		Tool   string `json:"tool"`   // tool_use: e.g. "bash", "read", "write"
		Text   string `json:"text"`   // text: the actual text content
		Reason string `json:"reason"` // step_finish: "stop" (final) or "tool-calls" (continuing)
		State  struct {
			Status string `json:"status"` // tool_use: "completed"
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
	switch m.Type {
	case "text":
		if m.Part.Text != "" {
			return []adapter.Event{{Type: protocol.EventText, Text: m.Part.Text, SessionID: sid}}
		}
	case "tool_use":
		name := m.Part.Tool
		if name != "" {
			return []adapter.Event{{Type: protocol.EventToolCall, ToolName: name}}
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
