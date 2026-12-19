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
