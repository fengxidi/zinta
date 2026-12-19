package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agentregistry/internal/protocol"
)

func discussionStores(t *testing.T, run func(*testing.T, Store)) {
	t.Helper()
	t.Run("memory", func(t *testing.T) { run(t, NewMem()) })
	t.Run("sqlite", func(t *testing.T) {
		s, err := OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "discussion.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		run(t, s)
	})
}
func discussionOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func discussionWantConflict(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
}
func seedDiscussionGroup(t *testing.T, s Store, id string) protocol.GroupConversation {
	t.Helper()
	seedDiscussionResources(t, s)
	g := protocol.GroupConversation{ID: id, OwnerUserID: "owner", Name: id, Status: "active", Version: 1, Members: []protocol.GroupMember{{AgentID: "agent", Name: "original"}}, ModeratorAgentID: "agent", CreatedAt: protocol.Now()}
	discussionOK(t, s.CreateGroup(context.Background(), g))
	return g
}
func seedDiscussionResources(t *testing.T, s Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.UserByID(ctx, "owner"); errors.Is(err, protocol.ErrNotFound) {
		discussionOK(t, s.CreateUser(ctx, protocol.User{ID: "owner", Name: "owner"}))
	} else {
		discussionOK(t, err)
	}
	if _, err := s.AgentByID(ctx, "agent"); errors.Is(err, protocol.ErrNotFound) {
		discussionOK(t, s.CreateAgent(ctx, protocol.Agent{ID: "agent", OwnerID: "owner", Name: "agent"}))
	} else {
		discussionOK(t, err)
	}
	for _, id := range []string{"session", "new-session"} {
		if _, err := s.SessionByID(ctx, id); errors.Is(err, protocol.ErrNotFound) {
			discussionOK(t, s.CreateSession(ctx, protocol.Session{ID: id, UserID: "owner", AgentID: "agent"}))
		} else {
			discussionOK(t, err)
		}
	}
}
func testDiscussion(id, group string) protocol.Discussion {
	return protocol.Discussion{ID: id, GroupID: group, GroupVersion: 1, OwnerUserID: "owner", Status: "pending", Version: 1, IdempotencyKey: "key", RequestHash: "hash", CreatedAt: protocol.Now(), Members: []protocol.GroupMember{{AgentID: "agent", Name: "original"}}, Revisions: []protocol.DiscussionRevision{{Revision: 1, Limitations: []string{"original"}}}, Executions: []protocol.DiscussionExecution{{ID: id + "-e", AgentID: "agent", SessionID: "session", Round: 1, Revision: 1, Attempt: 1, Kind: "member", Input: "original"}}}
}

