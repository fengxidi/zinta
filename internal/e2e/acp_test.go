package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// fakeACPAgent is a minimal Agent Client Protocol agent (JSON-RPC over stdio).
const fakeACPAgent = `
import json
import sys

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

while True:
    line = sys.stdin.readline()
    if not line:
        break
    msg = json.loads(line)
    method = msg.get("method")
    mid = msg.get("id")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1, "agentCapabilities": {"loadSession": True}}})
    elif method == "session/new":
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": "acp-sess-1"}})
    elif method == "session/load":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif method == "session/prompt":
        sid = msg["params"]["sessionId"]
        for chunk in ("hello ", "from acp"):
            send({"jsonrpc": "2.0", "method": "session/update",
                  "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk",
                                                          "content": {"type": "text", "text": chunk}}}})
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
    elif method == "session/cancel":
        pass
`

// TestACPAgent registers an ACP agent, lets the runner claim it and streams
// a turn through the hub: the ACP adapter is exercised end to end.
func TestACPAgent(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	h := newHarness(t)

	dir := t.TempDir()
	script := filepath.Join(dir, "fake_acp.py")
	if err := os.WriteFile(script, []byte(fakeACPAgent), 0o644); err != nil {
		t.Fatal(err)
	}
	ag, err := h.client.CreateAgent(h.ctx, client.CreateAgentRequest{
		Name:       "acp-bot",
		Type:       "acp",
		Visibility: protocol.VisibilityPublic,
		Conn: protocol.Conn{
			Mode:   protocol.ConnModeWS,
			Native: map[string]any{"binary": "python3", "args": []any{script}},
		},
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	runnerCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.startRunner(runnerCtx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	end, text := collectText(h.ctx, h.client, ag.ID, "hi")
	if end.Status != protocol.EndDone {
		t.Fatalf("turn status = %s (%s)", end.Status, end.Error)
	}
	if text != "hello from acp" {
		t.Fatalf("text = %q", text)
	}

	// The native ACP session id is recorded so later turns can resume it.
	sessions, err := h.client.ListSessions(h.ctx, ag.ID, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions.Items) != 1 || sessions.Items[0].NativeSessionID != "acp-sess-1" {
		t.Fatalf("sessions = %+v", sessions.Items)
	}
}
