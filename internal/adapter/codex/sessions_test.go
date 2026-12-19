package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestNativeCodexSessions(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "12", "19")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "01a28d8e-7baa-77b1-a76a-3d74096573c5"
	path := filepath.Join(dir, "rollout-2026-12-19T10-00-00-"+id+".jsonl")
	lines := "" +
		`{"timestamp":"2026-12-19T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"` + workdir + `"}}` + "\n" +
		`{"timestamp":"2026-12-19T10:00:01Z","type":"response_item","payload":{"type":"message","id":"u1","role":"user","content":[{"type":"input_text","text":"fix it"}]}}` + "\n" +
		`{"timestamp":"2026-12-19T10:00:02Z","type":"response_item","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"think"}]}}` + "\n" +
		`{"timestamp":"2026-12-19T10:00:03Z","type":"response_item","payload":{"type":"custom_tool_call","call_id":"call-1","name":"exec","input":"ls"}}` + "\n" +
		`{"timestamp":"2026-12-19T10:00:04Z","type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"call-1","output":[{"type":"input_text","text":"ok"}]}}` + "\n" +
		`{"timestamp":"2026-12-19T10:00:05Z","type":"response_item","payload":{"type":"message","id":"a1","role":"assistant","content":[{"type":"output_text","text":"done"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{"workdir": workdir, "env": map[string]any{"CODEX_HOME": root}}}
	d := &driver{}
	sessions, err := d.Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != id || sessions[0].Title != "fix it" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := d.SessionHistory(context.Background(), cfg, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 || events[0].Type != protocol.EventUserMessage || events[1].Type != protocol.EventThinking || events[2].Type != protocol.EventToolCall || events[4].Type != protocol.EventText {
		t.Fatalf("events = %+v", events)
	}
}
