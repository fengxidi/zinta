// Package discussion coordinates bounded multi-agent discussions on the Hub.
// Subscriptions never own execution lifetimes; every scheduling decision is durable.
package discussion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agentregistry/internal/adapter"
	"agentregistry/internal/chatrunner"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

type Options struct {
	ValidateAgent func(context.Context, string, protocol.Agent, bool) error
	AllowTurn     func(string) bool
	Logger        *slog.Logger
}

type StartInput struct {
	Topic              string `json:"topic"`
	Context            string `json:"context"`
	ExpectedOutcome    string `json:"expectedOutcome"`
	ParentDiscussionID string `json:"parentDiscussionId,omitempty"`
	MaxRounds          int    `json:"maxRounds"`
	TimeoutSeconds     int    `json:"timeoutSeconds"`
	IdempotencyKey     string `json:"idempotencyKey"`
	// MCP is request-scoped and is deliberately excluded from the durable
	// discussion snapshot. It is only used by tool-enabled member turns.
	MCP *protocol.MCPBinding `json:"-"`
}

type turnHandle interface {
	Recv(context.Context, int) (protocol.Event, bool, error)
	Wait() chatrunner.EndState
	Cancel()
}
type startedTurn struct {
	turnHandle
	turnID, sessionID string
}
type liveDiscussion struct {
	ctx    context.Context
	cancel context.CancelFunc
	mcp    *protocol.MCPBinding
}

type Service struct {
	st     store.Store
	opts   Options
	start  func(context.Context, chatrunner.Request) (startedTurn, error)
	mu     sync.Mutex // serializes snapshot mutations and lifecycle registration, not model execution
	live   map[string]*liveDiscussion
	closed bool
	wg     sync.WaitGroup
}

func New(st store.Store, chat *chatrunner.Service, opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	s := &Service{st: st, opts: opts, live: make(map[string]*liveDiscussion)}
	s.start = func(ctx context.Context, req chatrunner.Request) (startedTurn, error) {
		stream, _, err := chat.Start(ctx, req)
		if err != nil {
			return startedTurn{}, err
		}
		return startedTurn{stream, stream.TurnID, stream.SessionID}, nil
	}
	return s
}

func hash(s string) string     { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }
func bad(message string) error { return fmt.Errorf("%w: %s", protocol.ErrBadRequest, message) }

