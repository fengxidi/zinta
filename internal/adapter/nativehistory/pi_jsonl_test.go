package nativehistory

import (
	"os"
	"path/filepath"
	"testing"

	"agentregistry/internal/protocol"
)

func TestPiStyleSessionListAndHistory(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "2026-12-19T10-00-00-000Z_ses-1.jsonl")
	lines := "" +
		`{"type":"session","id":"ses-1","timestamp":"2026-12-19T10:00:00Z","cwd":"` + workdir + `"}` + "\n" +
		`{"type":"message","id":"u1","timestamp":"2026-12-19T10:00:01Z","message":{"role":"user","content":[{"type":"text","text":"hello"}]}}` + "\n" +
		`{"type":"message","id":"a1","timestamp":"2026-12-19T10:00:02Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"think"},{"type":"text","text":"answer"},{"type":"toolCall","id":"tc1","name":"bash","arguments":{"command":"ls"}}]}}` + "\n" +
		`{"type":"message","id":"r1","timestamp":"2026-12-19T10:00:03Z","message":{"role":"toolResult","toolCallId":"tc1","toolName":"bash","content":"ok"}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	sessions, err := ListPiStyleSessions([]string{root}, workdir, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "ses-1" || sessions[0].Title != "hello" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := LoadPiStyleHistory([]string{root}, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	kinds := make([]protocol.EventKind, 0, len(events))
	for _, event := range events {
		kinds = append(kinds, event.Type)
	}
	want := []protocol.EventKind{protocol.EventUserMessage, protocol.EventThinking, protocol.EventText, protocol.EventToolCall, protocol.EventToolResult}
	if len(kinds) != len(want) {
		t.Fatalf("events = %+v", events)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("event[%d] = %s, want %s (all=%v)", i, kinds[i], want[i], kinds)
		}
	}
}
