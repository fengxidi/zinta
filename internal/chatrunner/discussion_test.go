package chatrunner

import (
	"agentregistry/internal/auth"
	"agentregistry/internal/hubws"
	"context"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// Embedding Store makes any unexpected method call fail. These rejections
// must run before even the idempotency lookup or session resolution.
type discussionGuardStore struct {
	store.Store
	linked bool
	err    error
	calls  int
}

func (s *discussionGuardStore) DiscussionSession(context.Context, string) (bool, error) {
	s.calls++
	return s.linked, s.err
}

func TestStartRejectsPrivateDiscussionSessionBeforeReplay(t *testing.T) {
	st := &discussionGuardStore{linked: true}
	svc := New(st, nil, nil)
	_, _, err := svc.Start(t.Context(), Request{SessionID: "group-session", IdempotencyKey: "existing", Prompt: "private"})
	if !errors.Is(err, protocol.ErrConflict) || st.calls != 1 {
		t.Fatalf("err=%v calls=%d", err, st.calls)
	}
}
func TestStartDiscussionSessionLookupFailsClosed(t *testing.T) {
	failure := errors.New("store unavailable")
	st := &discussionGuardStore{err: failure}
	_, _, err := New(st, nil, nil).Start(t.Context(), Request{SessionID: "session", IdempotencyKey: "existing"})
	if !errors.Is(err, failure) {
		t.Fatalf("err=%v", err)
	}
}
func TestStartDiscussionRejectsUnsupportedBeforeBookkeeping(t *testing.T) {
	st := &discussionGuardStore{}
	_, _, err := New(st, nil, nil).Start(t.Context(), Request{SessionID: "group-session", Discussion: true, Agent: protocol.Agent{Type: "codex"}})
	if !errors.Is(err, protocol.ErrAdapter) || st.calls != 0 {
		t.Fatalf("err=%v calls=%d", err, st.calls)
	}
}
func TestDiscussionIdempotencyDoesNotReplayPrivateTurn(t *testing.T) {
	legacy := idemRequestHash("session", "prompt")
	if legacy != idemRequestHash("session", "prompt", false) {
		t.Fatal("changed legacy hash")
	}
	if legacy == idemRequestHash("session", "prompt", true) {
		t.Fatal("discussion can replay private turn")
	}
	if idemRequestHash("session", "prompt", true) == idemRequestHash("session", "prompt", true, true) {
		t.Fatal("tool discussion can replay pure discussion")
	}
}

func TestDiscussionDispatchWireAndRunnerRejection(t *testing.T) {
	for _, advertised := range []bool{false, true} {
		t.Run(fmt.Sprint(advertised), func(t *testing.T) {
			st := store.NewMem()
			user := protocol.User{ID: "user", Name: "user"}
			agent := protocol.Agent{ID: "agent", Name: "claude", OwnerID: user.ID, Type: "claudecode", Conn: protocol.Conn{Mode: protocol.ConnModeWS}}
			if err := st.CreateUser(t.Context(), user); err != nil {
				t.Fatal(err)
			}
			if err := st.CreateAgent(t.Context(), agent); err != nil {
				t.Fatal(err)
			}
			hub := hubws.New(st, nil, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hub.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), user)))
			}))
			defer server.Close()
			peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			_ = peer.SetReadDeadline(time.Now().Add(5 * time.Second))
			hello := protocol.Frame{Type: protocol.FrameHello, ProtocolVersion: protocol.ProtocolVersion, RunnerID: "runner", Claims: []protocol.Claim{{AgentName: agent.Name, Type: agent.Type}}, Adapters: []protocol.AdapterInfo{{Name: agent.Type, Caps: protocol.Caps{Discussion: advertised}}}}
			if err := peer.WriteJSON(hello); err != nil {
				t.Fatal(err)
			}
			var welcome protocol.Frame
			if err := peer.ReadJSON(&welcome); err != nil {
				t.Fatal(err)
			}
			if len(welcome.Assigned) != 1 {
				t.Fatalf("welcome=%+v", welcome)
			}
			svc := New(st, hub, nil)
			stream, _, err := svc.Start(t.Context(), Request{User: user, Agent: agent, Prompt: "discuss", Discussion: true, MCP: &protocol.MCPBinding{URL: "http://forbidden", Token: "secret"}})
			if !advertised {
				if !errors.Is(err, protocol.ErrAdapter) {
					t.Fatalf("old runner accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var execute protocol.Frame
			if err := peer.ReadJSON(&execute); err != nil {
				t.Fatal(err)
			}
			if !execute.Discussion || execute.MCPURL != "" || execute.MCPToken != "" {
				t.Fatalf("unsafe execute: %+v", execute)
			}
			if err := peer.WriteJSON(protocol.Frame{Type: protocol.FrameEnd, RequestID: execute.RequestID, Kind: protocol.EndKindError, Message: "runtime cannot enforce discussion"}); err != nil {
				t.Fatal(err)
			}
			done := make(chan EndState, 1)
			go func() { done <- stream.Wait() }()
			select {
			case state := <-done:
				if state.Status != protocol.EndError || !strings.Contains(state.Error, "cannot enforce") {
					t.Fatalf("rejection reported success: %+v", state)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("turn failed to finish")
			}
			turn, err := st.TurnByID(t.Context(), stream.TurnID)
			if err != nil || turn.Status != protocol.TurnError {
				t.Fatalf("stored turn=%+v err=%v", turn, err)
			}
		})
	}
}