func (s *Service) Start(ctx context.Context, user protocol.User, g protocol.GroupConversation, in StartInput) (protocol.Discussion, error) {
	if g.OwnerUserID != user.ID {
		return protocol.Discussion{}, protocol.ErrNotFound
	}
	if strings.TrimSpace(in.Topic) == "" {
		return protocol.Discussion{}, bad("话题不能为空")
	}
	for _, v := range []string{in.Topic, in.Context, in.ExpectedOutcome, in.IdempotencyKey} {
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return protocol.Discussion{}, bad("输入必须为有效 UTF-8 且不能包含 NUL")
		}
	}
	if len(in.Topic)+len(in.Context)+len(in.ExpectedOutcome) > 32<<10 {
		return protocol.Discussion{}, bad("话题、资料和预期产出合计不能超过 32 KiB")
	}
	if len(in.IdempotencyKey) > 128 {
		return protocol.Discussion{}, bad("幂等键不能超过 128 字节")
	}
	if in.MaxRounds == 0 {
		in.MaxRounds = g.MaxRounds
	}
	if in.MaxRounds == 0 {
		in.MaxRounds = 2
	}
	if in.TimeoutSeconds == 0 {
		in.TimeoutSeconds = g.TimeoutSeconds
	}
	if in.TimeoutSeconds == 0 {
		in.TimeoutSeconds = 900
	}
	if in.MaxRounds < 1 || in.MaxRounds > 2 || in.TimeoutSeconds < 60 || in.TimeoutSeconds > 1800 {
		return protocol.Discussion{}, bad("轮数须为 1–2，总超时须为 60–1800 秒")
	}
	if len(g.Members) < 2 || len(g.Members) > 4 {
		return protocol.Discussion{}, bad("请选择 2–4 位成员")
	}
	// Bind idempotency to submitted input and logical membership, not mutable
	// display names. Renaming an Agent must not turn a transport retry into a
	// conflict, while changing members, roles or defaults still does.
	type bindingMember struct {
		AgentID string
		Role    string
	}
	bindingMembers := make([]bindingMember, len(g.Members))
	for i, member := range g.Members {
		bindingMembers[i] = bindingMember{AgentID: member.AgentID, Role: member.Role}
	}
	raw, _ := json.Marshal(struct {
		Input      StartInput
		Members    []bindingMember
		Moderator  string
		AllowTools bool `json:"allowTools,omitempty"`
	}{in, bindingMembers, g.ModeratorAgentID, g.AllowTools})
	now := protocol.Now()
	d := protocol.Discussion{ID: protocol.NewID("ds"), GroupID: g.ID, GroupVersion: g.Version, OwnerUserID: user.ID, Topic: in.Topic, Context: in.Context, ExpectedOutcome: in.ExpectedOutcome, ParentDiscussionID: in.ParentDiscussionID, Members: append([]protocol.GroupMember(nil), g.Members...), ModeratorAgentID: g.ModeratorAgentID, MaxRounds: in.MaxRounds, TimeoutSeconds: in.TimeoutSeconds, AllowTools: g.AllowTools, Status: "pending", ActiveRevision: 1, Version: 1, IdempotencyKey: in.IdempotencyKey, RequestHash: hash(string(raw)), Deadline: now.Add(time.Duration(in.TimeoutSeconds) * time.Second), CreatedAt: now, UpdatedAt: now, Executions: []protocol.DiscussionExecution{}}
	d.Revisions = []protocol.DiscussionRevision{{Revision: 1, Reason: "初始讨论", Status: "pending", Deadline: d.Deadline, Limitations: []string{}}}
	if in.ParentDiscussionID != "" {
		p, err := s.st.DiscussionByID(ctx, in.ParentDiscussionID)
		if err != nil || p.OwnerUserID != user.ID || p.GroupID != g.ID {
			return protocol.Discussion{}, protocol.ErrNotFound
		}
		if protocol.DiscussionActive(p.Status) {
			return protocol.Discussion{}, fmt.Errorf("%w: 父讨论尚未结束", protocol.ErrConflict)
		}
	}
	// Reject pathological encoding expansion before any execution is reserved.
	for _, member := range d.Members {
		if _, err := prompt(d, member, 1, "member", s.parentSummary(ctx, d)); err != nil {
			return protocol.Discussion{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return protocol.Discussion{}, fmt.Errorf("%w: 服务正在退出", protocol.ErrBusy)
	}
	// Store checks idempotency before the active-discussion reservation. Replay does not dispatch again.
	saved, replay, err := s.st.CreateDiscussion(ctx, d)
	if err != nil {
		return protocol.Discussion{}, err
	}
	if replay {
		return saved, nil
	}
	s.launchLocked(saved, "", in.MCP)
	return saved, nil
}

func (s *Service) launchLocked(d protocol.Discussion, retryExecution string, bindings ...*protocol.MCPBinding) {
	var binding *protocol.MCPBinding
	if mcp := firstBinding(bindings); d.AllowTools && mcp != nil {
		copy := *mcp
		binding = &copy
	}
	ctx, cancel := context.WithDeadline(context.Background(), d.Deadline)
	run := &liveDiscussion{ctx: ctx, cancel: cancel, mcp: binding}
	s.live[d.ID] = run
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		defer func() { s.mu.Lock(); delete(s.live, d.ID); s.mu.Unlock() }()
		s.run(run, d.ID, retryExecution)
	}()
}

// mutate persists snapshot and ordered events atomically. An event factory may return nil
// for an already bridged child event; in that case no revision or sequence is changed.
func (s *Service) mutate(ctx context.Context, id string, fn func(*protocol.Discussion) ([]protocol.DiscussionEvent, error)) (protocol.Discussion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.st.DiscussionByID(ctx, id)
	if err != nil {
		return d, err
	}
	evs, err := fn(&d)
	if err != nil {
		return d, err
	}
	if evs == nil {
		return d, nil
	}
	old := d.Version
	d.Version++
	d.UpdatedAt = protocol.Now()
	for i := range evs {
		d.LastSeq++
		evs[i].DiscussionID = id
		evs[i].Seq = d.LastSeq
		evs[i].Revision = d.ActiveRevision
		evs[i].CreatedAt = d.UpdatedAt
	}
	if err = s.st.SaveDiscussion(ctx, d, old, evs); err != nil {
		return d, err
	}
	return d, nil
}
func event(kind string) []protocol.DiscussionEvent { return []protocol.DiscussionEvent{{Type: kind}} }
func execution(d *protocol.Discussion, id string) *protocol.DiscussionExecution {
	for i := range d.Executions {
		if d.Executions[i].ID == id {
			return &d.Executions[i]
		}
	}
	return nil
}
func activeRevision(d *protocol.Discussion) *protocol.DiscussionRevision {
	for i := range d.Revisions {
		if d.Revisions[i].Revision == d.ActiveRevision {
			return &d.Revisions[i]
		}
	}
	return nil
}

