package chatrunner

import (
	"context"
	"errors"
	"testing"
	"time"

	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

func TestDigest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		n    []int
		want int // expected max length
	}{
		{"short", "hello", nil, 5},
		{"default limit", string(make([]byte, 1000)), nil, digestLimit},
		{"custom limit", "abcdefghij", []int{5}, 5},
		{"utf8 boundary", "a\u00e9bc", []int{3}, 2}, // s[:3] trims trailing continuation byte 0xA9, leaves "a"+0xC3 (2 bytes)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := digest(tc.in, tc.n...)
			if len(got) > tc.want {
				t.Fatalf("digest len %d > %d: %q", len(got), tc.want, got)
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
