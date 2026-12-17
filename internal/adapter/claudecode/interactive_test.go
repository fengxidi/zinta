package claudecode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestInteractiveApprovalRoundTrip(t *testing.T) {
	_, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake_claude.py")
	const source = `#!/usr/bin/env python3
import json, sys
def send(x):
    sys.stdout.write(json.dumps(x) + "\n"); sys.stdout.flush()
def read():
    line = sys.stdin.readline()
    if not line: raise SystemExit(0)
    return json.loads(line)
prompt = read()
if prompt.get("type") != "user": raise SystemExit(2)
send({"type":"control_request","request_id":"perm-1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"echo approved","cwd":"/tmp"}}})
reply = read()
resp = reply.get("response") or {}
allowed = (resp.get("response") or {}).get("behavior") == "allow"
send({"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"approved if received" if allowed else "denied"}]}})
send({"type":"result","subtype":"success","is_error":False,"result":"approved" if allowed else "denied","session_id":"claude-session-1"})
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
	seq, err := (&driver{}).ChatStream(ctx, cfg, adapter.ChatRequest{
		Prompt: "run it",
		Approve: func(_ context.Context, approval adapter.Approval) (protocol.ApprovalDecision, error) {
			requested <- approval
			return protocol.ApprovalAccept, nil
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
		if approval.Kind != "command" || approval.Command != "echo approved" || approval.ToolName != "Bash" {
			t.Fatalf("approval = %+v", approval)
		}
	default:
		t.Fatalf("approval callback was not called; events=%+v", events)
	}
	last := events[len(events)-1]
	if last.Type != protocol.EventResult || last.Text != "approved" || last.SessionID != "claude-session-1" {
		t.Fatalf("terminal = %+v, events = %+v", last, events)
	}
}
