package claudecode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zinta/internal/adapter"
	"zinta/internal/protocol"
)

func TestNativeClaudeSessions(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	project := filepath.Join(root, "projects", claudeProjectDirName(workdir))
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

func TestNativeClaudeSessionsOnlyScanWorkdirProjectDir(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	if got := claudeProjectDirName("/home/alice/.claude"); got != "-home-alice--claude" {
		t.Fatalf("claudeProjectDirName = %q", got)
	}
	writeSession := func(dir, id string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		line := `{"type":"user","uuid":"u1","sessionId":"` + id + `","cwd":"` + workdir + `","timestamp":"2026-12-19T10:00:00Z","message":{"role":"user","content":"hello"}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSession(filepath.Join(root, "projects", claudeProjectDirName(workdir)), "wanted")
	writeSession(filepath.Join(root, "projects", "-totally-different-project"), "unrelated")

	cfg := adapter.Config{Raw: map[string]any{"workdir": workdir, "env": map[string]any{"CLAUDE_CONFIG_DIR": root}}}
	sessions, err := (&driver{}).Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "wanted" {
		t.Fatalf("sessions = %+v", sessions)
	}
}

func TestDeleteNativeClaudeSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	project := filepath.Join(root, "projects", "-tmp-project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, "claude-session-delete.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"user","sessionId":"claude-session-delete"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{"env": map[string]any{"CLAUDE_CONFIG_DIR": root}}}
	if err := (&driver{}).DeleteSession(context.Background(), cfg, "claude-session-delete"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("session file still exists: %v", err)
	}
}

func TestNativeClaudeHistoryPreservesImages(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	project := filepath.Join(root, "projects", claudeProjectDirName(workdir))
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, "claude-images.jsonl")
	lines := "" +
		`{"type":"user","uuid":"u1","sessionId":"claude-images","cwd":"` + workdir + `","timestamp":"2026-12-19T10:00:00Z","message":{"role":"user","content":[{"type":"text","text":"看这张图"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}}` + "\n" +
		`{"type":"assistant","uuid":"a1","sessionId":"claude-images","timestamp":"2026-12-19T10:00:01Z","message":{"id":"msg-a1","role":"assistant","content":[{"type":"text","text":"结果"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"BBBB"}}]}}` + "\n" +
		`{"type":"user","uuid":"r1","sessionId":"claude-images","timestamp":"2026-12-19T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"CCCC"}}]}]}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{"workdir": workdir, "env": map[string]any{"CLAUDE_CONFIG_DIR": root}}}
	d := &driver{}
	sessions, err := d.Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Title != "看这张图" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := d.SessionHistory(context.Background(), cfg, "claude-images")
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, event := range events {
		all.WriteString(event.Text)
		all.WriteByte('\n')
	}
	joined := all.String()
	for _, want := range []string{
		"![image](<data:image/png;base64,AAAA>)",
		"![image](<data:image/png;base64,BBBB>)",
		"![image](<data:image/png;base64,CCCC>)",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("events = %+v, missing %q", events, want)
		}
	}
}
