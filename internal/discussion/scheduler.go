package discussion

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"agentregistry/internal/chatrunner"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

const (
	bridgeBatchSize   = 32
	bridgeBatchWindow = 50 * time.Millisecond
)

func (s *Service) run(run *liveDiscussion, id, retryID string) {
	ctx := run.ctx
	err := s.schedule(ctx, id, retryID, run.mcp)
	if err != nil {
		s.opts.Logger.Warn("discussion scheduling stopped", "discussion", id, "error", err)
	}
	_, finishErr := s.mutate(context.Background(), id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		if !protocol.DiscussionActive(d.Status) {
			return nil, nil
		}
		status := "completed"
		switch {
		case d.Status == "canceling":
			status = "canceled"
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			status = "timed_out"
		case ctx.Err() != nil:
			status = "interrupted"
		case err != nil:
			status = "failed"
		default:
			r := activeRevision(d)
			if len(successful(latest(*d, 1, "member"))) == 0 {
				status = "failed"
			} else if r == nil || r.Summary == "" || len(limitations(*d)) > 0 {
				status = "partial"
			}
		}
		for i := range d.Executions {
			e := &d.Executions[i]
			if protocol.ExecutionActive(e.Status) {
				e.Status = status
				if status == "failed" {
					e.Error = fmt.Sprint(err)
				}
			}
		}
		d.Status = status
		if r := activeRevision(d); r != nil {
			r.Status = status
			r.Limitations = limitations(*d)
			if err != nil {
				r.Limitations = append(r.Limitations, err.Error())
			}
			if r.Summary == "" {
				r.Limitations = append(r.Limitations, "尚无最终总结；已有成员发言仍可查阅。")
			}
		}
		return event("discussion_finished"), nil
	})
	if finishErr != nil {
		s.opts.Logger.Error("discussion final persistence failed", "discussion", id, "error", finishErr)
	}
}

