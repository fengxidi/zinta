package store_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"

	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// newTestMySQL opens the real MySQL store and wipes every table.
//
// The test is skipped unless AGENTREGISTRY_TEST_MYSQL_DSN is set, and the DSN
// MUST point at a scratch database: the test deletes all rows it finds.
func newTestMySQL(t *testing.T) (*store.MySQL, *sql.DB, context.Context) {
	t.Helper()
	dsn := os.Getenv("AGENTREGISTRY_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("AGENTREGISTRY_TEST_MYSQL_DSN not set; skipping MySQL integration test (point it at a scratch database)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	raw, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("open raw connection: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })

	// Child tables first so the deletes never trip the foreign keys.
	for _, table := range []string{"discussion_session_references", "discussion_events", "discussions", "group_conversations", "turn_events", "turns", "sessions", "agent_shares", "agents", "api_keys", "audit_log", "oauth_codes", "oauth_tokens", "oauth_clients", "users"} {
		if _, err := raw.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			t.Fatalf("wipe %s: %v", table, err)
		}
	}
	return st, raw, ctx
}

func mkUser(t *testing.T, st *store.MySQL, ctx context.Context, name string, at time.Time) string {
	t.Helper()
	id := protocol.NewID("u")
	if err := st.CreateUser(ctx, protocol.User{ID: id, Name: name, CreatedAt: at}); err != nil {
		t.Fatalf("create user %s: %v", name, err)
	}
	return id
}

func mkAgent(t *testing.T, st *store.MySQL, ctx context.Context, ownerID, name string) string {
	t.Helper()
	id := protocol.NewID("ag")
	if err := st.CreateAgent(ctx, protocol.Agent{
		ID:        id,
		OwnerID:   ownerID,
		Name:      name,
		Type:      "mock",
		Conn:      protocol.Conn{Mode: protocol.ConnModeWS},
		CreatedAt: protocol.Now(),
	}); err != nil {
		t.Fatalf("create agent %s: %v", name, err)
	}
	return id
}

func mkSession(t *testing.T, st *store.MySQL, ctx context.Context, id, agentID, userID string, at time.Time) {
	t.Helper()
	if err := st.CreateSession(ctx, protocol.Session{
		ID:        id,
		AgentID:   agentID,
		UserID:    userID,
		Title:     "t",
		CreatedAt: at,
	}); err != nil {
		t.Fatalf("create session %s: %v", id, err)
	}
}

func mkTurn(t *testing.T, st *store.MySQL, ctx context.Context, id, sessionID string, seq int, at time.Time) {
	t.Helper()
	if err := st.CreateTurn(ctx, protocol.Turn{
		ID:           id,
		SessionID:    sessionID,
		Seq:          seq,
		PromptDigest: "p",
		Status:       protocol.TurnQueued,
		CreatedAt:    at,
	}); err != nil {
		t.Fatalf("create turn %s seq %d: %v", id, seq, err)
	}
}

// TestDeleteSessionRemovesTurnsAndEvents verifies the manual cascade: a
// session delete also removes its turns and persisted turn events.
func TestDeleteSessionRemovesTurnsAndEvents(t *testing.T) {
	st, _, ctx := newTestMySQL(t)
	at := protocol.Now()
	owner := mkUser(t, st, ctx, "del-owner", at)
	ag := mkAgent(t, st, ctx, owner, "del-agent")
	mkSession(t, st, ctx, "cs-del", ag, owner, at)
	mkTurn(t, st, ctx, "tn-del", "cs-del", 1, at)
	if err := st.AppendTurnEvent(ctx, protocol.TurnEvent{
		TurnID: "tn-del", Seq: 1, Type: string(protocol.EventText), Text: "hi", CreatedAt: at,
	}); err != nil {
		t.Fatalf("append event: %v", err)
	}

	if err := st.DeleteSession(ctx, "cs-del"); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, err := st.SessionByID(ctx, "cs-del"); err == nil {
		t.Fatal("session still present after delete")
	}
	if _, err := st.TurnByID(ctx, "tn-del"); err == nil {
		t.Fatal("turn still present after session delete")
	}
	if events, err := st.ListTurnEvents(ctx, "tn-del", 0, 10); err != nil || len(events) != 0 {
		t.Fatalf("events after delete = %d, err %v", len(events), err)
	}
	if err := st.DeleteSession(ctx, "cs-del"); err == nil {
		t.Fatal("deleting a missing session should fail")
	}
}

// TestCursorPaginationStaysInScope guards the SQL grouping of the cursor
// predicate: `scope AND (created_at < c OR (created_at = c AND id < i))` must
// not degrade to `scope AND created_at < c OR (...)` which would return rows
// belonging to other users/sessions once a page boundary shares a timestamp.
func TestCursorPaginationStaysInScope(t *testing.T) {
	st, _, ctx := newTestMySQL(t)
	at := protocol.Now()

	bob := mkUser(t, st, ctx, "bob", at)
	carol := mkUser(t, st, ctx, "carol", at)
	agentID := mkAgent(t, st, ctx, bob, "a1")

	// Interleave the ids so an ungrouped OR clause leaks the other scope.
	mkSession(t, st, ctx, "cs-b", agentID, bob, at)
	mkSession(t, st, ctx, "cs-a", agentID, bob, at)
	mkSession(t, st, ctx, "cs-d", agentID, carol, at)
	mkSession(t, st, ctx, "cs-c", agentID, carol, at)

	var bobSeen, carolSeen []string
	page, err := st.ListSessions(ctx, bob, "", 1, "")
	if err != nil {
		t.Fatalf("sessions page 1: %v", err)
	}
	bobSeen = append(bobSeen, page.Items[0].ID)
	for page.NextCursor != "" {
		page, err = st.ListSessions(ctx, bob, "", 1, page.NextCursor)
		if err != nil {
			t.Fatalf("sessions page next: %v", err)
		}
		for _, s := range page.Items {
			bobSeen = append(bobSeen, s.ID)
		}
	}
	if len(bobSeen) != 2 || bobSeen[0] != "cs-b" || bobSeen[1] != "cs-a" {
		t.Fatalf("bob sessions = %v, want [cs-b cs-a]", bobSeen)
	}

	page, err = st.ListSessions(ctx, carol, "", 10, "")
	if err != nil {
		t.Fatalf("sessions carol: %v", err)
	}
	for _, s := range page.Items {
		carolSeen = append(carolSeen, s.ID)
		if s.UserID != carol {
			t.Fatalf("carol page leaked session %s of user %s", s.ID, s.UserID)
		}
	}
	if len(carolSeen) != 2 {
		t.Fatalf("carol sessions = %v, want 2 rows", carolSeen)
	}

	// Same exercise for turns across two sessions of the same user.
	mkTurn(t, st, ctx, "tn-b", "cs-b", 2, at)
	mkTurn(t, st, ctx, "tn-a", "cs-b", 1, at)
	mkTurn(t, st, ctx, "tn-d", "cs-a", 2, at)
	mkTurn(t, st, ctx, "tn-c", "cs-a", 1, at)

	var turns []string
	tp, err := st.ListTurns(ctx, "cs-b", 1, "")
	if err != nil {
		t.Fatalf("turns page 1: %v", err)
	}
	turns = append(turns, tp.Items[0].ID)
	for tp.NextCursor != "" {
		tp, err = st.ListTurns(ctx, "cs-b", 1, tp.NextCursor)
		if err != nil {
			t.Fatalf("turns page next: %v", err)
		}
		for _, turn := range tp.Items {
			turns = append(turns, turn.ID)
		}
	}
	if len(turns) != 2 || turns[0] != "tn-b" || turns[1] != "tn-a" {
		t.Fatalf("session cs-b turns = %v, want [tn-b tn-a]", turns)
	}
}

// TestTurnEventsPersistAndFinish covers the durable-turn SQL: event upsert,
// ordered reads, and the transactional turn/session finish.
func TestTurnEventsPersistAndFinish(t *testing.T) {
	st, _, ctx := newTestMySQL(t)
	at := protocol.Now()
	bob := mkUser(t, st, ctx, "bob", at)
	agentID := mkAgent(t, st, ctx, bob, "a1")
	mkSession(t, st, ctx, "cs-1", agentID, bob, at)
	mkTurn(t, st, ctx, "tn-1", "cs-1", 1, at)

	if err := st.MarkTurnStarted(ctx, "tn-1", at); err != nil {
		t.Fatalf("mark started: %v", err)
	}

	for i, ev := range []protocol.TurnEvent{
		{Seq: 1, Type: string(protocol.EventText), Text: "hello"},
		{Seq: 2, Type: string(protocol.EventToolCall), ToolName: "shell", Text: "ls"},
		{Seq: 3, Type: string(protocol.EventResult), Text: "done", SessionID: "native-1"},
	} {
		ev.TurnID = "tn-1"
		if err := st.AppendTurnEvent(ctx, ev); err != nil {
			t.Fatalf("append event %d: %v", i, err)
		}
	}
	// A retried append of an existing seq overwrites instead of duplicating.
	if err := st.AppendTurnEvent(ctx, protocol.TurnEvent{
		TurnID: "tn-1", Seq: 2, Type: string(protocol.EventText), Text: "retried",
	}); err != nil {
		t.Fatalf("append duplicate: %v", err)
	}
	all, err := st.ListTurnEvents(ctx, "tn-1", 0, 0)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("events = %d, want 3", len(all))
	}
	if all[1].Text != "retried" || all[1].Type != string(protocol.EventText) {
		t.Fatalf("duplicate seq not overwritten: %+v", all[1])
	}
	tail, err := st.ListTurnEvents(ctx, "tn-1", 1, 0)
	if err != nil {
		t.Fatalf("list events after: %v", err)
	}
	if len(tail) != 2 || tail[0].Seq != 2 || tail[1].Seq != 3 {
		t.Fatalf("events after 1 = %+v, want seq 2,3", tail)
	}

	if err := st.FinishTurnAndSession(ctx, "tn-1", "cs-1", protocol.TurnDone, "", 3, 12, at, "native-1"); err != nil {
		t.Fatalf("finish turn: %v", err)
	}
	turn, err := st.TurnByID(ctx, "tn-1")
	if err != nil {
		t.Fatalf("turn by id: %v", err)
	}
	if turn.Status != protocol.TurnDone || turn.EventsCount != 3 || turn.TextLen != 12 || turn.FinishedAt == nil {
		t.Fatalf("finished turn = %+v", turn)
	}
	sess, err := st.SessionByID(ctx, "cs-1")
	if err != nil {
		t.Fatalf("session by id: %v", err)
	}
	if sess.Turns != 1 || sess.NativeSessionID != "native-1" {
		t.Fatalf("session after finish = %+v, want turns=1 native=native-1", sess)
	}

	if err := st.FinishTurnAndSession(ctx, "tn-missing", "cs-1", protocol.TurnDone, "", 0, 0, at, ""); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("finish missing turn err = %v, want ErrNotFound", err)
	}
}

