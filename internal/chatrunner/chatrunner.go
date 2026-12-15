// Package chatrunner schedules chat turns: session bookkeeping, per-session
// concurrency control, timeouts, native session id backfill and audit
// (design §7.1, §10). Execution is delegated to a runner over hubws for
// ws-connector agents, or to the http driver in-process for http-direct ones.
//
// Turns are durable: every event is persisted before it is mirrored to the
// caller, and a turn keeps running when the HTTP client disconnects. Callers
// can therefore replay a finished turn or re-attach to a running one from any
// seq (design §7.1.4).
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

// writeTimeout bounds one bookkeeping write so a stuck database cannot stall a
// turn forever.
const writeTimeout = 5 * time.Second

// Service coordinates turns between the API layer and runners.
type Service struct {
	st        store.Store
	hub       *hubws.Hub
	log       *slog.Logger
	startedAt time.Time

	mu      sync.Mutex
	busy    map[string]bool    // sessionID -> turn in flight
	running map[string]*Stream // turnID -> live turn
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
		running:   map[string]*Stream{},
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

// Stream is the API-layer view of a running turn. It keeps the full event log
// of the turn in memory (events are also persisted), so the original caller,
// a reconnecting client and a replay request can all read it from any seq.
type Stream struct {
	TurnID    string
	SessionID string

	mu      sync.Mutex
	log     []protocol.Event
	state   EndState
	done    bool
	changed chan struct{} // closed and replaced on every append/finish (broadcast)
	doneCh  chan struct{}
	cancel  context.CancelFunc
}

// EndState is the final outcome of a turn.
type EndState struct {
	Status          string // done | error | canceled | timeout
	Error           string
	NativeSessionID string
}

// Wait blocks until the turn finished and returns its final state.
func (s *Stream) Wait() EndState {
	<-s.doneCh
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Recv returns the next event after the caller has consumed `after` events
// (i.e. the event with Seq == after+1). It blocks until an event is available,
// the turn finishes or ctx is done. ok is false when no event remains and the
// turn already finished; err is non-nil when ctx ended first.
func (s *Stream) Recv(ctx context.Context, after int) (protocol.Event, bool, error) {
	for {
		s.mu.Lock()
		if after >= 0 && after < len(s.log) {
			ev := s.log[after]
			s.mu.Unlock()
			return ev, true, nil
		}
		if s.done {
			s.mu.Unlock()
			return protocol.Event{}, false, nil
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return protocol.Event{}, false, ctx.Err()
		}
	}
}

// Cancel asks the running turn to stop; the turn settles as canceled.
func (s *Stream) Cancel() {
	if s.cancel != nil {
		s.cancel()
	}
}

// publish appends one event to the in-memory log and wakes every reader.
func (s *Stream) publish(ev protocol.Event) {
	s.mu.Lock()
	s.log = append(s.log, ev)
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

// finish records the terminal state exactly once and wakes readers.
func (s *Stream) finish(state EndState) {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return
	}
	s.state = state
	s.done = true
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	close(s.doneCh)
}

// Start validates the request, creates bookkeeping records and launches the
// turn. The returned Stream must be drained or left behind; the turn keeps
// running in the background either way. Wait() releases the session lock.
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

	// Detach the turn from the HTTP request: a client disconnect stops the
	// mirror, never the execution (design §7.1.4).
	timeout := agentTimeout(req.Agent)
	tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)

	src, err := s.dispatch(tctx, req, session, turn)
	if err != nil {
		cancel()
		now := protocol.Now()
		if ferr := s.st.FinishTurnAndSession(context.WithoutCancel(ctx), turn.ID, session.ID,
			protocol.TurnError, err.Error(), 0, 0, now, ""); ferr != nil {
			s.log.Warn("chatrunner: finish failed turn", "turn", turn.ID, "err", ferr)
		}
		s.unlockSession(session.ID)
		return nil, err
	}

	st := &Stream{
		TurnID:    turn.ID,
		SessionID: session.ID,
		changed:   make(chan struct{}),
		doneCh:    make(chan struct{}),
		cancel:    cancel,
	}
	s.mu.Lock()
	s.running[turn.ID] = st
	s.mu.Unlock()

	go s.consume(tctx, cancel, req, session, turn, src, st)
	return st, nil
}

