package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agentregistry/internal/protocol"
	"gorm.io/gorm"
)

func referenceRaceStores(t *testing.T, run func(*testing.T, Store, Store)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) { s := NewMem(); run(t, s, s) })
	t.Run("sqlite", func(t *testing.T) {
		ctx := context.Background()
		path := filepath.Join(t.TempDir(), "refs-race.db")
		a, err := OpenSQLite(ctx, path)
		discussionOK(t, err)
		defer a.Close()
		b, err := OpenSQLite(ctx, path)
		discussionOK(t, err)
		defer b.Close()
		run(t, a, b)
	})
	t.Run("mysql", func(t *testing.T) { a, b := referenceMySQLStores(t); run(t, a, b) })
}
func referenceMySQLStores(t *testing.T) (*MySQL, *MySQL) {
	t.Helper()
	dsn := os.Getenv("AGENTREGISTRY_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("AGENTREGISTRY_TEST_MYSQL_DSN not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, err := Open(ctx, dsn)
	discussionOK(t, err)
	t.Cleanup(func() { a.Close() })
	b, err := Open(ctx, dsn)
	discussionOK(t, err)
	t.Cleanup(func() { b.Close() })
	return a, b
}
func referenceRaceFixture(t *testing.T, s Store) (context.Context, string, string, string, string) {
	t.Helper()
	ctx := context.Background()
	owner := protocol.NewID("ru")
	base := protocol.NewID("ra")
	target := protocol.NewID("ra")
	session := protocol.NewID("rs")
	discussionOK(t, s.CreateUser(ctx, protocol.User{ID: owner, Name: owner}))
	for _, id := range []string{base, target} {
		discussionOK(t, s.CreateAgent(ctx, protocol.Agent{ID: id, OwnerID: owner, Name: id}))
	}
	discussionOK(t, s.CreateSession(ctx, protocol.Session{ID: session, UserID: owner, AgentID: target}))
	// MySQL uses unique fixture IDs; remove only this fixture's rows afterwards.
	if db, ok := s.(*MySQL); ok {
		t.Cleanup(func() {
			ds := db.db.Model(&protocol.Discussion{}).Select("id").Where("owner_user_id = ?", owner)
			db.db.Where("discussion_id IN (?)", ds).Delete(&discussionSessionReference{})
			db.db.Where("discussion_id IN (?)", ds).Delete(&protocol.DiscussionEvent{})
			db.db.Where("owner_user_id = ?", owner).Delete(&protocol.Discussion{})
			db.db.Where("owner_user_id = ?", owner).Delete(&protocol.GroupConversation{})
			if err := db.DeleteUser(ctx, owner); err != nil {
				t.Errorf("fixture cleanup: %v", err)
			}
		})
	}
	return ctx, owner, base, target, session
}

func TestDiscussionReferenceDeletionRaces(t *testing.T) {
	referenceRaceStores(t, func(t *testing.T, a, b Store) {
		for _, kind := range []string{"create-group", "update-group", "create-discussion", "save-session", "save-agent"} {
			t.Run(kind, func(t *testing.T) {
				for i := 0; i < 8; i++ {
					ctx, owner, base, target, session := referenceRaceFixture(t, a)
					g := protocol.GroupConversation{ID: protocol.NewID("rg"), OwnerUserID: owner, Version: 1, Status: "active"}
					var write func() error
					deleteResource := func() error { return b.DeleteAgent(ctx, target) }
					if kind == "create-group" {
						g.Members = []protocol.GroupMember{{AgentID: target}}
						write = func() error { return a.CreateGroup(ctx, g) }
					} else {
						g.Members = []protocol.GroupMember{{AgentID: base}}
						discussionOK(t, a.CreateGroup(ctx, g))
						if kind == "update-group" {
							g.Version++
							g.Members = append(g.Members, protocol.GroupMember{AgentID: target})
							write = func() error { return a.UpdateGroup(ctx, g, 1) }
						} else {
							d := protocol.Discussion{ID: protocol.NewID("rd"), OwnerUserID: owner, GroupID: g.ID, GroupVersion: 1, Version: 1, Status: "pending", Members: g.Members}
							execution := protocol.DiscussionExecution{ID: protocol.NewID("re"), AgentID: target, SessionID: session, Revision: 1, Round: 1, Attempt: 1, Kind: "member"}
							if kind == "create-discussion" {
								d.Executions = []protocol.DiscussionExecution{execution}
								write = func() error { _, _, err := a.CreateDiscussion(ctx, d); return err }
							} else {
								_, _, err := a.CreateDiscussion(ctx, d)
								discussionOK(t, err)
								d.Version++
								d.Executions = []protocol.DiscussionExecution{execution}
								write = func() error { return a.SaveDiscussion(ctx, d, 1, nil) }
							}
							if kind != "save-agent" {
								deleteResource = func() error { return b.DeleteSession(ctx, session) }
							}
						}
					}
					start := make(chan struct{})
					w := make(chan error, 1)
					del := make(chan error, 1)
					go func() { <-start; w <- write() }()
					go func() { <-start; del <- deleteResource() }()
					close(start)
					writeErr, deleteErr := <-w, <-del
					if writeErr == nil {
						if !errors.Is(deleteErr, protocol.ErrConflict) {
							t.Fatalf("%s iteration %d: reference committed, deletion=%v", kind, i, deleteErr)
						}
					} else {
						if deleteErr != nil || !errors.Is(writeErr, protocol.ErrNotFound) {
							t.Fatalf("%s iteration %d: write=%v delete=%v", kind, i, writeErr, deleteErr)
						}
					}
				}
			})
		}
	})
}

func TestDiscussionMissingReferencesRejected(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		g := seedDiscussionGroup(t, s, "g")
		missing := g
		missing.ID = "missing-group"
		missing.Members = []protocol.GroupMember{{AgentID: "missing"}}
		if err := s.CreateGroup(ctx, missing); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("missing group member: %v", err)
		}
		missing = g
		missing.Version++
		missing.ModeratorAgentID = "missing"
		if err := s.UpdateGroup(ctx, missing, g.Version); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("missing moderator: %v", err)
		}
		d := testDiscussion("d", g.ID)
		d.Executions[0].SessionID = "missing"
		if _, _, err := s.CreateDiscussion(ctx, d); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("missing session: %v", err)
		}
		d.Executions[0].SessionID = "session"
		_, _, err := s.CreateDiscussion(ctx, d)
		discussionOK(t, err)
		d.Version++
		d.Executions[0].SessionID = "missing"
		if err := s.SaveDiscussion(ctx, d, 1, nil); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("missing save session: %v", err)
		}
		persisted, err := s.DiscussionByID(ctx, d.ID)
		discussionOK(t, err)
		if persisted.Version != 1 || persisted.Executions[0].SessionID != "session" {
			t.Fatal("failed validation mutated snapshot")
		}
		d.Executions[0].SessionID = "session"
		d.Executions[0].AgentID = "missing"
		if err := s.SaveDiscussion(ctx, d, 1, nil); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("missing execution agent: %v", err)
		}
	})
}

