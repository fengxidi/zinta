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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"zinta/internal/adapter"
	"zinta/internal/artifacts"
	"zinta/internal/hubws"
	"zinta/internal/protocol"
	"zinta/internal/store"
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
	Discussion       bool   // group-owned discussion turn; keeps its session private to the discussion
	AllowTools       bool   // discussion member may use the normal tool/MCP execution path
	Project          bool   // project-group turn; its session is private to the project requirement
	Workdir          string // optional per-turn working directory override (agent worktree)
	WorktreeRepoURL  string // remote Git URL used to prepare a missing worktree
	WorktreeRepoPath string // local Git repository path used to prepare a missing worktree
	WorktreeBranch   string // task branch to check out when preparing a missing worktree
	CollectArtifacts bool   // scan Workdir after a successful business-task turn
	User             protocol.User
	Agent            protocol.Agent
	Prompt           string
	Attachments      []protocol.Attachment
	SessionID        string // empty = create a new session
	IP               string // for audit
	// IdempotencyKey replays the turn an earlier request with the same key
	// started, instead of starting a second one (design §7.1.6).
	IdempotencyKey string
	// MCP is the current authenticated caller's request-scoped Zinta
	// MCP connection. It is forwarded to the adapter for this turn only.
	MCP *protocol.MCPBinding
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
	approve func(approvalID string, decision protocol.ApprovalDecision, scope string) error

	approvals map[string]struct{} // pending approval ids observed in the live log
}

// EndState is the final outcome of a turn.
type EndState struct {
	Status          string // done | error | canceled | timeout
	Error           string
	NativeSessionID string
	Artifacts       []string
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
	if ev.Approval != nil {
		if s.approvals == nil {
			s.approvals = map[string]struct{}{}
		}
		switch ev.Type {
		case protocol.EventApprovalRequest:
			s.approvals[ev.Approval.ID] = struct{}{}
		case protocol.EventApprovalResolved:
			delete(s.approvals, ev.Approval.ID)
		}
	}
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
	s.approvals = nil
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	close(s.doneCh)
}

// DecideApproval delivers a user's decision to the adapter that is currently
// blocked on approvalID. A pending request can be decided exactly once.
func (s *Stream) DecideApproval(approvalID string, decision protocol.ApprovalDecision, scope string) error {
	if approvalID == "" || !decision.Valid() {
		return fmt.Errorf("%w: invalid approval decision", protocol.ErrBadRequest)
	}
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return fmt.Errorf("%w: turn is not running", protocol.ErrConflict)
	}
	if _, ok := s.approvals[approvalID]; !ok {
		s.mu.Unlock()
		return fmt.Errorf("%w: approval %q", protocol.ErrNotFound, approvalID)
	}
	// Reserve the request before doing network I/O so two concurrent clicks
	// cannot deliver conflicting decisions.
	delete(s.approvals, approvalID)
	fn := s.approve
	s.mu.Unlock()
	if fn == nil {
		s.restoreApproval(approvalID)
		return fmt.Errorf("%w: this agent does not support interactive approval", protocol.ErrBadRequest)
	}
	if err := fn(approvalID, decision, scope); err != nil {
		s.restoreApproval(approvalID)
		return err
	}
	return nil
}

func (s *Stream) restoreApproval(approvalID string) {
	s.mu.Lock()
	if !s.done {
		if s.approvals == nil {
			s.approvals = map[string]struct{}{}
		}
		s.approvals[approvalID] = struct{}{}
	}
	s.mu.Unlock()
}

