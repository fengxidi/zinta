package discussion

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"agentregistry/internal/chatrunner"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

type testTurn struct {
	events   []protocol.Event
	end      chatrunner.EndState
	canceled chan struct{}
	once     sync.Once
	block    bool
}

func (t *testTurn) Recv(ctx context.Context, after int) (protocol.Event, bool, error) {
	if t.block {
		select {
		case <-t.canceled:
			return protocol.Event{}, false, nil
		case <-ctx.Done():
			return protocol.Event{}, false, ctx.Err()
		}
	}
	if after >= len(t.events) {
		return protocol.Event{}, false, nil
	}
	return t.events[after], true, nil
}
func (t *testTurn) Wait() chatrunner.EndState {
	if t.block {
		<-t.canceled
		return chatrunner.EndState{Status: protocol.EndCanceled}
	}
	return t.end
}
func (t *testTurn) Cancel() { t.once.Do(func() { close(t.canceled) }) }

type fixture struct {
	st       store.Store
	s        *Service
	u        protocol.User
	g        protocol.GroupConversation
	mu       sync.Mutex
	requests []chatrunner.Request
	hook     func(chatrunner.Request) error
	block    bool
	events   []protocol.Event
	started  chan struct{}
}

func newFixture(t *testing.T) *fixture { return newFixtureStoreMode(t, store.NewMem(), false) }
func newFixtureMode(t *testing.T, allowTools bool) *fixture {
	return newFixtureStoreMode(t, store.NewMem(), allowTools)
}
func newFixtureStore(t *testing.T, st store.Store) *fixture {
	return newFixtureStoreMode(t, st, false)
}
func newFixtureStoreMode(t *testing.T, st store.Store, allowTools bool) *fixture {
	t.Helper()
	ctx := context.Background()
	u := protocol.User{ID: "user", Name: "user"}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	g := protocol.GroupConversation{ID: "group", OwnerUserID: u.ID, Name: "讨论", Status: "active", Version: 1, MaxRounds: 2, TimeoutSeconds: 900, AllowTools: allowTools, ModeratorAgentID: "a", CreatedAt: protocol.Now()}
	for i, id := range []string{"a", "b", "c"} {
		a := protocol.Agent{ID: id, OwnerID: u.ID, Name: id, Type: "mock", Status: protocol.StatusOnline, Visibility: protocol.VisibilityPrivate}
		if err := st.CreateAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
		g.Members = append(g.Members, protocol.GroupMember{AgentID: id, Name: id, Role: fmt.Sprintf("role%d", i)})
	}
	if err := st.CreateGroup(ctx, g); err != nil {
		t.Fatal(err)
	}
	f := &fixture{st: st, u: u, g: g, started: make(chan struct{}, 20)}
	f.s = New(st, nil, Options{})
	f.s.start = func(ctx context.Context, r chatrunner.Request) (startedTurn, error) {
		f.mu.Lock()
		f.requests = append(f.requests, r)
		f.mu.Unlock()
		f.started <- struct{}{}
		if f.hook != nil {
			if err := f.hook(r); err != nil {
				return startedTurn{}, err
			}
		}
		id := protocol.NewID("tn")
		seq, err := st.MaxTurnSeq(ctx, r.SessionID)
		if err != nil {
			return startedTurn{}, err
		}
		if err := st.CreateTurn(ctx, protocol.Turn{ID: id, SessionID: r.SessionID, Seq: seq + 1, Status: protocol.TurnDone, CreatedAt: protocol.Now()}); err != nil {
			return startedTurn{}, err
		}
		text := "观点-" + r.Agent.Name
		if strings.Contains(r.Prompt, "你是本次讨论主持人") {
			text = "推荐结论：保留分歧，先验证。"
		}
		evs := append([]protocol.Event(nil), f.events...)
		if len(evs) == 0 {
			evs = []protocol.Event{{Type: protocol.EventText, Text: text, Seq: 1, TurnID: id}, {Type: protocol.EventResult, Text: text, Seq: 2, TurnID: id}}
		}
		for _, ev := range evs {
			if err := st.AppendTurnEvent(ctx, protocol.NewTurnEvent(id, ev, protocol.Now())); err != nil {
				return startedTurn{}, err
			}
		}
		return startedTurn{&testTurn{events: evs, end: chatrunner.EndState{Status: protocol.EndDone}, canceled: make(chan struct{}), block: f.block}, id, r.SessionID}, nil
	}
	t.Cleanup(f.s.Close)
	return f
}
func (f *fixture) startDiscussion(t *testing.T, in StartInput) protocol.Discussion {
	t.Helper()
	if in.Topic == "" {
		in.Topic = "如何设计插件系统"
	}
	d, err := f.s.Start(context.Background(), f.u, f.g, in)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func (f *fixture) finish(t *testing.T, id string) protocol.Discussion {
	t.Helper()
	done := make(chan struct{})
	go func() { f.s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("discussion did not finish")
	}
	d, err := f.st.DiscussionByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDiscussionRoundsIsolationSummaryAndReplay(t *testing.T) {
	f := newFixture(t)
	d := f.startDiscussion(t, StartInput{IdempotencyKey: "topic-1"})
	d = f.finish(t, d.ID)
	if d.Status != "completed" || len(d.Executions) != 7 || d.CallCount != 7 {
		t.Fatalf("unexpected result %s executions=%d calls=%d %+v", d.Status, len(d.Executions), d.CallCount, d.Revisions)
	}
	if summaryOf(d) == "" {
		t.Fatal("missing moderator summary")
	}
	sessions := map[string]string{}
	for _, e := range d.Executions {
		if e.Status != "succeeded" {
			t.Fatalf("execution failed: %+v", e)
		}
		if e.Kind == "summary" {
			if e.SessionID == sessions[e.AgentID] {
				t.Fatal("moderator reused member session")
			}
			continue
		}
		if e.Round == 1 {
			sessions[e.AgentID] = e.SessionID
			if strings.Contains(e.Input, "观点-") {
				t.Fatal("first round saw peer answer")
			}
		}
		if e.Round == 2 {
			if !strings.Contains(e.Input, "观点-a") || !strings.Contains(e.Input, "观点-b") {
				t.Fatal("peer viewpoints not included")
			}
			if e.SessionID != sessions[e.AgentID] {
				t.Fatal("second round failed to continue session")
			}
		}
	}
	f.mu.Lock()
	for _, r := range f.requests {
		if !r.Discussion || r.AllowTools || r.MCP != nil {
			t.Fatal("unsafe child request")
		}
	}
	f.mu.Unlock()
	events, err := f.s.Events(context.Background(), d.ID, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != d.LastSeq || events[len(events)-1].Type != "discussion_finished" {
		t.Fatal("terminal cursor mismatch")
	}
	childCount := 0
	for _, e := range events {
		if e.Type == "execution_event" {
			childCount++
			if e.Event == nil || e.Event.TurnID != e.TurnID {
				t.Fatal("event not hydrated")
			}
		}
	}
	if childCount != 14 {
		t.Fatalf("child events=%d", childCount)
	}
	replay, err := f.s.Start(context.Background(), f.u, f.g, StartInput{Topic: "如何设计插件系统", IdempotencyKey: "topic-1"})
	if err != nil || replay.ID != d.ID {
		t.Fatalf("replay: %v %+v", err, replay)
	}
	if _, err = f.s.Start(context.Background(), f.u, f.g, StartInput{Topic: "different", IdempotencyKey: "topic-1"}); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestMemberFailureRetryPreservesHistoryAndBudget(t *testing.T) {
	f := newFixture(t)
	fail := true
	f.hook = func(r chatrunner.Request) error {
		if fail && r.Agent.ID == "b" {
			return errors.New("offline test")
		}
		return nil
	}
	d := f.startDiscussion(t, StartInput{})
	d = f.finish(t, d.ID)
	if d.Status != "partial" {
		t.Fatalf("status %s", d.Status)
	}
	var target protocol.DiscussionExecution
	for _, e := range d.Executions {
		if e.AgentID == "b" {
			target = e
		}
	}
	oldSummary := summaryOf(d)
	fail = false
	retried, err := f.s.Retry(context.Background(), f.u.ID, d.ID, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	retried = f.finish(t, retried.ID)
	if retried.ActiveRevision != 2 || retried.Status != "partial" || retried.Revisions[0].Summary != oldSummary {
		t.Fatalf("retry did not preserve/mark partial: %+v", retried.Revisions)
	}
	var next protocol.DiscussionExecution
	for _, e := range retried.Executions {
		if e.AgentID == "b" && e.Revision == 2 {
			next = e
		}
	}
	if next.Input != target.Input || next.SessionID == target.SessionID {
		t.Fatal("retry changed frozen input or reused failed session")
	}
	if _, err = f.s.Retry(context.Background(), f.u.ID, d.ID, target.ID); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("unbounded retry %v", err)
	}
}

func TestCancellationCancelsAllWithoutStartingNextRound(t *testing.T) {
	f := newFixture(t)
	f.block = true
	d := f.startDiscussion(t, StartInput{})
	for range f.g.Members {
		select {
		case <-f.started:
		case <-time.After(3 * time.Second):
			t.Fatal("members not started")
		}
	}
	if _, err := f.s.Cancel(context.Background(), "another-user", d.ID); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatal("cross-user cancel accepted")
	}
	if _, err := f.s.Cancel(context.Background(), f.u.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	d = f.finish(t, d.ID)
	if d.Status != "canceled" || len(d.Executions) != 3 {
		t.Fatalf("cancel result %s calls %d", d.Status, len(d.Executions))
	}
	for _, e := range d.Executions {
		if protocol.ExecutionActive(e.Status) {
			t.Fatal("live child after terminal")
		}
	}
	g, _ := f.st.GroupByID(context.Background(), f.g.ID)
	if g.ActiveDiscussionID != "" {
		t.Fatal("group not released")
	}
}

func TestFollowupOnlyReusesMemberSessionsAndRoleChangeResets(t *testing.T) {
	f := newFixture(t)
	d := f.startDiscussion(t, StartInput{})
	d = f.finish(t, d.ID)
	parentSessions := map[string]string{}
	for _, e := range d.Executions {
		if e.Kind == "member" {
			parentSessions[e.AgentID] = e.SessionID
		}
	}
	g, _ := f.st.GroupByID(context.Background(), f.g.ID)
	g.Members[0].Role = "different"
	old := g.Version
	g.Version++
	if err := f.st.UpdateGroup(context.Background(), g, old); err != nil {
		t.Fatal(err)
	}
	f.g = g
	next := f.startDiscussion(t, StartInput{ParentDiscussionID: d.ID})
	next = f.finish(t, next.ID)
	for _, e := range next.Executions {
		if e.Round != 1 {
			continue
		}
		if e.AgentID == "a" {
			if e.SessionID == parentSessions[e.AgentID] {
				t.Fatal("changed role reused context")
			}
		} else if e.SessionID != parentSessions[e.AgentID] {
			t.Fatal("followup lost context")
		}
		if !strings.Contains(e.Input, "previousConclusion") {
			t.Fatal("parent summary absent")
		}
	}
}

func TestPromptBoundsAndPartialModeratorFailure(t *testing.T) {
	v := bounded(strings.Repeat("中文", 10000), 4096)
	if len(v) > 4096 || !utf8.ValidString(v) || !strings.Contains(v, "截断") {
		t.Fatal("unsafe utf8 boundary")
	}
	f := newFixture(t)
	f.hook = func(r chatrunner.Request) error {
		if strings.Contains(r.Prompt, "你是本次讨论主持人") {
			return errors.New("moderator failed")
		}
		return nil
	}
	d := f.startDiscussion(t, StartInput{})
	d = f.finish(t, d.ID)
	if d.Status != "partial" || summaryOf(d) != "" {
		t.Fatalf("false summary status=%s", d.Status)
	}
	for _, e := range d.Executions {
		if e.Kind == "summary" {
			f.hook = nil
			if _, err := f.s.Retry(context.Background(), f.u.ID, d.ID, e.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	d = f.finish(t, d.ID)
	if d.Status != "completed" || summaryOf(d) == "" {
		t.Fatalf("summary retry failed: %+v", d.Revisions)
	}
	if _, err := f.s.Start(context.Background(), f.u, f.g, StartInput{Topic: strings.Repeat("x", 33<<10)}); !errors.Is(err, protocol.ErrBadRequest) {
		t.Fatal("oversized prompt accepted")
	}
}

func TestAllFailuresSkipModeratorAndRateLimitPerChild(t *testing.T) {
	f := newFixture(t)
	f.s.opts.AllowTurn = func(string) bool { return false }
	d := f.startDiscussion(t, StartInput{})
	d = f.finish(t, d.ID)
	if d.Status != "failed" || len(d.Executions) != 3 || len(f.requests) != 0 {
		t.Fatalf("failed path: %+v", d)
	}
}

func TestRecoveryRepairsUnbridgedOutputWithoutStartingAgent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := protocol.Now()
	if err := f.st.CreateSession(ctx, protocol.Session{ID: "session", AgentID: "a", UserID: f.u.ID, Status: protocol.SessionActive}); err != nil {
		t.Fatal(err)
	}
	d := protocol.Discussion{ID: "crashed", GroupID: f.g.ID, GroupVersion: f.g.Version, OwnerUserID: f.u.ID, Status: "running", Version: 1, ActiveRevision: 1, Members: f.g.Members, MaxRounds: 2, Executions: []protocol.DiscussionExecution{{ID: "orphan", AgentID: "a", Kind: "member", Round: 1, Revision: 1, Attempt: 1, Status: "running", SessionID: "session"}}, Revisions: []protocol.DiscussionRevision{{Revision: 1, Status: "running"}}, CreatedAt: now}
	if _, _, err := f.st.CreateDiscussion(ctx, d); err != nil {
		t.Fatal(err)
	}
	turn := protocol.Turn{ID: "turn", SessionID: "session", Seq: 1, Status: protocol.TurnError, CreatedAt: now}
	rec := protocol.IdempotencyRecord{UserID: f.u.ID, AgentID: "a", KeyHash: hash("discussion-orphan"), Key: "discussion-orphan", TurnID: turn.ID, SessionID: turn.SessionID}
	if _, _, err := f.st.CreateTurnIdempotent(ctx, turn, rec); err != nil {
		t.Fatal(err)
	}
	if err := f.st.AppendTurnEvent(ctx, protocol.NewTurnEvent(turn.ID, protocol.Event{Seq: 1, Type: protocol.EventText, Text: "持久化但尚未转发"}, now)); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := f.st.DiscussionByID(ctx, d.ID)
	if got.Status != "interrupted" || got.Executions[0].Output != "持久化但尚未转发" || got.Executions[0].TurnID != turn.ID || len(f.requests) != 0 {
		t.Fatalf("bad recovery %+v", got)
	}
	evs, err := f.s.Events(ctx, d.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if evs[len(evs)-1].Type != "discussion_finished" {
		t.Fatal("recovery missing end")
	}
	n := got.LastSeq
	if err = f.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = f.st.DiscussionByID(ctx, d.ID)
	if got.LastSeq != n {
		t.Fatal("recovery duplicated events")
	}
}

func TestFullDiscussionOnSQLite(t *testing.T) {
	st, err := store.OpenSQLite(context.Background(), t.TempDir()+"/registry.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := newFixtureStore(t, st)
	d := f.startDiscussion(t, StartInput{IdempotencyKey: "sqlite-discussion"})
	d = f.finish(t, d.ID)
	if d.Status != "completed" || d.CallCount != 7 {
		t.Fatalf("SQLite result %s: %+v", d.Status, d.Revisions)
	}
	events, err := f.s.Events(context.Background(), d.ID, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != d.LastSeq {
		t.Fatalf("SQLite lost events %d/%d", len(events), d.LastSeq)
	}
	for _, e := range d.Executions {
		linked, err := st.DiscussionSession(context.Background(), e.SessionID)
		if err != nil || !linked {
			t.Fatalf("SQLite child not protected %s: %v", e.ID, err)
		}
	}
}

func TestFullDiscussionWithEphemeralConversations(t *testing.T) {
	base, err := store.OpenSQLite(context.Background(), t.TempDir()+"/registry.db")
	if err != nil {
		t.Fatal(err)
	}
	st := store.WithEphemeralConversations(base)
	t.Cleanup(func() { _ = st.Close() })
	f := newFixtureStore(t, st)
	d := f.startDiscussion(t, StartInput{IdempotencyKey: "ephemeral-discussion"})
	d = f.finish(t, d.ID)
	if d.Status != "completed" || d.CallCount != 7 {
		t.Fatalf("ephemeral result %s: %+v", d.Status, d.Revisions)
	}
	// Scoped child sessions must stay durable even though private chats are ephemeral.
	for _, e := range d.Executions {
		if e.SessionID == "" {
			t.Fatalf("execution missing child session: %+v", e)
		}
		linked, err := base.DiscussionSession(context.Background(), e.SessionID)
		if err != nil || !linked {
			t.Fatalf("durable child not protected %s: %v", e.ID, err)
		}
	}
}

func TestDeadlineIncludesBlockedMembersAndSuppressesSummary(t *testing.T) {
	f := newFixture(t)
	f.block = true
	ctx := context.Background()
	now := protocol.Now()
	d := protocol.Discussion{ID: "deadline", GroupID: f.g.ID, GroupVersion: f.g.Version, OwnerUserID: f.u.ID, Topic: "deadline test", Members: f.g.Members, ModeratorAgentID: "a", MaxRounds: 2, TimeoutSeconds: 60, Status: "pending", Version: 1, ActiveRevision: 1, Deadline: now.Add(200 * time.Millisecond), CreatedAt: now, Revisions: []protocol.DiscussionRevision{{Revision: 1, Status: "pending"}}}
	if _, _, err := f.st.CreateDiscussion(ctx, d); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	f.s.launchLocked(d, "")
	f.s.mu.Unlock()
	got := f.finish(t, d.ID)
	if got.Status != "timed_out" || len(got.Executions) != 3 {
		t.Fatalf("deadline failed status=%s calls=%d", got.Status, len(got.Executions))
	}
	for _, e := range got.Executions {
		if e.Kind == "summary" || e.Round > 1 || protocol.ExecutionActive(e.Status) {
			t.Fatal("work progressed beyond deadline")
		}
	}
}

func TestPromptBudgetKeepsLongPeerMaterialBounded(t *testing.T) {
	d := protocol.Discussion{ID: "budget", Topic: strings.Repeat("题", 10000), ActiveRevision: 1, MaxRounds: 2}
	for i := range 4 {
		m := protocol.GroupMember{AgentID: fmt.Sprint(i), Name: fmt.Sprint(i), Role: "审查"}
		d.Members = append(d.Members, m)
		for round := 1; round <= 2; round++ {
			d.Executions = append(d.Executions, protocol.DiscussionExecution{AgentID: m.AgentID, AgentName: m.Name, Round: round, Revision: 1, Kind: "member", Status: "succeeded", Output: strings.Repeat("长观点", 5000)})
		}
	}
	text, err := prompt(d, d.Members[0], 0, "summary", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(text) > 64<<10 || !utf8.ValidString(text) || !strings.Contains(text, "内容已截断") {
		t.Fatal("unbounded peer material")
	}
	if got := excerpt("很长的正文\n### 观点摘要\n选择方案 A"); got != "### 观点摘要\n选择方案 A" {
		t.Fatalf("summary extraction %q", got)
	}
}

func TestRecoveryDrainsMoreThanOneStorePageAndKeepsSuccess(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := protocol.Now()
	if err := f.st.CreateSession(ctx, protocol.Session{ID: "ss", AgentID: "a", UserID: f.u.ID, Status: protocol.SessionActive}); err != nil {
		t.Fatal(err)
	}
	d := protocol.Discussion{ID: "many-events", GroupID: f.g.ID, GroupVersion: 1, OwnerUserID: f.u.ID, Status: "running", Version: 1, ActiveRevision: 1, Members: f.g.Members, MaxRounds: 1, Executions: []protocol.DiscussionExecution{{ID: "e", AgentID: "a", Kind: "member", Round: 1, Revision: 1, Attempt: 1, Status: "running", SessionID: "ss", TurnID: "tn"}}, Revisions: []protocol.DiscussionRevision{{Revision: 1, Status: "running"}}, CreatedAt: now}
	if _, _, err := f.st.CreateDiscussion(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := f.st.CreateTurn(ctx, protocol.Turn{ID: "tn", SessionID: "ss", Status: protocol.TurnDone}); err != nil {
		t.Fatal(err)
	}
	for seq := 1; seq <= 601; seq++ {
		if err := f.st.AppendTurnEvent(ctx, protocol.NewTurnEvent("tn", protocol.Event{Seq: seq, Type: protocol.EventText, Text: "x"}, now)); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := f.st.DiscussionByID(ctx, d.ID)
	if got.Executions[0].LastTurnSeq != 601 || len(got.Executions[0].Output) != 601 || got.Executions[0].Status != "succeeded" {
		t.Fatalf("recovery lost page/success: %+v", got.Executions[0])
	}
	if _, err := f.s.Retry(ctx, f.u.ID, d.ID, "e"); !errors.Is(err, protocol.ErrConflict) {
		t.Fatal("successful durable turn was retryable")
	}
}

func TestRecoveryRestoresCompletedSummary(t *testing.T) {
	f := newFixture(t)
	d := f.startDiscussion(t, StartInput{})
	d = f.finish(t, d.ID)
	want := summaryOf(d)
	old := d.Version
	d.Version++
	d.Status = "running"
	d.Revisions[0].Summary = ""
	d.Revisions[0].SummaryTurnID = ""
	if err := f.st.SaveDiscussion(context.Background(), d, old, []protocol.DiscussionEvent{}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := f.st.DiscussionByID(context.Background(), d.ID)
	if got.Status != "completed" || summaryOf(got) != want || got.Revisions[0].SummaryTurnID == "" {
		t.Fatalf("lost completed summary: %+v", got.Revisions)
	}
	if len(f.requests) != 7 {
		t.Fatal("recovery replayed model")
	}
}

func TestInterruptedBoundaryResumesOnlyMissingPhases(t *testing.T) {
	f := newFixture(t)
	d := f.startDiscussion(t, StartInput{})
	d = f.finish(t, d.ID)
	// Simulate a durable checkpoint after round one, before any round-two intent.
	old := d.Version
	d.Version++
	d.Status = "running"
	d.CallCount = 3
	d.Executions = latest(d, 1, "member")
	d.Revisions[0].Summary = ""
	d.Revisions[0].SummaryTurnID = ""
	if err := f.st.SaveDiscussion(context.Background(), d, old, []protocol.DiscussionEvent{}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := f.st.DiscussionByID(context.Background(), d.ID)
	if !CanResume(got) {
		t.Fatal("boundary stranded")
	}
	if _, err := f.s.Resume(context.Background(), f.u.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	got = f.finish(t, d.ID)
	if got.Status != "completed" || got.CallCount != 7 || len(f.requests) != 11 {
		t.Fatalf("resume repeated calls or skipped phase: %s calls=%d requested=%d", got.Status, got.CallCount, len(f.requests))
	}
	for _, e := range got.Executions {
		if e.Round == 1 && e.Revision != 1 {
			t.Fatal("round one repeated")
		}
	}
}

func TestRegeneratedSummaryHasItsOwnRetry(t *testing.T) {
	f := newFixture(t)
	failMember := true
	failSummary := false
	f.hook = func(r chatrunner.Request) error {
		if r.Agent.ID == "b" && failMember {
			return errors.New("member failed")
		}
		if failSummary && strings.Contains(r.Prompt, "你是本次讨论主持人") {
			return errors.New("summary failed")
		}
		return nil
	}
	d := f.startDiscussion(t, StartInput{})
	d = f.finish(t, d.ID)
	var memberID string
	for _, e := range d.Executions {
		if e.AgentID == "b" {
			memberID = e.ID
		}
	}
	failMember = false
	failSummary = true
	if _, err := f.s.Retry(context.Background(), f.u.ID, d.ID, memberID); err != nil {
		t.Fatal(err)
	}
	d = f.finish(t, d.ID)
	var summaryID string
	for _, e := range d.Executions {
		if e.Kind == "summary" && e.Revision == 2 {
			summaryID = e.ID
		}
	}
	failSummary = false
	if _, err := f.s.Retry(context.Background(), f.u.ID, d.ID, summaryID); err != nil {
		t.Fatalf("new summary lost retry allowance: %v", err)
	}
	d = f.finish(t, d.ID)
	if summaryOf(d) == "" || d.ActiveRevision != 3 {
		t.Fatal("summary retry missing")
	}
}

func TestRetryRejectsStaleHistoricalSummary(t *testing.T) {
	f := newFixture(t)
	failMember := true
	failSummary := true
	f.hook = func(r chatrunner.Request) error {
		if (failMember && r.Agent.ID == "b") || (failSummary && strings.Contains(r.Prompt, "你是本次讨论主持人")) {
			return errors.New("failed first revision")
		}
		return nil
	}
	d := f.startDiscussion(t, StartInput{})
	d = f.finish(t, d.ID)
	var oldSummary protocol.DiscussionExecution
	for _, e := range d.Executions {
		if e.Kind == "summary" && e.Revision == 1 {
			oldSummary = e
		}
	}
	failMember = false
	failSummary = false
	var member protocol.DiscussionExecution
	for _, e := range d.Executions {
		if e.AgentID == "b" && e.Kind == "member" && e.Round == 1 {
			member = e
		}
	}
	if _, err := f.s.Retry(context.Background(), f.u.ID, d.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	d = f.finish(t, d.ID)
	if oldSummary.ID == "" || d.ActiveRevision < 2 {
		t.Fatalf("fixture did not produce a historical summary: rev=%d", d.ActiveRevision)
	}
	if _, err := f.s.Retry(context.Background(), f.u.ID, d.ID, oldSummary.ID); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("stale historical summary retry = %v, want conflict", err)
	}
}

func TestIdempotentReplayIgnoresAgentDisplayNameChanges(t *testing.T) {
	f := newFixture(t)
	input := StartInput{Topic: "stable topic", IdempotencyKey: "stable-key"}
	d := f.startDiscussion(t, input)
	d = f.finish(t, d.ID)
	g, err := f.st.GroupByID(context.Background(), f.g.ID)
	if err != nil {
		t.Fatal(err)
	}
	g.Members[0].Name = "Renamed Agent"
	oldVersion := g.Version
	g.Version++
	if err := f.st.UpdateGroup(context.Background(), g, oldVersion); err != nil {
		t.Fatal(err)
	}
	replay, err := f.s.Start(context.Background(), f.u, g, input)
	if err != nil || replay.ID != d.ID {
		t.Fatalf("display rename broke idempotent replay: id=%q err=%v", replay.ID, err)
	}
}

func TestToolDiscussionPropagatesModeMCPAndPrompt(t *testing.T) {
	f := newFixtureMode(t, true)
	binding := &protocol.MCPBinding{URL: "http://registry.test/mcp", Token: "request-token"}
	d := f.startDiscussion(t, StartInput{IdempotencyKey: "tool-topic", MCP: binding})
	d = f.finish(t, d.ID)
	if !d.AllowTools {
		t.Fatal("discussion did not snapshot tool mode")
	}
	if d.Status != "completed" {
		t.Fatalf("status = %s", d.Status)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		t.Fatal("no child requests")
	}
	for _, r := range f.requests {
		if !r.Discussion || !r.AllowTools || r.MCP == nil || r.MCP.Token != binding.Token {
			t.Fatalf("tool-mode child request = %+v", r)
		}
		if !strings.Contains(r.Prompt, "允许使用工具") || strings.Contains(r.Prompt, "不执行工具") {
			t.Fatalf("tool-mode prompt missing boundary: %s", r.Prompt)
		}
	}
}

func TestToolDiscussionBridgesApprovalEvents(t *testing.T) {
	f := newFixtureMode(t, true)
	approval := protocol.Approval{ID: "ap-tool", Kind: "command", Title: "run", Command: "printf ok"}
	resolved := approval
	resolved.Decision = protocol.ApprovalAccept
	f.events = []protocol.Event{
		{Type: protocol.EventApprovalRequest, Approval: &approval, Seq: 1},
		{Type: protocol.EventApprovalResolved, Approval: &resolved, Seq: 2},
		{Type: protocol.EventResult, Text: "used tool", Seq: 3},
	}
	d := f.startDiscussion(t, StartInput{IdempotencyKey: "approval-topic"})
	d = f.finish(t, d.ID)
	if d.Status != "completed" {
		t.Fatalf("status = %s", d.Status)
	}
	evs, err := f.s.Events(context.Background(), d.ID, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var sawRequest, sawResolved bool
	for _, ev := range evs {
		if ev.Type != "execution_event" || ev.Event == nil {
			continue
		}
		switch ev.Event.Type {
		case protocol.EventApprovalRequest:
			sawRequest = true
		case protocol.EventApprovalResolved:
			sawResolved = true
		}
	}
	if !sawRequest || !sawResolved {
		t.Fatalf("approval events missing: request=%v resolved=%v", sawRequest, sawResolved)
	}
}

type countingDiscussionStore struct {
	store.Store
	mu        sync.Mutex
	saves     int
	turnReads int
}

func (s *countingDiscussionStore) SaveDiscussion(ctx context.Context, d protocol.Discussion, expected int, events []protocol.DiscussionEvent) error {
	s.mu.Lock()
	s.saves++
	s.mu.Unlock()
	return s.Store.SaveDiscussion(ctx, d, expected, events)
}

func (s *countingDiscussionStore) ListTurnEvents(ctx context.Context, turnID string, afterSeq, limit int) ([]protocol.TurnEvent, error) {
	s.mu.Lock()
	s.turnReads++
	s.mu.Unlock()
	return s.Store.ListTurnEvents(ctx, turnID, afterSeq, limit)
}

func TestDiscussionBridgeBatchesStreamingWritesAndKeepsReferences(t *testing.T) {
	counting := &countingDiscussionStore{Store: store.NewMem()}
	f := newFixtureStoreMode(t, counting, false)
	f.events = make([]protocol.Event, 0, 101)
	for seq := 1; seq <= 100; seq++ {
		f.events = append(f.events, protocol.Event{Type: protocol.EventText, Text: "x", Seq: seq})
	}
	f.events = append(f.events, protocol.Event{Type: protocol.EventResult, Text: strings.Repeat("x", 100), Seq: 101})

	d := f.startDiscussion(t, StartInput{IdempotencyKey: "batched-stream", MaxRounds: 1})
	d = f.finish(t, d.ID)
	if d.Status != "completed" {
		t.Fatalf("status = %s", d.Status)
	}
	seqs := map[string][]int{}
	for after := 0; ; {
		evs, err := f.s.Events(context.Background(), d.ID, after, store.MaxLimit)
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) == 0 {
			break
		}
		for _, ev := range evs {
			if ev.Type == "execution_event" {
				seqs[ev.ExecutionID] = append(seqs[ev.ExecutionID], ev.TurnSeq)
			}
		}
		after = evs[len(evs)-1].Seq
	}
	if len(seqs) != 4 {
		t.Fatalf("execution event groups = %d, want 4", len(seqs))
	}
	for executionID, got := range seqs {
		if len(got) != 101 {
			t.Fatalf("%s child references = %d, want 101", executionID, len(got))
		}
		for i, seq := range got {
			if seq != i+1 {
				t.Fatalf("%s child reference %d = %d", executionID, i, seq)
			}
		}
	}
	counting.mu.Lock()
	saves := counting.saves
	turnReads := counting.turnReads
	counting.mu.Unlock()
	if saves >= 64 {
		t.Fatalf("streaming caused %d snapshot writes; batching did not constrain write amplification", saves)
	}
	if turnReads > 16 {
		t.Fatalf("event replay issued %d turn-event queries; expected per-turn range reads", turnReads)
	}
}

func TestAppendOutputDoesNotRecopySaturatedSnapshot(t *testing.T) {
	out := bounded(strings.Repeat("x", outputLimit+10), outputLimit)
	if len(out) != outputLimit || !strings.HasSuffix(out, truncationMarker) {
		t.Fatalf("unexpected bounded output len=%d", len(out))
	}
	if got := appendOutput(out, "more"); got != out {
		t.Fatal("saturated output changed after another delta")
	}
}