func TestDiscussionLifecycleAndAtomicCAS(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		g := seedDiscussionGroup(t, s, "g")
		mismatch := testDiscussion("mismatch", g.ID)
		mismatch.AllowTools = true
		_, _, err := s.CreateDiscussion(ctx, mismatch)
		discussionWantConflict(t, err)
		d := testDiscussion("d", g.ID)
		got, replay, err := s.CreateDiscussion(ctx, d)
		discussionOK(t, err)
		if replay || got.ID != d.ID {
			t.Fatal("unexpected replay")
		}
		claimed, err := s.GroupByID(ctx, g.ID)
		discussionOK(t, err)
		if claimed.ActiveDiscussionID != d.ID || claimed.Version != 2 {
			t.Fatalf("claim: %+v", claimed)
		}
		stale := g
		stale.Version++
		discussionWantConflict(t, s.UpdateGroup(ctx, stale, g.Version))
		got, replay, err = s.CreateDiscussion(ctx, d)
		discussionOK(t, err)
		if !replay || got.ID != d.ID {
			t.Fatal("busy group must replay")
		}
		changed := d
		changed.RequestHash = "different"
		_, _, err = s.CreateDiscussion(ctx, changed)
		discussionWantConflict(t, err)
		changed = d
		changed.OwnerUserID = "intruder"
		_, _, err = s.CreateDiscussion(ctx, changed)
		if !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("owner: %v", err)
		}
		changed = d
		changed.ID = "other"
		changed.IdempotencyKey = "another"
		_, _, err = s.CreateDiscussion(ctx, changed)
		discussionWantConflict(t, err)
		active, err := s.ActiveDiscussions(ctx)
		discussionOK(t, err)
		if len(active) != 1 {
			t.Fatal(active)
		}
		used, err := s.DiscussionSession(ctx, "session")
		discussionOK(t, err)
		if !used {
			t.Fatal("session association missing")
		}
		used, err = s.DiscussionSession(ctx, "")
		discussionOK(t, err)
		if used {
			t.Fatal("empty session is not reserved")
		}
		sessions, err := s.ListSessions(ctx, "owner", "", 10, "")
		discussionOK(t, err)
		if len(sessions.Items) != 1 || sessions.Items[0].ID != "new-session" {
			t.Fatalf("discussion child session leaked into private sessions: %+v", sessions.Items)
		}
		d.Version = 2
		d.Status = "completed"
		d.LastSeq = 2
		events := []protocol.DiscussionEvent{{DiscussionID: d.ID, Seq: 1, Type: "start", Event: &protocol.Event{}}, {DiscussionID: d.ID, Seq: 3, Type: "finish"}}
		discussionWantConflict(t, s.SaveDiscussion(ctx, d, 1, events))
		stored, err := s.DiscussionByID(ctx, d.ID)
		discussionOK(t, err)
		if stored.Version != 1 || stored.LastSeq != 0 || stored.Status != "pending" {
			t.Fatal("invalid append mutated snapshot")
		}
		claimed, err = s.GroupByID(ctx, g.ID)
		discussionOK(t, err)
		if claimed.ActiveDiscussionID != d.ID {
			t.Fatal("invalid append released group")
		}
		events[1].Seq = 2
		discussionOK(t, s.SaveDiscussion(ctx, d, 1, events))
		discussionWantConflict(t, s.SaveDiscussion(ctx, d, 1, events))
		rows, err := s.ListDiscussionEvents(ctx, d.ID, 0, 10)
		discussionOK(t, err)
		if len(rows) != 2 || rows[0].Event != nil || rows[1].Seq != 2 {
			t.Fatalf("events: %+v", rows)
		}
		rows, err = s.ListDiscussionEvents(ctx, d.ID, 1, 1)
		discussionOK(t, err)
		if len(rows) != 1 || rows[0].Seq != 2 {
			t.Fatal(rows)
		}
		claimed, err = s.GroupByID(ctx, g.ID)
		discussionOK(t, err)
		if claimed.ActiveDiscussionID != "" || claimed.Version != 3 {
			t.Fatalf("release: %+v", claimed)
		}
		// A different active task prevents terminal -> active retry.
		other := testDiscussion("other", g.ID)
		other.IdempotencyKey = "another"
		other.GroupVersion = claimed.Version
		_, _, err = s.CreateDiscussion(ctx, other)
		discussionOK(t, err)
		d.Status = "running"
		d.Version = 3
		discussionWantConflict(t, s.SaveDiscussion(ctx, d, 2, nil))
		// Saving an older terminal task must not release the newer claim.
		d.Status = "partial"
		discussionOK(t, s.SaveDiscussion(ctx, d, 2, nil))
		claimed, err = s.GroupByID(ctx, g.ID)
		discussionOK(t, err)
		if claimed.ActiveDiscussionID != other.ID {
			t.Fatal("terminal task stole current claim")
		}
		other.Status = "completed"
		other.Version = 2
		discussionOK(t, s.SaveDiscussion(ctx, other, 1, nil))
		d.Status = "running"
		d.Version = 4
		discussionOK(t, s.SaveDiscussion(ctx, d, 3, nil))
		claimed, err = s.GroupByID(ctx, g.ID)
		discussionOK(t, err)
		if claimed.ActiveDiscussionID != d.ID {
			t.Fatal("retry did not claim group")
		}
		d.Status = "completed"
		d.Version = 5
		discussionOK(t, s.SaveDiscussion(ctx, d, 4, nil))
		claimed, err = s.GroupByID(ctx, g.ID)
		discussionOK(t, err)
		claimed.Status = "archived"
		expected := claimed.Version
		claimed.Version++
		discussionOK(t, s.UpdateGroup(ctx, claimed, expected))
		got, replay, err = s.CreateDiscussion(ctx, testDiscussion("ignored", g.ID))
		discussionOK(t, err)
		if !replay || got.ID != d.ID || got.Version != 5 {
			t.Fatal("archived group replay failed")
		}
		other.ID = "new"
		other.IdempotencyKey = "new"
		_, _, err = s.CreateDiscussion(ctx, other)
		discussionWantConflict(t, err)
		d.Status = "running"
		d.Version = 6
		discussionWantConflict(t, s.SaveDiscussion(ctx, d, 5, nil))
	})
}

