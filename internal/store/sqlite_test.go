package store_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

func openSQLiteTestStore(t *testing.T, path string) *store.SQLite {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	st, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestSQLiteStoreWorkflowAndPersistence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nested", "registry.db")
	st := openSQLiteTestStore(t, path)
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("stat sqlite database: %v", err)
	} else if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("sqlite database mode = %04o, want 0600", mode)
	}
	now := protocol.Now()

	// Users and API keys, including JSON-serialized MCP scopes and duplicate mapping.
	alice := protocol.User{ID: "u-alice", Name: "alice", IsAdmin: true, GitHubID: 101, GitHubLogin: "alice-gh", CreatedAt: now}
	bob := protocol.User{ID: "u-bob", Name: "bob", OIDCIssuer: "https://sso.example", OIDCSubject: "bob-sub", CreatedAt: now.Add(time.Millisecond)}
	must(t, "create alice", st.CreateUser(ctx, alice))
	must(t, "create bob", st.CreateUser(ctx, bob))
	if err := st.CreateUser(ctx, protocol.User{ID: "u-dup", Name: "alice", CreatedAt: now}); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("duplicate user error = %v, want conflict", err)
	}
	gotUser, err := st.UserByGitHubID(ctx, 101)
	must(t, "find github user", err)
	if gotUser.ID != alice.ID {
		t.Fatalf("github user = %q, want %q", gotUser.ID, alice.ID)
	}
	gotUser, err = st.UserByOIDC(ctx, "https://sso.example", "bob-sub")
	must(t, "find oidc user", err)
	if gotUser.ID != bob.ID {
		t.Fatalf("oidc user = %q, want %q", gotUser.ID, bob.ID)
	}
	users, err := st.UsersByIDs(ctx, []string{alice.ID, bob.ID, "missing"})
	must(t, "users by ids", err)
	if len(users) != 2 {
		t.Fatalf("users by ids len = %d, want 2", len(users))
	}
	pageUsers, err := st.ListUsers(ctx, 1, "")
	must(t, "list users", err)
	if len(pageUsers.Items) != 1 || pageUsers.NextCursor == "" {
		t.Fatalf("list users page = %+v", pageUsers)
	}
	must(t, "disable bob", st.SetUserDisabled(ctx, bob.ID, true))
	gotUser, err = st.UserByID(ctx, bob.ID)
	must(t, "get disabled bob", err)
	if !gotUser.IsDisabled {
		t.Fatal("bob should be disabled")
	}

	key := protocol.APIKey{
		ID: "k-alice", UserID: alice.ID, Name: "scoped", TokenHash: "hash-alice",
		Scope: protocol.ScopeUser, Scopes: []string{protocol.ScopeMCPRead}, CreatedAt: now,
	}
	must(t, "create key", st.CreateAPIKey(ctx, key))
	if err := st.CreateAPIKey(ctx, protocol.APIKey{ID: "k-dup", UserID: bob.ID, Name: "dup", TokenHash: key.TokenHash, CreatedAt: now}); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("duplicate key error = %v, want conflict", err)
	}
	gotKey, err := st.APIKeyByHash(ctx, key.TokenHash)
	must(t, "find key", err)
	if len(gotKey.Scopes) != 1 || gotKey.Scopes[0] != protocol.ScopeMCPRead {
		t.Fatalf("serialized scopes = %#v", gotKey.Scopes)
	}
	must(t, "touch key", st.TouchAPIKey(ctx, key.ID, now.Add(time.Second)))
	if n, err := st.CountAPIKeysByUser(ctx, alice.ID); err != nil || n != 1 {
		t.Fatalf("count keys = %d, %v", n, err)
	}
	adminKeys, err := st.ListAllAPIKeys(ctx, "", 10, "")
	must(t, "list all keys", err)
	if len(adminKeys.Items) != 1 || adminKeys.Items[0].UserName != alice.Name {
		t.Fatalf("admin keys = %+v", adminKeys)
	}
	counts, err := st.BatchCountAPIKeysByUser(ctx, []string{alice.ID, bob.ID})
	must(t, "batch count keys", err)
	if counts[alice.ID] != 1 || counts[bob.ID] != 0 {
		t.Fatalf("batch key counts = %#v", counts)
	}

	// Agents, visibility, shares, JSON fields and nullable unique tokens.
	agentOne := protocol.Agent{
		ID: "ag-one", OwnerID: alice.ID, Name: "one", Type: "mock", Description: "first",
		Visibility: protocol.VisibilityPrivate, Conn: protocol.Conn{Mode: protocol.ConnModeWS, Native: map[string]any{"binary": "mock"}},
		Policy: protocol.AgentPolicy{MaxTurnsPerSession: 3, MaxDurationSeconds: 30},
		Status: protocol.StatusOffline, CreatedAt: now, UpdatedAt: now,
	}
	agentTwo := protocol.Agent{
		ID: "ag-two", OwnerID: alice.ID, Name: "two", Type: "mock",
		Visibility: protocol.VisibilityPrivate, Conn: protocol.Conn{Mode: protocol.ConnModeWS},
		Status: protocol.StatusOffline, CreatedAt: now, UpdatedAt: now,
	}
	publicAgent := protocol.Agent{
		ID: "ag-bob", OwnerID: bob.ID, Name: "public", Type: "mock",
		Visibility: protocol.VisibilityPublic, Conn: protocol.Conn{Mode: protocol.ConnModeWS},
		Status: protocol.StatusOffline, CreatedAt: now, UpdatedAt: now,
	}
	must(t, "create agent one", st.CreateAgent(ctx, agentOne))
	must(t, "create agent two", st.CreateAgent(ctx, agentTwo)) // must not collide on empty share_token
	must(t, "create public agent", st.CreateAgent(ctx, publicAgent))
	if err := st.CreateAgent(ctx, protocol.Agent{ID: "ag-dup", OwnerID: alice.ID, Name: "one", Type: "mock", Conn: protocol.Conn{Mode: protocol.ConnModeWS}, CreatedAt: now, UpdatedAt: now}); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("duplicate agent error = %v, want conflict", err)
	}

	agentOne.Description = "updated"
	agentOne.Policy.MaxTurnsPerSession = 4
	agentOne.ShareToken = "share-agent-one"
	must(t, "update agent", st.UpdateAgent(ctx, agentOne))
	gotAgent, err := st.AgentByID(ctx, agentOne.ID)
	must(t, "get updated agent", err)
	if gotAgent.Description != "updated" || gotAgent.Policy.MaxTurnsPerSession != 4 {
		t.Fatalf("updated agent = %+v", gotAgent)
	}
	gotAgent, err = st.AgentByShareToken(ctx, "share-agent-one")
	must(t, "agent by share token", err)
	if gotAgent.ID != agentOne.ID {
		t.Fatalf("shared agent = %q", gotAgent.ID)
	}
	must(t, "share agent", st.AddAgentShare(ctx, agentOne.ID, bob.ID, now))
	must(t, "share agent idempotently", st.AddAgentShare(ctx, agentOne.ID, bob.ID, now))
	if ok, err := st.IsAgentSharedWith(ctx, agentOne.ID, bob.ID); err != nil || !ok {
		t.Fatalf("is shared = %v, %v", ok, err)
	}
	shares, err := st.ListAgentShares(ctx, agentOne.ID)
	must(t, "list shares", err)
	if len(shares) != 1 || shares[0].UserName != "bob" {
		t.Fatalf("shares = %+v", shares)
	}
	visible, err := st.ListAgents(ctx, store.AgentFilter{ViewerID: bob.ID, Limit: 10})
	must(t, "list visible agents", err)
	seen := map[string]bool{}
	for _, a := range visible.Items {
		seen[a.ID] = true
	}
	if !seen[agentOne.ID] || !seen[publicAgent.ID] || seen[agentTwo.ID] {
		t.Fatalf("bob visible agents = %#v", seen)
	}
	must(t, "mark agent online", st.UpdateAgentStatus(ctx, agentOne.ID, protocol.StatusOnline, "rn-one", now))
	online, err := st.ListOnlineAgentIDs(ctx)
	must(t, "list online", err)
	if len(online) != 1 || online[0] != agentOne.ID {
		t.Fatalf("online ids = %#v", online)
	}
	own, err := st.ListOwnAgents(ctx, alice.ID)
	must(t, "list own agents", err)
	if len(own) != 2 {
		t.Fatalf("own agents = %d, want 2", len(own))
	}
	if n, err := st.CountAgentsByOwner(ctx, alice.ID); err != nil || n != 2 {
		t.Fatalf("count agents = %d, %v", n, err)
	}
	if n, err := st.CountAgentsByStatus(ctx, protocol.StatusOnline); err != nil || n != 1 {
		t.Fatalf("count online = %d, %v", n, err)
	}
	agentCounts, err := st.BatchCountAgentsByOwner(ctx, []string{alice.ID, bob.ID})
	must(t, "batch count agents", err)
	if agentCounts[alice.ID] != 2 || agentCounts[bob.ID] != 1 {
		t.Fatalf("batch agent counts = %#v", agentCounts)
	}

	// Sessions, durable turns, idempotency, events, sharing and settlement.
	session := protocol.Session{
		ID: "cs-one", AgentID: agentOne.ID, UserID: alice.ID,
		Status: protocol.SessionActive, Title: "sqlite", CreatedAt: now, UpdatedAt: now,
	}
	must(t, "create session", st.CreateSession(ctx, session))
	if n, err := st.CountActiveSessionsByAgent(ctx, agentOne.ID); err != nil || n != 1 {
		t.Fatalf("active sessions = %d, %v", n, err)
	}
	listedSessions, err := st.ListSessions(ctx, alice.ID, agentOne.ID, 10, "")
	must(t, "list sessions", err)
	if len(listedSessions.Items) != 1 {
		t.Fatalf("sessions = %d, want 1", len(listedSessions.Items))
	}
	shareExpires := now.Add(time.Hour)
	must(t, "share session", st.SetSessionShare(ctx, session.ID, "share-session", &shareExpires))
	if _, err := st.SessionByShareToken(ctx, "share-session"); err != nil {
		t.Fatalf("session by share token: %v", err)
	}

	turn := protocol.Turn{
		ID: "tn-one", SessionID: session.ID, Seq: 1, PromptDigest: "hello",
		Status: protocol.TurnQueued, CreatedAt: now,
	}
	rec := protocol.IdempotencyRecord{
		UserID: alice.ID, AgentID: agentOne.ID, KeyHash: "key-hash", Key: "key",
		TurnID: turn.ID, SessionID: session.ID, RequestHash: "request-hash", CreatedAt: now,
	}
	gotRec, replayed, err := st.CreateTurnIdempotent(ctx, turn, rec)
	must(t, "create idempotent turn", err)
	if replayed || gotRec.TurnID != turn.ID {
		t.Fatalf("first idempotent result = %+v, replayed %v", gotRec, replayed)
	}
	retry := turn
	retry.ID = "tn-retry"
	gotRec, replayed, err = st.CreateTurnIdempotent(ctx, retry, rec)
	must(t, "retry idempotent turn", err)
	if !replayed || gotRec.TurnID != turn.ID {
		t.Fatalf("retry idempotent result = %+v, replayed %v", gotRec, replayed)
	}
	if _, err := st.TurnByID(ctx, retry.ID); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("retry turn should have been rolled back, err = %v", err)
	}
	must(t, "mark turn started", st.MarkTurnStarted(ctx, turn.ID, now))
	must(t, "append event 1", st.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: turn.ID, Seq: 1, Type: string(protocol.EventText), Text: "hel", CreatedAt: now}))
	must(t, "overwrite event 1", st.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: turn.ID, Seq: 1, Type: string(protocol.EventText), Text: "hello", CreatedAt: now}))
	must(t, "append event 2", st.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: turn.ID, Seq: 2, Type: string(protocol.EventResult), Text: "world", CreatedAt: now}))
	approval := &protocol.Approval{ID: "ap-1", Kind: "command", Title: "Run tests", Command: "go test ./..."}
	must(t, "append approval event", st.AppendTurnEvent(ctx, protocol.TurnEvent{
		TurnID: turn.ID, Seq: 3, Type: string(protocol.EventApprovalRequest), Approval: approval, CreatedAt: now,
	}))
	must(t, "append tool result", st.AppendTurnEvent(ctx, protocol.TurnEvent{
		TurnID: turn.ID, Seq: 4, Type: string(protocol.EventToolResult), Text: "ok", ToolName: "shell",
		ToolCallID: "call-1", ToolStatus: "completed", CreatedAt: now,
	}))
	events, err := st.ListTurnEvents(ctx, turn.ID, 1, 10)
	must(t, "list events", err)
	if len(events) != 3 || events[0].Seq != 2 || events[0].Text != "world" {
		t.Fatalf("events after seq 1 = %+v", events)
	}
	allEvents, err := st.ListTurnEvents(ctx, turn.ID, 0, 10)
	must(t, "list all events", err)
	if len(allEvents) != 4 || allEvents[0].Text != "hello" || allEvents[2].Approval == nil || allEvents[2].Approval.Command != "go test ./..." || allEvents[3].ToolCallID != "call-1" || allEvents[3].ToolStatus != "completed" {
		t.Fatalf("all events = %+v", allEvents)
	}
	if n, err := st.MaxTurnSeq(ctx, session.ID); err != nil || n != 1 {
		t.Fatalf("max turn seq = %d, %v", n, err)
	}
	must(t, "finish turn and session", st.FinishTurnAndSession(ctx, turn.ID, session.ID, protocol.TurnDone, "", 2, 10, now, "native-one"))
	sessionAfter, err := st.SessionByID(ctx, session.ID)
	must(t, "get session after turn", err)
	if sessionAfter.Turns != 1 || sessionAfter.NativeSessionID != "native-one" {
		t.Fatalf("session rollup = %+v", sessionAfter)
	}
	listedTurns, err := st.ListTurns(ctx, session.ID, 10, "")
	must(t, "list turns", err)
	if len(listedTurns.Items) != 1 || listedTurns.Items[0].Status != protocol.TurnDone {
		t.Fatalf("turns = %+v", listedTurns)
	}
	if err := st.CreateTurn(ctx, protocol.Turn{ID: "tn-interrupted", SessionID: session.ID, Seq: 2, PromptDigest: "x", Status: protocol.TurnStreaming, CreatedAt: now.Add(time.Millisecond)}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.FailInterruptedTurns(ctx, now.Add(time.Second)); err != nil || n != 1 {
		t.Fatalf("fail interrupted turns = %d, %v", n, err)
	}
	gotInterrupted, err := st.TurnByID(ctx, "tn-interrupted")
	must(t, "get interrupted turn", err)
	if gotInterrupted.Status != protocol.TurnError || gotInterrupted.FinishedAt == nil {
		t.Fatalf("interrupted turn = %+v", gotInterrupted)
	}
	if err := st.CreateTurn(ctx, protocol.Turn{ID: "tn-error", SessionID: session.ID, Seq: 3, PromptDigest: "y", Status: protocol.TurnStreaming, CreatedAt: now.Add(2 * time.Millisecond)}); err != nil {
		t.Fatal(err)
	}
	must(t, "finish failed turn with native session", st.FinishTurnAndSession(ctx, "tn-error", session.ID, protocol.TurnError, "failed", 1, 0, now.Add(3*time.Millisecond), "native-after-error"))
	sessionAfter, err = st.SessionByID(ctx, session.ID)
	must(t, "get session after failed turn", err)
	if sessionAfter.Turns != 1 || sessionAfter.NativeSessionID != "native-after-error" {
		t.Fatalf("session after failed turn = %+v", sessionAfter)
	}

	// Audit pagination.
	for _, action := range []string{"one", "two", "three"} {
		must(t, "append audit", st.AppendAudit(ctx, protocol.AuditEntry{At: now, UserID: alice.ID, Action: action, Meta: map[string]any{"action": action}}))
	}
	auditPage, err := st.ListAudit(ctx, 2, "")
	must(t, "list audit", err)
	if len(auditPage.Items) != 2 || auditPage.NextCursor == "" {
		t.Fatalf("audit page = %+v", auditPage)
	}
	auditTail, err := st.ListAudit(ctx, 2, auditPage.NextCursor)
	must(t, "list audit tail", err)
	if len(auditTail.Items) != 1 {
		t.Fatalf("audit tail len = %d, want 1", len(auditTail.Items))
	}

	// OAuth client/code/token persistence and single-use semantics.
	client := protocol.OAuthClient{ID: "oauth-client", Name: "test", RedirectURIs: []string{"https://client.example/cb"}, CreatedAt: now}
	must(t, "create oauth client", st.CreateOAuthClient(ctx, client))
	if _, err := st.OAuthClientByID(ctx, client.ID); err != nil {
		t.Fatalf("find oauth client: %v", err)
	}
	code := protocol.OAuthCode{
		Hash: "code-hash", ClientID: client.ID, UserID: alice.ID, Scope: protocol.ScopeMCPRead,
		CodeChallenge: "challenge", RedirectURI: "https://client.example/cb", CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}
	must(t, "create oauth code", st.CreateOAuthCode(ctx, code))
	if _, err := st.ConsumeOAuthCode(ctx, code.Hash, now); err != nil {
		t.Fatalf("consume oauth code: %v", err)
	}
	if _, err := st.ConsumeOAuthCode(ctx, code.Hash, now); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("second consume error = %v, want not found", err)
	}
	token := protocol.OAuthToken{
		Hash: "token-hash", ClientID: client.ID, UserID: alice.ID, Scope: protocol.ScopeMCPRead,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	must(t, "create oauth token", st.CreateOAuthToken(ctx, token))
	if _, err := st.OAuthTokenByHash(ctx, token.Hash, now); err != nil {
		t.Fatalf("find oauth token: %v", err)
	}
	must(t, "revoke oauth token", st.RevokeOAuthToken(ctx, token.Hash, now))
	if _, err := st.OAuthTokenByHash(ctx, token.Hash, now); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("revoked oauth token error = %v, want not found", err)
	}

	// Explicit cascade cleanup.
	must(t, "delete session", st.DeleteSession(ctx, session.ID))
	if _, err := st.SessionByID(ctx, session.ID); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("deleted session still visible: %v", err)
	}
	if events, err := st.ListTurnEvents(ctx, turn.ID, 0, 10); err != nil || len(events) != 0 {
		t.Fatalf("events after session delete = %d, %v", len(events), err)
	}

	// Reopen the same file and verify durable data survives.
	if err := st.Close(); err != nil {
		t.Fatalf("close sqlite: %v", err)
	}
	reopened := openSQLiteTestStore(t, path)
	if _, err := reopened.UserByName(ctx, "alice"); err != nil {
		t.Fatalf("persisted user after reopen: %v", err)
	}
	if _, err := reopened.AgentByID(ctx, agentOne.ID); err != nil {
		t.Fatalf("persisted agent after reopen: %v", err)
	}
	if _, err := reopened.TurnByID(ctx, turn.ID); !errors.Is(err, protocol.ErrNotFound) {
		// The session delete intentionally removed the turn; this also verifies
		// deletion stayed durable across reopen.
		t.Fatalf("deleted turn after reopen: %v", err)
	}
	if _, err := reopened.OAuthClientByID(ctx, client.ID); err != nil {
		t.Fatalf("persisted oauth client after reopen: %v", err)
	}
}