func (s *Service) own(ctx context.Context, userID, id string) (protocol.Discussion, error) {
	d, err := s.st.DiscussionByID(ctx, id)
	if err != nil {
		return d, err
	}
	if d.OwnerUserID != userID {
		return protocol.Discussion{}, protocol.ErrNotFound
	}
	return d, nil
}

func (s *Service) Cancel(ctx context.Context, userID, id string) (protocol.Discussion, error) {
	if _, err := s.own(ctx, userID, id); err != nil {
		return protocol.Discussion{}, err
	}
	d, err := s.mutate(ctx, id, func(d *protocol.Discussion) ([]protocol.DiscussionEvent, error) {
		if !protocol.DiscussionActive(d.Status) || d.Status == "canceling" {
			return nil, nil
		}
		d.Status = "canceling"
		return event("discussion_canceling"), nil
	})
	if err == nil {
		s.mu.Lock()
		if r := s.live[id]; r != nil {
			r.cancel()
		}
		s.mu.Unlock()
	}
	return d, err
}

func (s *Service) Retry(ctx context.Context, userID, id, executionID string, mcp ...*protocol.MCPBinding) (protocol.Discussion, error) {
	if _, err := s.own(ctx, userID, id); err != nil {
		return protocol.Discussion{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return protocol.Discussion{}, protocol.ErrBusy
	}
	d, err := s.st.DiscussionByID(ctx, id)
	if err != nil {
		return d, err
	}
	if protocol.DiscussionActive(d.Status) || s.live[id] != nil {
		return d, fmt.Errorf("%w: 请等待讨论结束", protocol.ErrConflict)
	}
	e := execution(&d, executionID)
	if e == nil {
		return d, protocol.ErrNotFound
	}
	if e.Kind == "summary" && e.Revision != d.ActiveRevision {
		return d, fmt.Errorf("%w: 只能重试当前修订中的总结", protocol.ErrConflict)
	}
	if protocol.ExecutionActive(e.Status) || e.Status == "succeeded" {
		return d, fmt.Errorf("%w: 只能重试失败的执行", protocol.ErrConflict)
	}
	// Each logical member/round (or summary) has at most one retry across all revisions.
	count := 0
	for _, v := range d.Executions {
		if v.AgentID == e.AgentID && v.Round == e.Round && v.Kind == e.Kind && (e.Kind != "summary" || v.InputHash == e.InputHash) {
			count++
		}
	}
	if count >= 2 || d.CallCount >= 2*(len(d.Members)*d.MaxRounds+1) {
		return d, fmt.Errorf("%w: 重试调用额度已耗尽", protocol.ErrConflict)
	}
	old := d.Version
	d.Version++
	d.ActiveRevision++
	d.Status = "pending"
	d.Phase = ""
	d.UpdatedAt = protocol.Now()
	d.Deadline = d.UpdatedAt.Add(time.Duration(d.TimeoutSeconds) * time.Second)
	d.Revisions = append(d.Revisions, protocol.DiscussionRevision{Revision: d.ActiveRevision, Reason: "重试 " + e.AgentName, Status: "pending", Deadline: d.Deadline, Limitations: []string{}})
	d.LastSeq++
	ev := protocol.DiscussionEvent{DiscussionID: id, Seq: d.LastSeq, Revision: d.ActiveRevision, Type: "discussion_started", CreatedAt: d.UpdatedAt}
	if err = s.st.SaveDiscussion(ctx, d, old, []protocol.DiscussionEvent{ev}); err != nil {
		return d, err
	}
	s.launchLocked(d, executionID, firstBinding(mcp))
	return d, nil
}

// Close cancels all live discussions; lifecycle owners call it before closing the store.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	for _, r := range s.live {
		r.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// Events hydrates child references from the original durable output; no tool logs are duplicated.
// Contiguous child references are fetched per Turn instead of issuing one query per delta.
func (s *Service) Events(ctx context.Context, id string, after, limit int) ([]protocol.DiscussionEvent, error) {
	evs, err := s.st.ListDiscussionEvents(ctx, id, after, limit)
	if err != nil {
		return nil, err
	}
	type childKey struct {
		turnID string
		seq    int
	}
	needed := map[string]map[int]struct{}{}
	for _, e := range evs {
		if e.Type == "execution_event" && e.TurnID != "" && e.TurnSeq > 0 {
			if needed[e.TurnID] == nil {
				needed[e.TurnID] = map[int]struct{}{}
			}
			needed[e.TurnID][e.TurnSeq] = struct{}{}
		}
	}
	loaded := make(map[childKey]protocol.TurnEvent, len(evs))
	for turnID, seqs := range needed {
		minSeq, maxSeq := 0, 0
		for seq := range seqs {
			if minSeq == 0 || seq < minSeq {
				minSeq = seq
			}
			if seq > maxSeq {
				maxSeq = seq
			}
		}
		span := maxSeq - minSeq + 1
		// Normal bridge batches make a Turn's references contiguous even when
		// multiple agents interleave. Fall back to point reads for sparse or
		// legacy gaps rather than loading an unbounded range.
		if span > store.MaxLimit || span > len(seqs)*2 {
			continue
		}
		children, err := s.st.ListTurnEvents(ctx, turnID, minSeq-1, span)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if _, ok := seqs[child.Seq]; ok {
				loaded[childKey{turnID, child.Seq}] = child
			}
		}
	}
	for i := range evs {
		e := &evs[i]
		if e.Type == "execution_event" && e.TurnID != "" && e.TurnSeq > 0 {
			child, ok := loaded[childKey{e.TurnID, e.TurnSeq}]
			if !ok {
				children, err := s.st.ListTurnEvents(ctx, e.TurnID, e.TurnSeq-1, 1)
				if err != nil {
					return nil, err
				}
				if len(children) != 1 || children[0].Seq != e.TurnSeq {
					return nil, fmt.Errorf("missing child event %s/%d", e.TurnID, e.TurnSeq)
				}
				child = children[0]
			}
			v := child.Event()
			e.Event = &v
		}
	}
	return evs, nil
}

