// Package chatrunner schedules chat turns: session bookkeeping, per-session
// concurrency control, timeouts, native session id backfill and audit
// (design §7.1, §10). Execution is delegated to a runner over hubws for
// ws-connector agents, or to the http driver in-process for http-direct ones.
package chatrunner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/hubws"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// DefaultTimeout is used when an agent's config does not specify one (design §6.4).
const DefaultTimeout = 10 * time.Minute

// digestLimit bounds the stored prompt excerpt (design §3.4).
const digestLimit = 512

// Service coordinates turns between the API layer and runners.
type Service struct {
	st        store.Store
	hub       *hubws.Hub
	log       *slog.Logger
	startedAt time.Time

	mu   sync.Mutex
	busy map[string]bool // sessionID -> turn in flight
}

// New builds the service.
func New(st store.Store, hub *hubws.Hub, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		st:        st,
		hub:       hub,
		log:       log,
		startedAt: protocol.Now(),
		busy:      map[string]bool{},
	}
}

// Request describes one turn to start.
type Request struct {
	User      protocol.User
	Agent     protocol.Agent
	Prompt    string
	SessionID string // empty = create a new session
	IP        string // for audit
}

// Stream is the API-layer view of a running turn.
type Stream struct {
	Events    <-chan protocol.Event
	TurnID    string
	SessionID string

	done  chan struct{}
	state EndState

	svc *Service
}

// EndState is the final outcome of a turn.
type EndState struct {
	Status          string // done | error | canceled | timeout
	Error           string
	NativeSessionID string
}

// Wait blocks until the turn finished and returns its final state.
func (s *Stream) Wait() EndState {
	<-s.done
	return s.state
}

// Start validates the request, creates bookkeeping records and launches the
// turn. The returned Stream must be drained (or its context cancelled) by the
// caller; Wait() releases the session lock.
func (s *Service) Start(ctx context.Context, req Request) (*Stream, error) {
	session, err := s.resolveSession(ctx, req)
	if err != nil {
		return nil, err
	}

	// One turn per session at a time (design §7.1, 409 busy).
	s.mu.Lock()
	if s.busy[session.ID] {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: session %q already has a running turn", protocol.ErrBusy, session.ID)
	}
	s.busy[session.ID] = true
	s.mu.Unlock()

	maxSeq, err := s.st.MaxTurnSeq(ctx, session.ID)
	if err != nil {
		s.unlockSession(session.ID)
		return nil, fmt.Errorf("store: max turn seq: %w", err)
	}

	turn := protocol.Turn{
		ID:           protocol.NewID("tn"),
		SessionID:    session.ID,
		Seq:          maxSeq + 1,
		PromptDigest: digest(req.Prompt),
		Status:       protocol.TurnQueued,
		CreatedAt:    protocol.Now(),
	}
	if err := s.st.CreateTurn(ctx, turn); err != nil {
		s.unlockSession(session.ID)
		return nil, fmt.Errorf("store: create turn: %w", err)
	}
	if err := s.st.AppendAudit(ctx, protocol.AuditEntry{
		At: protocol.Now(), UserID: req.User.ID, Action: protocol.AuditChat,
		Target: req.Agent.ID, IP: req.IP,
		Meta: map[string]any{"sessionId": session.ID, "turnId": turn.ID, "agent": req.Agent.Name},
	}); err != nil {
		s.log.Warn("chatrunner: audit write failed", "turn", turn.ID, "err", err)
	}
	timeout := agentTimeout(req.Agent)
	tctx, cancel := context.WithTimeout(ctx, timeout)

	src, err := s.dispatch(tctx, req, session, turn)
	if err != nil {
		cancel()
		now := protocol.Now()
		_ = s.st.FinishTurn(ctx, turn.ID, protocol.TurnError, err.Error(), 0, 0, now)
		s.unlockSession(session.ID)
		return nil, err
	}

	events := make(chan protocol.Event, 64)
	st := &Stream{
		Events:    events,
		TurnID:    turn.ID,
		SessionID: session.ID,
		done:      make(chan struct{}),
		svc:       s,
	}

	go s.consume(tctx, cancel, req, session, turn, src, events, st)
	return st, nil
}

// dispatch picks the execution path for the agent type.
func (s *Service) dispatch(ctx context.Context, req Request, session protocol.Session, turn protocol.Turn) (<-chan protocol.Event, error) {
	if req.Agent.Conn.Mode == protocol.ConnModeHTTP {
		return s.dispatchHTTP(ctx, req, session)
	}
	stream, err := s.hub.Execute(ctx, req.Agent, req.Prompt, session.NativeSessionID, agentTimeout(req.Agent))
	if err != nil {
		return nil, err
	}
	return stream.Events, nil
}