func TestSQLiteConcurrentWrites(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "concurrent.db")
	st := openSQLiteTestStore(t, path)
	now := protocol.Now()
	must(t, "create user", st.CreateUser(ctx, protocol.User{ID: "u-1", Name: "user", CreatedAt: now}))
	must(t, "create agent", st.CreateAgent(ctx, protocol.Agent{ID: "ag-1", OwnerID: "u-1", Name: "a", Type: "mock", Conn: protocol.Conn{Mode: protocol.ConnModeWS}, CreatedAt: now, UpdatedAt: now}))
	must(t, "create session", st.CreateSession(ctx, protocol.Session{ID: "cs-1", AgentID: "ag-1", UserID: "u-1", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}))
	must(t, "create turn", st.CreateTurn(ctx, protocol.Turn{ID: "tn-1", SessionID: "cs-1", Seq: 1, PromptDigest: "p", Status: protocol.TurnStreaming, CreatedAt: now}))

	const workers, perWorker = 8, 10
	var wg sync.WaitGroup
	errs := make(chan error, workers*perWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				seq := worker*perWorker + i + 1
				errs <- st.AppendTurnEvent(ctx, protocol.TurnEvent{
					TurnID: "tn-1", Seq: seq, Type: string(protocol.EventText),
					Text: "event", CreatedAt: now.Add(time.Duration(seq) * time.Millisecond),
				})
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent append: %v", err)
		}
	}
	events, err := st.ListTurnEvents(ctx, "tn-1", 0, store.MaxLimit)
	must(t, "list concurrent events", err)
	if len(events) != workers*perWorker {
		t.Fatalf("events = %d, want %d", len(events), workers*perWorker)
	}
}