// Start validates the request, creates bookkeeping records and launches the
// turn. The returned Stream must be drained or left behind; the turn keeps
// running in the background either way. Wait() releases the session lock.
//
// A retried request carrying the same Idempotency-Key replays its original
// turn (replayed=true) instead of starting a second one (design §7.1.6).
func (s *Service) Start(ctx context.Context, req Request) (*Stream, bool, error) {
	if strings.TrimSpace(req.Prompt) == "" && len(req.Attachments) > 0 {
		req.Prompt = adapter.AttachmentFallbackPrompt(req.Attachments)
	}
	if req.Discussion && !req.AllowTools {
		if ok, reason := adapter.DiscussionSupport(req.Agent); !ok {
			return nil, false, fmt.Errorf("%w: %s", protocol.ErrAdapter, reason)
		}
		req.MCP = nil
	}
	if req.SessionID != "" {
		discussionLinked, err := s.st.DiscussionSession(ctx, req.SessionID)
		if err != nil {
			return nil, false, fmt.Errorf("store: discussion session lookup: %w", err)
		}
		if discussionLinked && (req.Project || (!req.Project && !req.Discussion)) {
			return nil, false, fmt.Errorf("%w: scoped sessions cannot accept private turns", protocol.ErrConflict)
		}
		projectLinked, err := s.st.ProjectSession(ctx, req.SessionID)
		if err != nil {
			return nil, false, fmt.Errorf("store: project session lookup: %w", err)
		}
		if projectLinked && ((!req.Project && !req.Discussion) || (req.Discussion && !req.Project)) {
			return nil, false, fmt.Errorf("%w: scoped sessions cannot accept private turns", protocol.ErrConflict)
		}
	}
	keyHash := ""
	if req.IdempotencyKey != "" {
		keyHash = idemKeyHash(req.IdempotencyKey)
		rec, err := s.st.IdempotencyByKey(ctx, req.User.ID, req.Agent.ID, keyHash)
		if err == nil {
			return s.replay(ctx, req, rec)
		}
		if !errors.Is(err, protocol.ErrNotFound) {
			return nil, false, fmt.Errorf("store: idempotency lookup: %w", err)
		}
	}

	session, err := s.resolveSession(ctx, req)
	if err != nil {
		return nil, false, err
	}

	// One turn per session at a time (design §7.1, 409 busy).
	s.mu.Lock()
	if s.busy[session.ID] {
		s.mu.Unlock()
		return nil, false, fmt.Errorf("%w: session %q already has a running turn", protocol.ErrBusy, session.ID)
	}
	s.busy[session.ID] = true
	s.mu.Unlock()

	maxSeq, err := s.st.MaxTurnSeq(ctx, session.ID)
	if err != nil {
		s.unlockSession(session.ID)
		return nil, false, fmt.Errorf("store: max turn seq: %w", err)
	}

	turn := protocol.Turn{
		ID:           protocol.NewID("tn"),
		SessionID:    session.ID,
		Seq:          maxSeq + 1,
		PromptDigest: digest(req.Prompt),
		Prompt:       req.Prompt,
		Status:       protocol.TurnQueued,
		CreatedAt:    protocol.Now(),
	}
	if keyHash == "" {
		if err := s.st.CreateTurn(ctx, turn); err != nil {
			s.unlockSession(session.ID)
			return nil, false, fmt.Errorf("store: create turn: %w", err)
		}
	} else {
		rec := protocol.IdempotencyRecord{
			UserID:      req.User.ID,
			AgentID:     req.Agent.ID,
			KeyHash:     keyHash,
			Key:         req.IdempotencyKey,
			TurnID:      turn.ID,
			SessionID:   session.ID,
			RequestHash: idemRequestHash(session.ID, idempotencyPrompt(req.Prompt, req.Attachments), req.Discussion, req.AllowTools),
			CreatedAt:   protocol.Now(),
		}
		stored, replay, err := s.st.CreateTurnIdempotent(ctx, turn, rec)
		if err != nil {
			s.unlockSession(session.ID)
			return nil, false, fmt.Errorf("store: create turn: %w", err)
		}
		if replay {
			s.unlockSession(session.ID)
			return s.replay(ctx, req, stored)
		}
	}
	if p := req.Agent.Policy; p.MaxTurnsPerSession > 0 && session.Turns >= p.MaxTurnsPerSession {
		s.unlockSession(session.ID)
		return nil, false, fmt.Errorf("%w: session reached the agent policy limit of %d turn(s)",
			protocol.ErrConflict, p.MaxTurnsPerSession)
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
	if p := req.Agent.Policy.MaxDurationSeconds; p > 0 {
		if d := time.Duration(p) * time.Second; d < timeout {
			timeout = d
		}
	}
	tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)

	src, approve, waitEnd, err := s.dispatch(tctx, req, session, turn)
	if err != nil {
		cancel()
		now := protocol.Now()
		if ferr := s.st.FinishTurnAndSession(context.WithoutCancel(ctx), turn.ID, session.ID,
			protocol.TurnError, err.Error(), 0, 0, now, ""); ferr != nil {
			s.log.Warn("chatrunner: finish failed turn", "turn", turn.ID, "err", ferr)
		}
		s.unlockSession(session.ID)
		return nil, false, err
	}

	st := &Stream{
		TurnID:    turn.ID,
		SessionID: session.ID,
		changed:   make(chan struct{}),
		doneCh:    make(chan struct{}),
		cancel:    cancel,
		approve:   approve,
		approvals: map[string]struct{}{},
	}
	s.mu.Lock()
	s.running[turn.ID] = st
	s.mu.Unlock()

	go s.consume(tctx, cancel, req, session, turn, src, waitEnd, st)
	return st, false, nil
}

