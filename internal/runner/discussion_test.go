package runner

import (
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/adapter"
	_ "agentregistry/internal/adapter/claudecode"
	_ "agentregistry/internal/adapter/codex"
	"agentregistry/internal/protocol"
	"github.com/gorilla/websocket"
)

func TestDiscussionRunnerRejectsUnsafeLocalConfig(t *testing.T) {
	for _, tc := range []struct {
		name   string
		local  localAgent
		reason string
	}{
		{"codex", localAgent{Type: "codex"}, "no verified"},
		{"custom command", localAgent{Type: "claudecode", Native: map[string]any{"binary": "/tmp/unsafe"}}, "custom binary"},
		{"static MCP flags", localAgent{Type: "claudecode", Native: map[string]any{"args": []string{"--mcp-config=evil.json"}}}, "custom arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accepted := make(chan *websocket.Conn, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err == nil {
					accepted <- ws
				}
			}))
			defer server.Close()
			peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			socket := <-accepted
			defer socket.Close()
			r := &Runner{local: map[string]localAgent{"agent": tc.local}}
			// No driver cache initialized: rejection must happen before opening one.
			r.execTurn(context.Background(), &wsConn{ws: socket}, protocol.Frame{Discussion: true, AgentName: "agent", RequestID: "request", MCPURL: "http://forbidden"}, &agentGate{slot: make(chan struct{}, 1)})
			_ = peer.SetReadDeadline(time.Now().Add(time.Second))
			var f protocol.Frame
			if err := peer.ReadJSON(&f); err != nil {
				t.Fatal(err)
			}
			if f.Type != protocol.FrameEnd || f.Kind != protocol.EndKindError || !strings.Contains(f.Message, tc.reason) {
				t.Fatalf("unexpected response %+v", f)
			}
		})
	}
}

func TestDiscussionMCPAndAdvertisements(t *testing.T) {
	f := protocol.Frame{Discussion: true, MCPURL: "http://forbidden", MCPToken: "secret"}
	if mcpBinding(f) != nil {
		t.Fatal("discussion received MCP")
	}
	f.Discussion = false
	if binding := mcpBinding(f); binding == nil || binding.Token != "secret" {
		t.Fatal("private MCP behavior changed")
	}
	caps := map[string]bool{}
	for _, info := range (&Runner{}).localAdapters() {
		caps[info.Name] = info.Caps.Discussion
	}
	if !caps["claudecode"] || caps["codex"] {
		t.Fatalf("advertisements: %v", caps)
	}
	// Direct Codex callers cannot escape through its exec or warm app-server path.
	d, err := adapter.Open("codex", adapter.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{"", "ask", "never", "ai"} {
		_, err = d.ChatStream(t.Context(), adapter.Config{Raw: map[string]any{"approvalPolicy": policy}}, adapter.ChatRequest{Discussion: true})
		if err == nil || !strings.Contains(err.Error(), "no verified") {
			t.Fatalf("policy %q: %v", policy, err)
		}
	}
}

type discussionCaptureDriver struct {
	adapter.Driver
	t      *testing.T
	called bool
}

func (d *discussionCaptureDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Discussion: true}
}
func (d *discussionCaptureDriver) ChatStream(ctx context.Context, _ adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	d.called = true
	if !req.Discussion || req.MCP != nil {
		d.t.Fatalf("unsafe adapter request: %+v", req)
	}
	decision, err := req.Approve(ctx, protocol.Approval{ID: "attempt", Kind: "command", Command: "echo unsafe"})
	if err != nil || decision != protocol.ApprovalDecline {
		d.t.Fatalf("discussion approval escaped deny: %s %v", decision, err)
	}
	return func(yield func(adapter.Event) bool) {
		yield(adapter.Event{Type: protocol.EventResult, Text: "pure text"})
	}, nil
}

func TestDiscussionRunnerPropagatesAndCannotApprove(t *testing.T) {
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err == nil {
			accepted <- ws
		}
	}))
	defer server.Close()
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	socket := <-accepted
	defer socket.Close()
	la := localAgent{Type: "claudecode", Native: map[string]any{"approvalPolicy": "never"}}
	drv := &discussionCaptureDriver{t: t}
	r := &Runner{local: map[string]localAgent{"agent": la}, drivers: map[string]cachedDriver{"agent": {typeName: la.Type, signature: localAgentSignature(la), driver: drv}}}
	// Round-trip the wire format, including an erroneous upstream MCP binding.
	raw, err := json.Marshal(protocol.Frame{Discussion: true, AgentName: "agent", RequestID: "request", MCPURL: "http://forbidden", MCPToken: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	var frame protocol.Frame
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatal(err)
	}
	r.execTurn(t.Context(), &wsConn{ws: socket}, frame, &agentGate{slot: make(chan struct{}, 1)})
	if !drv.called {
		t.Fatal("adapter not invoked")
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	var event, end protocol.Frame
	if err := peer.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if err := peer.ReadJSON(&end); err != nil {
		t.Fatal(err)
	}
	if event.Type != protocol.FrameEvent || event.Event == nil || event.Event.Text != "pure text" || end.Kind != protocol.EndKindTurn {
		t.Fatalf("unexpected frames %+v %+v", event, end)
	}
}
