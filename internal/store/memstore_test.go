package store

import (
	"context"
	"errors"
	"testing"
	"time"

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

func TestMemStoreCountAgentsByStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()

	for _, ag := range []protocol.Agent{
		newTestAgent("ag-1", "a1", "u-1", protocol.VisibilityPublic),
		newTestAgent("ag-2", "a2", "u-1", protocol.VisibilityPrivate),
		newTestAgent("ag-3", "a3", "u-2", protocol.VisibilityPublic),
	} {
		if err := st.CreateAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.UpdateAgentStatus(ctx, "ag-1", protocol.StatusOnline, "rn-1", protocol.Now())
	_ = st.UpdateAgentStatus(ctx, "ag-2", protocol.StatusOnline, "rn-1", protocol.Now())

	n, err := st.CountAgentsByStatus(ctx, protocol.StatusOnline)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("online = %d, want 2", n)
	}
	n, err = st.CountAgentsByStatus(ctx, protocol.StatusOffline)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("offline = %d, want 1", n)
	}
}

func TestMemStoreBatchCountAgentsByOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()

	for _, ag := range []protocol.Agent{
		newTestAgent("ag-1", "a1", "u-alice", protocol.VisibilityPublic),
		newTestAgent("ag-2", "a2", "u-alice", protocol.VisibilityPrivate),
		newTestAgent("ag-3", "a3", "u-bob", protocol.VisibilityPublic),
	} {
		if err := st.CreateAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}

	counts, err := st.BatchCountAgentsByOwner(ctx, []string{"u-alice", "u-bob", "u-nobody"})
	if err != nil {
		t.Fatal(err)
	}
	if counts["u-alice"] != 2 {
		t.Fatalf("alice = %d, want 2", counts["u-alice"])
	}
	if counts["u-bob"] != 1 {
		t.Fatalf("bob = %d, want 1", counts["u-bob"])
	}
	if counts["u-nobody"] != 0 {
		t.Fatalf("nobody = %d, want 0", counts["u-nobody"])
	}
}