// MaxReplayEvents bounds the events loaded when rebuilding a finished turn.
const MaxReplayEvents = 20000

// ReplayStream rebuilds a persisted turn as a finished Stream so callers can
// serve it exactly like a live one (design §7.1.5).
func ReplayStream(ctx context.Context, sr store.Store, turn protocol.Turn) (*Stream, error) {
	events, err := sr.ListTurnEvents(ctx, turn.ID, 0, MaxReplayEvents)
	if err != nil {
		return nil, fmt.Errorf("store: list turn events: %w", err)
	}
	state := TurnEndState(turn)
	if session, err := sr.SessionByID(ctx, turn.SessionID); err == nil {
		state.NativeSessionID = session.NativeSessionID
	}
	st := &Stream{
		TurnID:    turn.ID,
		SessionID: turn.SessionID,
		changed:   make(chan struct{}),
		doneCh:    make(chan struct{}),
	}
	for _, ev := range events {
		st.log = append(st.log, ev.Event())
	}
	st.finish(state)
	return st, nil
}

// TurnEndState maps a stored turn to the end state of a replayed stream. A
// turn that is neither terminal nor running died with a previous process and
// settles as an error (design §7.1.5).
func TurnEndState(turn protocol.Turn) EndState {
	switch turn.Status {
	case protocol.TurnDone, protocol.TurnError, protocol.TurnCanceled, protocol.TurnTimeout:
		return EndState{Status: turn.Status, Error: turn.Error}
	default:
		return EndState{Status: protocol.TurnError, Error: "turn is no longer running"}
	}
}

// replay serves the turn an idempotency key already started (design §7.1.6).
func (s *Service) replay(ctx context.Context, req Request, rec protocol.IdempotencyRecord) (*Stream, bool, error) {
	if (req.SessionID != "" && req.SessionID != rec.SessionID) || rec.RequestHash != idemRequestHash(rec.SessionID, idempotencyPrompt(req.Prompt, req.Attachments), req.Discussion, req.AllowTools) {
		return nil, false, fmt.Errorf("%w: idempotency key %q was already used for a different request", protocol.ErrConflict, rec.Key)
	}
	if st, ok := s.Attach(rec.TurnID); ok {
		return st, true, nil
	}
	turn, err := s.st.TurnByID(ctx, rec.TurnID)
	if err != nil {
		return nil, false, err
	}
	st, err := ReplayStream(ctx, s.st, turn)
	if err != nil {
		return nil, false, err
	}
	return st, true, nil
}

// idemKeyHash addresses an Idempotency-Key (case sensitive, bounded size).
func idemKeyHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func idempotencyPrompt(prompt string, attachments []protocol.Attachment) string {
	if len(attachments) == 0 {
		return prompt
	}
	raw, _ := json.Marshal(attachments)
	return prompt + "\x00attachments:" + string(raw)
}