func TestToolDiscussionUsesNormalExecutionAndMCP(t *testing.T) {
	st := store.NewMem()
	user := protocol.User{ID: "user", Name: "user"}
	agent := protocol.Agent{ID: "agent", Name: "codex", OwnerID: user.ID, Type: "codex", Conn: protocol.Conn{Mode: protocol.ConnModeWS}}
	if err := st.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	hub := hubws.New(st, nil, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), user)))
	}))
	defer server.Close()
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	_ = peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := peer.WriteJSON(protocol.Frame{
		Type: protocol.FrameHello, ProtocolVersion: protocol.ProtocolVersion, RunnerID: "runner",
		Claims:   []protocol.Claim{{AgentName: agent.Name, Type: agent.Type}},
		Adapters: []protocol.AdapterInfo{{Name: agent.Type, Caps: protocol.Caps{}}},
	}); err != nil {
		t.Fatal(err)
	}
	var welcome protocol.Frame
	if err := peer.ReadJSON(&welcome); err != nil || len(welcome.Assigned) != 1 {
		t.Fatalf("welcome=%+v err=%v", welcome, err)
	}
	svc := New(st, hub, nil)
	binding := &protocol.MCPBinding{URL: "http://registry.test/mcp", Token: "caller-token"}
	stream, _, err := svc.Start(t.Context(), Request{
		User: user, Agent: agent, Prompt: "use tools", Discussion: true, AllowTools: true, MCP: binding,
	})
	if err != nil {
		t.Fatal(err)
	}
	var execute protocol.Frame
	if err := peer.ReadJSON(&execute); err != nil {
		t.Fatal(err)
	}
	if execute.Discussion || execute.MCPURL != binding.URL || execute.MCPToken != binding.Token || execute.MCPAgentID != agent.ID {
		t.Fatalf("tool discussion frame = %+v", execute)
	}
	if stream.approve == nil {
		t.Fatal("tool-enabled discussion lost its approval callback")
	}
	if err := peer.WriteJSON(protocol.Frame{
		Type: protocol.FrameEvent, RequestID: execute.RequestID,
		Event: &protocol.Event{Type: protocol.EventResult, Text: "tool discussion done"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := peer.WriteJSON(protocol.Frame{Type: protocol.FrameEnd, RequestID: execute.RequestID, Kind: protocol.EndKindTurn}); err != nil {
		t.Fatal(err)
	}
	done := make(chan EndState, 1)
	go func() { done <- stream.Wait() }()
	select {
	case state := <-done:
		if state.Status != protocol.EndDone {
			t.Fatalf("tool discussion end = %+v", state)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tool discussion did not finish")
	}
	turn, err := st.TurnByID(t.Context(), stream.TurnID)
	if err != nil || turn.Status != protocol.TurnDone {
		t.Fatalf("stored turn=%+v err=%v", turn, err)
	}
}
