package chatrunner

import (
	"context"
	"errors"
	"iter"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"zinta/internal/adapter"
	"zinta/internal/protocol"
	"zinta/internal/store"
)

func TestDigest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		n    []int
		want string
	}{
		{"short", "hello", nil, "hello"},
		{"default limit", string(make([]byte, 1000)), nil, string(make([]byte, digestLimit))},
		{"custom limit", "abcdefghij", []int{5}, "abcde"},
		{"utf8 boundary includes complete rune", "a\u00e9bc", []int{3}, "a\u00e9"},
		{"utf8 boundary drops partial rune", "a\u00e9bc", []int{2}, "a"},
		{"multi-byte rune fits at limit", "ab\u4e2d\u6587", []int{5}, "ab\u4e2d"},
		{"multi-byte rune split at limit", "ab\u4e2d\u6587", []int{4}, "ab"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := digest(tc.in, tc.n...)
			if got != tc.want {
				t.Fatalf("digest = %q, want %q", got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("digest returned invalid UTF-8: %x", got)
			}
		})
	}
}

func TestAgentTimeout(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		native map[string]any
		want   time.Duration
	}{
		{"default", nil, DefaultTimeout},
		{"empty string", map[string]any{"timeout": ""}, DefaultTimeout},
		{"valid", map[string]any{"timeout": "5m"}, 5 * time.Minute},
		{"invalid", map[string]any{"timeout": "bogus"}, DefaultTimeout},
		{"zero", map[string]any{"timeout": "0s"}, DefaultTimeout},
		{"negative", map[string]any{"timeout": "-1s"}, DefaultTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ag := protocol.Agent{Conn: protocol.Conn{Native: tc.native}}
			if got := agentTimeout(ag); got != tc.want {
				t.Fatalf("agentTimeout = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResolveSessionCreatesNew(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)

	// Create prerequisite data.
	u := protocol.User{ID: "u-1", Name: "alice", CreatedAt: protocol.Now()}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	ag := protocol.Agent{
		ID: "ag-1", Name: "bot", OwnerID: "u-1", Type: "mock",
		Conn:   protocol.Conn{Mode: protocol.ConnModeWS},
		Status: protocol.StatusOffline, CreatedAt: protocol.Now(), UpdatedAt: protocol.Now(),
	}
	if err := st.CreateAgent(ctx, ag); err != nil {
		t.Fatal(err)
	}

	req := Request{User: u, Agent: ag, Prompt: "hello"}
	sess, err := svc.resolveSession(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if sess.UserID != "u-1" || sess.AgentID != "ag-1" {
		t.Fatalf("session: %+v", sess)
	}
	if sess.Status != protocol.SessionActive {
		t.Fatalf("status = %q", sess.Status)
	}
}

func TestResolveSessionReusesExisting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)

	u := protocol.User{ID: "u-1", Name: "alice", CreatedAt: protocol.Now()}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	ag := protocol.Agent{
		ID: "ag-1", Name: "bot", OwnerID: "u-1", Type: "mock",
		Conn:   protocol.Conn{Mode: protocol.ConnModeWS},
		Status: protocol.StatusOffline, CreatedAt: protocol.Now(), UpdatedAt: protocol.Now(),
	}
	if err := st.CreateAgent(ctx, ag); err != nil {
		t.Fatal(err)
	}
	now := protocol.Now()
	sess := protocol.Session{ID: "cs-1", AgentID: "ag-1", UserID: "u-1", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}

	got, err := svc.resolveSession(ctx, Request{User: u, Agent: ag, Prompt: "hi", SessionID: "cs-1"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "cs-1" {
		t.Fatalf("expected session cs-1, got %q", got.ID)
	}
}

func TestResolveSessionRejectsWrongUser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)

	u1 := protocol.User{ID: "u-1", Name: "alice", CreatedAt: protocol.Now()}
	u2 := protocol.User{ID: "u-2", Name: "bob", CreatedAt: protocol.Now()}
	if err := st.CreateUser(ctx, u1); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateUser(ctx, u2); err != nil {
		t.Fatal(err)
	}
	ag := protocol.Agent{
		ID: "ag-1", Name: "bot", OwnerID: "u-1", Type: "mock",
		Conn:   protocol.Conn{Mode: protocol.ConnModeWS},
		Status: protocol.StatusOffline, CreatedAt: protocol.Now(), UpdatedAt: protocol.Now(),
	}
	if err := st.CreateAgent(ctx, ag); err != nil {
		t.Fatal(err)
	}
	now := protocol.Now()
	sess := protocol.Session{ID: "cs-1", AgentID: "ag-1", UserID: "u-1", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}

	// bob tries to use alice's session
	_, err := svc.resolveSession(ctx, Request{User: u2, Agent: ag, Prompt: "hi", SessionID: "cs-1"})
	if err == nil {
		t.Fatal("expected error for cross-user session access")
	}
}

func TestResolveSessionRejectsClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)

	u := protocol.User{ID: "u-1", Name: "alice", CreatedAt: protocol.Now()}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	ag := protocol.Agent{
		ID: "ag-1", Name: "bot", OwnerID: "u-1", Type: "mock",
		Conn:   protocol.Conn{Mode: protocol.ConnModeWS},
		Status: protocol.StatusOffline, CreatedAt: protocol.Now(), UpdatedAt: protocol.Now(),
	}
	if err := st.CreateAgent(ctx, ag); err != nil {
		t.Fatal(err)
	}
	now := protocol.Now()
	sess := protocol.Session{ID: "cs-1", AgentID: "ag-1", UserID: "u-1", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := st.CloseSession(ctx, "cs-1"); err != nil {
		t.Fatal(err)
	}

	_, err := svc.resolveSession(ctx, Request{User: u, Agent: ag, Prompt: "hi", SessionID: "cs-1"})
	if err == nil {
		t.Fatal("expected error for closed session")
	}
}

func TestStreamApprovalIsDeliveredOnce(t *testing.T) {
	t.Parallel()
	var gotID, gotScope string
	var gotDecision protocol.ApprovalDecision
	st := &Stream{
		approvals: map[string]struct{}{"ap-1": {}},
		approve: func(id string, decision protocol.ApprovalDecision, scope string) error {
			gotID, gotDecision, gotScope = id, decision, scope
			return nil
		},
	}
	if err := st.DecideApproval("ap-1", protocol.ApprovalAcceptForSession, "session"); err != nil {
		t.Fatal(err)
	}
	if gotID != "ap-1" || gotDecision != protocol.ApprovalAcceptForSession || gotScope != "session" {
		t.Fatalf("delivered = %q %q %q", gotID, gotDecision, gotScope)
	}
	if err := st.DecideApproval("ap-1", protocol.ApprovalAccept, "once"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("second decision error = %v, want not found", err)
	}
}

func TestDecideApprovalChecksTurnOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)
	now := protocol.Now()
	u1 := protocol.User{ID: "u-1", Name: "alice", CreatedAt: now}
	u2 := protocol.User{ID: "u-2", Name: "bob", CreatedAt: now}
	ag := protocol.Agent{ID: "ag-1", Name: "bot", OwnerID: u1.ID, Type: "mock", Conn: protocol.Conn{Mode: protocol.ConnModeWS}, CreatedAt: now, UpdatedAt: now}
	sess := protocol.Session{ID: "cs-1", AgentID: ag.ID, UserID: u1.ID, Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	turn := protocol.Turn{ID: "tn-1", SessionID: sess.ID, Seq: 1, PromptDigest: "go", Status: protocol.TurnStreaming, CreatedAt: now}
	for _, fn := range []func() error{
		func() error { return st.CreateUser(ctx, u1) },
		func() error { return st.CreateUser(ctx, u2) },
		func() error { return st.CreateAgent(ctx, ag) },
		func() error { return st.CreateSession(ctx, sess) },
		func() error { return st.CreateTurn(ctx, turn) },
	} {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}
	live := &Stream{approvals: map[string]struct{}{"ap-1": {}}, approve: func(string, protocol.ApprovalDecision, string) error { return nil }}
	svc.running[turn.ID] = live

	if err := svc.DecideApproval(ctx, u2.ID, turn.ID, "ap-1", protocol.ApprovalAccept, "once"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("wrong owner error = %v, want not found", err)
	}
	if err := svc.DecideApproval(ctx, u1.ID, turn.ID, "ap-1", protocol.ApprovalAccept, "once"); err != nil {
		t.Fatalf("owner decision: %v", err)
	}
}

