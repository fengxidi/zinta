package codex

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestAppServerApprovalRoundTrip(t *testing.T) {
	_, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake_codex_app_server.py")
	const source = `#!/usr/bin/env python3
import json, sys
def send(x):
    sys.stdout.write(json.dumps(x) + "\n"); sys.stdout.flush()
def read():
    line = sys.stdin.readline()
    if not line: raise SystemExit(0)
    return json.loads(line)
while True:
    m = read()
    method = m.get("method")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":m["id"],"result":{"userAgent":"fake","codexHome":"/tmp","platformFamily":"unix","platformOs":"linux"}})
    elif method == "initialized":
        pass
    elif method == "thread/start":
        send({"jsonrpc":"2.0","id":m["id"],"result":{"thread":{"id":"thread-1"},"model":"fake","modelProvider":"fake","cwd":"/tmp"}})
    elif method == "turn/start":
        send({"jsonrpc":"2.0","id":m["id"],"result":{"turn":{"id":"turn-1","status":"inProgress","items":[]}}})
        send({"jsonrpc":"2.0","id":99,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread-1","turnId":"turn-1","itemId":"item-1","kind":"command","command":"echo approved","cwd":"/tmp","reason":"test approval"}})
        reply = read()
        decision = (reply.get("result") or {}).get("decision")
        if decision != "acceptForSession":
            send({"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"failed","error":{"message":"wrong decision: " + str(decision)}}}})
            continue
        send({"jsonrpc":"2.0","method":"item/reasoning/summaryTextDelta","params":{"threadId":"thread-1","turnId":"turn-1","itemId":"reason-1","delta":"checking files"}})
        send({"jsonrpc":"2.0","method":"item/started","params":{"threadId":"thread-1","turnId":"turn-1","item":{"id":"item-3","type":"commandExecution","command":"cat file","status":"inProgress"}}})
        send({"jsonrpc":"2.0","method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"id":"item-3","type":"commandExecution","command":"cat file","status":"completed","aggregatedOutput":"file data","exitCode":0}}})
        send({"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"thread-1","turnId":"turn-1","itemId":"item-2","delta":"approved"}})
        send({"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}})
`
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{
		"binary": script, "workdir": dir, "approvalPolicy": "ask",
	}}
	requested := make(chan protocol.Approval, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d := &driver{}
	defer d.Close()
	seq, err := d.ChatStream(ctx, cfg, adapter.ChatRequest{
		Prompt: "run it",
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
	select {
	case approval := <-requested:
		if approval.Kind != "command" || approval.Command != "echo approved" || approval.Reason != "test approval" {
			t.Fatalf("approval = %+v", approval)
		}
	default:
		t.Fatalf("approval callback was not called; events=%+v", events)
	}
	if len(events) < 2 {
		t.Fatalf("events = %+v", events)
	}
	last := events[len(events)-1]
	if last.Type != protocol.EventResult || last.SessionID != "thread-1" {
		t.Fatalf("terminal = %+v, events = %+v", last, events)
	}
	for _, ev := range events {
		if ev.SessionID != "thread-1" {
			t.Fatalf("event lost thread session id: %+v", ev)
		}
	}
	text := ""
	var sawThinking, sawToolCall, sawToolResult bool
	for _, ev := range events {
		switch ev.Type {
		case protocol.EventText:
			text += ev.Text
		case protocol.EventThinking:
			sawThinking = sawThinking || ev.Text == "checking files"
		case protocol.EventToolCall:
			sawToolCall = ev.ToolCallID == "item-3" && ev.ToolName == "shell" && ev.Text == "cat file"
		case protocol.EventToolResult:
			sawToolResult = ev.ToolCallID == "item-3" && ev.ToolStatus == "completed" && ev.Text == "file data"
		}
	}
	if text != "approved" {
		t.Fatalf("text = %q", text)
	}
	if !sawThinking || !sawToolCall || !sawToolResult {
		t.Fatalf("thinking=%v toolCall=%v toolResult=%v events=%+v", sawThinking, sawToolCall, sawToolResult, events)
	}
}

func TestAppServerReusesWarmSession(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake_codex_reuse.py")
	counter := filepath.Join(dir, "starts.txt")
	const source = `#!/usr/bin/env python3
import json, sys
counter = sys.argv[-1]
with open(counter, "a") as f:
    f.write("start\n")
turn = 0
def send(x):
    sys.stdout.write(json.dumps(x) + "\n")
    sys.stdout.flush()
def read():
    line = sys.stdin.readline()
    if not line:
        raise SystemExit(0)
    return json.loads(line)
while True:
    m = read()
    method = m.get("method")
    if method == "initialize":
        send({"jsonrpc":"2.0","id":m["id"],"result":{"userAgent":"fake","codexHome":"/tmp","platformFamily":"unix","platformOs":"linux"}})
    elif method == "thread/start":
        send({"jsonrpc":"2.0","id":m["id"],"result":{"thread":{"id":"thread-1"},"model":"fake","modelProvider":"fake","cwd":"/tmp"}})
    elif method == "thread/resume":
        send({"jsonrpc":"2.0","id":m["id"],"result":{"thread":{"id":"thread-1"},"model":"fake","modelProvider":"fake","cwd":"/tmp"}})
    elif method == "turn/start":
        turn += 1
        params = m.get("params") or {}
        with open(counter, "a") as f:
            f.write("effort=" + str(params.get("effort")) + "\n")
        send({"jsonrpc":"2.0","id":m["id"],"result":{"turn":{"id":"turn-%d" % turn,"status":"inProgress","items":[]}}})
        send({"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"thread-1","turnId":"turn-%d" % turn,"itemId":"item-%d" % turn,"delta":"reply-%d" % turn}})
        send({"jsonrpc":"2.0","method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-%d" % turn,"status":"completed"}}})
`
	if err := os.WriteFile(script, []byte(source), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := adapter.Config{Raw: map[string]any{
		"binary": script, "workdir": dir, "approvalPolicy": "ask", "thinking": "high", "args": []any{counter},
	}}
	d := &driver{}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	runTurn := func(req adapter.ChatRequest) []adapter.Event {
		t.Helper()
		seq, err := d.ChatStream(ctx, cfg, req)
		if err != nil {
			t.Fatal(err)
		}
		var events []adapter.Event
		for ev := range seq {
			events = append(events, ev)
		}
		return events
	}
	first := runTurn(adapter.ChatRequest{Prompt: "one"})
	if last := first[len(first)-1]; last.Type != protocol.EventResult || last.SessionID != "thread-1" {
		t.Fatalf("first terminal = %+v, events = %+v", last, first)
	}
	second := runTurn(adapter.ChatRequest{Prompt: "two", NativeSessionID: "thread-1"})
	if last := second[len(second)-1]; last.Type != protocol.EventResult || last.SessionID != "thread-1" {
		t.Fatalf("second terminal = %+v, events = %+v", last, second)
	}
	if text := joinText(second); text != "reply-2" {
		t.Fatalf("second text = %q", text)
	}
	raw, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if starts := strings.Count(string(raw), "start\n"); starts != 1 {
		t.Fatalf("app-server started %d times, want 1; log = %q", starts, raw)
	}
	if !strings.Contains(string(raw), "effort=high\n") {
		t.Fatalf("turn/start did not carry reasoning effort; log = %q", raw)
	}
}

func joinText(events []adapter.Event) string {
	var b strings.Builder
	for _, ev := range events {
		if ev.Type == protocol.EventText {
			b.WriteString(ev.Text)
		}
	}
	return b.String()
}
