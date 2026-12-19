package omp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func testConfig(raw map[string]any) adapter.Config {
	return adapter.Config{Raw: raw}
}

func TestValidate(t *testing.T) {
	t.Parallel()
	d := &driver{}
	for _, raw := range []map[string]any{
		{},
		{"approvalPolicy": "ask"},
		{"approvalPolicy": "never", "provider": "anthropic", "model": "claude", "thinking": "high"},
		{"binary": "omp", "args": []any{"--profile", "work"}},
	} {
		if err := d.Validate(testConfig(raw)); err != nil {
			t.Fatalf("Validate(%v) = %v", raw, err)
		}
	}
	for _, tc := range []struct {
		name string
		raw  map[string]any
		want string
	}{
		{name: "empty binary", raw: map[string]any{"binary": " "}, want: "binary must not be empty"},
		{name: "shell meta", raw: map[string]any{"binary": "omp; rm -rf /"}, want: "shell metacharacters"},
		{name: "arg shell meta", raw: map[string]any{"args": []any{"hello;world"}}, want: "shell metacharacters"},
		{name: "non-string arg", raw: map[string]any{"args": []any{"safe", 123}}, want: "args must be strings"},
		{name: "too many args", raw: map[string]any{"args": make([]any, 33)}, want: "at most 32"},
		{name: "AI approval", raw: map[string]any{"approvalPolicy": "ai"}, want: "AI approval"},
		{name: "bad policy", raw: map[string]any{"approvalPolicy": "sometimes"}, want: "approvalPolicy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := d.Validate(testConfig(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestNativeSessionHistoryFallback(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "sessions", "project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "2026-12-19T10-00-00-000Z_omp-session-1.jsonl")
	lines := `{"type":"session","id":"omp-session-1","timestamp":"2026-12-19T10:00:00Z","cwd":"` + workdir + `"}` + "\n" +
		`{"type":"message","id":"u1","timestamp":"2026-12-19T10:00:01Z","message":{"role":"user","content":[{"type":"text","text":"hello"}]}}` + "\n" +
		`{"type":"message","id":"a1","timestamp":"2026-12-19T10:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(map[string]any{"workdir": workdir, "sessionsDir": filepath.Join(root, "sessions")})
	d := &driver{}
	sessions, err := d.Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "omp-session-1" || sessions[0].Title != "hello" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := d.SessionHistory(context.Background(), cfg, "omp-session-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != protocol.EventUserMessage || events[1].Type != protocol.EventText || events[1].At.IsZero() {
		t.Fatalf("events = %+v", events)
	}
}

func TestParseModelsCatalog(t *testing.T) {
	t.Parallel()
	got, err := parseModelsCatalog([]byte(`{"models":[{"provider":"openwebui","id":"qwen4-max","selector":"openwebui/qwen4-max","name":"qwen4-max"},{"provider":"openwebui","id":"qwen4-max","selector":"openwebui/qwen4-max","name":"duplicate"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Value != "openwebui/qwen4-max" || got[0].Provider != "openwebui" || got[0].Label != "openwebui / qwen4-max" {
		t.Fatalf("models = %+v", got)
	}
}

func TestBuildArgs(t *testing.T) {
	t.Parallel()
	d := &driver{}
	cfg := testConfig(map[string]any{
		"provider": "probe",
		"model":    "probe-model",
		"thinking": "high",
		"args":     []any{"--profile", "work"},
	})
	got := d.buildArgs(cfg, adapter.ChatRequest{Prompt: "hello"})
	want := []string{
		"acp",
		"--provider", "probe",
		"--model", "probe-model",
		"--thinking", "high",
		"--no-pty",
		"--profile", "work",
		"--approval-mode", "always-ask",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %#v, want %#v", got, want)
	}

	cfg.Raw["approvalPolicy"] = "never"
	got = d.buildArgs(cfg, adapter.ChatRequest{Prompt: "hello"})
	if tail := got[len(got)-2:]; !reflect.DeepEqual(tail, []string{"--approval-mode", "yolo"}) {
		t.Fatalf("full-access tail = %#v", tail)
	}
}

func TestDiscussionArgsDisableToolsAndDiscovery(t *testing.T) {
	t.Parallel()
	d := &driver{}
	if !d.Capabilities().Discussion {
		t.Fatal("OMP adapter must advertise verified discussion capability")
	}
	cfg := testConfig(map[string]any{
		"model":          "probe/probe",
		"approvalPolicy": "never",
	})
	got := d.buildArgs(cfg, adapter.ChatRequest{Discussion: true, Prompt: "discuss"})
	for _, want := range []string{
		"acp", "--model", "probe/probe", "--no-pty",
		"--no-tools", "--tools=", "--no-extensions", "--no-skills", "--no-rules",
		"--no-context-files", "--no-lsp", "--offline", "--approval-mode", "always-ask",
	} {
		if !contains(got, want) {
			t.Fatalf("discussion args %#v missing %q", got, want)
		}
	}
	if contains(got, "yolo") {
		t.Fatalf("discussion args must not auto-approve tools: %#v", got)
	}
	transformed := d.acpConfig(cfg, adapter.ChatRequest{Discussion: true})
	if transformed.Raw["approvalPolicy"] != "ask" || transformed.Raw["permission"] != "deny" || transformed.Raw["elicitation"] != true {
		t.Fatalf("discussion ACP config is not fail closed: %#v", transformed.Raw)
	}
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func TestDiscussionVersion(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"omp/19.6.1", "19.6.1", "omp/19.7.0"} {
		if !discussionVersionSupported(version) {
			t.Fatalf("%q should be supported", version)
		}
	}
	for _, version := range []string{"omp/18.12.6", "omp/19.6.0", "omp/20.0.0", ""} {
		if discussionVersionSupported(version) {
			t.Fatalf("%q should be rejected", version)
		}
	}
}

func TestChatStreamUsesACPMode(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.json")
	script := filepath.Join(dir, "fake-omp.py")
	const source = `#!/usr/bin/env python3
import json, os, sys
with open(os.environ["OMP_ARGS_FILE"], "w", encoding="utf-8") as f:
    json.dump(sys.argv[1:], f)
def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    if not line.strip():
        continue
    msg = json.loads(line)
    method = msg.get("method")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":msg["id"],"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":True}}})
    elif method == "session/load":
        send({"jsonrpc":"2.0","id":msg["id"],"result":{}})
    elif method == "session/new":
        send({"jsonrpc":"2.0","id":msg["id"],"result":{"sessionId":"ses-new"}})
    elif method == "session/prompt":
        send({"jsonrpc":"2.0","method":"session/update","params":{"sessionId":msg["params"]["sessionId"],"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello from fake ACP"}}}})
        send({"jsonrpc":"2.0","id":msg["id"],"result":{"stopReason":"end_turn"}})
`
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_ARGS_FILE", argsFile)
	cfg := testConfig(map[string]any{
		"binary":         script,
		"workdir":        dir,
		"model":          "probe/model",
		"approvalPolicy": "ask",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seq, err := (&driver{}).ChatStream(ctx, cfg, adapter.ChatRequest{
		Prompt:          "hi",
		NativeSessionID: "ses-old",
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []adapter.Event
	for ev := range seq {
		events = append(events, ev)
	}
	if len(events) == 0 {
		t.Fatal("no events")
	}
	last := events[len(events)-1]
	if last.Type != protocol.EventResult || last.Text != "hello from fake ACP" || last.SessionID != "ses-old" {
		t.Fatalf("terminal event = %+v", last)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"acp", "--model", "probe/model", "--no-pty", "--approval-mode", "always-ask",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("argv = %#v, want %#v", got, want)
	}
}