// TestDeleteAgentRemovesTurnEvents verifies the explicit cascade: a schema
// created by AutoMigrate alone has no foreign keys, so DeleteAgent must clean
// turn_events, turns and sessions itself.
func TestDeleteAgentRemovesTurnEvents(t *testing.T) {
	st, raw, ctx := newTestMySQL(t)
	at := protocol.Now()
	bob := mkUser(t, st, ctx, "bob", at)
	agentID := mkAgent(t, st, ctx, bob, "a1")
	mkSession(t, st, ctx, "cs-1", agentID, bob, at)
	mkTurn(t, st, ctx, "tn-1", "cs-1", 1, at)
	if err := st.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: "tn-1", Seq: 1, Type: string(protocol.EventText), Text: "hi"}); err != nil {
		t.Fatalf("append event: %v", err)
	}

	if err := st.DeleteAgent(ctx, agentID); err != nil {
		t.Fatalf("delete agent: %v", err)
	}
	for _, tc := range []struct{ table, query string }{
		{"turn_events", "SELECT COUNT(*) FROM turn_events WHERE turn_id = 'tn-1'"},
		{"turns", "SELECT COUNT(*) FROM turns WHERE session_id = 'cs-1'"},
		{"sessions", "SELECT COUNT(*) FROM sessions WHERE id = 'cs-1'"},
	} {
		var n int
		if err := raw.QueryRowContext(ctx, tc.query).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", tc.table, err)
		}
		if n != 0 {
			t.Fatalf("%s rows after DeleteAgent = %d, want 0", tc.table, n)
		}
	}
	if _, err := st.AgentByID(ctx, agentID); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("AgentByID after delete err = %v, want ErrNotFound", err)
	}
}

