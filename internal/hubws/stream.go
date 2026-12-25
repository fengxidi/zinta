package hubws

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"zinta/internal/adapter"
	"zinta/internal/protocol"
)

// waiter tracks one in-flight turn between hub and runner.
type waiter struct {
	requestID string
	agentID   string
	runnerID  string
	conn      *conn

	events chan protocol.Event // buffered; closed when the turn terminates
	endCh  chan endInfo        // buffered 1; the runner-reported termination
	done   chan struct{}       // closed when the turn terminates

	mu       sync.Mutex
	closed   bool
	released bool
}

type endInfo struct {
	kind      string // turn_end | error
	message   string
	artifacts []string
}

// finish closes the event channel exactly once and publishes the outcome.
func (w *waiter) finish(info endInfo) {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	close(w.events)
	close(w.done)
	w.mu.Unlock()
	w.endCh <- info
}

// deliver forwards one event unless the turn already terminated.
func (w *waiter) deliver(ev protocol.Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	select {
	case w.events <- ev:
	case <-w.done:
	}
}

// takeRelease claims the one-shot queue release token.
func (w *waiter) takeRelease() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.released {
		return false
	}
	w.released = true
	return true
}

// Stream is the hub-side view of one in-flight turn handed to chatrunner.
type Stream struct {
	Events <-chan protocol.Event

	h *Hub
	w *waiter
}

// EndResult is the runner-reported termination of a turn.
type EndResult struct {
	Kind      string // turn_end | error
	Message   string
	Artifacts []string
}

// ExecuteOptions controls optional per-turn behavior on the runner channel.
type ExecuteOptions struct {
	Discussion       bool
	Workdir          string
	WorktreeRepoURL  string
	WorktreeRepoPath string
	WorktreeBranch   string
	CollectArtifacts bool
	Attachments      []protocol.Attachment
}

// Wait blocks until the turn terminates (runner end frame, runner loss or a
// hub-side forced termination).
func (s *Stream) Wait() EndResult {
	info := <-s.w.endCh
	return EndResult{Kind: info.kind, Message: info.message, Artifacts: append([]string(nil), info.artifacts...)}
}

// Approve sends the user's decision for one pending approval back to the
// runner that owns this turn. The adapter remains blocked until this frame is
// delivered and its callback returns.
func (s *Stream) Approve(approvalID string, decision protocol.ApprovalDecision, scope string) error {
	if approvalID == "" || !decision.Valid() {
		return fmt.Errorf("%w: invalid approval decision", protocol.ErrBadRequest)
	}
	if s == nil || s.w == nil || s.w.conn == nil {
		return fmt.Errorf("%w: approval request %q", protocol.ErrNotFound, approvalID)
	}
	if err := s.w.conn.send(protocol.Frame{
		Type:             protocol.FrameApprovalDecision,
		RequestID:        s.w.requestID,
		ApprovalID:       approvalID,
		ApprovalDecision: decision,
		ApprovalScope:    scope,
	}); err != nil {
		return fmt.Errorf("%w: runner connection lost: %v", protocol.ErrRunnerGone, err)
	}
	return nil
}

// Execute sends one turn down the reverse channel (design §7.2) and returns
// its event stream. Cancelling ctx sends a cancel frame; a hard deadline
// force-finishes so the waiter can never leak.
func (h *Hub) Execute(ctx context.Context, ag protocol.Agent, sessionID, prompt, nativeSession string, timeout time.Duration, mcp *protocol.MCPBinding, discussion ...bool) (*Stream, error) {
	opts := ExecuteOptions{}
	if len(discussion) > 0 {
		opts.Discussion = discussion[0]
	}
	return h.ExecuteWithOptions(ctx, ag, sessionID, prompt, nativeSession, timeout, mcp, opts)
}