func (s *Service) schedule(ctx context.Context, id, retryID string, mcp *protocol.MCPBinding) error {
	d, err := s.mutate(ctx, id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		if d.Status == "canceling" {
			return nil, context.Canceled
		}
		d.Status = "running"
		activeRevision(d).Status = "running"
		return event("discussion_started"), nil
	})
	if err != nil {
		return err
	}
	if retryID == "resume-boundary" {
		if len(latest(d, 1, "member")) == 0 {
			if err = s.round(ctx, id, 1, mcp); err != nil {
				return err
			}
		}
		d, err = s.st.DiscussionByID(ctx, id)
		if err != nil {
			return err
		}
		if d.MaxRounds == 2 && len(latest(d, 2, "member")) == 0 && len(successful(latest(d, 1, "member"))) >= 2 {
			if err = s.round(ctx, id, 2, mcp); err != nil {
				return err
			}
		}
	} else if retryID != "" {
		prev := execution(&d, retryID)
		if prev == nil {
			return protocol.ErrNotFound
		}
		next := *prev
		next.ID = protocol.NewID("dx")
		next.Revision = d.ActiveRevision
		next.Attempt = prev.Attempt + 1
		next.Status = "pending"
		next.TurnID = ""
		next.SessionID = ""
		next.Output = ""
		next.Error = ""
		next.LastTurnSeq = 0
		next.CreatedAt = protocol.Now()
		// Retry consumes the original frozen input, so later peer answers cannot change its question.
		_, err = s.prepare(ctx, id, []protocol.DiscussionExecution{next}, phaseFor(next.Round, next.Kind))
		if err != nil {
			return err
		}
		if err = s.execute(ctx, id, next.ID, mcp); err != nil {
			return err
		}
		if next.Kind == "summary" {
			return s.publishSummary(ctx, id, next.ID)
		}
	} else {
		if err = s.round(ctx, id, 1, mcp); err != nil {
			return err
		}
		d, err = s.st.DiscussionByID(ctx, id)
		if err != nil {
			return err
		}
		if d.MaxRounds == 2 && len(successful(latest(d, 1, "member"))) >= 2 {
			if err = s.round(ctx, id, 2, mcp); err != nil {
				return err
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	d, err = s.st.DiscussionByID(ctx, id)
	if err != nil {
		return err
	}
	if len(successful(latest(d, 1, "member"))) == 0 {
		return nil
	}
	var moderator protocol.GroupMember
	for _, m := range d.Members {
		if m.AgentID == d.ModeratorAgentID {
			moderator = m
		}
	}
	if moderator.AgentID == "" {
		return bad("主持人不在讨论成员中")
	}
	body, err := prompt(d, moderator, 0, "summary", s.parentSummary(ctx, d))
	if err != nil {
		return err
	}
	e := newExecution(d, moderator, 0, "summary", body)
	_, err = s.prepare(ctx, id, []protocol.DiscussionExecution{e}, "summary")
	if err != nil {
		return err
	}
	if err = s.execute(ctx, id, e.ID, mcp); err != nil {
		return err
	}
	return s.publishSummary(ctx, id, e.ID)
}
func phaseFor(round int, kind string) string {
	if kind == "summary" {
		return "summary"
	}
	return fmt.Sprintf("round_%d", round)
}
func newExecution(d protocol.Discussion, m protocol.GroupMember, round int, kind, body string) protocol.DiscussionExecution {
	return protocol.DiscussionExecution{ID: protocol.NewID("dx"), Revision: d.ActiveRevision, Round: round, AgentID: m.AgentID, AgentName: m.Name, Role: m.Role, Kind: kind, Attempt: 1, Status: "pending", Input: body, InputHash: hash(body), CreatedAt: protocol.Now()}
}

func (s *Service) parentSummary(ctx context.Context, d protocol.Discussion) string {
	if d.ParentDiscussionID == "" {
		return ""
	}
	parent, err := s.st.DiscussionByID(ctx, d.ParentDiscussionID)
	if err != nil {
		return ""
	}
	return summaryOf(parent)
}

func (s *Service) prepare(ctx context.Context, id string, es []protocol.DiscussionExecution, phase string) (protocol.Discussion, error) {
	return s.mutate(ctx, id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if d.Status != "running" {
			return nil, context.Canceled
		}
		if d.CallCount+len(es) > 2*(len(d.Members)*d.MaxRounds+1) {
			return nil, fmt.Errorf("%w: 调用额度已耗尽", protocol.ErrConflict)
		}
		d.Phase = phase
		d.CallCount += len(es)
		d.Executions = append(d.Executions, es...)
		return event("phase_started"), nil
	})
}

func (s *Service) round(ctx context.Context, id string, round int, mcp *protocol.MCPBinding) error {
	d, err := s.st.DiscussionByID(ctx, id)
	if err != nil {
		return err
	}
	es := []protocol.DiscussionExecution{}
	for _, m := range d.Members {
		if round == 2 {
			eligible := false
			for _, prev := range successful(latest(d, 1, "member")) {
				if prev.AgentID == m.AgentID {
					eligible = true
				}
			}
			if !eligible {
				continue
			}
		}
		body, err := prompt(d, m, round, "member", s.parentSummary(ctx, d))
		if err != nil {
			return err
		}
		es = append(es, newExecution(d, m, round, "member", body))
	}
	if _, err = s.prepare(ctx, id, es, phaseFor(round, "member")); err != nil {
		return err
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(es))
	for _, e := range es {
		wg.Add(1)
		go func(e protocol.DiscussionExecution) { defer wg.Done(); errs <- s.execute(ctx, id, e.ID, mcp) }(e)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			return e
		}
	}
	return ctx.Err()
}

func (s *Service) publishSummary(ctx context.Context, id, executionID string) error {
	_, err := s.mutate(ctx, id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		e := execution(d, executionID)
		if e == nil {
			return nil, protocol.ErrNotFound
		}
		if e.Status != "succeeded" {
			return nil, nil
		}
		r := activeRevision(d)
		r.Summary = e.Output
		r.SummaryTurnID = e.TurnID
		r.Limitations = limitations(*d)
		return event("summary_ready"), nil
	})
	return err
}

