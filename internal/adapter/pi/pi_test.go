package pi

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestParseSessionID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "session header",
			line: `{"type":"session","version":3,"id":"01a17c4a-4e9e-7523-bfc3-c0054db5815f","timestamp":"2026-10-27T07:36:47.006Z","cwd":"/tmp"}`,
			want: "01a17c4a-4e9e-7523-bfc3-c0054db5815f",
		},
		{
			name: "non-session event",
			line: `{"type":"agent_start"}`,
			want: "",
		},
		{
			name: "garbage input",
			line: `not json`,
			want: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := parseSessionID(tc.line); got != tc.want {
				t.Fatalf("session id = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseModelsOutput(t *testing.T) {
	t.Parallel()
	got := parseModelsOutput("provider   model              context\nopenwebui  gemini-4-carbon    1M\noepnwebui  deepseek-v4.1-flash 1M\n")
	if len(got) != 2 || got[0].Value != "openwebui/gemini-4-carbon" || got[1].Value != "oepnwebui/deepseek-v4.1-flash" {
		t.Fatalf("models = %+v", got)
	}
}

func TestParseLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		line  string
		kinds []protocol.EventKind
		check func(t *testing.T, evs []protocol.Event)
	}{
		{
			name:  "text_delta event",
			line:  `{"type":"message_update","usage":{"input":1},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Hello"}}`,
			kinds: []protocol.EventKind{protocol.EventText},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "Hello" {
					t.Fatalf("text = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "toolcall_start event",
			line:  `{"type":"message_update","usage":{},"assistantMessageEvent":{"type":"toolcall_start","id":"tc1","toolName":"bash"}}`,
			kinds: []protocol.EventKind{protocol.EventToolCall},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].ToolName != "bash" {
					t.Fatalf("toolName = %q", evs[0].ToolName)
				}
			},
		},
		{
			name:  "tool_execution_start event",
			line:  `{"type":"tool_execution_start","toolCallId":"tc1","toolName":"read","args":{"path":"x"}}`,
			kinds: []protocol.EventKind{protocol.EventToolCall},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].ToolName != "read" {
					t.Fatalf("toolName = %q", evs[0].ToolName)
				}
			},
		},
		{
			name:  "turn_end with error stopReason",
			line:  `{"type":"turn_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"401 invalid x-api-key"},"toolResults":[]}`,
			kinds: []protocol.EventKind{protocol.EventError},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "401 invalid x-api-key" {
					t.Fatalf("error text = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "turn_end normal (ignored)",
			line:  `{"type":"turn_end","message":{"role":"assistant","content":[],"stopReason":"end_turn"},"toolResults":[]}`,
			kinds: nil,
		},
		{
			name:  "text_delta empty (ignored)",
			line:  `{"type":"message_update","usage":{},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":""}}`,
			kinds: nil,
		},
		{
			name:  "thinking_delta event",
			line:  `{"type":"message_update","usage":{},"assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"x"}}`,
			kinds: []protocol.EventKind{protocol.EventThinking},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "x" {
					t.Fatalf("thinking = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "tool_execution_end event",
			line:  `{"type":"tool_execution_end","toolCallId":"tc1","toolName":"read","result":{"content":[{"type":"text","text":"file contents"}]},"isError":false}`,
			kinds: []protocol.EventKind{protocol.EventToolResult},
			check: func(t *testing.T, evs []protocol.Event) {
				ev := evs[0]
				if ev.ToolCallID != "tc1" || ev.ToolStatus != "completed" || ev.Text == "" {
					t.Fatalf("tool result = %+v", ev)
				}
			},
		},
		{
			name:  "session header (ignored by parseLine)",
			line:  `{"type":"session","version":3,"id":"abc","timestamp":"...","cwd":"/tmp"}`,
			kinds: nil,
		},
		{
			name:  "garbage input",
			line:  `not json at all`,
			kinds: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			evs := parseLine(tc.line)
			if len(evs) != len(tc.kinds) {
				t.Fatalf("got %d events, want %d: %+v", len(evs), len(tc.kinds), evs)
			}
			for i, kind := range tc.kinds {
				if evs[i].Type != kind {
					t.Fatalf("event %d type = %s, want %s", i, evs[i].Type, kind)
				}
			}
			if tc.check != nil {
				tc.check(t, evs)
			}
		})
	}
}

func TestValidateRejectsShellMeta(t *testing.T) {
	t.Parallel()
	d := &driver{}
	if err := d.Validate(mapConfig(map[string]any{"binary": "pi; rm -rf /"})); err == nil {
		t.Fatal("expected shell metacharacters to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"binary": "pi", "args": []any{"a", "b"}})); err != nil {
		t.Fatalf("plain args rejected: %v", err)
	}
	if err := d.Validate(mapConfig(map[string]any{"args": make([]any, 33)})); err == nil {
		t.Fatal("expected >32 args to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"args": []any{"safe", 123}})); err == nil {
		t.Fatal("expected non-string args to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"args": []any{"hello;world"}})); err == nil {
		t.Fatal("expected shell meta in args to be rejected")
	}
}

func TestBuildArgs(t *testing.T) {
	t.Parallel()
	d := &driver{}
	cfg := mapConfig(map[string]any{
		"provider": "anthropic",
		"model":    "claude-sonnet",
		"thinking": "high",
		"args":     []any{"--approve"},
	})
	got := d.buildArgs(cfg, adapter.ChatRequest{Prompt: "hello", NativeSessionID: "ses_1"})
	want := []string{
		"-p", "--mode", "json",
		"--provider", "anthropic",
		"--model", "claude-sonnet",
		"--thinking", "high",
		"--session-id", "ses_1",
		"--approve",
		"--", "hello",
	}
	if len(got) != len(want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("arg %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func mapConfig(raw map[string]any) adapter.Config {
	return adapter.Config{Raw: raw}
}

func TestBuildArgsWithMCPExtension(t *testing.T) {
	t.Parallel()
	d := &driver{}
	cfg := mapConfig(map[string]any{"args": []any{"--approve"}})
	got := d.buildArgsWithExtension(cfg, adapter.ChatRequest{Prompt: "hello"}, "/tmp/registry-mcp.js")
	want := []string{
		"-p", "--mode", "json",
		"--extension", "/tmp/registry-mcp.js",
		"--approve",
		"--", "hello",
	}
	if len(got) != len(want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("arg %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestWriteMCPExtensionIsPrivateAndSecretFree(t *testing.T) {
	t.Parallel()
	path, err := writeMCPExtension()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o600 {
		t.Fatalf("mode = %o, want 600", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	source := string(raw)
	for _, want := range []string{"agent_registry_list_agents", "agent_registry_chat", "AGENT_REGISTRY_MCP_TOKEN", "AGENT_REGISTRY_AGENT_ID", "X-Agent-Registry-Agent-ID"} {
		if !strings.Contains(source, want) {
			t.Fatalf("extension source missing %q", want)
		}
	}
}

func TestStreamJSONPropagatesSessionID(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake_pi.py")
	const source = `#!/usr/bin/env python3
import json, sys
def send(x):
    sys.stdout.write(json.dumps(x) + "\n")
    sys.stdout.flush()
send({"type":"session","id":"ses-pi-1"})
send({"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"hello"}})
send({"type":"turn_end","message":{"stopReason":"end_turn"}})
`
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := mapConfig(map[string]any{
		"binary":  script,
		"workdir": dir,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seq, err := (&driver{}).ChatStream(ctx, cfg, adapter.ChatRequest{Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	var events []adapter.Event
	for ev := range seq {
		events = append(events, ev)
	}
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	for _, ev := range events {
		if ev.SessionID != "ses-pi-1" {
			t.Fatalf("event lost session id: %+v", ev)
		}
	}
}