// Explicitly establish an old RR snapshot before taking the resource lock.
// A plain reference SELECT would incorrectly report no reference here.
func TestMySQLDiscussionDeletionGuardsUseCurrentReads(t *testing.T) {
	a, b := referenceMySQLStores(t)
	ctx, owner, base, target, session := referenceRaceFixture(t, a)
	g := protocol.GroupConversation{ID: protocol.NewID("rg"), OwnerUserID: owner, Version: 1, Status: "active", Members: []protocol.GroupMember{{AgentID: target}}}
	check := func(write func(), guard func(*gorm.DB) (bool, error)) {
		t.Helper()
		tx := a.db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		discussionOK(t, tx.Error)
		defer tx.Rollback()
		var n int64
		discussionOK(t, tx.Model(&protocol.User{}).Count(&n).Error)
		write()
		used, err := guard(tx)
		discussionOK(t, err)
		if !used {
			t.Fatal("guard read an obsolete repeatable-read snapshot")
		}
	}
	check(func() { discussionOK(t, b.CreateGroup(ctx, g)) }, func(tx *gorm.DB) (bool, error) {
		if err := lockDiscussionAgent(tx, target); err != nil {
			return false, err
		}
		return discussionAgentDB(tx, target)
	})
	d := protocol.Discussion{ID: protocol.NewID("rd"), OwnerUserID: owner, GroupID: g.ID, GroupVersion: 1, Status: "pending", Version: 1, Members: []protocol.GroupMember{{AgentID: base}}}
	_, _, err := a.CreateDiscussion(ctx, d)
	discussionOK(t, err)
	d.Version++
	d.Executions = []protocol.DiscussionExecution{{ID: protocol.NewID("re"), AgentID: target, SessionID: session}}
	check(func() { discussionOK(t, b.SaveDiscussion(ctx, d, 1, nil)) }, func(tx *gorm.DB) (bool, error) {
		if _, err := lockDiscussionSession(tx, session); err != nil {
			return false, err
		}
		return discussionSessionCurrentDB(tx, session)
	})
}

