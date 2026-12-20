package acp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

// fakeAgent is a minimal ACP agent: JSON-RPC over stdio. The optional first
// argument selects a behaviour: "permission" asks the client for permission
// before answering, "no-load" rejects session/load.
const fakeAgent = `
import json
import sys

mode = sys.argv[1] if len(sys.argv) > 1 else "basic"
next_id = 900
mcp_seen = False
selected_model = ""
selected_effort = ""

model_options = [{
    "id": "model",
    "name": "Model",
    "category": "model",
    "type": "select",
    "currentValue": "provider/default",
    "options": [
        {"value": "provider/default", "name": "Default"},
        {"value": "openwebui/gemini-4-carbon", "name": "Gemini 4 Carbon"},
    ],
}]

effort_option = {
    "id": "effort",
    "name": "Reasoning effort",
    "category": "thought_level",
    "type": "select",
    "currentValue": "medium",
    "options": [
        {"value": "low", "name": "Low"},
        {"value": "medium", "name": "Medium"},
        {"value": "high", "name": "High"},
    ],
}

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

def reply(i, result):
    send({"jsonrpc": "2.0", "id": i, "result": result})

def err(i, code, message):
    send({"jsonrpc": "2.0", "id": i, "error": {"code": code, "message": message}})

def permission(sid):
    global next_id
    next_id += 1
    send({"jsonrpc": "2.0", "id": next_id, "method": "session/request_permission",
          "params": {"sessionId": sid, "toolCall": {"toolCallId": "t1", "title": "run tests"},
                     "options": [
                         {"optionId": "deny-1", "kind": "reject_once", "name": "Deny"},
                         {"optionId": "allow-1", "kind": "allow_once", "name": "Allow"}]}})
    while True:
        line = sys.stdin.readline()
        if not line:
            sys.exit(0)
        msg = json.loads(line)
        if msg.get("id") == next_id:
            outcome = (msg.get("result") or {}).get("outcome") or {}
            if outcome.get("outcome") == "selected":
                return "perm:" + outcome.get("optionId", "?")
            return "perm:cancelled"

def elicitation(sid):
    global next_id
    next_id += 1
    send({"jsonrpc": "2.0", "id": next_id, "method": "elicitation/create",
          "params": {"sessionId": sid, "message": "Approve edit for src/app.js",
                     "requestedSchema": {"type": "object", "properties": {
                         "value": {"type": "string", "enum": ["Approve Once", "Approve for this session", "Deny"]}},
                         "required": ["value"]}}})
    while True:
        line = sys.stdin.readline()
        if not line:
            sys.exit(0)
        msg = json.loads(line)
        if msg.get("id") == next_id:
            result = msg.get("result") or {}
            return "elicitation:" + str((result.get("content") or {}).get("value", result.get("action", "?")))

def prompt(sid, mid):
    global mcp_seen, selected_model, selected_effort
    if mode == "permission":
        chunk = permission(sid)
    elif mode == "elicitation":
        chunk = elicitation(sid)
    elif mode == "mcp":
        chunk = "mcp-ok" if mcp_seen else "mcp-missing"
    else:
        chunk = "hello "
    if selected_model:
        chunk = "model:" + selected_model + " "
    if selected_effort:
        chunk = "effort:" + selected_effort + " " + chunk
    send({"jsonrpc": "2.0", "method": "session/update",
          "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk",
                                                  "content": {"type": "text", "text": chunk}}}})
    send({"jsonrpc": "2.0", "method": "session/update",
          "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk",
                                                  "content": {"type": "text", "text": "from acp"}}}})
    send({"jsonrpc": "2.0", "method": "session/update",
          "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_thought_chunk",
                                                  "content": {"type": "text", "text": "checking tests"}}}})
    send({"jsonrpc": "2.0", "method": "session/update",
          "params": {"sessionId": sid, "update": {"sessionUpdate": "tool_call", "toolCallId": "tc-1",
                                                  "title": "run tests", "kind": "read", "rawInput": {"command": "go test"}}}})
    send({"jsonrpc": "2.0", "method": "session/update",
          "params": {"sessionId": sid, "update": {"sessionUpdate": "tool_call_update", "toolCallId": "tc-1",
                                                  "status": "completed", "rawOutput": "ok\nPASS"}}})
    reply(mid, {"stopReason": "end_turn"})

while True:
    line = sys.stdin.readline()
    if not line:
        break
    msg = json.loads(line)
    method = msg.get("method")
    mid = msg.get("id")
    if method == "initialize":
        reply(mid, {"protocolVersion": 1, "agentCapabilities": {"loadSession": mode != "no-load"}})
    elif method == "session/new":
        servers = (msg.get("params") or {}).get("mcpServers") or []
        mcp_seen = any(
            s.get("name") == "agent-registry" and s.get("type") == "http" and s.get("url")
            and any(h.get("name") == "X-Agent-Registry-Agent-ID" and h.get("value") == "ag-self"
                    for h in (s.get("headers") or []))
            for s in servers
        )
        if mode == "mcp" and not mcp_seen:
            err(mid, -32602, "missing MCP binding")
            continue
        reply(mid, {"sessionId": "sess-new", "configOptions": model_options + [effort_option]})
    elif method == "session/load":
        if mode == "no-load":
            err(mid, -32601, "session/load not supported")
        else:
            if mode == "replay-load":
                send({"jsonrpc": "2.0", "method": "session/update",
                      "params": {"sessionId": msg["params"]["sessionId"], "update": {
                          "sessionUpdate": "agent_message_chunk",
                          "content": {"type": "text", "text": "stale history"}}}})
            if mode == "history":
                send({"jsonrpc": "2.0", "method": "session/update",
                      "params": {"sessionId": msg["params"]["sessionId"], "update": {
                          "sessionUpdate": "user_message_chunk", "messageId": "u-1",
                          "content": {"type": "text", "text": "please fix it"}}}})
                send({"jsonrpc": "2.0", "method": "session/update",
                      "params": {"sessionId": msg["params"]["sessionId"], "update": {
                          "sessionUpdate": "agent_message_chunk", "messageId": "a-1",
                          "content": {"type": "text", "text": "fixed"}}}})
            if mode == "history-many":
                for i in range(600):
                    send({"jsonrpc": "2.0", "method": "session/update",
                          "params": {"sessionId": msg["params"]["sessionId"], "update": {
                              "sessionUpdate": "agent_message_chunk", "messageId": "a-many",
                              "content": {"type": "text", "text": "x"}}}})
            reply(mid, {"configOptions": model_options + [effort_option]})
    elif method == "session/list":
        reply(mid, {"sessions": [{"sessionId": "sess-old", "title": "Old work",
                                  "cwd": msg["params"]["cwd"],
                                  "updatedAt": "2026-12-19T10:00:00Z"}]})
    elif method == "session/set_config_option":
        params = msg.get("params") or {}
        if params.get("configId") == "model":
            selected_model = params.get("value", "")
        elif params.get("configId") == "effort":
            selected_effort = params.get("value", "")
        reply(mid, {"configOptions": model_options})
    elif method == "session/prompt":
        prompt(msg["params"]["sessionId"], mid)
    elif method == "session/cancel":
        pass
    elif mid is not None:
        err(mid, -32601, "unknown method")
`