// idemRequestHash fingerprints the logical request behind a key, so reusing a
// key for a different prompt is rejected instead of silently replayed.
func idemRequestHash(sessionID, prompt string, discussion ...bool) string {
	// Preserve existing private/pure-discussion hashes; tool-enabled discussions
	// must not replay either of them.
	if len(discussion) > 0 && discussion[0] {
		if len(discussion) > 1 && discussion[1] {
			sessionID = "discussion-tools\x00" + sessionID
		} else {
			sessionID = "discussion\x00" + sessionID
		}
	}
	sum := sha256.Sum256([]byte(sessionID + "\x00" + prompt))
	return hex.EncodeToString(sum[:])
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

// DecideApproval authorizes and forwards one approval decision for a live turn.
func (s *Service) DecideApproval(ctx context.Context, userID, turnID, approvalID string, decision protocol.ApprovalDecision, scope string) error {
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
	return st.DecideApproval(approvalID, decision, scope)
}

// dispatch picks the execution path for the agent type.
func (s *Service) dispatch(ctx context.Context, req Request, session protocol.Session, turn protocol.Turn) (<-chan protocol.Event, func(string, protocol.ApprovalDecision, string) error, func() hubws.EndResult, error) {
	req.MCP = mcpBindingForAgent(req.MCP, req.Agent)
	pure := req.Discussion && !req.AllowTools
	if req.Agent.Conn.Mode == protocol.ConnModeHTTP {
		events, err := s.dispatchHTTP(ctx, req, session)
		return events, nil, nil, err
	}
	stream, err := s.hub.ExecuteWithOptions(ctx, req.Agent, session.ID, adapter.PromptWithAttachments(req.Prompt, req.Attachments), session.NativeSessionID, agentTimeout(req.Agent), req.MCP, hubws.ExecuteOptions{Discussion: pure, Workdir: req.Workdir, WorktreeRepoURL: req.WorktreeRepoURL, WorktreeRepoPath: req.WorktreeRepoPath, WorktreeBranch: req.WorktreeBranch, CollectArtifacts: req.CollectArtifacts, Attachments: req.Attachments})
	if err != nil {
		return nil, nil, nil, err
	}
	return stream.Events, stream.Approve, stream.Wait, nil
}

// mcpBindingForAgent copies the caller-scoped binding and records which Agent
// is executing this turn. The copy prevents one turn's identity from mutating
// another request that shares the original binding value.
func mcpBindingForAgent(binding *protocol.MCPBinding, agent protocol.Agent) *protocol.MCPBinding {
	if binding == nil || binding.URL == "" {
		return binding
	}
	copy := *binding
	copy.AgentID = agent.ID
	return &copy
}

// dispatchHTTP runs a http-direct agent in the hub process (design §6.5).
func (s *Service) dispatchHTTP(ctx context.Context, req Request, session protocol.Session) (<-chan protocol.Event, error) {
	native := maps.Clone(req.Agent.Conn.Native)
	if req.Workdir != "" {
		if native == nil {
			native = map[string]any{}
		}
		native["workdir"] = req.Workdir
	}
	cfg := adapter.Config{Raw: native}
	drv, err := adapter.Open(req.Agent.Type, cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", protocol.ErrAdapter, err)
	}
	seq, err := drv.ChatStream(ctx, cfg, adapter.ChatRequest{
		Discussion:      req.Discussion && !req.AllowTools,
		Prompt:          adapter.PromptWithAttachments(req.Prompt, req.Attachments),
		Attachments:     req.Attachments,
		NativeSessionID: session.NativeSessionID,
		MCP:             req.MCP,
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
	session protocol.Session, turn protocol.Turn, src <-chan protocol.Event, waitEnd func() hubws.EndResult, st *Stream) {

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
		nativeID      string
		count         int
		textLen       int
		errMsg        string
		sawEventError bool
	)

	for ev := range src {
		count++
		ev.Seq = count
		ev.TurnID = turn.ID
		ev.At = protocol.Now()
		// Native session IDs can arrive before the terminal result. Keep the
		// latest value so a failed or canceled turn can still continue its
		// conversation on the next turn.
		if ev.SessionID != "" {
			nativeID = ev.SessionID
		}
		switch ev.Type {
		case protocol.EventResult:
			textLen += len(ev.Text)
		case protocol.EventError:
			sawEventError = true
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

	var artifactPaths []string
	if waitEnd != nil {
		result := waitEnd()
		if result.Kind == protocol.EndKindError && status == protocol.TurnDone {
			status, end = protocol.TurnError, protocol.EndError
			errMsg = result.Message
			if errMsg == "" {
				errMsg = "runner ended the turn with an error"
			}
		}
		if status == protocol.TurnDone {
			artifactPaths = append([]string(nil), result.Artifacts...)
		}
	}
	if req.CollectArtifacts && waitEnd == nil && status == protocol.TurnDone {
		scanned, scanErr := artifacts.Scan(req.Workdir)
		if scanErr != nil {
			status, end = protocol.TurnError, protocol.EndError
			errMsg = "collect deliverables: " + scanErr.Error()
		} else {
			artifactPaths = scanned
		}
	}
	if status == protocol.TurnError && errMsg != "" && !sawEventError {
		count++
		ev := protocol.Event{Type: protocol.EventError, Text: errMsg, Seq: count, TurnID: turn.ID, At: protocol.Now()}
		s.persistEvent(ctx, turn.ID, ev)
		st.publish(ev)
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

	st.finish(EndState{Status: end, Error: errMsg, NativeSessionID: nativeID, Artifacts: append([]string(nil), artifactPaths...)})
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

// Busy reports whether a turn is currently running for the session. The hub
// uses it to refuse deleting a session mid-turn (the in-process registry is
// authoritative on the single-replica hub).
func (s *Service) Busy(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy[sessionID]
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

// digest returns at most n bytes of s, cut on a valid UTF-8 rune boundary.
func digest(s string, n ...int) string {
	limit := digestLimit
	if len(n) > 0 {
		limit = n[0]
	}
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
