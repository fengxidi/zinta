package claudecode

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestNativeClaudeSessions(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	project := filepath.Join(root, "projects", "-tmp-project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, "claude-session-1.jsonl")
	lines := "" +
		`{"type":"user","uuid":"u1","sessionId":"claude-session-1","cwd":"` + workdir + `","timestamp":"2026-12-19T10:00:00Z","message":{"role":"user","content":"fix it"}}` + "\n" +
		`{"type":"assistant","uuid":"a1","sessionId":"claude-session-1","timestamp":"2026-12-19T10:00:01Z","message":{"id":"msg-a1","role":"assistant","content":[{"type":"thinking","thinking":"checking"},{"type":"text","text":"done"},{"type":"tool_use","id":"tool-1","name":"edit","input":{"file_path":"a.ts"}}]}}` + "\n" +
		`{"type":"user","uuid":"r1","sessionId":"claude-session-1","timestamp":"2026-12-19T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-1","content":"ok"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{"workdir": workdir, "env": map[string]any{"CLAUDE_CONFIG_DIR": root}}}
	d := &driver{}
	sessions, err := d.Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "claude-session-1" || sessions[0].Title != "fix it" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := d.SessionHistory(context.Background(), cfg, "claude-session-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 || events[0].Type != protocol.EventUserMessage || events[3].Type != protocol.EventToolCall || events[4].Type != protocol.EventToolResult {
		t.Fatalf("events = %+v", events)
	}
}
