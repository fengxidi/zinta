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

// fakeACPWorkdirAgent reports the cwd supplied to session/new. It verifies
// that per-agent registrations run in isolated workspaces on one Runner.
const fakeACPWorkdirAgent = `
import json
import sys

def send(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

cwd_by_session = {}
while True:
    line = sys.stdin.readline()
    if not line:
        break
    msg = json.loads(line)
    method = msg.get("method")
    mid = msg.get("id")
    if method == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocolVersion": 1, "agentCapabilities": {}}})
    elif method == "session/new":
        cwd = msg["params"]["cwd"]
        sid = "session-" + str(len(cwd_by_session) + 1)
        cwd_by_session[sid] = cwd
        send({"jsonrpc": "2.0", "id": mid, "result": {"sessionId": sid}})
    elif method == "session/prompt":
        sid = msg["params"]["sessionId"]
        send({"jsonrpc": "2.0", "method": "session/update",
              "params": {"sessionId": sid, "update": {"sessionUpdate": "agent_message_chunk",
                  "content": {"type": "text", "text": "cwd=" + cwd_by_session[sid]}}}})
        send({"jsonrpc": "2.0", "id": mid, "result": {"stopReason": "end_turn"}})
`

func TestACPAgentsUseIndependentWorkdirs(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	h := newHarness(t)
	script := filepath.Join(t.TempDir(), "fake_acp_workdir.py")
	if err := os.WriteFile(script, []byte(fakeACPWorkdirAgent), 0o644); err != nil {
		t.Fatal(err)
	}
	workspaces := []string{t.TempDir(), t.TempDir()}
	names := []string{"workspace-a", "workspace-b"}
	agents := make([]protocol.Agent, len(workspaces))
	for i, workspace := range workspaces {
		ag, err := h.client.CreateAgent(h.ctx, client.CreateAgentRequest{
			Name: names[i], Type: "acp", Visibility: protocol.VisibilityPublic,
			Conn: protocol.Conn{Mode: protocol.ConnModeWS, Native: map[string]any{
				"binary": "python3", "args": []any{script}, "workdir": workspace,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		agents[i] = ag
	}

	runnerCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.startRunner(runnerCtx)
	for _, ag := range agents {
		h.waitAgentStatus(ag.ID, protocol.StatusOnline)
	}
	for i, ag := range agents {
		end, text := collectText(h.ctx, h.client, ag.ID, "where")
		if end.Status != protocol.EndDone || text != "cwd="+workspaces[i] {
			t.Fatalf("%s ran with %q (%s), want cwd=%s", ag.Name, text, end.Error, workspaces[i])
		}
	}
}