func TestSQLiteDiscussionReferenceMigrationResume(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "resume.db")
	s, err := OpenSQLite(ctx, path)
	discussionOK(t, err)
	seedDiscussionGroup(t, s, "g")
	d := testDiscussion("d", "g")
	_, _, err = s.CreateDiscussion(ctx, d)
	discussionOK(t, err)
	// Model a crash after CREATE TABLE but before any backfill/marker commit.
	discussionOK(t, s.db.Where("discussion_id = ?", d.ID).Delete(&discussionSessionReference{}).Error)
	discussionOK(t, s.db.Where("name = ?", discussionReferencesMigrationName).Delete(&discussionReferenceMigration{}).Error)
	discussionOK(t, s.Close())
	s, err = OpenSQLite(ctx, path)
	discussionOK(t, err)
	used, err := s.DiscussionSession(ctx, "session")
	discussionOK(t, err)
	if !used {
		t.Fatal("existing empty reference table was not resumed")
	}
	// A failure during backfill cannot mark the migration complete or leave a
	// partially rebuilt index. The next open must retry the same migration.
	discussionOK(t, s.db.Where("name = ?", discussionReferencesMigrationName).Delete(&discussionReferenceMigration{}).Error)
	discussionOK(t, s.db.Where("discussion_id = ?", d.ID).Delete(&discussionSessionReference{}).Error)
	discussionOK(t, s.db.Exec(`CREATE TRIGGER reject_reference_backfill BEFORE INSERT ON discussion_session_references BEGIN SELECT RAISE(ABORT, 'injected backfill failure'); END`).Error)
	if err := migrateDiscussionSessionReferences(s.db); err == nil {
		t.Fatal("expected backfill failure")
	}
	var n int64
	discussionOK(t, s.db.Model(&discussionReferenceMigration{}).Where("name = ? AND completed = ?", discussionReferencesMigrationName, true).Count(&n).Error)
	if n != 0 {
		t.Fatal("failed migration marked complete")
	}
	discussionOK(t, s.db.Exec("DROP TRIGGER reject_reference_backfill").Error)
	discussionOK(t, s.Close())
	s, err = OpenSQLite(ctx, path)
	discussionOK(t, err)
	defer s.Close()
	used, err = s.DiscussionSession(ctx, "session")
	discussionOK(t, err)
	if !used {
		t.Fatal("failed migration did not retry")
	}
	var marker discussionReferenceMigration
	discussionOK(t, s.db.First(&marker, "name = ?", discussionReferencesMigrationName).Error)
	if !marker.Completed {
		t.Fatal(fmt.Sprint("migration marker not committed: ", marker))
	}
}
