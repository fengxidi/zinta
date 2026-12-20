package nativehistory

import (
	"os"
	"path/filepath"
	"strings"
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

func TestDeletePiStyleSessionRemovesCompanionDirectory(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "2026-12-20T10-00-00-000Z_ses-delete.jsonl")
	body := `{"type":"session","id":"ses-delete","timestamp":"2026-12-20T10:00:00Z","cwd":"` + workdir + `"}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	companion := strings.TrimSuffix(path, ".jsonl")
	if err := os.MkdirAll(filepath.Join(companion, "blobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(companion, "blobs", "data.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := DeletePiStyleSession([]string{root}, "ses-delete"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("session file still exists: %v", err)
	}
	if _, err := os.Stat(companion); !os.IsNotExist(err) {
		t.Fatalf("companion directory still exists: %v", err)
	}
}

func TestPiStyleHistoryPreservesImagesAndUniqueFallbackIDs(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "2026-12-19T10-00-00-000Z_ses-img.jsonl")
	lines := "" +
		`{"type":"session","id":"ses-img","timestamp":"2026-12-19T10:00:00Z","cwd":"` + workdir + `"}` + "\n" +
		`{"type":"message","id":"u1","timestamp":"2026-12-19T10:00:01Z","message":{"role":"user","content":[{"type":"text","text":"看图"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}}` + "\n" +
		`{"type":"message","timestamp":"2026-12-19T10:00:02Z","message":{"role":"assistant","content":[{"type":"text","text":"第一段"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"BBBB"}}]}}` + "\n" +
		`{"type":"message","timestamp":"2026-12-19T10:00:03Z","message":{"role":"assistant","content":[{"type":"text","text":"第二段"}]}}` + "\n" +
		`{"type":"message","timestamp":"2026-12-19T10:00:04Z","message":{"role":"toolResult","toolCallId":"t1","toolName":"view_image","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"CCCC"}}]}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	info, events, err := parsePiStyleFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "看图" {
		t.Fatalf("title = %q", info.Title)
	}
	var all strings.Builder
	assistantIDs := map[string]bool{}
	for _, event := range events {
		all.WriteString(event.Text)
		all.WriteByte('\n')
		if event.Type == protocol.EventText && strings.TrimSpace(event.Text) != "" {
			assistantIDs[event.MessageID] = true
		}
	}
	for _, want := range []string{
		"![image](<data:image/png;base64,AAAA>)",
		"![image](<data:image/png;base64,BBBB>)",
		"![image](<data:image/png;base64,CCCC>)",
	} {
		if !strings.Contains(all.String(), want) {
			t.Fatalf("events = %+v, missing %q", events, want)
		}
	}
	if len(assistantIDs) != 2 {
		t.Fatalf("assistant message ids = %v, events = %+v", assistantIDs, events)
	}
}