func (s *Service) continueSession(ctx context.Context, d protocol.Discussion, e protocol.DiscussionExecution) string {
	if e.Kind == "summary" || e.Attempt > 1 {
		return ""
	}
	if e.Round == 2 {
		for _, prev := range successful(latest(d, 1, "member")) {
			if prev.AgentID == e.AgentID {
				return prev.SessionID
			}
		}
	}
	if d.ParentDiscussionID != "" {
		parent, err := s.st.DiscussionByID(ctx, d.ParentDiscussionID)
		if err != nil {
			return ""
		}
		// Reuse only a successful, active session whose role still agrees.
		for i := len(parent.Executions) - 1; i >= 0; i-- {
			v := parent.Executions[i]
			if v.Kind == "member" && v.AgentID == e.AgentID && v.Role == e.Role && v.Status == "succeeded" {
				ss, err := s.st.SessionByID(ctx, v.SessionID)
				if err == nil && ss.Status == protocol.SessionActive {
					return ss.ID
				}
			}
		}
	}
	return ""
}

func (s *Service) execute(ctx context.Context, id, executionID string, mcp *protocol.MCPBinding) error {
	d, err := s.st.DiscussionByID(ctx, id)
	if err != nil {
		return err
	}
	ref := execution(&d, executionID)
	if ref == nil {
		return protocol.ErrNotFound
	}
	e := *ref
	fail := func(cause error) error {
		status := "failed"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			status = "timed_out"
		} else if ctx.Err() != nil {
			status = "canceled"
		}
		return s.finishExecution(id, e.ID, status, cause.Error())
	}
	if ctx.Err() != nil {
		return fail(ctx.Err())
	}
	user, err := s.st.UserByID(ctx, d.OwnerUserID)
	if err != nil {
		return fail(err)
	}
	if user.IsDisabled {
		return fail(protocol.ErrForbidden)
	}
	a, err := s.st.AgentByID(ctx, e.AgentID)
	if err != nil {
		return fail(err)
	}
	if err = s.validateAgent(ctx, user.ID, a, d.AllowTools); err != nil {
		return fail(err)
	}
	if s.opts.AllowTurn != nil && !s.opts.AllowTurn(user.ID) {
		return fail(protocol.ErrRateLimited)
	}
	sessionID := s.continueSession(ctx, d, e)
	if sessionID == "" {
		now := protocol.Now()
		sessionID = protocol.NewID("cs")
		if err = store.CreateScopedSession(ctx, s.st, protocol.Session{ID: sessionID, AgentID: e.AgentID, UserID: user.ID, Title: bounded(d.Topic, 240), Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}); err != nil {
			return fail(err)
		}
	}
	_, err = s.mutate(ctx, id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		if d.Status != "running" || ctx.Err() != nil {
			return nil, context.Canceled
		}
		v := execution(d, e.ID)
		v.SessionID = sessionID
		v.Status = "submitted"
		return []protocol.DiscussionEvent{{Type: "execution_submitted", ExecutionID: e.ID, AgentID: e.AgentID}}, nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		return err
	}
	t, err := s.start(ctx, chatrunner.Request{User: user, Agent: a, Prompt: e.Input, SessionID: sessionID, IdempotencyKey: "discussion-" + e.ID, Discussion: true, AllowTools: d.AllowTools, MCP: mcp})
	if err != nil {
		return fail(err)
	}
	// ChatRunner deliberately detaches its lifetime from the caller. Forward cancellation explicitly,
	// including cancellation that happened while Start was creating the underlying turn.
	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			t.Cancel()
		case <-stopWatch:
		}
	}()
	defer close(stopWatch)
	_, err = s.mutate(context.Background(), id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		v := execution(d, e.ID)
		v.TurnID = t.turnID
		v.SessionID = t.sessionID
		return []protocol.DiscussionEvent{{Type: "execution_submitted", ExecutionID: e.ID, AgentID: e.AgentID, TurnID: t.turnID}}, nil
	})
	if err != nil {
		t.Cancel()
		t.Wait()
		return err
	}
	// Drain until the Turn is terminal, even after cancellation, to persist the final child references.
	recvErr, consumeErr := s.consumeTurnEvents(id, e.ID, t)
	if consumeErr != nil {
		t.Cancel()
		t.Wait()
		if recvErr {
			return fail(consumeErr)
		}
		return consumeErr
	}
	end := t.Wait()
	status := "failed"
	switch end.Status {
	case protocol.EndDone:
		status = "succeeded"
	case protocol.EndCanceled:
		status = "canceled"
	case protocol.EndTimeout:
		status = "timed_out"
	}
	if status == "succeeded" {
		current, loadErr := s.st.DiscussionByID(context.Background(), id)
		if loadErr != nil {
			return loadErr
		}
		if v := execution(&current, e.ID); v != nil && v.Output == "" {
			status = "failed"
			end.Error = "Agent 未返回可见回答"
		}
	}
	return s.finishExecution(id, e.ID, status, end.Error)
}