func TestMySQLIdempotencyAndInterruptedTurns(t *testing.T) {
	st, _, ctx := newTestMySQL(t)
	at := protocol.Now()
	bob := mkUser(t, st, ctx, "bob", at)
	agentID := mkAgent(t, st, ctx, bob, "a1")
	mkSession(t, st, ctx, "cs-1", agentID, bob, at)

	if _, err := st.IdempotencyByKey(ctx, bob, agentID, "h1"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("missing key err = %v, want ErrNotFound", err)
	}

	rec := protocol.IdempotencyRecord{
		UserID: bob, AgentID: agentID, KeyHash: "h1", Key: "req-1",
		TurnID: "tn-1", SessionID: "cs-1", RequestHash: "rh", CreatedAt: at,
	}
	turn := protocol.Turn{ID: "tn-1", SessionID: "cs-1", Seq: 1, Status: protocol.TurnQueued, CreatedAt: at}
	stored, replay, err := st.CreateTurnIdempotent(ctx, turn, rec)
	if err != nil || replay || stored.TurnID != "tn-1" {
		t.Fatalf("first claim: stored=%+v replay=%v err=%v", stored, replay, err)
	}
	// Duplicate claim hits the primary key and replays the winner.
	turn2 := protocol.Turn{ID: "tn-2", SessionID: "cs-1", Seq: 2, Status: protocol.TurnQueued, CreatedAt: at}
	stored, replay, err = st.CreateTurnIdempotent(ctx, turn2, rec)
	if err != nil || !replay || stored.TurnID != "tn-1" {
		t.Fatalf("duplicate claim: stored=%+v replay=%v err=%v", stored, replay, err)
	}
	// The loser's turn must not be inserted.
	if _, err := st.TurnByID(ctx, "tn-2"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("loser turn inserted: %v", err)
	}

	// Startup sweep settles everything left non-terminal.
	if err := st.CreateTurn(ctx, protocol.Turn{ID: "tn-3", SessionID: "cs-1", Seq: 3, Status: protocol.TurnQueued, CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	n, err := st.FailInterruptedTurns(ctx, protocol.Now())
	if err != nil || n != 2 {
		t.Fatalf("FailInterruptedTurns = %d, %v; want 2", n, err)
	}
	settled, err := st.TurnByID(ctx, "tn-1")
	if err != nil {
		t.Fatal(err)
	}
	if settled.Status != protocol.TurnError || settled.FinishedAt == nil {
		t.Fatalf("settled turn = %+v", settled)
	}
}

// TestMySQLAgentsWithoutShareLinks: share_token is nullable and agents
// without a link must insert NULL, otherwise the unique index turns one
// legacy "" row into a global conflict for every later agent.
func TestMySQLAgentsWithoutShareLinks(t *testing.T) {
	st, raw, ctx := newTestMySQL(t)
	owner := mkUser(t, st, ctx, "owner", protocol.Now())
	// A legacy row holding the empty string (the exact production shape).
	if _, err := raw.ExecContext(ctx,
		`INSERT INTO agents (id, name, owner_id, type, visibility, conn, share_token, status, created_at, updated_at)
		 VALUES (?, ?, ?, 'mock', 'private', '{"mode":"ws-connector"}', '', 'offline', NOW(3), NOW(3))`,
		protocol.NewID("ag"), "legacy-empty", owner); err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}
	for i, name := range []string{"no-link-a", "no-link-b", "no-link-c"} {
		ag := protocol.Agent{
			ID: protocol.NewID("ag"), Name: name, OwnerID: owner, OwnerName: "owner",
			Type: "mock", Visibility: protocol.VisibilityPrivate,
			Conn:   protocol.Conn{Mode: protocol.ConnModeWS, Native: map[string]any{}},
			Status: protocol.StatusOffline, CreatedAt: protocol.Now(), UpdatedAt: protocol.Now(),
		}
		if err := st.CreateAgent(ctx, ag); err != nil {
			t.Fatalf("create agent %d (%s): %v", i, name, err)
		}
	}
	var nulls int
	if err := raw.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agents WHERE share_token IS NULL`).Scan(&nulls); err != nil {
		t.Fatalf("count null share tokens: %v", err)
	}
	if nulls != 3 {
		t.Fatalf("agents without links with NULL share_token = %d, want 3", nulls)
	}
}

// TestAgentShareTokenLifecycle pins the NULL-vs-empty semantics of
// agents.share_token: the unique index tolerates many NULLs but only one
// empty string, so the store must never write "".
func TestAgentShareTokenLifecycle(t *testing.T) {
	st, raw, ctx := newTestMySQL(t)
	uid := mkUser(t, st, ctx, "alice", protocol.Now())
	a := mkAgent(t, st, ctx, uid, "a")
	_ = mkAgent(t, st, ctx, uid, "b") // second empty token must not collide

	var nulls int
	if err := raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM agents WHERE share_token IS NULL").Scan(&nulls); err != nil {
		t.Fatal(err)
	}
	if nulls != 2 {
		t.Fatalf("NULL share_token rows = %d, want 2", nulls)
	}

	ag, err := st.AgentByID(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	ag.Description = "patched"
	ag.Policy = protocol.AgentPolicy{MaxTurnsPerSession: 3, MaxDurationSeconds: 120}
	if err := st.UpdateAgent(ctx, ag); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := st.AgentByID(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if got.Description != "patched" || got.Policy.MaxTurnsPerSession != 3 || got.Policy.MaxDurationSeconds != 120 {
		t.Fatalf("update lost fields: %+v", got)
	}

	got.ShareToken = "sh_test"
	if err := st.UpdateAgent(ctx, got); err != nil {
		t.Fatalf("set share token: %v", err)
	}
	if got, _ = st.AgentByID(ctx, a); got.ShareToken != "sh_test" {
		t.Fatalf("share token = %q, want sh_test", got.ShareToken)
	}

	got.ShareToken = ""
	if err := st.UpdateAgent(ctx, got); err != nil {
		t.Fatalf("clear share token: %v", err)
	}
	var isNull bool
	if err := raw.QueryRowContext(ctx, "SELECT share_token IS NULL FROM agents WHERE id = ?", a).Scan(&isNull); err != nil {
		t.Fatal(err)
	}
	if !isNull {
		t.Fatal("cleared share token was not written as NULL")
	}
}

// TestOAuthLifecycle covers the OAuth tables the MCP endpoint relies on:
// dynamic clients, single-use codes and revocable access tokens.
func TestOAuthLifecycle(t *testing.T) {
	st, _, ctx := newTestMySQL(t)
	now := protocol.Now()
	client := protocol.OAuthClient{
		ID: protocol.NewID("mcpc"), Name: "it",
		RedirectURIs: []string{"http://127.0.0.1:8976/cb", "https://example.com/cb"},
		CreatedAt:    now,
	}
	if err := st.CreateOAuthClient(ctx, client); err != nil {
		t.Fatalf("create client: %v", err)
	}
	got, err := st.OAuthClientByID(ctx, client.ID)
	if err != nil || len(got.RedirectURIs) != 2 || got.Name != "it" {
		t.Fatalf("client round trip: %+v %v", got, err)
	}

	code := protocol.OAuthCode{
		Hash: "hash-code", ClientID: client.ID, UserID: "u1", Scope: protocol.ScopeMCPRead,
		CodeChallenge: "challenge", RedirectURI: client.RedirectURIs[0],
		CreatedAt: now, ExpiresAt: now.Add(protocol.OAuthCodeTTL),
	}
	if err := st.CreateOAuthCode(ctx, code); err != nil {
		t.Fatalf("create code: %v", err)
	}
	if _, err := st.ConsumeOAuthCode(ctx, code.Hash, now); err != nil {
		t.Fatalf("consume: %v", err)
	}
	if _, err := st.ConsumeOAuthCode(ctx, code.Hash, now); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("second consume err = %v, want not found", err)
	}

	expired := code
	expired.Hash = "hash-expired"
	expired.ExpiresAt = now.Add(-time.Minute)
	if err := st.CreateOAuthCode(ctx, expired); err != nil {
		t.Fatalf("create expired code: %v", err)
	}
	if _, err := st.ConsumeOAuthCode(ctx, expired.Hash, now); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("expired consume err = %v, want not found", err)
	}

	tok := protocol.OAuthToken{
		Hash: "hash-token", ClientID: client.ID, UserID: "u1", Scope: protocol.ScopeMCPRead,
		CreatedAt: now, ExpiresAt: now.Add(protocol.OAuthTokenTTL),
	}
	if err := st.CreateOAuthToken(ctx, tok); err != nil {
		t.Fatalf("create token: %v", err)
	}
	if _, err := st.OAuthTokenByHash(ctx, tok.Hash, now); err != nil {
		t.Fatalf("active token: %v", err)
	}
	if _, err := st.OAuthTokenByHash(ctx, tok.Hash, now.Add(protocol.OAuthTokenTTL+time.Second)); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("expired token err = %v", err)
	}
	if err := st.RevokeOAuthToken(ctx, tok.Hash, now); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := st.OAuthTokenByHash(ctx, tok.Hash, now); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("revoked token err = %v", err)
	}
}