func python(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	return path
}

func fakeConfig(t *testing.T, mode string) (adapter.Config, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake_acp.py")
	if err := os.WriteFile(path, []byte(fakeAgent), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []any{path}
	if mode != "" {
		args = append(args, mode)
	}
	return adapter.Config{Raw: map[string]any{
		"binary": python(t),
		"args":   args,
	}}, path
}

func stream(t *testing.T, cfg adapter.Config, req adapter.ChatRequest) []adapter.Event {
	t.Helper()
	d := &driver{}
	if err := d.Validate(cfg); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	seq, err := d.ChatStream(ctx, cfg, req)
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	var events []adapter.Event
	for ev := range seq {
		events = append(events, ev)
	}
	return events
}

func assertTerminal(t *testing.T, events []adapter.Event) adapter.Event {
	t.Helper()
	if len(events) == 0 {
		t.Fatalf("no events")
	}
	last := events[len(events)-1]
	if last.Type != protocol.EventResult && last.Type != protocol.EventError {
		t.Fatalf("last event = %+v, want result or error", last)
	}
	for _, ev := range events[:len(events)-1] {
		if ev.Type == protocol.EventResult || ev.Type == protocol.EventError {
			t.Fatalf("terminal event before the end: %+v", ev)
		}
	}
	return last
}

func TestChatStream(t *testing.T) {
	cfg, _ := fakeConfig(t, "")
	events := stream(t, cfg, adapter.ChatRequest{Prompt: "hi"})
	last := assertTerminal(t, events)
	if last.Type != protocol.EventResult {
		t.Fatalf("terminal = %+v", last)
	}
	if last.SessionID != "sess-new" {
		t.Fatalf("sessionId = %q, want sess-new", last.SessionID)
	}
	if last.Text != "hello from acp" {
		t.Fatalf("result text = %q", last.Text)
	}
	for _, ev := range events {
		if ev.SessionID != "sess-new" {
			t.Fatalf("event lost session id: %+v", ev)
		}
	}

	var text strings.Builder
	var tools []string
	var outputs []string
	var thoughts []string
	for _, ev := range events {
		switch ev.Type {
		case protocol.EventText:
			text.WriteString(ev.Text)
		case protocol.EventToolCall:
			tools = append(tools, ev.ToolName)
		case protocol.EventToolResult:
			outputs = append(outputs, ev.Text)
		case protocol.EventThinking:
			thoughts = append(thoughts, ev.Text)
		}
	}
	if text.String() != "hello from acp" {
		t.Fatalf("text events = %q", text.String())
	}
	if len(tools) != 1 || tools[0] != "run tests" {
		t.Fatalf("tool calls = %v", tools)
	}
	if len(outputs) != 1 || outputs[0] != "ok\nPASS" {
		t.Fatalf("tool outputs = %v", outputs)
	}
	if len(thoughts) != 1 || thoughts[0] != "checking tests" {
		t.Fatalf("thinking = %v", thoughts)
	}
}

func TestChatStreamSelectsConfiguredModel(t *testing.T) {
	cfg, _ := fakeConfig(t, "")
	cfg.Raw["model"] = "gemini-4-carbon"
	events := stream(t, cfg, adapter.ChatRequest{Prompt: "hi"})
	last := assertTerminal(t, events)
	if last.Type != protocol.EventResult || last.Text != "model:openwebui/gemini-4-carbon from acp" {
		t.Fatalf("terminal = %+v", last)
	}

	cfg.Raw["model"] = "openwebui/gemini-4-carbon"
	events = stream(t, cfg, adapter.ChatRequest{Prompt: "hi", NativeSessionID: "sess-old"})
	last = assertTerminal(t, events)
	if last.Type != protocol.EventResult || last.SessionID != "sess-old" || last.Text != "model:openwebui/gemini-4-carbon from acp" {
		t.Fatalf("resumed terminal = %+v", last)
	}
}

func TestChatStreamSelectsConfiguredThinking(t *testing.T) {
	cfg, _ := fakeConfig(t, "")
	cfg.Raw["thinking"] = "high"
	events := stream(t, cfg, adapter.ChatRequest{Prompt: "hi"})
	last := assertTerminal(t, events)
	if last.Type != protocol.EventResult || last.Text != "effort:high hello from acp" {
		t.Fatalf("terminal = %+v", last)
	}
}

func TestChatStreamRejectsUnknownConfiguredModel(t *testing.T) {
	cfg, _ := fakeConfig(t, "")
	cfg.Raw["model"] = "missing-model"
	events := stream(t, cfg, adapter.ChatRequest{Prompt: "hi"})
	last := assertTerminal(t, events)
	if last.Type != protocol.EventError || !strings.Contains(last.Text, `model "missing-model" is not available`) {
		t.Fatalf("terminal = %+v", last)
	}
}

func TestModelsReadsSessionConfigOptions(t *testing.T) {
	cfg, _ := fakeConfig(t, "")
	got, err := (&driver{}).Models(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Value != "provider/default" || got[1].Value != "openwebui/gemini-4-carbon" || got[1].Provider != "openwebui" {
		t.Fatalf("models = %+v", got)
	}
}

func TestSessionLoadReplayIsDiscarded(t *testing.T) {
	cfg, _ := fakeConfig(t, "replay-load")
	events := stream(t, cfg, adapter.ChatRequest{Prompt: "again", NativeSessionID: "sess-old"})
	last := assertTerminal(t, events)
	if last.Type != protocol.EventResult || last.Text != "hello from acp" || last.SessionID != "sess-old" {
		t.Fatalf("terminal after session/load = %+v", last)
	}
	for _, ev := range events {
		if strings.Contains(ev.Text, "stale history") {
			t.Fatalf("session/load replay leaked into prompt events: %+v", ev)
		}
	}
}

func TestPermissionAllowAndDeny(t *testing.T) {
	cfg, _ := fakeConfig(t, "permission")
	events := stream(t, cfg, adapter.ChatRequest{Prompt: "run tests"})
	last := assertTerminal(t, events)
	if last.Text != "perm:allow-1from acp" {
		t.Fatalf("allow text = %q", last.Text)
	}

	cfg.Raw["permission"] = "deny"
	events = stream(t, cfg, adapter.ChatRequest{Prompt: "run tests"})
	last = assertTerminal(t, events)
	if last.Text != "perm:deny-1from acp" {
		t.Fatalf("deny text = %q", last.Text)
	}
}

func TestACPMCPBinding(t *testing.T) {
	cfg, _ := fakeConfig(t, "mcp")
	events := stream(t, cfg, adapter.ChatRequest{
		Prompt: "discover agents",
		MCP: &protocol.MCPBinding{
			URL: "http://127.0.0.1:7788/mcp", Token: "agt_test", AgentID: "ag-self",
		},
	})
	last := assertTerminal(t, events)
	if last.Type != protocol.EventResult || last.Text != "mcp-okfrom acp" {
		t.Fatalf("MCP enabled result = %+v", last)
	}
}

func TestPermissionAskBlocksUntilDecision(t *testing.T) {
	cfg, _ := fakeConfig(t, "permission")
	cfg.Raw["approvalPolicy"] = "ask"
	requested := make(chan adapter.Approval, 1)
	decide := make(chan protocol.ApprovalDecision, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d := &driver{}
	seq, err := d.ChatStream(ctx, cfg, adapter.ChatRequest{
		Prompt: "run tests",
		Approve: func(_ context.Context, approval adapter.Approval) (protocol.ApprovalDecision, error) {
			requested <- approval
			return <-decide, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan []adapter.Event, 1)
	go func() {
		var events []adapter.Event
		for ev := range seq {
			events = append(events, ev)
		}
		done <- events
	}()
	var approval adapter.Approval
	select {
	case approval = <-requested:
	case <-time.After(5 * time.Second):
		t.Fatal("permission callback was not invoked")
	}
	if approval.Title != "run tests" {
		t.Fatalf("approval = %+v", approval)
	}
	select {
	case events := <-done:
		t.Fatalf("turn completed before approval: %+v", events)
	case <-time.After(100 * time.Millisecond):
	}
	decide <- protocol.ApprovalAcceptForSession
	events := <-done
	last := assertTerminal(t, events)
	if last.Type != protocol.EventResult || last.Text != "perm:allow-1from acp" {
		t.Fatalf("terminal after allow = %+v", last)
	}
}

func TestElicitationApprovalUsesSessionChoice(t *testing.T) {
	cfg, _ := fakeConfig(t, "elicitation")
	cfg.Raw["approvalPolicy"] = "ask"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	requested := make(chan adapter.Approval, 1)
	seq, err := (&driver{}).ChatStream(ctx, cfg, adapter.ChatRequest{
		Prompt: "edit a file",
		Approve: func(_ context.Context, approval adapter.Approval) (protocol.ApprovalDecision, error) {
			requested <- approval
			return protocol.ApprovalAcceptForSession, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []adapter.Event
	for ev := range seq {
		events = append(events, ev)
	}
	approval := <-requested
	if approval.ToolName != "edit" || len(approval.Options) != 3 {
		t.Fatalf("approval = %+v", approval)
	}
	last := assertTerminal(t, events)
	if last.Type != protocol.EventResult || !strings.Contains(last.Text, "elicitation:Approve for this session") {
		t.Fatalf("terminal = %+v", last)
	}
}

func TestInitializeAdvertisesElicitationOnlyWhenEnabled(t *testing.T) {
	without := acpInitializeParams(false)["clientCapabilities"].(map[string]any)
	if _, ok := without["elicitation"]; ok {
		t.Fatalf("generic ACP must not advertise elicitation: %#v", without)
	}
	with := acpInitializeParams(true)["clientCapabilities"].(map[string]any)
	if _, ok := with["elicitation"]; !ok {
		t.Fatalf("enabled ACP client must advertise elicitation: %#v", with)
	}
}

func TestSessionDiscoveryAndHistory(t *testing.T) {
	cfg, _ := fakeConfig(t, "history")
	ctx := context.Background()
	sessions, err := (&driver{}).Sessions(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].ID != "sess-old" || sessions[0].Title != "Old work" {
		t.Fatalf("sessions = %+v", sessions)
	}
	history, err := (&driver{}).SessionHistory(ctx, cfg, "sess-old")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Type != protocol.EventUserMessage || history[0].MessageID != "u-1" || history[1].Type != protocol.EventText || history[1].Text != "fixed" {
		t.Fatalf("history = %+v", history)
	}
}

func TestSessionHistoryDrainsLargeReplay(t *testing.T) {
	cfg, _ := fakeConfig(t, "history-many")
	history, err := (&driver{}).SessionHistory(context.Background(), cfg, "sess-old")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 600 {
		t.Fatalf("history events = %d, want 600", len(history))
	}
}

func TestNativeSession(t *testing.T) {
	// The agent supports loadSession: the native id is reused.
	cfg, _ := fakeConfig(t, "")
	events := stream(t, cfg, adapter.ChatRequest{Prompt: "again", NativeSessionID: "sess-old"})
	if last := assertTerminal(t, events); last.SessionID != "sess-old" {
		t.Fatalf("sessionId = %q, want sess-old", last.SessionID)
	}

	// The agent rejects loadSession: a fresh session id is reported.
	cfg, _ = fakeConfig(t, "no-load")
	events = stream(t, cfg, adapter.ChatRequest{Prompt: "again", NativeSessionID: "sess-old"})
	if last := assertTerminal(t, events); last.SessionID != "sess-new" {
		t.Fatalf("fallback sessionId = %q, want sess-new", last.SessionID)
	}
}

func TestValidate(t *testing.T) {
	d := &driver{}
	if err := d.Validate(adapter.Config{Raw: map[string]any{}}); err == nil {
		t.Fatal("empty config accepted")
	}
	if err := d.Validate(adapter.Config{Raw: map[string]any{"binary": "codex;rm -rf /"}}); err == nil {
		t.Fatal("shell metacharacters accepted")
	}
	if err := d.Validate(adapter.Config{Raw: map[string]any{"binary": "codex", "permission": "maybe"}}); err == nil {
		t.Fatal("bad permission accepted")
	}
	if err := d.Validate(adapter.Config{Raw: map[string]any{"binary": "codex", "args": []any{1}}}); err == nil {
		t.Fatal("non-string arg accepted")
	}
	if _, err := d.Detect(context.Background(), adapter.Config{Raw: map[string]any{"binary": "definitely-not-on-path-acp"}}); err == nil {
		t.Fatal("missing binary detected as available")
	}
}

func TestUnsupportedClientRequest(t *testing.T) {
	// fs/read_text_file is answered with a JSON-RPC method-not-found error;
	// the fake agent ignores our answer, so the turn must still finish.
	cfg, _ := fakeConfig(t, "")
	events := stream(t, cfg, adapter.ChatRequest{Prompt: "hi"})
	if last := assertTerminal(t, events); last.Type != protocol.EventResult {
		t.Fatalf("terminal = %+v", last)
	}
}

func TestPermissionAskCancellationUnblocks(t *testing.T) {
	cfg, _ := fakeConfig(t, "permission")
	cfg.Raw["approvalPolicy"] = "ask"
	ctx, cancel := context.WithCancel(context.Background())
	requested := make(chan struct{}, 1)
	seq, err := (&driver{}).ChatStream(ctx, cfg, adapter.ChatRequest{
		Prompt: "run tests",
		Approve: func(ctx context.Context, _ adapter.Approval) (protocol.ApprovalDecision, error) {
			requested <- struct{}{}
			<-ctx.Done()
			return protocol.ApprovalCancel, ctx.Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		for range seq {
		}
		close(done)
	}()
	select {
	case <-requested:
	case <-time.After(5 * time.Second):
		t.Fatal("approval was not requested")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelling the turn did not release the approval wait")
	}
}

func TestHandleNotificationExtractsTextAndImages(t *testing.T) {
	c := &conn{events: make(chan adapter.Event, 8), done: make(chan struct{})}
	c.handleNotification(wireMessage{
		Method: "session/update",
		Params: json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","messageId":"a1","content":{"type":"text","text":"hello"}}}`),
	})
	c.handleNotification(wireMessage{
		Method: "session/update",
		Params: json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","messageId":"a1","content":{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}}}`),
	})
	c.handleNotification(wireMessage{
		Method: "session/update",
		Params: json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","rawOutput":[{"type":"input_image","image_url":"data:image/png;base64,BBBB"}]}}`),
	})
	first := <-c.events
	if first.Type != protocol.EventText || first.Text != "hello" {
		t.Fatalf("first event = %+v", first)
	}
	second := <-c.events
	if second.Type != protocol.EventText || second.Text != "![image](<data:image/png;base64,AAAA>)" {
		t.Fatalf("second event = %+v", second)
	}
	third := <-c.events
	if third.Type != protocol.EventToolResult || third.Text != "![image](<data:image/png;base64,BBBB>)" {
		t.Fatalf("third event = %+v", third)
	}
}