type mcpCaptureDriver struct {
	got     chan *protocol.MCPBinding
	workdir chan string
}

func (d *mcpCaptureDriver) Name() string                  { return "mcp-capture" }
func (d *mcpCaptureDriver) Validate(adapter.Config) error { return nil }
func (d *mcpCaptureDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (d *mcpCaptureDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true}
}
func (d *mcpCaptureDriver) ChatStream(_ context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	d.got <- req.MCP
	if d.workdir != nil {
		d.workdir <- cfg.String("workdir", "")
	}
	return func(yield func(adapter.Event) bool) {
		yield(adapter.Event{Type: protocol.EventResult, Text: "ok"})
	}, nil
}

func TestHTTPDirectTurnReceivesMCPBinding(t *testing.T) {
	t.Parallel()
	typeName := protocol.NewID("mcp-http")
	driver := &mcpCaptureDriver{got: make(chan *protocol.MCPBinding, 1)}
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return driver, nil })

	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)
	now := protocol.Now()
	user := protocol.User{ID: "u-mcp", Name: "mcp", CreatedAt: now}
	agent := protocol.Agent{
		ID: "ag-mcp", Name: "agent", OwnerID: user.ID, Type: typeName,
		Conn: protocol.Conn{Mode: protocol.ConnModeHTTP}, Status: protocol.StatusOnline,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}
	binding := &protocol.MCPBinding{URL: "https://hub.example/mcp", Token: "caller-token", AgentID: "ag-caller"}
	stream, _, err := svc.Start(ctx, Request{User: user, Agent: agent, Prompt: "discover", MCP: binding})
	if err != nil {
		t.Fatal(err)
	}
	if state := stream.Wait(); state.Status != protocol.TurnDone {
		t.Fatalf("turn state = %+v", state)
	}
	select {
	case got := <-driver.got:
		if got == nil || got.URL != binding.URL || got.Token != binding.Token || got.AgentID != agent.ID {
			t.Fatalf("MCP binding = %+v", got)
		}
		if binding.AgentID != "ag-caller" {
			t.Fatalf("original binding was mutated: %+v", binding)
		}
	default:
		t.Fatal("adapter did not receive MCP binding")
	}
}