func (s *Service) validateAgent(ctx context.Context, userID string, a protocol.Agent, allowTools bool) error {
	if s.opts.ValidateAgent != nil {
		return s.opts.ValidateAgent(ctx, userID, a, allowTools)
	}
	if a.Status == protocol.StatusDisabled {
		return protocol.ErrOffline
	}
	if a.OwnerID != userID && a.Visibility != protocol.VisibilityPublic {
		ok, err := s.st.IsAgentSharedWith(ctx, a.ID, userID)
		if err != nil {
			return err
		}
		if !ok {
			return protocol.ErrForbidden
		}
	}
	if !allowTools {
		if ok, reason := adapter.DiscussionSupport(a); !ok {
			return bad(reason)
		}
	}
	return nil
}

func firstBinding(bindings []*protocol.MCPBinding) *protocol.MCPBinding {
	if len(bindings) == 0 {
		return nil
	}
	return bindings[0]
}

// CanResume identifies an interrupted scheduling boundary, not a failed attempt.
// It never offers to re-execute a successful durable Turn.
func CanResume(d protocol.Discussion) bool {
	if d.Status != "interrupted" {
		return false
	}
	first := latest(d, 1, "member")
	if len(first) == 0 {
		return true
	}
	if len(first) != len(d.Members) || len(successful(first)) != len(first) {
		return false
	}
	if d.MaxRounds == 2 {
		second := latest(d, 2, "member")
		if len(second) == 0 {
			return true
		}
		if len(second) != len(d.Members) || len(successful(second)) != len(second) {
			return false
		}
	}
	return len(latest(d, 0, "summary")) == 0
}

// Resume requires an explicit user action after restart and prepares only missing phases.
func (s *Service) Resume(ctx context.Context, userID, id string, mcp ...*protocol.MCPBinding) (protocol.Discussion, error) {
	if _, err := s.own(ctx, userID, id); err != nil {
		return protocol.Discussion{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.live[id] != nil {
		return protocol.Discussion{}, protocol.ErrBusy
	}
	d, err := s.st.DiscussionByID(ctx, id)
	if err != nil {
		return d, err
	}
	if !CanResume(d) {
		return d, fmt.Errorf("%w: 不是可继续的阶段边界；失败步骤请使用重试", protocol.ErrConflict)
	}
	old := d.Version
	d.Version++
	d.ActiveRevision++
	d.Status = "pending"
	d.UpdatedAt = protocol.Now()
	d.Deadline = d.UpdatedAt.Add(time.Duration(d.TimeoutSeconds) * time.Second)
	d.Revisions = append(d.Revisions, protocol.DiscussionRevision{Revision: d.ActiveRevision, Reason: "手动继续未完成阶段", Status: "pending", Deadline: d.Deadline, Limitations: []string{}})
	d.LastSeq++
	ev := protocol.DiscussionEvent{DiscussionID: id, Seq: d.LastSeq, Revision: d.ActiveRevision, Type: "discussion_started", CreatedAt: d.UpdatedAt}
	if err = s.st.SaveDiscussion(ctx, d, old, []protocol.DiscussionEvent{ev}); err != nil {
		return d, err
	}
	s.launchLocked(d, "resume-boundary", firstBinding(mcp))
	return d, nil
}
