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
	return adapter.Capabilities{Streaming: true, Sessions: true}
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
	if wd := cfg.String("workdir", ""); wd != "" {
		if st, err := os.Stat(expandHome(wd)); err != nil || !st.IsDir() {
			return adapter.DetectInfo{}, fmt.Errorf("claudecode: workdir %s is not a directory", wd)
		}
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

// ChatStream runs one headless turn.
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	bin := cfg.String("binary", "claude")
	workdir := expandHome(cfg.String("workdir", ""))
	if workdir != "" {
		if st, err := os.Stat(workdir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("claudecode: workdir %s is not a directory", workdir)
		}
	}

	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	if model := cfg.String("model", ""); model != "" {
		args = append(args, "--model", model)
	}
	if req.NativeSessionID != "" {
		args = append(args, "--resume", req.NativeSessionID)
	}
	args = append(args, cfg.StringSlice("args")...)
	useStdin := len(req.Prompt) > stdinThreshold
	if !useStdin {
		args = append(args, req.Prompt)
	}

	cmd := exec.CommandContext(ctx, bin, args...)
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
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 256<<10), 16<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			for _, ev := range parseLine([]byte(line)) {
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
			yield(adapter.Event{Type: protocol.EventError, Text: "claudecode: " + truncate(msg, 2000)})
		}
	}, nil
}

// sdkMessage is the subset of claude stream-json events we consume.
type sdkMessage struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	Result    string `json:"result"`
	SessionID string `json:"session_id"`
	IsError   bool   `json:"is_error"`
	Message   struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
			Name string `json:"name"`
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
					out = append(out, adapter.Event{Type: protocol.EventText, Text: block.Text})
				}
			case "tool_use":
				if block.Name != "" {
					out = append(out, adapter.Event{Type: protocol.EventToolCall, ToolName: block.Name})
				}
			}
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
	default:
		return nil // system / user / stream_event frames are irrelevant here
	}
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	}
	return p
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
