package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

func TestEphemeralConversationsKeepsRegistryButNotChats(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "local.db")
	base, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := base.CreateUser(ctx, protocol.User{ID: "u1", Name: "user", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := base.CreateAgent(ctx, protocol.Agent{ID: "a1", OwnerID: "u1", Name: "agent", Type: "omp", Conn: protocol.Conn{Mode: protocol.ConnModeWS}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	ephemeral := store.WithEphemeralConversations(base)
	session := protocol.Session{ID: "s1", AgentID: "a1", UserID: "u1", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := ephemeral.CreateSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	if err := ephemeral.CreateTurn(ctx, protocol.Turn{ID: "t1", SessionID: "s1", Seq: 1, Status: protocol.TurnQueued, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := ephemeral.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: "t1", Seq: 1, Type: string(protocol.EventText), Text: "private", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := ephemeral.SessionByID(ctx, "s1"); err != nil {
		t.Fatalf("in-memory session missing: %v", err)
	}
	if err := ephemeral.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.AgentByID(ctx, "a1"); err != nil {
		t.Fatalf("registry record should remain in SQLite: %v", err)
	}
	if _, err := reopened.SessionByID(ctx, "s1"); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("private session should not be written to SQLite: %v", err)
	}
}

func TestEphemeralConversationsKeepsScopedSessionsDurable(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "local.db")
	base, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := base.CreateUser(ctx, protocol.User{ID: "u1", Name: "user", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := base.CreateAgent(ctx, protocol.Agent{ID: "a1", OwnerID: "u1", Name: "agent", Type: "omp", Conn: protocol.Conn{Mode: protocol.ConnModeWS}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	ephemeral := store.WithEphemeralConversations(base)

	private := protocol.Session{ID: "s-private", AgentID: "a1", UserID: "u1", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := ephemeral.CreateSession(ctx, private); err != nil {
		t.Fatal(err)
	}
	scoped := protocol.Session{ID: "s-scoped", AgentID: "a1", UserID: "u1", Title: "group child", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}
	if err := store.CreateScopedSession(ctx, ephemeral, scoped); err != nil {
		t.Fatal(err)
	}
	if err := ephemeral.CreateTurn(ctx, protocol.Turn{ID: "t-scoped", SessionID: scoped.ID, Seq: 1, Status: protocol.TurnQueued, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := ephemeral.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: "t-scoped", Seq: 1, Type: string(protocol.EventText), Text: "member output", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}

	group := protocol.GroupConversation{ID: "g1", OwnerUserID: "u1", Name: "group", Status: "active", Version: 1, Members: []protocol.GroupMember{{AgentID: "a1", Name: "agent"}}, ModeratorAgentID: "a1", CreatedAt: now}
	if err := ephemeral.CreateGroup(ctx, group); err != nil {
		t.Fatal(err)
	}
	d := protocol.Discussion{
		ID: "d1", GroupID: group.ID, GroupVersion: 1, OwnerUserID: "u1", Status: "pending", Version: 1,
		IdempotencyKey: "key", RequestHash: "hash", CreatedAt: now,
		Members:   []protocol.GroupMember{{AgentID: "a1", Name: "agent"}},
		Revisions: []protocol.DiscussionRevision{{Revision: 1}},
		Executions: []protocol.DiscussionExecution{{
			ID: "e1", AgentID: "a1", Round: 1, Revision: 1, Attempt: 1, Kind: "member", Input: "topic",
		}},
	}
	if _, _, err := ephemeral.CreateDiscussion(ctx, d); err != nil {
		t.Fatal(err)
	}
	// The scheduler writes the child session back into the discussion snapshot;
	// this must validate against the same durable store that holds the session.
	d.Version = 2
	d.LastSeq = 1
	d.Executions[0].SessionID = scoped.ID
	d.Executions[0].Status = "submitted"
	events := []protocol.DiscussionEvent{{DiscussionID: d.ID, Seq: 1, Type: "execution_submitted", ExecutionID: "e1", AgentID: "a1"}}
	if err := ephemeral.SaveDiscussion(ctx, d, 1, events); err != nil {
		t.Fatalf("save discussion with durable child session: %v", err)
	}
	linked, err := ephemeral.DiscussionSession(ctx, scoped.ID)
	if err != nil || !linked {
		t.Fatalf("scoped session should be linked to its discussion: linked=%v err=%v", linked, err)
	}
	eventsOut, err := ephemeral.ListTurnEvents(ctx, "t-scoped", 0, 10)
	if err != nil || len(eventsOut) != 1 || eventsOut[0].Text != "member output" {
		t.Fatalf("durable turn events: %+v err=%v", eventsOut, err)
	}
	page, err := ephemeral.ListSessions(ctx, "u1", "", 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != private.ID {
		t.Fatalf("scoped sessions must stay out of private sessions: %+v", page.Items)
	}

	if err := ephemeral.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.SessionByID(ctx, scoped.ID); err != nil {
		t.Fatalf("scoped session should be durable: %v", err)
	}
	if _, err := reopened.TurnByID(ctx, "t-scoped"); err != nil {
		t.Fatalf("scoped turn should be durable: %v", err)
	}
	durableEvents, err := reopened.ListTurnEvents(ctx, "t-scoped", 0, 10)
	if err != nil || len(durableEvents) != 1 || durableEvents[0].Text != "member output" {
		t.Fatalf("scoped turn events should be durable: %+v err=%v", durableEvents, err)
	}
	stored, err := reopened.DiscussionByID(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Executions) != 1 || stored.Executions[0].SessionID != scoped.ID {
		t.Fatalf("discussion session reference was not persisted: %+v", stored.Executions)
	}
	if _, err := reopened.SessionByID(ctx, private.ID); !errors.Is(err, protocol.ErrNotFound) {
		t.Fatalf("private session should not be written to SQLite: %v", err)
	}
}
