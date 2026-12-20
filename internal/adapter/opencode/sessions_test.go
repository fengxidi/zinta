package opencode

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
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
	if _, err := db.Exec(`INSERT INTO session(id,parent_id,title,directory,time_created,time_updated) VALUES(?,?,?,?,?,?)`, "ses-child", "ses-1", "child task", workdir, 1000, 3000); err != nil {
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

func TestDeleteNativeOpenCodeSessionCascadesRows(t *testing.T) {
	dir := t.TempDir()
	workdir := t.TempDir()
	path := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`PRAGMA foreign_keys = ON`,
		`CREATE TABLE session (id TEXT PRIMARY KEY, parent_id TEXT, title TEXT, directory TEXT, time_created INTEGER, time_updated INTEGER)`,
		`CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, time_created INTEGER, data TEXT, FOREIGN KEY(session_id) REFERENCES session(id) ON DELETE CASCADE)`,
		`CREATE TABLE part (id TEXT PRIMARY KEY, message_id TEXT NOT NULL, session_id TEXT, time_created INTEGER, data TEXT, FOREIGN KEY(message_id) REFERENCES message(id) ON DELETE CASCADE)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO session(id,title,directory,time_created,time_updated) VALUES(?,?,?,?,?)`, "ses-delete", "delete me", workdir, 1000, 2000); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO message(id,session_id,time_created,data) VALUES(?,?,?,?)`, "m1", "ses-delete", 1000, `{"role":"user"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO part(id,message_id,session_id,time_created,data) VALUES(?,?,?,?,?)`, "p1", "m1", "ses-delete", 1000, `{"type":"text","text":"hi"}`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "fake-opencode")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{
		"binary": bin,
		"env":    map[string]any{"OPENCODE_DATA_DIR": dir},
	}}
	if err := (&driver{}).DeleteSession(context.Background(), cfg, "ses-delete"); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range []string{"session", "message", "part"} {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("%s rows = %d, want 0", table, count)
		}
	}
}

func TestNativeOpenCodeSkipsSyntheticAndPreservesImages(t *testing.T) {
	dir := t.TempDir()
	workdir := t.TempDir()
	path := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE session (id TEXT PRIMARY KEY, parent_id TEXT, title TEXT, directory TEXT, time_created INTEGER, time_updated INTEGER)`,
		`CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT, time_created INTEGER, data TEXT)`,
		`CREATE TABLE part (id TEXT PRIMARY KEY, message_id TEXT, session_id TEXT, time_created INTEGER, data TEXT)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO session(id,title,directory,time_created,time_updated) VALUES(?,?,?,?,?)`, "ses-img", "New session - 2026-12-20T00:00:00.000Z", workdir, 1000, 2000); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO message(id,session_id,time_created,data) VALUES('m1','ses-img',1000,'{"role":"user"}')`,
		`INSERT INTO message(id,session_id,time_created,data) VALUES('m2','ses-img',1100,'{"role":"assistant"}')`,
		`INSERT INTO part(id,message_id,session_id,time_created,data) VALUES('p1','m1','ses-img',1000,'{"type":"text","synthetic":true,"text":"hidden"}')`,
		`INSERT INTO part(id,message_id,session_id,time_created,data) VALUES('p2','m1','ses-img',1001,'{"type":"file","mime":"image/png","url":"data:image/png;base64,AAAA","filename":"shot.png"}')`,
		`INSERT INTO part(id,message_id,session_id,time_created,data) VALUES('p2b','m1','ses-img',1002,'{"type":"text","text":"看这张图"}')`,
		`INSERT INTO part(id,message_id,session_id,time_created,data) VALUES('p3','m2','ses-img',1100,'{"type":"patch","hash":"abc","files":["a.ts"]}')`,
		`INSERT INTO part(id,message_id,session_id,time_created,data) VALUES('p4','m2','ses-img',1101,'{"type":"tool","callID":"t1","tool":"view_image","state":{"status":"completed","input":{},"output":[{"type":"input_image","image_url":"data:image/png;base64,BBBB"}]}}')`,
	} {
		if _, err := db.Exec(statement); err != nil {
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
	if len(sessions) != 1 || sessions[0].Title != "看这张图" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := d.SessionHistory(context.Background(), cfg, "ses-img")
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, event := range events {
		all.WriteString(event.Text)
		all.WriteByte('\n')
	}
	joined := all.String()
	if strings.Contains(joined, "hidden") {
		t.Fatalf("synthetic text leaked: %+v", events)
	}
	for _, want := range []string{
		"![image](<data:image/png;base64,AAAA>)",
		"![image](<data:image/png;base64,BBBB>)",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("events = %+v, missing %q", events, want)
		}
	}
}
