// Package opencode drives the opencode CLI in JSON mode (design §6.6).
// Its output mapping is intentionally tolerant because the format could not
// be verified on this host; treat this driver as experimental.
package opencode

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

// ChatStream runs `opencode run --format json ...`.
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	bin := cfg.String("binary", "opencode")
	workdir := expandHome(cfg.String("workdir", ""))
	if workdir != "" {
		if st, err := os.Stat(workdir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("opencode: workdir %s is not a directory", workdir)
		}
	}

	args := []string{"run", "--format", "json"}
	if model := cfg.String("model", ""); model != "" {
		args = append(args, "--model", model)
	}
	if req.NativeSessionID != "" {
		args = append(args, "--session", req.NativeSessionID)
	}
	args = append(args, cfg.StringSlice("args")...)
	args = append(args, req.Prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = workdir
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

	return func(yield func(adapter.Event) bool) {
		if err := cmd.Start(); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "opencode: start: " + err.Error()})
			return
		}
		var (
			full      strings.Builder
			errText   string
			sessionID string
			sawResult bool
		)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 256<<10), 16<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || line[0] != '{' {
				continue
			}
			evs, sid := parseLine([]byte(line))
			if sid != "" {
				sessionID = sid
			}
			for _, ev := range evs {
				switch ev.Type {
				case protocol.EventText:
					full.WriteString(ev.Text)
				case protocol.EventResult:
					sawResult = true
					if ev.Text != "" {
						full.Reset()
						full.WriteString(ev.Text)
					}
				case protocol.EventError:
					errText = ev.Text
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
		if errText != "" {
			return // already terminated with an error event
		}
		if waitErr != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = waitErr.Error()
			}
			yield(adapter.Event{Type: protocol.EventError, Text: "opencode: " + truncate(msg, 2000)})
			return
		}
		if !sawResult {
			// The JSON stream has no explicit result frame; synthesize one so
			// the adapter contract (exactly one terminal event) holds.
			yield(adapter.Event{Type: protocol.EventResult, Text: full.String(), SessionID: sessionID})
		}
	}, nil
}

// parseLine tolerantly maps one JSON line to events plus any session id.
// Field names are probed across the variants seen in opencode's JSON mode.
func parseLine(line []byte) ([]adapter.Event, string) {
	var raw map[string]any
	if err := json.Unmarshal(line, &raw); err != nil {
		return nil, ""
	}
	sessionID := firstString(raw, "sessionID", "session_id", "sessionId", "session")

	typ := firstString(raw, "type", "kind")
	switch typ {
	case "text", "message", "assistant":
		text := firstString(raw, "text", "content")
		if text == "" {
			text = nestedText(raw)
		}
		if text != "" {
			return []adapter.Event{{Type: protocol.EventText, Text: text}}, sessionID
		}
	case "result":
		text := firstString(raw, "text", "result", "content")
		return []adapter.Event{{Type: protocol.EventResult, Text: text, SessionID: sessionID}}, sessionID
	case "tool_use", "tool", "tool_call":
		name := firstString(raw, "name", "tool", "toolName")
		return []adapter.Event{{Type: protocol.EventToolCall, ToolName: name}}, sessionID
	case "error":
		text := firstString(raw, "text", "error", "message")
		if text == "" {
			text = "opencode reported an error"
		}
		return []adapter.Event{{Type: protocol.EventError, Text: text, SessionID: sessionID}}, sessionID
	}
	return nil, sessionID
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// nestedText digs into {"part":{"text":...}} style payloads.
func nestedText(m map[string]any) string {
	for _, k := range []string{"part", "message", "data"} {
		if sub, ok := m[k].(map[string]any); ok {
			if s := firstString(sub, "text", "content"); s != "" {
				return s
			}
		}
	}
	return ""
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
