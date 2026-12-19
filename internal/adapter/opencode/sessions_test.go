package opencode

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/glebarez/go-sqlite"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestNativeOpenCodeSessions(t *testing.T) {
	dir := t.TempDir()
	workdir := t.TempDir()
	path := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`CREATE TABLE session (id TEXT PRIMARY KEY, parent_id TEXT, title TEXT, directory TEXT, time_created INTEGER, time_updated INTEGER)`,
		`CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, data TEXT)`,
		`CREATE TABLE part (id TEXT PRIMARY KEY, message_id TEXT, session_id TEXT, time_created INTEGER, data TEXT)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO session(id,title,directory,time_created,time_updated) VALUES(?,?,?,?,?)`, "ses-1", "OpenCode work", workdir, 1000, 2000); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO message(id,session_id,time_created,data) VALUES(?,?,?,?)`, "m1", "ses-1", 1000, `{"role":"user","time":{"created":1000}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO message(id,session_id,time_created,data) VALUES(?,?,?,?)`, "m2", "ses-1", 1100, `{"role":"assistant","time":{"created":1100}}`); err != nil {
		t.Fatal(err)
	}
	parts := []struct{ id, message, data string }{
		{"p1", "m1", `{"type":"text","text":"hello"}`},
		{"p2", "m2", `{"type":"reasoning","text":"think"}`},
		{"p3", "m2", `{"type":"text","text":"answer"}`},
		{"p4", "m2", `{"type":"tool","callID":"tool-1","tool":"bash","state":{"status":"completed","input":{"command":"ls"},"output":"ok"}}`},
	}
	for _, part := range parts {
		if _, err := db.Exec(`INSERT INTO part(id,message_id,session_id,time_created,data) VALUES(?,?,?,?,?)`, part.id, part.message, "ses-1", 1000, part.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{"workdir": workdir, "env": map[string]any{"OPENCODE_DATA_DIR": dir}}}
	d := &driver{}
	sessions, err := d.Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "ses-1" || sessions[0].Title != "OpenCode work" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := d.SessionHistory(context.Background(), cfg, "ses-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 || events[0].Type != protocol.EventUserMessage || events[1].Type != protocol.EventThinking || events[2].Type != protocol.EventText || events[3].Type != protocol.EventToolCall || events[4].Type != protocol.EventToolResult {
		t.Fatalf("events = %+v", events)
	}
}