func TestDiscussionCopiesAndPagination(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		g := seedDiscussionGroup(t, s, "g")
		g.Members[0].Name = "mutated"
		stored, err := s.GroupByID(ctx, "g")
		discussionOK(t, err)
		if stored.Members[0].Name != "original" {
			t.Fatal("create aliases members")
		}
		stored.Members[0].Name = "mutated"
		pg, err := s.ListGroups(ctx, "owner", 1, "")
		discussionOK(t, err)
		if pg.Items[0].Members[0].Name != "original" {
			t.Fatal("read aliases members")
		}
		pg.Items[0].Members[0].Name = "mutated"
		d := testDiscussion("d", "g")
		created, _, err := s.CreateDiscussion(ctx, d)
		discussionOK(t, err)
		created.Revisions[0].Limitations[0] = "mutated"
		d.Executions[0].Input = "mutated"
		d.Members[0].Name = "mutated"
		d.Revisions[0].Limitations[0] = "mutated"
		check := func(d protocol.Discussion) {
			t.Helper()
			if d.Executions[0].Input != "original" || d.Members[0].Name != "original" || d.Revisions[0].Limitations[0] != "original" {
				t.Fatalf("aggregate alias: %+v", d)
			}
		}
		d, err = s.DiscussionByID(ctx, "d")
		discussionOK(t, err)
		check(d)
		d.Revisions[0].Limitations[0] = "mutated"
		active, err := s.ActiveDiscussions(ctx)
		discussionOK(t, err)
		check(active[0])
		active[0].Revisions[0].Limitations[0] = "mutated"
		page, err := s.ListDiscussions(ctx, "g", 1, "")
		discussionOK(t, err)
		check(page.Items[0])
		page.Items[0].Revisions[0].Limitations[0] = "mutated"
		d, err = s.DiscussionByID(ctx, "d")
		discussionOK(t, err)
		check(d)
		d.Status = "completed"
		d.Version++
		discussionOK(t, s.SaveDiscussion(ctx, d, 1, nil))
		d.Revisions[0].Limitations[0] = "mutated"
		d, err = s.DiscussionByID(ctx, "d")
		discussionOK(t, err)
		check(d)
		for i := 0; i < 3; i++ {
			n := testDiscussion(fmt.Sprint("p", i), "g")
			n.IdempotencyKey = ""
			n.GroupVersion = 3
			n.Status = "completed"
			n.CreatedAt = d.CreatedAt.Add(time.Duration(i+1) * time.Millisecond)
			_, _, err := s.CreateDiscussion(ctx, n)
			discussionOK(t, err)
		}
		page, err = s.ListDiscussions(ctx, "g", 2, "")
		discussionOK(t, err)
		if len(page.Items) != 2 || page.Items[0].ID != "p2" || page.NextCursor == "" {
			t.Fatal(page)
		}
		page, err = s.ListDiscussions(ctx, "g", 2, page.NextCursor)
		discussionOK(t, err)
		if len(page.Items) != 2 || page.Items[0].ID != "p0" || page.NextCursor != "" {
			t.Fatal(page)
		}
		_, err = s.ListGroups(ctx, "owner", 2, "bad!")
		if !errors.Is(err, protocol.ErrBadRequest) {
			t.Fatal(err)
		}
		pg, err = s.ListGroups(ctx, "intruder", 10, "")
		discussionOK(t, err)
		if len(pg.Items) != 0 {
			t.Fatal("owner isolation")
		}
		// Same key in another group is a different reservation.
		seedDiscussionGroup(t, s, "g2")
		_, replay, err := s.CreateDiscussion(ctx, testDiscussion("d2", "g2"))
		discussionOK(t, err)
		if replay {
			t.Fatal("key leaked between groups")
		}
	})
}

