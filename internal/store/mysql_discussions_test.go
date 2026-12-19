package store_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"agentregistry/internal/protocol"
)

// Uses the existing opt-in scratch-MySQL fixture. SQLite exercises the same
// implementation unconditionally; this covers native row-lock behavior when a
// MySQL test database is available.
func TestMySQLDiscussionPersistence(t *testing.T) {
	st, _, ctx := newTestMySQL(t)
	must(t, "create owner", st.CreateUser(ctx, protocol.User{ID: "owner", Name: "owner"}))
	g := protocol.GroupConversation{ID: "discussion-group", OwnerUserID: "owner", Status: "active", Version: 1, CreatedAt: protocol.Now()}
	must(t, "create group", st.CreateGroup(ctx, g))
	start := make(chan struct{})
	errs := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, _, err := st.CreateDiscussion(ctx, protocol.Discussion{ID: fmt.Sprint("discussion-", i), GroupID: g.ID, GroupVersion: 1, OwnerUserID: g.OwnerUserID, Status: "pending", Version: 1, IdempotencyKey: "same-key", RequestHash: "same-hash"})
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		must(t, "concurrent replay", err)
	}
	page, err := st.ListDiscussions(ctx, g.ID, 10, "")
	must(t, "list discussions", err)
	if len(page.Items) != 1 {
		t.Fatalf("got %d reservations", len(page.Items))
	}
	d := page.Items[0]
	d.Version++
	d.Status = "completed"
	d.LastSeq = 1
	must(t, "save snapshot and event", st.SaveDiscussion(ctx, d, 1, []protocol.DiscussionEvent{{DiscussionID: d.ID, Seq: 1, Type: "finished"}}))
	if err := st.SaveDiscussion(ctx, d, 1, nil); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("stale CAS: %v", err)
	}
	g, err = st.GroupByID(ctx, g.ID)
	must(t, "released group", err)
	if g.ActiveDiscussionID != "" || g.Version != 3 {
		t.Fatalf("group: %+v", g)
	}
	rows, err := st.ListDiscussionEvents(ctx, d.ID, 0, 10)
	must(t, "read event", err)
	if len(rows) != 1 || rows[0].Seq != 1 {
		t.Fatal(rows)
	}
	d.Version++
	d.Status = "running"
	must(t, "retry claim", st.SaveDiscussion(ctx, d, 2, nil))
	d.Version++
	d.Status = "completed"
	must(t, "retry release", st.SaveDiscussion(ctx, d, 3, nil))
	g, err = st.GroupByID(ctx, g.ID)
	must(t, "read idle group", err)
	expected := g.Version
	g.Version++
	g.Status = "archived"
	must(t, "archive", st.UpdateGroup(ctx, g, expected))
	d.Version++
	d.Status = "running"
	if err := st.SaveDiscussion(ctx, d, 4, nil); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("archived retry: %v", err)
	}
	_, replayed, err := st.CreateDiscussion(ctx, d)
	must(t, "archived replay", err)
	if !replayed {
		t.Fatal("expected replay")
	}
}
