package e2e

import (
	"strings"
	"testing"
	"time"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// TestSessionPauseAndDelete: closing is the pause semantic (transcript kept,
// further turns refused), deleting removes the session with its turns and
// events, and a session cannot be deleted mid-turn (design §7.1.6).
func TestSessionPauseAndDelete(t *testing.T) {
	h := newHarness(t)
	ag := h.registerMock("lifespan")
	h.startRunner(h.ctx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	var meta client.StreamMeta
	if _, err := h.client.StreamAgentMessage(h.ctx, ag.ID, "hello", "", func(protocol.Event) error {
		return nil
	}, &meta); err != nil {
		t.Fatalf("chat: %v", err)
	}
	if meta.SessionID == "" || meta.TurnID == "" {
		t.Fatalf("missing ids: session=%q turn=%q", meta.SessionID, meta.TurnID)
	}

	// Pause: status becomes closed, the session stays listed, new turns are
	// refused with session_closed, and the transcript remains readable.
	if err := h.client.CloseSession(h.ctx, meta.SessionID); err != nil {
		t.Fatalf("pause: %v", err)
	}
	s, err := h.client.GetSession(h.ctx, meta.SessionID)
	if err != nil {
		t.Fatalf("get paused session: %v", err)
	}
	if s.Status != protocol.SessionClosed {
		t.Fatalf("paused session status = %q, want closed", s.Status)
	}
	page, err := h.client.ListSessions(h.ctx, ag.ID, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range page.Items {
		if item.ID == meta.SessionID && item.Status == protocol.SessionClosed {
			found = true
		}
	}
	if !found {
		t.Fatal("paused session is not listed as closed")
	}
	if _, err := h.client.StreamSessionMessage(h.ctx, meta.SessionID, "again", func(protocol.Event) error {
		return nil
	}, nil); !client.IsCode(err, protocol.CodeSessionClosed) {
		t.Fatalf("turn on paused session err = %v, want session_closed", err)
	}
	if events, _, err := h.client.TurnEvents(h.ctx, meta.TurnID, 0, 0); err != nil || len(events) == 0 {
		t.Fatalf("transcript after pause = %d events, err %v", len(events), err)
	}

	// Delete: session and its turns/events disappear.
	if err := h.client.DeleteSession(h.ctx, meta.SessionID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := h.client.GetSession(h.ctx, meta.SessionID); !client.IsCode(err, protocol.CodeNotFound) {
		t.Fatalf("get deleted session err = %v, want not_found", err)
	}
	if _, _, err := h.client.TurnEvents(h.ctx, meta.TurnID, 0, 0); !client.IsCode(err, protocol.CodeNotFound) {
		t.Fatalf("events of deleted session err = %v, want not_found", err)
	}

	// A running session must be stopped before it can be deleted.
	slow := h.startSlowRunner("lifespan-slow", 30)
	prompt := strings.Repeat("z", 600)
	seen := make(chan struct{}, 64)
	var slowMeta client.StreamMeta
	done := make(chan error, 1)
	go func() {
		_, err := h.client.StreamAgentMessage(h.ctx, slow.ID, prompt, "", func(protocol.Event) error {
			select {
			case seen <- struct{}{}:
			default:
			}
			return nil
		}, &slowMeta)
		done <- err
	}()
	select {
	case <-seen:
	case <-time.After(waitBudget):
		t.Fatal("no event arrived before the deadline")
	}
	if err := h.client.DeleteSession(h.ctx, slowMeta.SessionID); !client.IsCode(err, protocol.CodeBusy) {
		t.Fatalf("delete running session err = %v, want busy", err)
	}
	if err := h.client.CancelTurn(h.ctx, slowMeta.TurnID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("stream after cancel: %v", err)
	}
	waitTurnStatus(t, h.client, slowMeta.TurnID, protocol.TurnCanceled)
	if err := h.client.DeleteSession(h.ctx, slowMeta.SessionID); err != nil {
		t.Fatalf("delete canceled session: %v", err)
	}
}
