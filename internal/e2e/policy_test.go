package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// registerPolicyAgent registers a ws mock agent carrying a hub policy.
func (h *harness) registerPolicyAgent(name string, delayMs int, policy protocol.AgentPolicy) protocol.Agent {
	h.t.Helper()
	ag, err := h.client.CreateAgent(h.ctx, client.CreateAgentRequest{
		Name:       name,
		Type:       "mock",
		Visibility: protocol.VisibilityPrivate,
		Conn: protocol.Conn{
			Mode:   protocol.ConnModeWS,
			Native: map[string]any{"delayMs": delayMs},
		},
		Policy: policy,
	})
	if err != nil {
		h.t.Fatalf("create policy agent: %v", err)
	}
	return ag
}

// TestAgentPolicyMaxTurns: the hub refuses a follow-up turn once the session
// reached the agent's turn budget (409 conflict), and a fresh session works.
func TestAgentPolicyMaxTurns(t *testing.T) {
	h := newHarness(t)
	ag := h.registerPolicyAgent("limited", 1, protocol.AgentPolicy{MaxTurnsPerSession: 1})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.startRunner(ctx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	var meta client.StreamMeta
	if _, err := h.client.StreamAgentMessage(h.ctx, ag.ID, "first", "", func(protocol.Event) error { return nil }, &meta); err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if meta.SessionID == "" {
		t.Fatal("no session id")
	}

	_, err := h.client.StreamAgentMessage(h.ctx, ag.ID, "second", meta.SessionID, func(protocol.Event) error { return nil }, nil)
	if err == nil || !strings.Contains(err.Error(), "policy limit") {
		t.Fatalf("second turn err = %v, want policy limit conflict", err)
	}
	if !client.IsCode(err, protocol.CodeConflict) {
		t.Fatalf("second turn err = %v, want conflict code", err)
	}

	// A new session is allowed again.
	if _, err := h.client.StreamAgentMessage(h.ctx, ag.ID, "fresh session", "", func(protocol.Event) error { return nil }, nil); err != nil {
		t.Fatalf("fresh session turn: %v", err)
	}
}

// TestAgentPolicyMaxDuration: a turn exceeding the policy budget is cut to a
// timeout terminal state even though the adapter's own timeout is longer.
func TestAgentPolicyMaxDuration(t *testing.T) {
	h := newHarness(t)
	// 9 chunks * 150ms ≈ 1.35s of work, policy budget 1s.
	ag := h.registerPolicyAgent("slow-limited", 150, protocol.AgentPolicy{MaxDurationSeconds: 1})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h.startRunner(ctx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	var meta client.StreamMeta
	prompt := strings.Repeat("abcdefghij", 40)
	start := time.Now()
	_, _ = h.client.StreamAgentMessage(h.ctx, ag.ID, prompt, "", func(protocol.Event) error { return nil }, &meta)
	if meta.TurnID == "" {
		t.Fatal("no turn id")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("turn ran %s despite 1s policy", elapsed)
	}
	turn := waitTurnStatus(t, h.client, meta.TurnID, protocol.TurnTimeout)
	if turn.Error == "" {
		t.Fatal("timeout turn has no error text")
	}
}