// Attach returns the live stream of a running turn.
func (s *Service) Attach(turnID string) (*Stream, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.running[turnID]
	return st, ok
}

// Cancel stops a running turn owned by userID (design §7.1.5).
func (s *Service) Cancel(ctx context.Context, userID, turnID string) error {
	turn, err := s.st.TurnByID(ctx, turnID)
	if err != nil {
		return err
	}
	session, err := s.st.SessionByID(ctx, turn.SessionID)
	if err != nil {
		return err
	}
	if session.UserID != userID {
		return fmt.Errorf("%w: turn %q", protocol.ErrNotFound, turnID)
	}
	s.mu.Lock()
	st := s.running[turnID]
	s.mu.Unlock()
	if st == nil {
		return fmt.Errorf("%w: turn %q is not running", protocol.ErrConflict, turnID)
	}
	st.Cancel()
	return nil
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

// consume drains upstream events, persists and mirrors them, and settles the
// turn bookkeeping exactly once.
func (s *Service) consume(ctx context.Context, cancel context.CancelFunc, req Request,
	session protocol.Session, turn protocol.Turn, src <-chan protocol.Event, st *Stream) {

	defer cancel()
	defer s.unlockSession(session.ID)
	defer func() {
		s.mu.Lock()
		delete(s.running, turn.ID)
		s.mu.Unlock()
	}()

	if err := s.st.MarkTurnStarted(context.WithoutCancel(ctx), turn.ID, protocol.Now()); err != nil {
		s.log.Warn("chatrunner: mark started", "turn", turn.ID, "err", err)
	}

	var (
		nativeID string
		count    int
		textLen  int
		errMsg   string
	)

	for ev := range src {
		count++
		ev.Seq = count
		ev.TurnID = turn.ID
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
		s.persistEvent(ctx, turn.ID, ev)
		st.publish(ev)
	}

	status, end := protocol.TurnDone, protocol.EndDone
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		status, end = protocol.TurnCanceled, protocol.EndCanceled
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		status, end = protocol.TurnTimeout, protocol.EndTimeout
	case errMsg != "":
		status, end = protocol.TurnError, protocol.EndError
	}
	if errMsg == "" {
		switch end {
		case protocol.EndCanceled:
			errMsg = "canceled"
		case protocol.EndTimeout:
			errMsg = "turn timed out"
		}
	}

	now := protocol.Now()
	bg, cancelBg := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancelBg()
	if err := s.st.FinishTurnAndSession(bg, turn.ID, session.ID, status, errMsg, count, textLen, now, nativeID); err != nil {
		s.log.Warn("chatrunner: finish turn", "turn", turn.ID, "err", err)
	}
	if status != protocol.TurnDone {
		s.st.AppendAudit(bg, protocol.AuditEntry{
			At: now, UserID: req.User.ID, Action: protocol.AuditTurnError,
			Target: req.Agent.ID,
			Meta:   map[string]any{"turnId": turn.ID, "status": status, "error": errMsg},
		})
	}

	st.finish(EndState{Status: end, Error: errMsg, NativeSessionID: nativeID})
}

// persistEvent writes one event durably before it is mirrored to callers. A
// failed write is logged, never fatal: the turn must keep running.
func (s *Service) persistEvent(ctx context.Context, turnID string, ev protocol.Event) {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	if err := s.st.AppendTurnEvent(wctx, protocol.NewTurnEvent(turnID, ev, protocol.Now())); err != nil {
		s.log.Warn("chatrunner: persist event", "turn", turnID, "seq", ev.Seq, "err", err)
	}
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