func TestTurnPersistsFullPromptAndBoundedDigest(t *testing.T) {
	t.Parallel()
	typeName := protocol.NewID("full-prompt")
	driver := &mcpCaptureDriver{got: make(chan *protocol.MCPBinding, 1)}
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return driver, nil })

	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)
	now := protocol.Now()
	user := protocol.User{ID: "u-prompt", Name: "prompt", CreatedAt: now}
	agent := protocol.Agent{
		ID: "ag-prompt", Name: "agent", OwnerID: user.ID, Type: typeName,
		Conn: protocol.Conn{Mode: protocol.ConnModeHTTP}, Status: protocol.StatusOnline,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}

	prompt := strings.Repeat("完整提示词", 200)
	stream, _, err := svc.Start(ctx, Request{User: user, Agent: agent, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	if state := stream.Wait(); state.Status != protocol.TurnDone {
		t.Fatalf("turn state = %+v", state)
	}
	turn, err := st.TurnByID(ctx, stream.TurnID)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Prompt != prompt {
		t.Fatalf("stored prompt len = %d, want %d", len(turn.Prompt), len(prompt))
	}
	if len(turn.PromptDigest) > digestLimit {
		t.Fatalf("digest length = %d, want <= %d", len(turn.PromptDigest), digestLimit)
	}
}

func TestProjectWorkdirOverrideAndSessionIsolation(t *testing.T) {
	t.Parallel()
	typeName := protocol.NewID("project-http")
	driver := &mcpCaptureDriver{got: make(chan *protocol.MCPBinding, 2), workdir: make(chan string, 2)}
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return driver, nil })

	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)
	now := protocol.Now()
	user := protocol.User{ID: "u-project", Name: "project", CreatedAt: now}
	agent := protocol.Agent{
		ID: "ag-project", Name: "project-agent", OwnerID: user.ID, Type: typeName,
		Conn:   protocol.Conn{Mode: protocol.ConnModeHTTP, Native: map[string]any{"workdir": "/configured"}},
		Status: protocol.StatusOnline, CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}
	group := protocol.ProjectGroup{ID: "pg1", OwnerUserID: user.ID, Name: "Project", Status: protocol.ProjectGroupStatusActive, Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := st.CreateProjectGroup(ctx, group); err != nil {
		t.Fatal(err)
	}
	req := protocol.ProjectRequirement{ID: "pr1", GroupID: group.ID, OwnerUserID: user.ID, Title: "R", Status: protocol.RequirementStatusExecuting, Version: 1, CreatedAt: now, UpdatedAt: now}
	if _, _, err := st.CreateProjectRequirement(ctx, req); err != nil {
		t.Fatal(err)
	}
	sess := protocol.Session{ID: "ps1", AgentID: agent.ID, UserID: user.ID, Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := st.CreateSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := st.LinkProjectSession(ctx, sess.ID, req.ID); err != nil {
		t.Fatal(err)
	}

	if _, _, err := svc.Start(ctx, Request{User: user, Agent: agent, Prompt: "private", SessionID: sess.ID}); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("private turn into project session err=%v", err)
	}
	stream, _, err := svc.Start(ctx, Request{User: user, Agent: agent, Prompt: "task", SessionID: sess.ID, Project: true, AllowTools: true, Workdir: "/task/worktree"})
	if err != nil {
		t.Fatal(err)
	}
	if state := stream.Wait(); state.Status != protocol.TurnDone {
		t.Fatalf("project turn state=%+v", state)
	}
	select {
	case got := <-driver.workdir:
		if got != "/task/worktree" {
			t.Fatalf("workdir=%q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("adapter did not receive workdir override")
	}
}

type earlySessionDriver struct{}

func (d *earlySessionDriver) Name() string                  { return "early-session" }
func (d *earlySessionDriver) Validate(adapter.Config) error { return nil }
func (d *earlySessionDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (d *earlySessionDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true}
}
func (d *earlySessionDriver) ChatStream(context.Context, adapter.Config, adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	return func(yield func(adapter.Event) bool) {
		yield(adapter.Event{Type: protocol.EventText, Text: "partial", SessionID: "native-early"})
		yield(adapter.Event{Type: protocol.EventError, Text: "failed after session creation"})
	}, nil
}

func TestFailedTurnStillPersistsEarlyNativeSessionID(t *testing.T) {
	t.Parallel()
	typeName := protocol.NewID("early-session")
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) {
		return &earlySessionDriver{}, nil
	})

	ctx := context.Background()
	st := store.NewMem()
	svc := New(st, nil, nil)
	now := protocol.Now()
	user := protocol.User{ID: "u-early", Name: "early", CreatedAt: now}
	agent := protocol.Agent{
		ID: "ag-early", Name: "agent", OwnerID: user.ID, Type: typeName,
		Conn: protocol.Conn{Mode: protocol.ConnModeHTTP}, Status: protocol.StatusOnline,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}

	stream, _, err := svc.Start(ctx, Request{User: user, Agent: agent, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	state := stream.Wait()
	if state.Status != protocol.TurnError || state.NativeSessionID != "native-early" {
		t.Fatalf("end state = %+v", state)
	}
	session, err := st.SessionByID(ctx, stream.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if session.NativeSessionID != "native-early" || session.Turns != 0 {
		t.Fatalf("session after failed turn = %+v", session)
	}
}