func TestDeleteGroupCascadesDiscussionHistory(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		g1 := seedDiscussionGroup(t, s, "g1")
		g2 := seedDiscussionGroup(t, s, "g2")
		d1 := testDiscussion("d1", g1.ID)
		created, _, err := s.CreateDiscussion(ctx, d1)
		discussionOK(t, err)
		discussionWantConflict(t, s.DeleteGroup(ctx, g1.ID))

		discussionOK(t, s.CreateTurn(ctx, protocol.Turn{ID: "t", SessionID: "session", Seq: 1, CreatedAt: protocol.Now()}))
		discussionOK(t, s.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: "t", Seq: 1, Type: "text", Text: "kept while referenced", CreatedAt: protocol.Now()}))
		created.Status = "completed"
		created.Version++
		created.LastSeq = 1
		discussionOK(t, s.SaveDiscussion(ctx, created, 1, []protocol.DiscussionEvent{{DiscussionID: created.ID, Seq: 1, Type: "finished", CreatedAt: protocol.Now()}}))

		d2 := testDiscussion("d2", g2.ID)
		_, _, err = s.CreateDiscussion(ctx, d2)
		discussionOK(t, err)
		stored2, err := s.DiscussionByID(ctx, d2.ID)
		discussionOK(t, err)
		stored2.Status = "completed"
		stored2.Version++
		stored2.LastSeq = 1
		discussionOK(t, s.SaveDiscussion(ctx, stored2, 1, []protocol.DiscussionEvent{{DiscussionID: stored2.ID, Seq: 1, Type: "finished", CreatedAt: protocol.Now()}}))

		discussionOK(t, s.DeleteGroup(ctx, g1.ID))
		if _, err := s.GroupByID(ctx, g1.ID); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("deleted group: %v", err)
		}
		if _, err := s.DiscussionByID(ctx, d1.ID); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("deleted discussion: %v", err)
		}
		events, err := s.ListDiscussionEvents(ctx, d1.ID, 0, 10)
		discussionOK(t, err)
		if len(events) != 0 {
			t.Fatalf("deleted discussion events: %+v", events)
		}
		used, err := s.DiscussionSession(ctx, "session")
		discussionOK(t, err)
		if !used {
			t.Fatal("session shared with another group must remain referenced")
		}
		if _, err := s.SessionByID(ctx, "session"); err != nil {
			t.Fatalf("shared session was deleted: %v", err)
		}
		if _, err := s.TurnByID(ctx, "t"); err != nil {
			t.Fatalf("shared session turn was deleted: %v", err)
		}

		discussionOK(t, s.DeleteGroup(ctx, g2.ID))
		used, err = s.DiscussionSession(ctx, "session")
		discussionOK(t, err)
		if used {
			t.Fatal("private session reference survived group deletion")
		}
		if _, err := s.SessionByID(ctx, "session"); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("discussion-only session survived: %v", err)
		}
		if _, err := s.TurnByID(ctx, "t"); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("discussion-only turn survived: %v", err)
		}
		rows, err := s.ListTurnEvents(ctx, "t", 0, 10)
		discussionOK(t, err)
		if len(rows) != 0 {
			t.Fatalf("discussion-only turn events survived: %+v", rows)
		}
		if _, err := s.SessionByID(ctx, "new-session"); err != nil {
			t.Fatalf("unrelated session was deleted: %v", err)
		}
	})
}

