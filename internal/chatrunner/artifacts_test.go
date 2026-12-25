package chatrunner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"zinta/internal/auth"
	"zinta/internal/hubws"
	"zinta/internal/protocol"
	"zinta/internal/store"
)

func TestWorkdirArtifactsReturnedInEndState(t *testing.T) {
	st := store.NewMem()
	user := protocol.User{ID: "u-artifact", Name: "artifact", CreatedAt: protocol.Now()}
	agent := protocol.Agent{
		ID: "ag-artifact", Name: "artifact", OwnerID: user.ID, Type: "mock",
		Conn: protocol.Conn{Mode: protocol.ConnModeWS}, Status: protocol.StatusOnline,
		CreatedAt: protocol.Now(), UpdatedAt: protocol.Now(),
	}
	if err := st.CreateUser(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAgent(context.Background(), agent); err != nil {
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
		Type: protocol.FrameHello, ProtocolVersion: protocol.ProtocolVersion, RunnerID: "runner-artifact",
		Claims:   []protocol.Claim{{AgentName: agent.Name, Type: agent.Type}},
		Adapters: []protocol.AdapterInfo{{Name: agent.Type, Caps: protocol.Caps{Streaming: true}}},
	}); err != nil {
		t.Fatal(err)
	}
	var welcome protocol.Frame
	if err := peer.ReadJSON(&welcome); err != nil || len(welcome.Assigned) != 1 {
		t.Fatalf("welcome=%+v err=%v", welcome, err)
	}
	svc := New(st, hub, nil)
	stream, _, err := svc.Start(context.Background(), Request{
		User: user, Agent: agent, Prompt: "business task", Project: true, AllowTools: true,
		Workdir: "/work/business/outputs/req/T1", CollectArtifacts: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var execute protocol.Frame
	if err := peer.ReadJSON(&execute); err != nil {
		t.Fatal(err)
	}
	if execute.Type != protocol.FrameExecute || execute.Workdir != "/work/business/outputs/req/T1" || !execute.CollectArtifacts {
		t.Fatalf("execute=%+v", execute)
	}
	if err := peer.WriteJSON(protocol.Frame{
		Type: protocol.FrameEvent, RequestID: execute.RequestID,
		Event: &protocol.Event{Type: protocol.EventResult, Text: "done"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := peer.WriteJSON(protocol.Frame{
		Type: protocol.FrameEnd, RequestID: execute.RequestID, Kind: protocol.EndKindTurn,
		Artifacts: []string{"report.xlsx", "charts/summary.png"},
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan EndState, 1)
	go func() { done <- stream.Wait() }()
	select {
	case state := <-done:
		if state.Status != protocol.TurnDone || len(state.Artifacts) != 2 || state.Artifacts[0] != "report.xlsx" {
			t.Fatalf("state=%+v", state)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish")
	}
}
