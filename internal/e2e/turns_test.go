package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// registerMockDelay registers a ws mock agent that paces its reply, so tests
// can observe a turn while it is still running.
func (h *harness) registerMockDelay(name string, delayMs int) protocol.Agent {
	h.t.Helper()
	ag, err := h.client.CreateAgent(h.ctx, client.CreateAgentRequest{
		Name:       name,
		Type:       "mock",
		Visibility: protocol.VisibilityPublic,
		Conn: protocol.Conn{
			Mode:   protocol.ConnModeWS,
			Native: map[string]any{"delayMs": delayMs},
		},
	})
	if err != nil {
		h.t.Fatalf("create agent: %v", err)
	}
	return ag
}

// startSlowRunner registers a paced mock agent and brings a runner online.
func (h *harness) startSlowRunner(name string, delayMs int) protocol.Agent {
	h.t.Helper()
	ag := h.registerMockDelay(name, delayMs)
	ctx, cancel := context.WithCancel(context.Background())
	h.t.Cleanup(cancel)
	h.startRunner(ctx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)
	return ag
}

// waitTurnStatus polls until the turn reaches want (or the budget expires).
func waitTurnStatus(t *testing.T, c *client.Client, turnID, want string) protocol.Turn {
	t.Helper()
	deadline := time.Now().Add(waitBudget)
	var last protocol.Turn
	for time.Now().Before(deadline) {
		turn, err := c.GetTurn(context.Background(), turnID)
		if err == nil {
			last = turn
			if turn.Status == want {
				return turn
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("turn %s status = %q, want %q", turnID, last.Status, want)
	return last
}

// eventText concatenates the text events of a replayed turn.
func eventText(events []protocol.Event) string {
	var sb strings.Builder
	for _, ev := range events {
		if ev.Type == protocol.EventText {
			sb.WriteString(ev.Text)
		}
	}
	return sb.String()
}

// TestTurnSurvivesDisconnectAndReplays: a turn must finish even when the
// caller hangs up mid-stream, and its persisted events must be replayable
// afterwards (design §7.1.4).
func TestTurnSurvivesDisconnectAndReplays(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("durable", 20)

	prompt := strings.Repeat("abc", 120)
	reqCtx, reqCancel := context.WithCancel(h.ctx)
	var meta client.StreamMeta
	seen := make(chan struct{}, 64)
	done := make(chan error, 1)
	go func() {
		_, err := h.client.StreamAgentMessage(reqCtx, ag.ID, prompt, "", func(protocol.Event) error {
			select {
			case seen <- struct{}{}:
			default:
			}
			return nil
		}, &meta)
		done <- err
	}()

	select {
	case <-seen:
	case <-time.After(waitBudget):
		t.Fatal("no event arrived before the deadline")
	}
	reqCancel() // the client disappears mid-turn
	<-done

	if meta.TurnID == "" {
		t.Fatal("hub did not expose X-Turn-Id on the streaming response")
	}

	// The turn keeps running after the disconnect and still finishes.
	turn := waitTurnStatus(t, h.client, meta.TurnID, protocol.TurnDone)
	if turn.EventsCount == 0 {
		t.Fatal("finished turn has no persisted events")
	}

	events, end, err := h.client.TurnEvents(h.ctx, meta.TurnID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if end.Status != protocol.EndDone {
		t.Fatalf("replay end frame = %+v, want done", end)
	}
	if got := eventText(events); got != "echo: "+prompt {
		t.Fatalf("replayed text = %q, want the full echo", got)
	}

	// Replay resumes from a cursor instead of starting over.
	tail, tailEnd, err := h.client.TurnEvents(h.ctx, meta.TurnID, len(events)-2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 2 || tailEnd.Status != protocol.EndDone {
		t.Fatalf("tail replay = %d events, end %+v; want 2 events and done", len(tail), tailEnd)
	}

	// Another user cannot read someone else's turn.
	_, bobToken := h.seedKey("bob", protocol.ScopeUser)
	bob := client.New(h.srv.URL, bobToken)
	if _, err := bob.GetTurn(h.ctx, meta.TurnID); !client.IsCode(err, protocol.CodeNotFound) {
		t.Fatalf("foreign GET turn err = %v, want not_found", err)
	}
	if _, _, err := bob.TurnEvents(h.ctx, meta.TurnID, 0, 0); !client.IsCode(err, protocol.CodeNotFound) {
		t.Fatalf("foreign replay err = %v, want not_found", err)
	}
}

// TestTurnCancel: POST /turns/{id}/cancel stops a running turn and settles it
// as canceled (design §7.1.5).
func TestTurnCancel(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("cancelable", 30)

	prompt := strings.Repeat("x", 600)
	var meta client.StreamMeta
	seen := make(chan struct{}, 64)
	type result struct {
		end protocol.EndFrame
		err error
	}
	res := make(chan result, 1)
	go func() {
		end, err := h.client.StreamAgentMessage(h.ctx, ag.ID, prompt, "", func(protocol.Event) error {
			select {
			case seen <- struct{}{}:
			default:
			}
			return nil
		}, &meta)
		res <- result{end, err}
	}()

	select {
	case <-seen:
	case <-time.After(waitBudget):
		t.Fatal("no event arrived before the deadline")
	}
	if err := h.client.CancelTurn(h.ctx, meta.TurnID); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	select {
	case r := <-res:
		if r.err != nil {
			t.Fatalf("stream error after cancel: %v", r.err)
		}
		if r.end.Status != protocol.EndCanceled {
			t.Fatalf("end frame after cancel = %+v, want canceled", r.end)
		}
	case <-time.After(waitBudget):
		t.Fatal("canceled turn did not finish")
	}

	waitTurnStatus(t, h.client, meta.TurnID, protocol.TurnCanceled)

	events, end, err := h.client.TurnEvents(h.ctx, meta.TurnID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("canceled turn persisted no events")
	}
	if end.Status != protocol.EndCanceled {
		t.Fatalf("replayed end frame = %+v, want canceled", end)
	}

	// A finished turn can no longer be canceled.
	if err := h.client.CancelTurn(h.ctx, meta.TurnID); !client.IsCode(err, protocol.CodeConflict) {
		t.Fatalf("second cancel err = %v, want conflict", err)
	}
}

// TestTurnAttachWhileRunning: a client that lost its stream can re-attach to
// the running turn and receive the remaining events live.
func TestTurnAttachWhileRunning(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("attachable", 40)

	prompt := strings.Repeat("y", 40*24) // ~40 paced events
	reqCtx, reqCancel := context.WithCancel(h.ctx)
	var meta client.StreamMeta
	seen := make(chan struct{}, 64)
	firstDone := make(chan error, 1)
	go func() {
		_, err := h.client.StreamAgentMessage(reqCtx, ag.ID, prompt, "", func(protocol.Event) error {
			select {
			case seen <- struct{}{}:
			default:
			}
			return nil
		}, &meta)
		firstDone <- err
	}()

	// Hang up after two events so a good part of the turn is still ahead.
	<-seen
	<-seen
	reqCancel()
	<-firstDone

	replayDone := make(chan struct{})
	var (
		events []protocol.Event
		end    protocol.EndFrame
		err    error
	)
	go func() {
		events, end, err = h.client.TurnEvents(h.ctx, meta.TurnID, 0, 0)
		close(replayDone)
	}()

	// While the re-attached replay is blocked on the live stream the turn must
	// still be running.
	turn, gerr := h.client.GetTurn(h.ctx, meta.TurnID)
	if gerr != nil {
		t.Fatal(gerr)
	}
	if turn.Status != protocol.TurnStreaming {
		t.Fatalf("turn status while streaming = %q, want streaming", turn.Status)
	}

	select {
	case <-replayDone:
	case <-time.After(waitBudget):
		t.Fatal("attached stream did not finish")
	}
	if err != nil {
		t.Fatal(err)
	}
	if end.Status != protocol.EndDone {
		t.Fatalf("attached end frame = %+v, want done", end)
	}
	if got := eventText(events); got != "echo: "+prompt {
		t.Fatalf("attached text = %q, want the full echo", got)
	}
}

// TestSessionTurnsAndPagination: turns are listed per session and replayed in
// bounded pages.
func TestSessionTurnsAndPagination(t *testing.T) {
	h := newHarness(t)
	ag := h.registerMock("paginated")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.startRunner(ctx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	end, _ := collectText(h.ctx, h.client, ag.ID, "first")
	if end.SessionID == "" {
		t.Fatal("first turn missing sessionId")
	}
	if _, err := h.client.StreamSessionMessage(h.ctx, end.SessionID, "second", nil, nil); err != nil {
		t.Fatal(err)
	}

	page, err := h.client.ListSessionTurns(h.ctx, end.SessionID, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("session turns = %d, want 2", len(page.Items))
	}
	if page.Items[0].Seq != 2 || page.Items[1].Seq != 1 {
		t.Fatalf("turn seqs = %d,%d; want 2,1 (newest first)", page.Items[0].Seq, page.Items[1].Seq)
	}

	turnID := page.Items[0].ID
	first, endFrame, err := h.client.TurnEvents(h.ctx, turnID, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 {
		t.Fatalf("paged replay = %d events, want 1", len(first))
	}
	if endFrame.Status != "" {
		t.Fatalf("truncated replay must omit the end frame, got %+v", endFrame)
	}
	rest, restEnd, err := h.client.TurnEvents(h.ctx, turnID, 1, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if restEnd.Status != protocol.EndDone {
		t.Fatalf("tail end frame = %+v, want done", restEnd)
	}
	if len(rest) == 0 {
		t.Fatal("tail replay returned no events")
	}
}