func TestDiscussionDeleteReferences(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		discussionOK(t, s.CreateUser(ctx, protocol.User{ID: "owner", Name: "owner"}))
		discussionOK(t, s.CreateUser(ctx, protocol.User{ID: "agent-owner", Name: "agent-owner"}))
		discussionOK(t, s.CreateAgent(ctx, protocol.Agent{ID: "agent", OwnerID: "agent-owner", Name: "agent"}))
		discussionOK(t, s.CreateSession(ctx, protocol.Session{ID: "session", AgentID: "agent", UserID: "owner"}))
		seedDiscussionGroup(t, s, "g")
		discussionWantConflict(t, s.DeleteAgent(ctx, "agent"))
		discussionWantConflict(t, s.DeleteUser(ctx, "agent-owner"))
		discussionWantConflict(t, s.DeleteUser(ctx, "owner"))
		d := testDiscussion("d", "g")
		_, _, err := s.CreateDiscussion(ctx, d)
		discussionOK(t, err)
		discussionWantConflict(t, s.DeleteSession(ctx, "session"))
		d.Status = "completed"
		d.Version++
		discussionOK(t, s.SaveDiscussion(ctx, d, 1, nil))
		// Removing a current member must not erase the historical reference.
		g, err := s.GroupByID(ctx, "g")
		discussionOK(t, err)
		oldVersion := g.Version
		g.Version++
		g.Members = nil
		g.ModeratorAgentID = ""
		discussionOK(t, s.UpdateGroup(ctx, g, oldVersion))
		discussionWantConflict(t, s.DeleteSession(ctx, "session"))
		discussionWantConflict(t, s.DeleteAgent(ctx, "agent"))
		_, err = s.SessionByID(ctx, "session")
		discussionOK(t, err)
		_, err = s.UserByID(ctx, "agent-owner")
		discussionOK(t, err)
	})
}

func TestDiscussionConcurrentClaims(t *testing.T) {
	for _, kind := range []string{"memory", "sqlite"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			var a, b Store
			if kind == "memory" {
				a = NewMem()
				b = a
			} else {
				path := filepath.Join(t.TempDir(), "race.db")
				x, err := OpenSQLite(ctx, path)
				discussionOK(t, err)
				defer x.Close()
				y, err := OpenSQLite(ctx, path)
				discussionOK(t, err)
				defer y.Close()
				a = x
				b = y
			}
			seedDiscussionGroup(t, a, "g")
			start := make(chan struct{})
			errs := make(chan error, 12)
			var wg sync.WaitGroup
			for i := 0; i < 12; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					s := a
					if i%2 != 0 {
						s = b
					}
					d := testDiscussion(fmt.Sprint("race", i), "g")
					d.IdempotencyKey = d.ID
					_, _, err := s.CreateDiscussion(ctx, d)
					errs <- err
				}(i)
			}
			close(start)
			wg.Wait()
			close(errs)
			wins := 0
			for err := range errs {
				if err == nil {
					wins++
				} else {
					discussionWantConflict(t, err)
				}
			}
			if wins != 1 {
				t.Fatalf("claims won: %d", wins)
			}
			// Concurrent snapshots cannot append two copies of the next sequence.
			current, err := a.ListDiscussions(ctx, "g", 1, "")
			discussionOK(t, err)
			base := current.Items[0]
			base.Version++
			base.LastSeq = 1
			start = make(chan struct{})
			errs = make(chan error, 12)
			for i := 0; i < 12; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					st := a
					if i%2 != 0 {
						st = b
					}
					errs <- st.SaveDiscussion(ctx, base, 1, []protocol.DiscussionEvent{{DiscussionID: base.ID, Seq: 1, Type: fmt.Sprint(i)}})
				}(i)
			}
			close(start)
			wg.Wait()
			close(errs)
			wins = 0
			for err := range errs {
				if err == nil {
					wins++
				} else {
					discussionWantConflict(t, err)
				}
			}
			if wins != 1 {
				t.Fatalf("CAS winners: %d", wins)
			}
			events, err := a.ListDiscussionEvents(ctx, base.ID, 0, 10)
			discussionOK(t, err)
			if len(events) != 1 {
				t.Fatal("concurrent append duplicated event")
			}
			// Concurrent identical submissions must all return the same persisted row.
			seedDiscussionGroup(t, a, "replay")
			start = make(chan struct{})
			errs = make(chan error, 12)
			for i := 0; i < 12; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					s := a
					if i%2 != 0 {
						s = b
					}
					d := testDiscussion(fmt.Sprint("replay", i), "replay")
					_, _, err := s.CreateDiscussion(ctx, d)
					errs <- err
				}(i)
			}
			close(start)
			wg.Wait()
			close(errs)
			for err := range errs {
				discussionOK(t, err)
			}
			page, err := a.ListDiscussions(ctx, "replay", 20, "")
			discussionOK(t, err)
			if len(page.Items) != 1 {
				t.Fatalf("replays created %d rows", len(page.Items))
			}
			// Sequence uniqueness is scoped to a discussion, not global.
			replayed := page.Items[0]
			replayed.Version++
			replayed.LastSeq = 1
			discussionOK(t, a.SaveDiscussion(ctx, replayed, 1, []protocol.DiscussionEvent{{DiscussionID: replayed.ID, Seq: 1}}))
		})
	}
}

