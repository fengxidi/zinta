package runner

import (
	"context"
	"encoding/json"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

type connectionTestDriver struct {
	started  chan string
	finished chan string
}

func (d *connectionTestDriver) Name() string                  { return "connection-test" }
func (d *connectionTestDriver) Validate(adapter.Config) error { return nil }
func (d *connectionTestDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (d *connectionTestDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true}
}
func (d *connectionTestDriver) ChatStream(ctx context.Context, _ adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	d.started <- req.Prompt
	return func(func(adapter.Event) bool) {
		<-ctx.Done()
		d.finished <- req.Prompt
	}, nil
}

// A dropped WebSocket must cancel connection-owned work even though the
// Runner process remains alive to reconnect. Queued work must never start.
func TestConnectionLossCancelsActiveAndQueuedTurns(t *testing.T) {
	driver := &connectionTestDriver{started: make(chan string, 4), finished: make(chan string, 4)}
	typeName := protocol.NewID("test")
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return driver, nil })
	agent := protocol.Agent{Name: "worker", Type: typeName, Conn: protocol.Conn{Mode: protocol.ConnModeWS}}
	upgrader := websocket.Upgrader{}
	connected := make(chan *websocket.Conn, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/runner/agents", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.RunnerClaims{Agents: []protocol.Agent{agent}})
	})
	mux.HandleFunc("/ws/runner", func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		connected <- ws
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	r, err := New(Config{HubURL: server.URL, Key: "test", StateDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	go func() { done <- r.connectAndServe(ctx) }()
	var ws *websocket.Conn
	select {
	case ws = <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("Runner did not connect")
	}
	t.Cleanup(func() { _ = ws.Close() })
	for _, id := range []string{"first", "queued"} {
		if err := ws.WriteJSON(protocol.Frame{Type: protocol.FrameExecute, RequestID: id, AgentName: agent.Name, Prompt: id}); err != nil {
			t.Fatal(err)
		}
		if id == "first" {
			select {
			case got := <-driver.started:
				if got != "first" {
					t.Fatalf("started %q", got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("active turn did not start")
			}
		}
	}
	// Synchronize on receipt of both frames before disconnecting, so this
	// exercises cancellation of an actual queued invocation.
	deadline := time.Now().Add(5 * time.Second)
	for {
		r.mu.Lock()
		count := len(r.cancels)
		r.mu.Unlock()
		if count == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queued turn was not registered")
		}
		time.Sleep(time.Millisecond)
	}
	_ = ws.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("dropped connection unexpectedly succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("connection loop did not exit")
	}
	if ctx.Err() != nil {
		t.Fatal("process context was canceled by the test")
	}
	select {
	case got := <-driver.finished:
		if got != "first" {
			t.Fatalf("unexpected finished invocation %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("active invocation survived its connection")
	}
	deadline = time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		pending := len(r.cancels) + len(r.gates)
		r.mu.Unlock()
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("connection left queued work or execution gates behind")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case got := <-driver.started:
		t.Fatalf("queued invocation started after disconnect: %s", got)
	default:
	}
}

func TestWorkdirOverrideDoesNotMutateAgentConfig(t *testing.T) {
	la := localAgent{Native: map[string]any{"workdir": "/configured", "model": "x"}}
	effective := nativeForTurn(la, "/agent-worktree")
	if effective["workdir"] != "/agent-worktree" || effective["model"] != "x" {
		t.Fatalf("effective config=%v", effective)
	}
	if la.Native["workdir"] != "/configured" {
		t.Fatalf("agent config mutated=%v", la.Native)
	}
	if got := nativeForTurn(la, ""); got["workdir"] != "/configured" {
		t.Fatalf("empty override changed config=%v", got)
	}
}

type approvalTestDriver struct {
	mcp chan *protocol.MCPBinding
}

func (d *approvalTestDriver) Name() string                  { return "approval-test" }
func (d *approvalTestDriver) Validate(adapter.Config) error { return nil }
func (d *approvalTestDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (d *approvalTestDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true}
}
func (d *approvalTestDriver) ChatStream(ctx context.Context, _ adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if d.mcp != nil {
		d.mcp <- req.MCP
	}
	return func(yield func(adapter.Event) bool) {
		decision, err := req.Approve(ctx, adapter.Approval{
			ID: "adapter-approval", Kind: "command", Title: "Run command", Command: "echo ok",
		})
		if err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: err.Error()})
			return
		}
		if decision != protocol.ApprovalAcceptForSession {
			yield(adapter.Event{Type: protocol.EventError, Text: "denied: " + string(decision)})
			return
		}
		yield(adapter.Event{Type: protocol.EventResult, Text: "approved"})
	}, nil
}

func TestApprovalDecisionRoundTrip(t *testing.T) {
	typeName := protocol.NewID("approval")
	driver := &approvalTestDriver{mcp: make(chan *protocol.MCPBinding, 1)}
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return driver, nil })
	agent := protocol.Agent{Name: "worker", Type: typeName, Conn: protocol.Conn{Mode: protocol.ConnModeWS}}
	upgrader := websocket.Upgrader{}
	connected := make(chan *websocket.Conn, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/runner/agents", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.RunnerClaims{Agents: []protocol.Agent{agent}})
	})
	mux.HandleFunc("/ws/runner", func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		connected <- ws
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	r, err := New(Config{HubURL: server.URL, Key: "test", StateDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() { _ = r.connectAndServe(ctx) }()
	ws := <-connected
	t.Cleanup(func() { _ = ws.Close() })

	if err := ws.WriteJSON(protocol.Frame{
		Type: protocol.FrameExecute, RequestID: "rq-approval", AgentName: agent.Name, Prompt: "go",
		MCPURL: "https://hub.example/mcp", MCPToken: "caller-token", MCPAgentID: "ag-worker",
	}); err != nil {
		t.Fatal(err)
	}
	var approvalID string
	deadline := time.Now().Add(5 * time.Second)
	for approvalID == "" {
		_ = ws.SetReadDeadline(deadline)
		var f protocol.Frame
		if err := ws.ReadJSON(&f); err != nil {
			t.Fatalf("read approval request: %v", err)
		}
		if f.Type == protocol.FrameEvent && f.Event != nil && f.Event.Type == protocol.EventApprovalRequest && f.Event.Approval != nil {
			approvalID = f.Event.Approval.ID
			if f.Event.Approval.Command != "echo ok" {
				t.Fatalf("approval = %+v", f.Event.Approval)
			}
		}
	}
	if err := ws.WriteJSON(protocol.Frame{
		Type: protocol.FrameApprovalDecision, RequestID: "rq-approval",
		ApprovalID: approvalID, ApprovalDecision: protocol.ApprovalAcceptForSession, ApprovalScope: "session",
	}); err != nil {
		t.Fatal(err)
	}
	var sawResolved, sawResult bool
	for {
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		var f protocol.Frame
		if err := ws.ReadJSON(&f); err != nil {
			t.Fatalf("read approval completion: %v", err)
		}
		if f.Type == protocol.FrameEvent && f.Event != nil {
			switch f.Event.Type {
			case protocol.EventApprovalResolved:
				sawResolved = f.Event.Approval != nil && f.Event.Approval.Decision == protocol.ApprovalAcceptForSession
			case protocol.EventResult:
				sawResult = f.Event.Text == "approved"
			}
		}
		if f.Type == protocol.FrameEnd {
			if f.Kind != protocol.EndKindTurn {
				t.Fatalf("end = %+v", f)
			}
			break
		}
	}
	if !sawResolved || !sawResult {
		t.Fatalf("resolved=%v result=%v", sawResolved, sawResult)
	}
	select {
	case mcp := <-driver.mcp:
		if mcp == nil || mcp.URL != "https://hub.example/mcp" || mcp.Token != "caller-token" || mcp.AgentID != "ag-worker" {
			t.Fatalf("runner MCP binding = %+v", mcp)
		}
	default:
		t.Fatal("runner did not pass MCP binding to adapter")
	}
}

type cacheTestDriver struct {
	id     int
	closed chan int
}

func (d *cacheTestDriver) Name() string                  { return "cache-test" }
func (d *cacheTestDriver) Validate(adapter.Config) error { return nil }
func (d *cacheTestDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (d *cacheTestDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true}
}
func (d *cacheTestDriver) ChatStream(context.Context, adapter.Config, adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	return func(func(adapter.Event) bool) {}, nil
}
func (d *cacheTestDriver) Close() error {
	select {
	case d.closed <- d.id:
	default:
	}
	return nil
}

func TestDriverCacheReusesAndClosesChangedDriver(t *testing.T) {
	typeName := protocol.NewID("cache")
	closed := make(chan int, 4)
	nextID := 0
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) {
		nextID++
		return &cacheTestDriver{id: nextID, closed: closed}, nil
	})
	r, err := New(Config{HubURL: "http://example.invalid", Key: "test", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	la := localAgent{Type: typeName, Native: map[string]any{"model": "one"}}
	first, err := r.driverFor("worker", la)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.driverFor("worker", la)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("unchanged agent config did not reuse driver")
	}
	la.Native = map[string]any{"model": "two"}
	third, err := r.driverFor("worker", la)
	if err != nil {
		t.Fatal(err)
	}
	if third == first {
		t.Fatal("changed agent config reused stale driver")
	}
	select {
	case id := <-closed:
		if id != 1 {
			t.Fatalf("closed driver %d, want 1", id)
		}
	case <-time.After(time.Second):
		t.Fatal("old driver was not closed")
	}
	r.closeAllDrivers()
}

func TestSessionApprovalRemembersSimilarCommands(t *testing.T) {
	r, err := New(Config{HubURL: "http://example.invalid", Key: "test", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	session := "session:cs-1"
	r.rememberSessionApproval(session, protocol.Approval{Kind: "command", Command: "go test ./internal/..."})
	if !r.approvalAllowed(session, protocol.Approval{Kind: "command", Command: "go test ./..."}) {
		t.Fatal("similar go test command was not auto-approved")
	}
	if r.approvalAllowed(session, protocol.Approval{Kind: "command", Command: "git status"}) {
		t.Fatal("unrelated command was auto-approved")
	}
	if r.approvalAllowed("session:cs-2", protocol.Approval{Kind: "command", Command: "go test ./..."}) {
		t.Fatal("approval rule leaked to another session")
	}

	r.rememberSessionApproval(session, protocol.Approval{Kind: "command", Command: "rm -rf /tmp/a"})
	if r.approvalAllowed(session, protocol.Approval{Kind: "command", Command: "rm -rf /tmp/b"}) {
		t.Fatal("destructive command was treated as similar")
	}
	if !r.approvalAllowed(session, protocol.Approval{Kind: "command", Command: "rm -rf /tmp/a"}) {
		t.Fatal("exact destructive command was not remembered")
	}
}
