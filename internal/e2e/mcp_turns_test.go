package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agentregistry/internal/protocol"
)

type mcpTurn struct {
	TurnID          string `json:"turnId"`
	SessionID       string `json:"sessionId"`
	Status          string `json:"status"`
	Result          string `json:"result"`
	Error           string `json:"error"`
	Replayed        bool   `json:"replayed"`
	ResultTruncated bool   `json:"resultTruncated"`
}

type mcpEvents struct {
	TurnID    string           `json:"turnId"`
	SessionID string           `json:"sessionId"`
	Status    string           `json:"status"`
	Events    []protocol.Event `json:"events"`
	NextAfter int              `json:"nextAfter"`
	HasMore   bool             `json:"hasMore"`
}

func callMCP[T any](t *testing.T, session *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: %s", name, toolText(res))
	}
	var out T
	if err := json.Unmarshal([]byte(toolText(res)), &out); err != nil {
		t.Fatalf("decode %s: %v (%s)", name, err, toolText(res))
	}
	return out
}

func waitMCPTurn(t *testing.T, session *mcp.ClientSession, id, want string) mcpTurn {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		out := callMCP[mcpTurn](t, session, "get_turn", map[string]any{"turnId": id})
		if out.Status == want {
			return out
		}
		switch out.Status {
		case "done", "error", "canceled", "timeout":
			t.Fatalf("turn reached %s, want %s: %+v", out.Status, want, out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("turn %s did not reach %s", id, want)
	return mcpTurn{}
}

// Catches a blocking submit, execution tied to the caller connection, missing
// persisted result retrieval, and a lost session ID on continuation.
func TestMCPAsyncReconnectAndContinue(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("async", 150)
	session := h.connectMCP(t, h.userToken)
	prompt := strings.Repeat("work ", 24)
	started := callMCP[mcpTurn](t, session, "start_chat", map[string]any{
		"agent": ag.ID, "prompt": prompt, "idempotencyKey": "first-job",
	})
	if started.TurnID == "" || started.SessionID == "" || started.Replayed {
		t.Fatalf("invalid submission: %+v", started)
	}
	initial := callMCP[mcpTurn](t, session, "get_turn", map[string]any{"turnId": started.TurnID})
	if initial.Status != "queued" && initial.Status != "streaming" {
		t.Fatalf("submit waited for execution: %+v", initial)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	reconnected := h.connectMCP(t, h.userToken)
	finished := waitMCPTurn(t, reconnected, started.TurnID, "done")
	if finished.Result != "echo: "+prompt || finished.SessionID != started.SessionID {
		t.Fatalf("incorrect persisted result: %+v", finished)
	}
	replayed := callMCP[mcpTurn](t, reconnected, "start_chat", map[string]any{
		"agent": ag.ID, "prompt": prompt, "idempotencyKey": "first-job",
	})
	if replayed.TurnID != started.TurnID || !replayed.Replayed {
		t.Fatalf("duplicate submission executed twice: %+v", replayed)
	}
	if msg := toolError(t, reconnected, "start_chat", map[string]any{
		"agent": ag.ID, "prompt": "changed", "idempotencyKey": "first-job",
	}); !strings.Contains(msg, "different request") {
		t.Fatalf("changed idempotent payload: %s", msg)
	}
	continued := callMCP[mcpTurn](t, reconnected, "start_chat", map[string]any{
		"agent": ag.ID, "prompt": "follow up", "sessionId": started.SessionID,
	})
	finished = waitMCPTurn(t, reconnected, continued.TurnID, "done")
	if finished.SessionID != started.SessionID || !strings.Contains(finished.Result, "echo(resumed ") || !strings.HasSuffix(finished.Result, ": follow up") {
		t.Fatalf("conversation context was not resumed: %+v", finished)
	}
}

// Catches page overlap, skipped result events, and status reads that wait for
// execution instead of returning the available progress.
func TestMCPTurnEventsPagination(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("events", 100)
	session := h.connectMCP(t, h.userToken)
	prompt := strings.Repeat("chunk ", 20)
	started := callMCP[mcpTurn](t, session, "start_chat", map[string]any{"agent": ag.ID, "prompt": prompt})
	initial := callMCP[mcpEvents](t, session, "get_turn_events", map[string]any{"turnId": started.TurnID, "limit": 2})
	if initial.Status != "queued" && initial.Status != "streaming" {
		t.Fatalf("event snapshot waited for completion: %+v", initial)
	}
	waitMCPTurn(t, session, started.TurnID, "done")
	after := 0
	var events []protocol.Event
	for pages := 0; ; pages++ {
		if pages > 20 {
			t.Fatal("pagination did not terminate")
		}
		page := callMCP[mcpEvents](t, session, "get_turn_events", map[string]any{"turnId": started.TurnID, "after": after, "limit": 2})
		if page.TurnID != started.TurnID || page.SessionID != started.SessionID || page.Status != "done" || len(page.Events) > 2 {
			t.Fatalf("bad event page: %+v", page)
		}
		for _, ev := range page.Events {
			if ev.Seq != after+1 || ev.TurnID != started.TurnID {
				t.Fatalf("skipped/duplicated event after %d: %+v", after, ev)
			}
			after = ev.Seq
			events = append(events, ev)
		}
		if page.NextAfter != after {
			t.Fatalf("cursor = %d, want %d", page.NextAfter, after)
		}
		if !page.HasMore {
			break
		}
	}
	if got := eventText(events); got != "echo: "+prompt {
		t.Fatalf("paged text = %q", got)
	}
	if len(events) == 0 || events[len(events)-1].Type != protocol.EventResult {
		t.Fatalf("terminal result event missing: %+v", events)
	}
	tail := callMCP[mcpEvents](t, session, "get_turn_events", map[string]any{"turnId": started.TurnID, "after": after})
	if tail.Events == nil || len(tail.Events) != 0 || tail.HasMore || tail.NextAfter != after {
		t.Fatalf("bad empty tail: %+v", tail)
	}
}

// Catches scope bypasses and public-agent visibility being confused with
// permission to read or cancel somebody else's execution.
func TestMCPTurnPermissionsAndCancel(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("permissions", 100)
	key, err := h.client.CreateKey(h.ctx, "chat-only", protocol.ScopeMCPChat)
	if err != nil {
		t.Fatal(err)
	}
	owner := h.connectMCP(t, key.Token)
	started := callMCP[mcpTurn](t, owner, "start_chat", map[string]any{"agent": ag.ID, "prompt": strings.Repeat("long job ", 100)})
	readKey, err := h.client.CreateKey(h.ctx, "metadata-only", protocol.ScopeMCPRead)
	if err != nil {
		t.Fatal(err)
	}
	readOnly := h.connectMCP(t, readKey.Token)
	for _, name := range []string{"get_turn", "get_turn_events", "cancel_turn"} {
		if msg := toolError(t, readOnly, name, map[string]any{"turnId": started.TurnID}); !strings.Contains(msg, "mcp:chat") {
			t.Errorf("metadata-only %s: %s", name, msg)
		}
	}
	if msg := toolError(t, readOnly, "start_chat", map[string]any{"agent": ag.ID, "prompt": "work"}); !strings.Contains(msg, "mcp:chat") {
		t.Errorf("metadata-only submit: %s", msg)
	}
	_, bobToken := h.seedKey("bob", protocol.ScopeUser)
	bob := h.connectMCP(t, bobToken)
	for _, name := range []string{"get_turn", "get_turn_events", "cancel_turn"} {
		if msg := toolError(t, bob, name, map[string]any{"turnId": started.TurnID}); !strings.Contains(msg, "not found") {
			t.Errorf("foreign %s: %s", name, msg)
		}
	}
	// Chat-only credentials can read their own progress and stop their work.
	callMCP[mcpEvents](t, owner, "get_turn_events", map[string]any{"turnId": started.TurnID})
	canceled := callMCP[mcpTurn](t, owner, "cancel_turn", map[string]any{"turnId": started.TurnID})
	if canceled.Status != "canceling" || canceled.TurnID != started.TurnID {
		t.Fatalf("bad cancel acknowledgement: %+v", canceled)
	}
	finished := waitMCPTurn(t, owner, started.TurnID, "canceled")
	if finished.Error == "" {
		t.Fatal("canceled turn is missing its error")
	}
	if msg := toolError(t, owner, "cancel_turn", map[string]any{"turnId": started.TurnID}); !strings.Contains(msg, "not running") {
		t.Fatalf("terminal cancel: %s", msg)
	}
}

// Catches malformed input starting work and inconsistent validation between
// the synchronous and asynchronous entry points.
func TestMCPTurnValidation(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("validation", 1)
	session := h.connectMCP(t, h.userToken)
	for _, name := range []string{"chat", "start_chat"} {
		for _, prompt := range []string{"  ", "a\x00b", strings.Repeat("x", (1<<20)+1)} {
			toolError(t, session, name, map[string]any{"agent": ag.ID, "prompt": prompt})
		}
	}
	toolError(t, session, "start_chat", map[string]any{"agent": ag.ID, "prompt": "hi", "idempotencyKey": strings.Repeat("x", 129)})
	started := callMCP[mcpTurn](t, session, "start_chat", map[string]any{"agent": ag.ID, "prompt": "hi"})
	waitMCPTurn(t, session, started.TurnID, "done")
	for _, args := range []map[string]any{
		{"turnId": started.TurnID, "after": -1},
		{"turnId": started.TurnID, "limit": -1},
		{"turnId": started.TurnID, "limit": 501},
		{"turnId": " "},
	} {
		toolError(t, session, "get_turn_events", args)
	}
}

// Catches a retried key silently returning work from an explicitly different
// conversation, rather than rejecting the mismatched request.
func TestMCPAsyncIdempotencyBindsSession(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("idempotency-session", 1)
	session := h.connectMCP(t, h.userToken)
	first := callMCP[mcpTurn](t, session, "start_chat", map[string]any{
		"agent": ag.ID, "prompt": "same prompt", "idempotencyKey": "bound-key",
	})
	waitMCPTurn(t, session, first.TurnID, "done")
	other := callMCP[mcpTurn](t, session, "start_chat", map[string]any{"agent": ag.ID, "prompt": "another session"})
	waitMCPTurn(t, session, other.TurnID, "done")
	msg := toolError(t, session, "start_chat", map[string]any{
		"agent": ag.ID, "prompt": "same prompt", "idempotencyKey": "bound-key", "sessionId": other.SessionID,
	})
	if !strings.Contains(msg, "different request") {
		t.Fatalf("mismatched session replay: %s", msg)
	}
}

// Seeds durable output directly to exercise large transcripts without
// spending model time generating them. Retrieval still uses the real MCP
// transport, authorization, handlers and store.
func (h *harness) seedFinishedMCPOutput(events []protocol.Event) string {
	h.t.Helper()
	now := protocol.Now()
	ag := h.registerMock("stored-output")
	session := protocol.Session{ID: protocol.NewID("cs"), AgentID: ag.ID, UserID: h.user.ID, Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := h.store.CreateSession(h.ctx, session); err != nil {
		h.t.Fatal(err)
	}
	turn := protocol.Turn{ID: protocol.NewID("tn"), SessionID: session.ID, Seq: 1, Status: protocol.TurnStreaming, CreatedAt: now}
	if err := h.store.CreateTurn(h.ctx, turn); err != nil {
		h.t.Fatal(err)
	}
	for i, ev := range events {
		ev.Seq = i + 1
		if err := h.store.AppendTurnEvent(h.ctx, protocol.NewTurnEvent(turn.ID, ev, now)); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := h.store.FinishTurnAndSession(h.ctx, turn.ID, session.ID, protocol.TurnDone, "", len(events), 0, now, ""); err != nil {
		h.t.Fatal(err)
	}
	return turn.ID
}

// Catches the store's smaller page cap truncating a larger MCP page, stopping
// result aggregation early, and cutting a UTF-8 character at the result cap.
func TestMCPTurnLargeOutput(t *testing.T) {
	h := newHarness(t)
	events := make([]protocol.Event, 550)
	for i := range events {
		events[i] = protocol.Event{Type: protocol.EventText, Text: "draft "}
	}
	fullResult := strings.Repeat("界", 23000)
	events = append(events, protocol.Event{Type: protocol.EventResult, Text: fullResult})
	id := h.seedFinishedMCPOutput(events)
	session := h.connectMCP(t, h.userToken)
	out := callMCP[mcpTurn](t, session, "get_turn", map[string]any{"turnId": id})
	if !out.ResultTruncated || !utf8.ValidString(out.Result) || out.Result != strings.Repeat("界", 21845) {
		t.Fatalf("result length=%d, truncated=%v; want UTF-8 prefix of the final result", len(out.Result), out.ResultTruncated)
	}
	page := callMCP[mcpEvents](t, session, "get_turn_events", map[string]any{"turnId": id, "limit": 500})
	if len(page.Events) != 500 || page.NextAfter != 500 || !page.HasMore {
		t.Fatalf("large page: count=%d, cursor=%d, hasMore=%v", len(page.Events), page.NextAfter, page.HasMore)
	}
	tail := callMCP[mcpEvents](t, session, "get_turn_events", map[string]any{"turnId": id, "after": page.NextAfter, "limit": 500})
	if len(tail.Events) != 51 || tail.NextAfter != 551 || tail.HasMore || tail.Events[50].Text != fullResult {
		t.Fatalf("full result recovery: count=%d, cursor=%d, hasMore=%v", len(tail.Events), tail.NextAfter, tail.HasMore)
	}
}

func TestMCPTurnTextFallbackAcrossPages(t *testing.T) {
	h := newHarness(t)
	events := make([]protocol.Event, 250)
	for i := range events {
		events[i] = protocol.Event{Type: protocol.EventText, Text: "line\n"}
	}
	id := h.seedFinishedMCPOutput(events)
	session := h.connectMCP(t, h.userToken)
	out := callMCP[mcpTurn](t, session, "get_turn", map[string]any{"turnId": id})
	if out.Result != strings.Repeat("line\n", 250) || out.ResultTruncated {
		t.Fatalf("incomplete text fallback: %d bytes, truncated=%v", len(out.Result), out.ResultTruncated)
	}
}

// OAuth-only callers cannot use REST. The complete asynchronous workflow
// must therefore be available through MCP with mcp:chat alone.
func TestMCPAsyncOAuthClient(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("oauth-async", 1)
	session := h.connectMCP(t, h.loginOAuth(t, protocol.ScopeMCPChat))
	started := callMCP[mcpTurn](t, session, "start_chat", map[string]any{"agent": ag.ID, "prompt": "oauth work"})
	finished := waitMCPTurn(t, session, started.TurnID, "done")
	if finished.Result != "echo: oauth work" {
		t.Fatalf("OAuth result: %+v", finished)
	}
}