func TestSQLiteDiscussionEventFailureRollsBackSnapshotAndClaim(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "rollback.db")
	s, err := OpenSQLite(ctx, path)
	discussionOK(t, err)
	seedDiscussionGroup(t, s, "g")
	d := testDiscussion("d", "g")
	_, _, err = s.CreateDiscussion(ctx, d)
	discussionOK(t, err)
	discussionOK(t, s.db.Exec(`CREATE TRIGGER reject_discussion_event BEFORE INSERT ON discussion_events BEGIN SELECT RAISE(ABORT, 'injected event failure'); END`).Error)
	d.Executions[0].SessionID = "new-session"
	d.Version = 2
	d.Status = "completed"
	d.LastSeq = 1
	e := []protocol.DiscussionEvent{{DiscussionID: d.ID, Seq: 1}}
	if err := s.SaveDiscussion(ctx, d, 1, e); err == nil {
		t.Fatal("expected injected failure")
	}
	old, err := s.DiscussionByID(ctx, d.ID)
	discussionOK(t, err)
	if old.Version != 1 || old.LastSeq != 0 || old.Status != "pending" {
		t.Fatal("snapshot escaped rollback")
	}
	used, err := s.DiscussionSession(ctx, "new-session")
	discussionOK(t, err)
	if used {
		t.Fatal("reference escaped rollback")
	}
	used, err = s.DiscussionSession(ctx, "session")
	discussionOK(t, err)
	if !used {
		t.Fatal("rollback removed old reference")
	}

	g, err := s.GroupByID(ctx, "g")
	discussionOK(t, err)
	if g.ActiveDiscussionID != d.ID || g.Version != 2 {
		t.Fatal("claim escaped rollback")
	}
	discussionOK(t, s.db.Exec("DROP TRIGGER reject_discussion_event").Error)
	discussionOK(t, s.SaveDiscussion(ctx, d, 1, e))
	discussionOK(t, s.Close())
	s, err = OpenSQLite(ctx, path)
	discussionOK(t, err)
	defer s.Close()
	old, err = s.DiscussionByID(ctx, d.ID)
	discussionOK(t, err)
	if old.Version != 2 || old.LastSeq != 1 || old.Revisions[0].Limitations[0] != "original" {
		t.Fatal("restart lost aggregate")
	}
	rows, err := s.ListDiscussionEvents(ctx, d.ID, 0, 10)
	discussionOK(t, err)
	if len(rows) != 1 {
		t.Fatal("restart lost events")
	}
}