// dispatchHTTP runs a http-direct agent in the hub process (design §6.5).
func (s *Service) dispatchHTTP(ctx context.Context, req Request, session protocol.Session) (<-chan protocol.Event, error) {
	cfg := adapter.Config{Raw: req.Agent.Conn.Native}
	drv, err := adapter.Open(req.Agent.Type, cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", protocol.ErrAdapter, err)
	}
	seq, err := drv.ChatStream(ctx, cfg, adapter.ChatRequest{
		Prompt:          req.Prompt,
		NativeSessionID: session.NativeSessionID,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", protocol.ErrAdapter, err)
	}
	out := make(chan protocol.Event, 64)
	go func() {
		defer close(out)
		for ev := range seq {
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// consume drains upstream events, mirrors them to the API layer, and settles
// the turn bookkeeping exactly once.
func (s *Service) consume(ctx context.Context, cancel context.CancelFunc, req Request,
	session protocol.Session, turn protocol.Turn, src <-chan protocol.Event,
	events chan<- protocol.Event, st *Stream) {

	defer cancel()
	defer close(st.done)
	defer close(events)
	defer s.unlockSession(session.ID)

	started := protocol.Now()
	if err := s.st.MarkTurnStarted(context.Background(), turn.ID, started); err != nil {
		s.log.Warn("chatrunner: mark started", "turn", turn.ID, "err", err)
	}

	var (
		nativeID string
		count    int
		textLen  int
		errMsg   string
	)

	for ev := range src {
		switch ev.Type {
		case protocol.EventResult:
			if ev.SessionID != "" {
				nativeID = ev.SessionID
			}
			textLen += len(ev.Text)
		case protocol.EventError:
			errMsg = ev.Text
		case protocol.EventText:
			textLen += len(ev.Text)
		}
		count++
		select {
		case events <- ev:
		case <-ctx.Done():
			// Downstream (client) went away: keep draining upstream so the
			// runner finishes cleanly, but stop mirroring.
		}
	}

	status := protocol.TurnDone
	end := protocol.EndDone
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		status, end = protocol.TurnCanceled, protocol.EndCanceled
		if errMsg == "" {
			errMsg = "canceled"
		}
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		status, end = protocol.TurnError, protocol.EndTimeout
		if errMsg == "" {
			errMsg = "turn timed out"
		}
	case errMsg != "":
		status, end = protocol.TurnError, protocol.EndError
	}

	now := protocol.Now()
	bg, cancelBg := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelBg()
	if err := s.st.FinishTurn(bg, turn.ID, status, errMsg, count, textLen, now); err != nil {
		s.log.Warn("chatrunner: finish turn", "turn", turn.ID, "err", err)
	}
	if status == protocol.TurnDone {
		if err := s.st.RecordTurnDone(bg, session.ID, nativeID, now); err != nil {
			s.log.Warn("chatrunner: record session", "session", session.ID, "err", err)
		}
	} else {
		s.st.AppendAudit(bg, protocol.AuditEntry{
			At: now, UserID: req.User.ID, Action: protocol.AuditTurnError,
			Target: req.Agent.ID,
			Meta:   map[string]any{"turnId": turn.ID, "status": status, "error": errMsg},
		})
	}

	st.state = EndState{Status: end, Error: errMsg, NativeSessionID: nativeID}
}

// resolveSession finds or creates the session this turn belongs to.
func (s *Service) resolveSession(ctx context.Context, req Request) (protocol.Session, error) {
	if req.SessionID != "" {
		session, err := s.st.SessionByID(ctx, req.SessionID)
		if err != nil {
			return protocol.Session{}, err
		}
		if session.UserID != req.User.ID {
			return protocol.Session{}, fmt.Errorf("%w: session belongs to another user", protocol.ErrNotFound)
		}
		if session.AgentID != req.Agent.ID {
			return protocol.Session{}, fmt.Errorf("%w: session belongs to another agent", protocol.ErrNotFound)
		}
		if session.Status != protocol.SessionActive {
			return protocol.Session{}, fmt.Errorf("%w: session %q", protocol.ErrSessionClosed, session.ID)
		}
		return session, nil
	}
	now := protocol.Now()
	session := protocol.Session{
		ID:        protocol.NewID("cs"),
		AgentID:   req.Agent.ID,
		UserID:    req.User.ID,
		Status:    protocol.SessionActive,
		Title:     digest(req.Prompt, 60),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.st.CreateSession(ctx, session); err != nil {
		return protocol.Session{}, fmt.Errorf("store: create session: %w", err)
	}
	return session, nil
}

func (s *Service) unlockSession(id string) {
	s.mu.Lock()
	delete(s.busy, id)
	s.mu.Unlock()
}

// agentTimeout reads cfg.timeout interpreted by the owning driver.
func agentTimeout(ag protocol.Agent) time.Duration {
	raw, ok := ag.Conn.Native["timeout"].(string)
	if !ok || raw == "" {
		return DefaultTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return DefaultTimeout
	}
	return d
}

// digest returns at most n bytes of s, cut on a rune boundary.
func digest(s string, n ...int) string {
	limit := digestLimit
	if len(n) > 0 {
		limit = n[0]
	}
	if len(s) <= limit {
		return s
	}
	cut := s[:limit]
	for len(cut) > 0 && !isUTF8Start(cut[len(cut)-1]) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

func isUTF8Start(b byte) bool { return b&0xC0 != 0x80 }
