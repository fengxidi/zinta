package store

import (
	"context"
	"errors"
	"testing"

	"agentregistry/internal/protocol"
)

func newTestAgent(id, name, owner, visibility string) protocol.Agent {
	now := protocol.Now()
	return protocol.Agent{
		ID: id, Name: name, OwnerID: owner, OwnerName: owner, Type: "mock",
		Visibility: visibility, Conn: protocol.Conn{Mode: protocol.ConnModeWS},
		Status: protocol.StatusOffline, CreatedAt: now, UpdatedAt: now,
	}
}

func TestMemStoreUsersAndKeys(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()

	u := protocol.User{ID: "u-1", Name: "alice", CreatedAt: protocol.Now()}
	if err := st.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateUser(ctx, u); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("duplicate user: %v", err)
	}
	if _, err := st.UserByName(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UserByName(ctx, "bob"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("missing user: %v", err)
	}

	k := protocol.APIKey{ID: "k-1", UserID: u.ID, Name: "main", TokenHash: "h1", Scope: protocol.ScopeUser, CreatedAt: protocol.Now()}
	if err := st.CreateAPIKey(ctx, k); err != nil {
		t.Fatal(err)
	}
	got, err := st.APIKeyByHash(ctx, "h1")
	if err != nil || got.ID != "k-1" {
		t.Fatalf("by hash: %+v, %v", got, err)
	}
	if err := st.DeleteAPIKey(ctx, "k-1", "u-2"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("cross-user delete: %v", err)
	}
	if err := st.DeleteAPIKey(ctx, "k-1", "u-1"); err != nil {
		t.Fatal(err)
	}
}

func TestMemStoreAgentVisibilityAndPaging(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()

	for _, ag := range []protocol.Agent{
		newTestAgent("ag-1", "pub", "u-alice", protocol.VisibilityPublic),
		newTestAgent("ag-2", "priv", "u-alice", protocol.VisibilityPrivate),
		newTestAgent("ag-3", "bob-pub", "u-bob", protocol.VisibilityPublic),
	} {
		if err := st.CreateAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}

	// bob sees the two public agents only.
	page, err := st.ListAgents(ctx, AgentFilter{ViewerID: "u-bob"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("bob sees %d agents, want 2", len(page.Items))
	}

	// alice sees her two + bob's public one.
	page, err = st.ListAgents(ctx, AgentFilter{ViewerID: "u-alice"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("alice sees %d agents, want 3", len(page.Items))
	}

	// pagination: limit 1 returns a cursor that walks the rest.
	seen := map[string]bool{}
	cursor := ""
	for i := 0; i < 5; i++ {
		page, err = st.ListAgents(ctx, AgentFilter{ViewerID: "u-alice", Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range page.Items {
			seen[a.ID] = true
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 3 {
		t.Fatalf("paging visited %d agents, want 3", len(seen))
	}

	// status update through the claim path.
	if err := st.UpdateAgentStatus(ctx, "ag-1", protocol.StatusOnline, "rn-1", protocol.Now()); err != nil {
		t.Fatal(err)
	}
	ag, _ := st.AgentByID(ctx, "ag-1")
	if ag.Status != protocol.StatusOnline || ag.RunnerID != "rn-1" {
		t.Fatalf("status: %+v", ag)
	}
}

func TestMemStoreSessionsTurnsAndDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()
	if err := st.CreateUser(ctx, protocol.User{ID: "u-1", Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAgent(ctx, newTestAgent("ag-1", "bot", "u-1", protocol.VisibilityPrivate)); err != nil {
		t.Fatal(err)
	}

	now := protocol.Now()
	s := protocol.Session{ID: "cs-1", AgentID: "ag-1", UserID: "u-1", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := st.CreateSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateTurn(ctx, protocol.Turn{ID: "tn-1", SessionID: "cs-1", Seq: 1, Status: protocol.TurnQueued, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishTurn(ctx, "tn-1", protocol.TurnDone, "", 3, 10, now); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordTurnDone(ctx, "cs-1", "native-1", now); err != nil {
		t.Fatal(err)
	}
	got, _ := st.SessionByID(ctx, "cs-1")
	if got.Turns != 1 || got.NativeSessionID != "native-1" {
		t.Fatalf("session after turn: %+v", got)
	}

	n, err := st.CountActiveSessionsByAgent(ctx, "ag-1")
	if err != nil || n != 1 {
		t.Fatalf("active sessions = %d, %v", n, err)
	}

	// Deleting the agent cascades to sessions.
	if err := st.DeleteAgent(ctx, "ag-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SessionByID(ctx, "cs-1"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("session survived cascade: %v", err)
	}
}

func TestMemStoreAudit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()
	for i := 0; i < 3; i++ {
		if err := st.AppendAudit(ctx, protocol.AuditEntry{Action: protocol.AuditChat, UserID: "u-1"}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := st.ListAudit(ctx, 2, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.NextCursor == "" {
		t.Fatalf("audit page: %+v", page)
	}
	page2, err := st.ListAudit(ctx, 2, page.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(page2.Items) != 1 {
		t.Fatalf("audit page 2: %+v", page2)
	}
}