func TestDiscussionGroupConfigurationVersion(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		g := seedDiscussionGroup(t, s, "g")
		g.Version = 2
		g.Members[0].Role = "reviewer"
		discussionOK(t, s.UpdateGroup(ctx, g, 1))
		stale := testDiscussion("d", "g")
		_, _, err := s.CreateDiscussion(ctx, stale)
		discussionWantConflict(t, err)
		g, err = s.GroupByID(ctx, "g")
		discussionOK(t, err)
		if g.ActiveDiscussionID != "" || g.Version != 2 {
			t.Fatal("stale snapshot claimed group")
		}
		stale.GroupVersion = 2
		_, _, err = s.CreateDiscussion(ctx, stale)
		discussionOK(t, err)
		stale.GroupVersion = 1
		got, replay, err := s.CreateDiscussion(ctx, stale)
		discussionOK(t, err)
		if !replay || got.GroupVersion != 2 {
			t.Fatal("replay must ignore group version")
		}
	})
}

func TestDiscussionUnreferencedUserCleanup(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		discussionOK(t, s.CreateUser(ctx, protocol.User{ID: "u", Name: "u"}))
		discussionOK(t, s.CreateAgent(ctx, protocol.Agent{ID: "a", OwnerID: "u", Name: "a"}))
		discussionOK(t, s.CreateSession(ctx, protocol.Session{ID: "s", AgentID: "a", UserID: "u"}))
		discussionOK(t, s.CreateTurn(ctx, protocol.Turn{ID: "t", SessionID: "s", Seq: 1}))
		discussionOK(t, s.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: "t", Seq: 1}))
		discussionOK(t, s.DeleteUser(ctx, "u"))
		_, err := s.AgentByID(ctx, "a")
		if !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("orphan agent: %v", err)
		}
		_, err = s.SessionByID(ctx, "s")
		if !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("orphan session: %v", err)
		}
		_, err = s.TurnByID(ctx, "t")
		if !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("orphan turn: %v", err)
		}
		rows, err := s.ListTurnEvents(ctx, "t", 0, 10)
		discussionOK(t, err)
		if len(rows) != 0 {
			t.Fatal("orphan events")
		}
	})
}

func TestDiscussionIdempotencyLookup(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		seedDiscussionGroup(t, s, "g")
		d := testDiscussion("d", "g")
		d.IdempotencyKey = "Key"
		_, _, err := s.CreateDiscussion(ctx, d)
		discussionOK(t, err)
		got, err := s.DiscussionByIdempotency(ctx, "owner", "g", "Key")
		discussionOK(t, err)
		if got.ID != d.ID || got.RequestHash != d.RequestHash {
			t.Fatal(got)
		}
		got.Revisions[0].Limitations[0] = "mutated"
		got, err = s.DiscussionByIdempotency(ctx, "owner", "g", "Key")
		discussionOK(t, err)
		if got.Revisions[0].Limitations[0] != "original" {
			t.Fatal("lookup aliases nested aggregate")
		}
		for _, in := range [][3]string{{"owner", "g", ""}, {"owner", "g", "key"}, {"other", "g", "Key"}, {"owner", "other", "Key"}} {
			_, err = s.DiscussionByIdempotency(ctx, in[0], in[1], in[2])
			if !errors.Is(err, protocol.ErrNotFound) {
				t.Fatalf("lookup %v: %v", in, err)
			}
		}
	})
}

