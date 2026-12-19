package hubapi

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "agentregistry/internal/adapter/mock"
	"agentregistry/internal/auth"
	"agentregistry/internal/chatrunner"
	"agentregistry/internal/hubws"
	"agentregistry/internal/protocol"
	"agentregistry/internal/runner"
	"agentregistry/internal/store"
)

// Exercise real REST, websocket capability negotiation, scheduler and Runner.
func TestDiscussionRESTWithRunner(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := store.NewMem()
	u, token := seedUser(t, st, "integration-owner", "integration-owner")
	runnerToken, hash := auth.NewToken()
	if err := st.CreateAPIKey(ctx, protocol.APIKey{ID: "runner-key", UserID: u.ID, TokenHash: hash, Scope: protocol.ScopeRunner}); err != nil {
		t.Fatal(err)
	}
	hub := hubws.New(st, log, 8)
	api := New(st, hub, chatrunner.New(st, hub, log), Options{Logger: log})
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	defer api.Close()
	for _, seed := range []struct {
		id    string
		delay int
	}{{"a", 0}, {"b", 0}, {"slow-a", 50}, {"slow-b", 50}} {
		id := seed.id
		if err := st.CreateAgent(ctx, protocol.Agent{ID: id, Name: id, OwnerID: u.ID, Type: "mock", Status: protocol.StatusOffline, Conn: protocol.Conn{Mode: protocol.ConnModeWS, Native: map[string]any{"delayMs": seed.delay}}}); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	run, err := runner.New(runner.Config{HubURL: server.URL, Key: runnerToken, StateDir: dir, SockPath: filepath.Join(dir, "control.sock"), Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stopRunner := context.WithCancel(ctx)
	runnerDone := make(chan struct{})
	go func() { defer close(runnerDone); _ = run.Run(runCtx) }()
	defer func() {
		stopRunner()
		select {
		case <-runnerDone:
		case <-time.After(3 * time.Second):
			t.Error("runner did not stop")
		}
	}()
	for !hub.Online("a") || !hub.Online("b") || !hub.Online("slow-a") || !hub.Online("slow-b") {
		select {
		case <-ctx.Done():
			t.Fatal("runner did not claim agents")
		case <-time.After(10 * time.Millisecond):
		}
	}
	request := func(method, path, body string, want int) []byte {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		resp, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, raw)
		}
		return raw
	}
	var g protocol.GroupConversation
	if err := json.Unmarshal(request("POST", "/api/v1/groups", `{"name":"wire group","members":[{"agentId":"a"},{"agentId":"b"}]}`, 201), &g); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/groups/" + g.ID + "/discussions"
	input := `{"topic":"Compare the approaches","idempotencyKey":"first"}`
	var d protocol.Discussion
	if err := json.Unmarshal(request("POST", path, input, 202), &d); err != nil {
		t.Fatal(err)
	}
	raw := request("GET", "/api/v1/discussions/"+d.ID+"/events?limit=2", "", 200)
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	seq, ends, hydrated := 0, 0, 0
	for scanner.Scan() {
		var ev struct {
			Type    string
			Seq     int
			Status  string
			LastSeq int
			Event   *protocol.Event
		}
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Type == "end" {
			ends++
			if ev.Status != "completed" || ev.LastSeq != seq {
				t.Fatalf("end: %+v", ev)
			}
		} else {
			seq++
			if ev.Seq != seq {
				t.Fatalf("sequence %d != %d", ev.Seq, seq)
			}
			if ev.Event != nil {
				hydrated++
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if ends != 1 || hydrated == 0 {
		t.Fatalf("end=%d hydrated=%d", ends, hydrated)
	}
	if err := json.Unmarshal(request("GET", "/api/v1/discussions/"+d.ID, "", 200), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Executions) != 5 || d.CallCount != 5 {
		t.Fatalf("expected two rounds and summary: %+v", d)
	}
	for _, e := range d.Executions {
		if e.Status != "succeeded" || e.TurnID == "" || e.SessionID == "" {
			t.Fatalf("execution: %+v", e)
		}
	}
	// Tool mode uses the same persisted group while allowing the normal execution path.
	var toolGroup protocol.GroupConversation
	if err := json.Unmarshal(request("POST", "/api/v1/groups", `{"name":"tool wire group","allowTools":true,"members":[{"agentId":"a"},{"agentId":"b"}]}`, 201), &toolGroup); err != nil {
		t.Fatal(err)
	}
	var toolDiscussion protocol.Discussion
	if err := json.Unmarshal(request("POST", "/api/v1/groups/"+toolGroup.ID+"/discussions", `{"topic":"Inspect the workspace","maxRounds":1}`, 202), &toolDiscussion); err != nil {
		t.Fatal(err)
	}
	for {
		if err := json.Unmarshal(request("GET", "/api/v1/discussions/"+toolDiscussion.ID, "", 200), &toolDiscussion); err != nil {
			t.Fatal(err)
		}
		if !protocol.DiscussionActive(toolDiscussion.Status) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("tool discussion did not finish")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if !toolDiscussion.AllowTools || toolDiscussion.Status != "completed" || len(toolDiscussion.Executions) != 3 {
		t.Fatalf("tool discussion = %+v", toolDiscussion)
	}

	// Existing keys bypass fresh availability checks; different inputs still conflict.
	if err := st.UpdateAgentStatus(ctx, "a", protocol.StatusOffline, "", protocol.Now()); err != nil {
		t.Fatal(err)
	}
	var replay protocol.Discussion
	if err := json.Unmarshal(request("POST", path, input, 202), &replay); err != nil {
		t.Fatal(err)
	}
	if replay.ID != d.ID || replay.CallCount != 5 {
		t.Fatalf("replay dispatched: %+v", replay)
	}
	request("POST", path, `{"topic":"changed","idempotencyKey":"first"}`, 409)
	request("POST", path, `{"topic":"new","idempotencyKey":"second"}`, 503)
	// Archive also leaves an already submitted request replayable.
	fresh, _ := st.GroupByID(ctx, g.ID)
	archive, _ := json.Marshal(map[string]int{"version": fresh.Version})
	request("POST", "/api/v1/groups/"+g.ID+"/archive", string(archive), 200)
	request("POST", path, input, 202)
	// A separate group uses pre-claimed slow Agents to exercise cancellation over
	// the real runner channel. Updating only the store would leave the runner's
	// already claimed configuration unchanged, making this test racy.
	if err := json.Unmarshal(request("POST", "/api/v1/groups", `{"name":"cancel group","members":[{"agentId":"slow-a"},{"agentId":"slow-b"}]}`, 201), &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(request("POST", "/api/v1/groups/"+g.ID+"/discussions", `{"topic":"cancel me"}`, 202), &d); err != nil {
		t.Fatal(err)
	}
	// Wait until the real Runner has accepted a child, exercising cancellation
	// across the websocket instead of only canceling a pending coordinator.
	for {
		current, err := st.DiscussionByID(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		live := false
		for _, e := range current.Executions {
			if e.TurnID != "" && protocol.ExecutionActive(e.Status) {
				live = true
				break
			}
		}
		if live {
			break
		}
		if !protocol.DiscussionActive(current.Status) {
			t.Fatalf("discussion ended before cancellation: %s", current.Status)
		}
		select {
		case <-ctx.Done():
			t.Fatal("no child turn submitted")
		case <-time.After(10 * time.Millisecond):
		}
	}
	request("POST", "/api/v1/discussions/"+d.ID+"/cancel", "", 202)
	canceled := request("GET", "/api/v1/discussions/"+d.ID+"/events", "", 200)
	if !strings.Contains(string(canceled), `"status":"canceled"`) {
		t.Fatalf("cancel stream: %s", canceled)
	}
}