func TestSQLiteMemoryAndDeleteAgent(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(ctx, ":memory:")
	must(t, "open in-memory sqlite", err)
	defer st.Close()

	now := protocol.Now()
	must(t, "create user", st.CreateUser(ctx, protocol.User{ID: "u-1", Name: "user", CreatedAt: now}))
	must(t, "create agent", st.CreateAgent(ctx, protocol.Agent{ID: "ag-1", OwnerID: "u-1", Name: "a", Type: "mock", Conn: protocol.Conn{Mode: protocol.ConnModeWS}, CreatedAt: now, UpdatedAt: now}))
	must(t, "create session", st.CreateSession(ctx, protocol.Session{ID: "cs-1", AgentID: "ag-1", UserID: "u-1", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}))
	must(t, "create turn", st.CreateTurn(ctx, protocol.Turn{ID: "tn-1", SessionID: "cs-1", Seq: 1, PromptDigest: "p", Status: protocol.TurnQueued, CreatedAt: now}))
	must(t, "append event", st.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: "tn-1", Seq: 1, Type: string(protocol.EventText), Text: "x", CreatedAt: now}))

	must(t, "delete agent", st.DeleteAgent(ctx, "ag-1"))
	if _, err := st.AgentByID(ctx, "ag-1"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("deleted agent visible: %v", err)
	}
	if _, err := st.SessionByID(ctx, "cs-1"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("session survived agent delete: %v", err)
	}
	if events, err := st.ListTurnEvents(ctx, "tn-1", 0, 10); err != nil || len(events) != 0 {
		t.Fatalf("events survived agent delete: %d, %v", len(events), err)
	}
}

func must(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}
