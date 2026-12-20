package codex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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
		`{"timestamp":"2026-12-19T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"` + workdir + `","thread_source":"user","source":"vscode"}}` + "\n" +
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

func TestDeleteNativeCodexSessionFallsBackToRolloutFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "12", "20")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "01a2920d-5bb1-7680-a5a6-82b6ceb35d58"
	path := filepath.Join(dir, "rollout-2026-12-20T10-00-00-"+id+".jsonl")
	body := `{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + workdir + `","thread_source":"user"}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "fake-codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{
		"binary": bin, "workdir": workdir,
		"env": map[string]any{"CODEX_HOME": root},
	}}
	if err := (&driver{}).DeleteSession(context.Background(), cfg, id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("rollout still exists: %v", err)
	}
}

func TestNativeCodexSessionsSkipInternalThreads(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "12", "20")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	userID := "01a2920d-5bb1-7680-a5a6-82b6ceb35d58"
	guardianID := "01a29214-0f5a-7361-b7c3-740c7ab2bd22"
	subagentID := "01a28794-3122-77e0-9cfd-3a601e39db14"
	files := map[string]string{
		filepath.Join(dir, "rollout-user-"+userID+".jsonl"): `{"type":"session_meta","payload":{"id":"` + userID + `","cwd":"` + workdir + `","thread_source":"user","source":"vscode"}}` + "\n" +
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"real conversation"}]}}` + "\n",
		filepath.Join(dir, "rollout-guardian-"+guardianID+".jsonl"): `{"type":"session_meta","payload":{"id":"` + guardianID + `","cwd":"` + workdir + `","thread_source":"guardian_review","source":{"subagent":{"other":"guardian"}},"parent_thread_id":"` + userID + `"}}` + "\n" +
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"The following is the Codex agent history"}]}}` + "\n",
		filepath.Join(dir, "rollout-subagent-"+subagentID+".jsonl"): `{"type":"session_meta","payload":{"id":"` + subagentID + `","cwd":"` + workdir + `","thread_source":"subagent","source":{"subagent":{"thread_spawn":{"agent_nickname":"Hypatia"}}}}` + "\n" +
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"implement internal task"}]}}` + "\n",
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := adapter.Config{Raw: map[string]any{"workdir": workdir, "env": map[string]any{"CODEX_HOME": root}}}
	sessions, err := (&driver{}).Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != userID || sessions[0].Title != "real conversation" {
		t.Fatalf("sessions = %+v", sessions)
	}
}

func TestNativeCodexHistoryIgnoresInjectedUserMessages(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "12", "20")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "01a2920d-5bb1-7680-a5a6-82b6ceb35d59"
	path := filepath.Join(dir, "rollout-injected-"+id+".jsonl")
	lines := "" +
		`{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + workdir + `","thread_source":"user","source":"vscode"}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<turn_aborted>interrupted</turn_aborted>"}]}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<subagent_notification>done</subagent_notification>"}]}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"actual question"}]}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"actual answer"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{"workdir": workdir, "env": map[string]any{"CODEX_HOME": root}}}
	d := &driver{}
	sessions, err := d.Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Title != "actual question" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := d.SessionHistory(context.Background(), cfg, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != protocol.EventUserMessage || events[0].Text != "actual question" || events[1].Type != protocol.EventText || events[1].Text != "actual answer" {
		t.Fatalf("events = %+v", events)
	}
}

func TestNativeCodexHistoryPreservesImagesAndRequestTitle(t *testing.T) {
	root := t.TempDir()
	workdir := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "12", "20")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "01a2920d-5bb1-7680-a5a6-82b6ceb35d60"
	path := filepath.Join(dir, "rollout-images-"+id+".jsonl")
	lines := "" +
		`{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + workdir + `","thread_source":"user","source":"vscode"}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# Files mentioned by the user:\n\n## shot.png: /tmp/shot.png\nImage attachment: true\n\n## My request:\n解释这张图"},{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]}}` + "\n" +
		`{"type":"response_item","payload":{"type":"custom_tool_call","call_id":"call-image","name":"view_image","input":"{}"}}` + "\n" +
		`{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"call-image","output":[{"type":"input_image","image_url":"data:image/png;base64,BBBB"}]}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"结果如下："},{"type":"output_image","image_url":"https://example.com/result.png"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{"workdir": workdir, "env": map[string]any{"CODEX_HOME": root}}}
	d := &driver{}
	sessions, err := d.Sessions(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Title != "解释这张图" {
		t.Fatalf("sessions = %+v", sessions)
	}
	events, err := d.SessionHistory(context.Background(), cfg, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 4 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].Type != protocol.EventUserMessage || !strings.Contains(events[0].Text, "![image](<data:image/png;base64,AAAA>)") {
		t.Fatalf("user image event = %+v", events[0])
	}
	if events[2].Type != protocol.EventToolResult || !strings.Contains(events[2].Text, "![image](<data:image/png;base64,BBBB>)") {
		t.Fatalf("tool image event = %+v", events[2])
	}
	if events[3].Type != protocol.EventText || !strings.Contains(events[3].Text, "![image](<https://example.com/result.png>)") {
		t.Fatalf("assistant image event = %+v", events[3])
	}
}