func TestDiscussionSessionReferencesFollowupAndReplacement(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		seedDiscussionGroup(t, s, "g1")
		seedDiscussionGroup(t, s, "g2")
		first := testDiscussion("first", "g1")
		second := testDiscussion("second", "g2")
		_, _, err := s.CreateDiscussion(ctx, first)
		discussionOK(t, err)
		_, _, err = s.CreateDiscussion(ctx, second)
		discussionOK(t, err)
		first.Executions[0].SessionID = "new-session"
		first.Version++
		discussionOK(t, s.SaveDiscussion(ctx, first, 1, nil))
		for _, id := range []string{"session", "new-session"} {
			used, err := s.DiscussionSession(ctx, id)
			discussionOK(t, err)
			if !used {
				t.Fatalf("lost shared reference %s", id)
			}
		}
		second.Executions[0].SessionID = "new-session"
		second.Version++
		discussionOK(t, s.SaveDiscussion(ctx, second, 1, nil))
		used, err := s.DiscussionSession(ctx, "session")
		discussionOK(t, err)
		if used {
			t.Fatal("stale session reference")
		}
		first.Executions = nil
		first.Version++
		discussionOK(t, s.SaveDiscussion(ctx, first, 2, nil))
		used, err = s.DiscussionSession(ctx, "new-session")
		discussionOK(t, err)
		if !used {
			t.Fatal("removal erased followup reference")
		}
	})
}

func TestSQLiteDiscussionSessionIndexAndBackfill(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "refs.db")
	s, err := OpenSQLite(ctx, path)
	discussionOK(t, err)
	seedDiscussionGroup(t, s, "g")
	d := testDiscussion("d", "g")
	_, _, err = s.CreateDiscussion(ctx, d)
	discussionOK(t, err)
	if !s.db.Migrator().HasIndex(&protocol.Discussion{}, "idx_discussion_idempotency") {
		t.Fatal("missing idempotency lookup index")
	}
	// Simulate the aggregate-only development schema, then upgrade on reopen.
	discussionOK(t, s.db.Migrator().DropTable(&discussionSessionReference{}))
	discussionOK(t, s.Close())
	s, err = OpenSQLite(ctx, path)
	discussionOK(t, err)
	defer s.Close()
	used, err := s.DiscussionSession(ctx, "session")
	discussionOK(t, err)
	if !used {
		t.Fatal("backfill missed execution session")
	}
	// Corrupt the large payload deliberately. Hot-path checks and Agent guards
	// must work without fetching or deserializing execution prompts/outputs.
	discussionOK(t, s.db.Model(&protocol.Discussion{}).Where("id = ?", d.ID).UpdateColumn("executions", "invalid json").Error)
	used, err = s.DiscussionSession(ctx, "session")
	discussionOK(t, err)
	if !used {
		t.Fatal("indexed reference lost")
	}
	_, err = discussionAgentDB(s.db, "unreferenced-agent")
	discussionOK(t, err)
	// Prove the join path also protects Sessions owned by an Agent absent from
	// the member snapshot, without loading execution JSON.
	discussionOK(t, s.CreateAgent(ctx, protocol.Agent{ID: "session-agent", OwnerID: "owner", Name: "session-agent"}))
	discussionOK(t, s.db.Model(&protocol.Session{}).Where("id = ?", "session").UpdateColumn("agent_id", "session-agent").Error)
	discussionWantConflict(t, s.DeleteAgent(ctx, "session-agent"))
}

func TestDiscussionToolModeRoundTrip(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		g := seedDiscussionGroup(t, s, "tool-group")
		g.AllowTools = true
		g.Version = 2
		discussionOK(t, s.UpdateGroup(ctx, g, 1))
		d := testDiscussion("tool-d", g.ID)
		d.GroupVersion = g.Version
		d.AllowTools = true
		got, replay, err := s.CreateDiscussion(ctx, d)
		discussionOK(t, err)
		if replay || !got.AllowTools {
			t.Fatalf("created tool discussion = %+v replay=%v", got, replay)
		}
		got.Version = 2
		got.Status = "completed"
		got.LastSeq = 1
		discussionOK(t, s.SaveDiscussion(ctx, got, 1, []protocol.DiscussionEvent{{DiscussionID: got.ID, Seq: 1, Type: "finished"}}))
		stored, err := s.DiscussionByID(ctx, got.ID)
		discussionOK(t, err)
		if !stored.AllowTools || stored.Status != "completed" {
			t.Fatalf("stored tool discussion = %+v", stored)
		}
	})
}
