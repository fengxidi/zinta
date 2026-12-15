package e2e

import (
	"strings"
	"testing"
	"time"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// TestIdempotencyKeyReplaysTurn: retrying a message with the same
// Idempotency-Key must attach to the original turn instead of starting a
// second one, both while it is running and after it finished (design §7.1.6).
func TestIdempotencyKeyReplaysTurn(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("idem", 100)
	prompt := "hello idempotent"

	type result struct {
		meta client.StreamMeta
		text string
	}
	firstDone := make(chan result, 1)
	firstEvent := make(chan struct{}, 1)
	go func() {
		var sb strings.Builder
		var meta client.StreamMeta
		_, _ = h.client.StreamAgentMessage(client.WithIdempotencyKey(h.ctx, "req-1"), ag.ID, prompt, "",
			func(ev protocol.Event) error {
				if ev.Type == protocol.EventText {
					sb.WriteString(ev.Text)
					select {
					case firstEvent <- struct{}{}:
					default:
					}
				}
				return nil
			}, &meta)
		firstDone <- result{meta, sb.String()}
	}()

	select {
	case <-firstEvent:
	case <-time.After(waitBudget):
		t.Fatal("first stream produced no event")
	}

	// Retry while the original turn is still streaming.
	var secondSB strings.Builder
	var second client.StreamMeta
	end, err := h.client.StreamAgentMessage(client.WithIdempotencyKey(h.ctx, "req-1"), ag.ID, prompt, "",
		func(ev protocol.Event) error {
			if ev.Type == protocol.EventText {
				secondSB.WriteString(ev.Text)
			}
			return nil
		}, &second)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !second.Replayed {
		t.Fatal("retry did not report X-Idempotent-Replay")
	}
	if end.Status != protocol.EndDone {
		t.Fatalf("retry end = %+v, want done", end)
	}

	first := <-firstDone
	if first.meta.TurnID != second.TurnID || first.meta.SessionID != second.SessionID {
		t.Fatalf("retry hit a different turn: first %s/%s, second %s/%s",
			first.meta.TurnID, first.meta.SessionID, second.TurnID, second.SessionID)
	}
	if first.text != secondSB.String() || first.text != "echo: "+prompt {
		t.Fatalf("text mismatch: first %q, second %q", first.text, secondSB.String())
	}

	// The session holds exactly one turn: the retry did not create another.
	page, err := h.client.ListSessionTurns(h.ctx, second.SessionID, 0, "")
	if err != nil {
		t.Fatalf("list turns: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("session has %d turns, want 1", len(page.Items))
	}

	// A retry after completion replays the stored turn without re-running it.
	var third client.StreamMeta
	var thirdSB strings.Builder
	end, err = h.client.StreamAgentMessage(client.WithIdempotencyKey(h.ctx, "req-1"), ag.ID, prompt, "",
		func(ev protocol.Event) error {
			if ev.Type == protocol.EventText {
				thirdSB.WriteString(ev.Text)
			}
			return nil
		}, &third)
	if err != nil {
		t.Fatalf("replay after finish: %v", err)
	}
	if !third.Replayed || third.TurnID != second.TurnID || end.Status != protocol.EndDone {
		t.Fatalf("late replay = %+v/%v, want replayed done turn %s", third, end, second.TurnID)
	}
	if thirdSB.String() != "echo: "+prompt {
		t.Fatalf("late replay text = %q", thirdSB.String())
	}

	// Reusing the key for a different request is a conflict, not a replay.
	if _, err := h.client.StreamAgentMessage(client.WithIdempotencyKey(h.ctx, "req-1"), ag.ID, "other prompt", "", nil, nil); !client.IsCode(err, protocol.CodeConflict) {
		t.Fatalf("key reuse err = %v, want conflict", err)
	}
}