// ExecuteWithOptions sends one turn and optionally requests a workdir override
// on the runner host. Pure discussion turns never receive a workdir override.
func (h *Hub) ExecuteWithOptions(ctx context.Context, ag protocol.Agent, sessionID, prompt, nativeSession string, timeout time.Duration, mcp *protocol.MCPBinding, opts ExecuteOptions) (*Stream, error) {
	pure := opts.Discussion
	c := h.connFor(ag.ID)
	if c == nil {
		return nil, fmt.Errorf("%w: agent %q has no runner connection", protocol.ErrOffline, ag.Name)
	}
	if pure {
		if ok, reason := adapter.DiscussionSupport(ag); !ok {
			return nil, fmt.Errorf("%w: %s", protocol.ErrAdapter, reason)
		}
		c.mu.Lock()
		supported := c.adapterCaps[ag.Type].Discussion
		c.mu.Unlock()
		if !supported {
			return nil, fmt.Errorf("%w: runner does not advertise discussion safety for %s; upgrade runner", protocol.ErrAdapter, ag.Type)
		}
		mcp = nil
	}
	sem := h.queue(ag.ID)
	select {
	case sem <- struct{}{}:
	default:
		return nil, fmt.Errorf("%w: agent %q queue is full", protocol.ErrBusy, ag.Name)
	}

	reqID := protocol.NewID("rq")
	w := &waiter{
		requestID: reqID,
		agentID:   ag.ID,
		runnerID:  c.runnerIDOf(),
		conn:      c,
		events:    make(chan protocol.Event, eventBuffer),
		endCh:     make(chan endInfo, 1),
		done:      make(chan struct{}),
	}
	h.mu.Lock()
	h.waiters[reqID] = w
	h.mu.Unlock()

	deadline := protocol.Now().Add(timeout)
	f := protocol.Frame{
		Discussion:       pure,
		Type:             protocol.FrameExecute,
		RequestID:        reqID,
		AgentName:        ag.Name,
		SessionID:        sessionID,
		Prompt:           prompt,
		Attachments:      opts.Attachments,
		NativeSessionID:  nativeSession,
		Workdir:          opts.Workdir,
		WorktreeRepoURL:  opts.WorktreeRepoURL,
		WorktreeRepoPath: opts.WorktreeRepoPath,
		WorktreeBranch:   opts.WorktreeBranch,
		CollectArtifacts: opts.CollectArtifacts,
		DeadlineAt:       &deadline,
	}
	if pure {
		f.Workdir = ""
	}
	if mcp != nil && mcp.URL != "" {
		f.MCPURL = mcp.URL
		f.MCPToken = mcp.Token
		f.MCPAgentID = mcp.AgentID
	}
	if err := c.send(f); err != nil {
		h.dropWaiter(reqID)
		h.releaseQueue(ag.ID)
		return nil, fmt.Errorf("%w: send execute: %v", protocol.ErrRunnerGone, err)
	}

	go func() {
		hard := time.NewTimer(timeout + 15*time.Second)
		defer hard.Stop()
		select {
		case <-ctx.Done():
			_ = c.send(protocol.Frame{Type: protocol.FrameCancel, RequestID: reqID})
			select { // short grace for the runner's own end frame
			case <-w.done:
			case <-time.After(10 * time.Second):
				h.dropWaiter(reqID)
				h.finishWaiter(w, endInfo{kind: protocol.EndKindError, message: "canceled locally"})
			}
		case <-w.done:
		case <-hard.C:
			h.dropWaiter(reqID)
			h.finishWaiter(w, endInfo{kind: protocol.EndKindError, message: "hub deadline exceeded"})
		}
	}()

	return &Stream{Events: w.events, h: h, w: w}, nil
}

// Check probes one agent's runner for liveness (design §7.1 /check).
func (h *Hub) Check(ctx context.Context, ag protocol.Agent) (bool, string) {
	c := h.connFor(ag.ID)
	if c == nil {
		return false, "no runner connection"
	}
	reqID := protocol.NewID("chk")
	ch := make(chan protocol.Frame, 1)
	h.mu.Lock()
	h.checks[reqID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.checks, reqID)
		h.mu.Unlock()
	}()
	if err := c.send(protocol.Frame{Type: protocol.FrameCheck, RequestID: reqID, AgentName: ag.Name}); err != nil {
		return false, "send failed: " + err.Error()
	}
	select {
	case f := <-ch:
		ok := f.OK != nil && *f.OK
		detail := f.Detail
		if detail == "" {
			if ok {
				detail = "ok"
			} else {
				detail = "check failed"
			}
		}
		return ok, detail
	case <-time.After(checkTimeout):
		return false, "check timeout"
	case <-ctx.Done():
		return false, "canceled"
	}
}

// Online reports whether a runner currently serves the agent.
func (h *Hub) Online(agentID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.agentConn[agentID] != nil
}

// Metrics snapshots every runner connection.
func (h *Hub) Metrics() []RunnerMetrics {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]RunnerMetrics, 0, len(h.metrics))
	for _, m := range h.metrics {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RunnerID < out[j].RunnerID })
	return out
}

func (h *Hub) connFor(agentID string) *conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.agentConn[agentID]
}

// queue returns the per-agent execute semaphore, creating it on first use.
func (h *Hub) queue(agentID string) chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	sem := h.sem[agentID]
	if sem == nil {
		sem = make(chan struct{}, h.queueSize)
		h.sem[agentID] = sem
	}
	return sem
}

func (h *Hub) releaseQueue(agentID string) {
	h.mu.Lock()
	sem := h.sem[agentID]
	h.mu.Unlock()
	if sem == nil {
		return
	}
	select {
	case <-sem:
	default:
	}
}

// finishWaiter terminates a waiter and releases its queue slot exactly once.
func (h *Hub) finishWaiter(w *waiter, info endInfo) {
	w.finish(info)
	if w.takeRelease() {
		h.releaseQueue(w.agentID)
	}
}

func (h *Hub) dropWaiter(reqID string) {
	h.mu.Lock()
	delete(h.waiters, reqID)
	h.mu.Unlock()
}

// SupportsDiscussion reports whether the currently attached runner advertises
// a task-scoped pure-text execution boundary for the agent's adapter type.
// An omitted capability means false, so older runners cannot silently execute
// a discussion turn through the regular private-chat path.
func (h *Hub) SupportsDiscussion(agent protocol.Agent) (bool, string) {
	c := h.connFor(agent.ID)
	if c == nil {
		return false, fmt.Sprintf("agent %q has no runner connection", agent.Name)
	}
	c.mu.Lock()
	supported := c.adapterCaps[agent.Type].Discussion
	c.mu.Unlock()
	if !supported {
		return false, fmt.Sprintf("runner for agent %q does not advertise discussion safety for %s; upgrade runner", agent.Name, agent.Type)
	}
	return true, ""
}