func TestMemStoreBatchCountAPIKeysByUser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()

	_ = st.CreateUser(ctx, protocol.User{ID: "u-1", Name: "alice"})
	_ = st.CreateUser(ctx, protocol.User{ID: "u-2", Name: "bob"})

	for i, uid := range []string{"u-1", "u-1", "u-2"} {
		k := protocol.APIKey{
			ID: protocol.NewID("k"), UserID: uid, Name: "key",
			TokenHash: "h" + string(rune('0'+i)), Scope: protocol.ScopeUser,
			CreatedAt: protocol.Now(),
		}
		if err := st.CreateAPIKey(ctx, k); err != nil {
			t.Fatal(err)
		}
	}

	counts, err := st.BatchCountAPIKeysByUser(ctx, []string{"u-1", "u-2", "u-3"})
	if err != nil {
		t.Fatal(err)
	}
	if counts["u-1"] != 2 {
		t.Fatalf("alice keys = %d, want 2", counts["u-1"])
	}
	if counts["u-2"] != 1 {
		t.Fatalf("bob keys = %d, want 1", counts["u-2"])
	}
	if counts["u-3"] != 0 {
		t.Fatalf("unknown keys = %d, want 0", counts["u-3"])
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

func TestMemStoreIdempotency(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()

	rec := protocol.IdempotencyRecord{
		UserID: "u-1", AgentID: "ag-1", KeyHash: "hash", Key: "req-1",
		TurnID: "tn-1", SessionID: "cs-1", RequestHash: "rh", CreatedAt: protocol.Now(),
	}
	if _, err := st.IdempotencyByKey(ctx, "u-1", "ag-1", "hash"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}
	turn := protocol.Turn{ID: "tn-1", SessionID: "cs-1", Seq: 1, Status: protocol.TurnQueued, CreatedAt: protocol.Now()}
	stored, replay, err := st.CreateTurnIdempotent(ctx, turn, rec)
	if err != nil || replay {
		t.Fatalf("first insert: replay=%v err=%v", replay, err)
	}
	if stored.TurnID != "tn-1" {
		t.Fatalf("stored = %+v", stored)
	}
	// A second claim inserts nothing and returns the winner.
	stored, replay, err = st.CreateTurnIdempotent(ctx, protocol.Turn{ID: "tn-2"}, rec)
	if err != nil || !replay || stored.TurnID != "tn-1" {
		t.Fatalf("duplicate claim: stored=%+v replay=%v err=%v", stored, replay, err)
	}
	if got, err := st.IdempotencyByKey(ctx, "u-1", "ag-1", "hash"); err != nil || got.TurnID != "tn-1" {
		t.Fatalf("lookup: %+v err=%v", got, err)
	}
	// The scope is per user and per agent: other callers keep their own keys.
	if _, err := st.IdempotencyByKey(ctx, "u-1", "ag-2", "hash"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("different agent should not see the key: %v", err)
	}
}

func TestMemStoreFailInterruptedTurns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := NewMem()
	now := protocol.Now()
	for _, tt := range []struct{ id, status string }{
		{"tn-q", protocol.TurnQueued},
		{"tn-s", protocol.TurnStreaming},
		{"tn-d", protocol.TurnDone},
		{"tn-e", protocol.TurnError},
	} {
		if err := st.CreateTurn(ctx, protocol.Turn{ID: tt.id, SessionID: "cs-1", Status: tt.status, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := st.FailInterruptedTurns(ctx, now)
	if err != nil || n != 2 {
		t.Fatalf("FailInterruptedTurns = %d, %v; want 2", n, err)
	}
	for _, id := range []string{"tn-q", "tn-s"} {
		turn, err := st.TurnByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if turn.Status != protocol.TurnError || turn.FinishedAt == nil {
			t.Fatalf("%s = %+v, want settled error", id, turn)
		}
	}
	for _, id := range []string{"tn-d", "tn-e"} {
		turn, _ := st.TurnByID(ctx, id)
		if turn.Status == protocol.TurnError && id == "tn-d" {
			t.Fatalf("%s was overwritten", id)
		}
	}
	if n, _ := st.FailInterruptedTurns(ctx, now); n != 0 {
		t.Fatalf("second sweep = %d, want 0", n)
	}
}

func TestMemStoreOAuthCodesAndTokens(t *testing.T) {
	ctx := context.Background()
	m := NewMem()
	now := protocol.Now()

	client := protocol.OAuthClient{
		ID: protocol.NewID("mcpc"), Name: "test",
		RedirectURIs: []string{"http://127.0.0.1:8976/cb"}, CreatedAt: now,
	}
	if err := m.CreateOAuthClient(ctx, client); err != nil {
		t.Fatal(err)
	}
	if got, err := m.OAuthClientByID(ctx, client.ID); err != nil || got.Name != "test" {
		t.Fatalf("client round trip: %v %v", got, err)
	}
	if client.AllowsRedirect("http://evil") {
		t.Fatal("unregistered redirect accepted")
	}

	code := protocol.OAuthCode{
		Hash: "h1", ClientID: client.ID, UserID: "u1", Scope: protocol.ScopeMCPRead,
		CodeChallenge: "c", RedirectURI: client.RedirectURIs[0],
		CreatedAt: now, ExpiresAt: now.Add(protocol.OAuthCodeTTL),
	}
	if err := m.CreateOAuthCode(ctx, code); err != nil {
		t.Fatal(err)
	}
	got, err := m.ConsumeOAuthCode(ctx, code.Hash, now)
	if err != nil || got.Hash != "h1" {
		t.Fatalf("consume: %v %v", got, err)
	}
	if _, err := m.ConsumeOAuthCode(ctx, code.Hash, now); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("second consume err = %v, want not found", err)
	}

	expired := protocol.OAuthCode{
		Hash: "h2", ClientID: client.ID, UserID: "u1", Scope: protocol.ScopeMCPRead,
		CodeChallenge: "c", RedirectURI: client.RedirectURIs[0],
		CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(-time.Minute),
	}
	if err := m.CreateOAuthCode(ctx, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ConsumeOAuthCode(ctx, expired.Hash, now); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("expired code err = %v, want not found", err)
	}

	tok := protocol.OAuthToken{
		Hash: "t1", ClientID: client.ID, UserID: "u1", Scope: protocol.ScopeMCPRead,
		CreatedAt: now, ExpiresAt: now.Add(protocol.OAuthTokenTTL),
	}
	if err := m.CreateOAuthToken(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, err := m.OAuthTokenByHash(ctx, tok.Hash, now); err != nil {
		t.Fatalf("active token: %v", err)
	}
	if _, err := m.OAuthTokenByHash(ctx, tok.Hash, now.Add(protocol.OAuthTokenTTL+time.Second)); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("expired token err = %v", err)
	}
	if err := m.RevokeOAuthToken(ctx, tok.Hash, now); err != nil {
		t.Fatal(err)
	}
	if _, err := m.OAuthTokenByHash(ctx, tok.Hash, now); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("revoked token err = %v", err)
	}
}

// TestMemStoreDeleteSession verifies deleting a session also removes its turns
// and persisted turn events.
func TestMemStoreDeleteSession(t *testing.T) {
	m := NewMem()
	now := protocol.Now()
	if err := m.CreateUser(context.Background(), protocol.User{ID: "u-1", Name: "u", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := m.CreateAgent(context.Background(), protocol.Agent{ID: "ag-1", OwnerID: "u-1", Name: "a", Type: "mock", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	session := protocol.Session{ID: "cs-1", AgentID: "ag-1", UserID: "u-1", Status: protocol.SessionActive, CreatedAt: now}
	if err := m.CreateSession(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	turn := protocol.Turn{ID: "tn-1", SessionID: "cs-1", Seq: 1, Status: protocol.TurnDone, CreatedAt: now}
	if err := m.CreateTurn(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	if err := m.AppendTurnEvent(context.Background(), protocol.TurnEvent{TurnID: "tn-1", Seq: 1, Type: string(protocol.EventText), Text: "hi", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteSession(context.Background(), "cs-1"); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, err := m.SessionByID(context.Background(), "cs-1"); err == nil {
		t.Fatal("session still present after delete")
	}
	if _, err := m.TurnByID(context.Background(), "tn-1"); err == nil {
		t.Fatal("turn still present after session delete")
	}
	if events, err := m.ListTurnEvents(context.Background(), "tn-1", 0, 10); err != nil || len(events) != 0 {
		t.Fatalf("events after delete = %d, err %v", len(events), err)
	}
	if err := m.DeleteSession(context.Background(), "cs-missing"); err == nil {
		t.Fatal("deleting an unknown session should fail")
	}
}