func (s *Service) bridge(ctx context.Context, id, executionID string, ev protocol.Event) error {
	return s.bridgeBatch(ctx, id, executionID, []protocol.Event{ev})
}

func batchableEvent(kind protocol.EventKind) bool {
	return kind == protocol.EventText || kind == protocol.EventThinking
}

// consumeTurnEvents coalesces high-frequency stream deltas into one snapshot
// transaction while preserving one ordered discussion-event reference per child
// Turn event. Approvals, tool activity and terminal frames flush immediately.
func (s *Service) consumeTurnEvents(id, executionID string, t turnHandle) (bool, error) {
	after := 0
	batch := make([]protocol.Event, 0, bridgeBatchSize)
	var deadline time.Time
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := s.bridgeBatch(context.Background(), id, executionID, batch)
		batch = batch[:0]
		deadline = time.Time{}
		return err
	}
	for {
		recvCtx := context.Background()
		cancel := func() {}
		if !deadline.IsZero() {
			wait := time.Until(deadline)
			if wait <= 0 {
				if err := flush(); err != nil {
					return false, err
				}
				continue
			}
			recvCtx, cancel = context.WithTimeout(context.Background(), wait)
		}
		ev, ok, err := t.Recv(recvCtx, after)
		cancel()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				if flushErr := flush(); flushErr != nil {
					return false, flushErr
				}
				continue
			}
			return true, err
		}
		if !ok {
			return false, flush()
		}
		batch = append(batch, ev)
		after = ev.Seq
		if deadline.IsZero() {
			deadline = time.Now().Add(bridgeBatchWindow)
		}
		if len(batch) >= bridgeBatchSize || !batchableEvent(ev.Type) {
			if err := flush(); err != nil {
				return false, err
			}
		}
	}
}

func (s *Service) bridgeBatch(ctx context.Context, id, executionID string, events []protocol.Event) error {
	if len(events) == 0 {
		return nil
	}
	_, err := s.mutate(ctx, id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		e := execution(d, executionID)
		if e == nil {
			return nil, protocol.ErrNotFound
		}
		next := e.LastTurnSeq
		accepted := make([]protocol.Event, 0, len(events))
		for _, ev := range events {
			if ev.Seq <= next {
				continue
			}
			if ev.Seq != next+1 {
				return nil, fmt.Errorf("child event sequence gap: %d after %d", ev.Seq, next)
			}
			next = ev.Seq
			accepted = append(accepted, ev)
		}
		if len(accepted) == 0 {
			return nil, nil
		}
		refs := make([]protocol.DiscussionEvent, 0, len(accepted))
		for _, ev := range accepted {
			switch ev.Type {
			case protocol.EventText:
				e.Output = appendOutput(e.Output, ev.Text)
				e.Status = "running"
			case protocol.EventResult:
				if ev.Text != "" {
					e.Output = bounded(ev.Text, outputLimit)
				}
			case protocol.EventApprovalRequest:
				e.Status = "waiting_approval"
			case protocol.EventApprovalResolved:
				e.Status = "running"
			case protocol.EventError:
				e.Error = ev.Text
			}
			refs = append(refs, protocol.DiscussionEvent{Type: "execution_event", ExecutionID: e.ID, AgentID: e.AgentID, TurnID: e.TurnID, TurnSeq: ev.Seq})
		}
		e.LastTurnSeq = next
		return refs, nil
	})
	return err
}

func (s *Service) finishExecution(id, executionID, status, message string) error {
	_, err := s.mutate(context.Background(), id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		e := execution(d, executionID)
		if e == nil {
			return nil, protocol.ErrNotFound
		}
		e.Status = status
		e.Error = message
		return []protocol.DiscussionEvent{{Type: "execution_finished", ExecutionID: e.ID, AgentID: e.AgentID, TurnID: e.TurnID}}, nil
	})
	return err
}
