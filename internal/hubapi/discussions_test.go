package hubapi

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"agentregistry/internal/protocol"
)

func TestDiscussionOwnershipReplayAndPrivateTranscript(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "owner", "owner")
	_, other := seedUser(t, st, "other", "other")
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.CreateGroup(ctx, protocol.GroupConversation{ID: "g", OwnerUserID: u.ID, Status: "active", Version: 1}))
	must(st.CreateAgent(ctx, protocol.Agent{ID: "a", Name: "a", OwnerID: u.ID, Type: "mock"}))
	must(st.CreateSession(ctx, protocol.Session{ID: "child", AgentID: "a", UserID: u.ID, Status: protocol.SessionActive}))
	d, _, err := st.CreateDiscussion(ctx, protocol.Discussion{ID: "d", GroupID: "g", GroupVersion: 1, OwnerUserID: u.ID, Status: "pending", Version: 1, Executions: []protocol.DiscussionExecution{{ID: "e", AgentID: "a", SessionID: "child", Status: "failed"}}})
	must(err)
	d.Status = "completed"
	d.Version++
	d.LastSeq = 3
	must(st.SaveDiscussion(ctx, d, d.Version-1, []protocol.DiscussionEvent{{DiscussionID: d.ID, Seq: 1, Type: "discussion_started"}, {DiscussionID: d.ID, Seq: 2, Type: "phase_started"}, {DiscussionID: d.ID, Seq: 3, Type: "discussion_finished"}}))
	for _, route := range []struct{ method, path string }{{"GET", "/api/v1/discussions/d"}, {"GET", "/api/v1/discussions/d/events"}, {"POST", "/api/v1/discussions/d/cancel"}, {"POST", "/api/v1/discussions/d/resume"}, {"POST", "/api/v1/discussions/d/executions/e/retry"}} {
		for _, credential := range []string{"", other} {
			want := 404
			if credential == "" {
				want = 401
			}
			w := groupRequest(s, credential, route.method, route.path, "")
			if w.Code != want {
				t.Fatalf("%s: %d %s", route.path, w.Code, w.Body)
			}
		}
	}
	for _, after := range []int{0, 1, 3, 99} {
		w := groupRequest(s, token, "GET", fmt.Sprintf("/api/v1/discussions/d/events?limit=1&after=%d", after), "")
		if w.Code != 200 {
			t.Fatalf("events: %d %s", w.Code, w.Body)
		}
		scan := bufio.NewScanner(strings.NewReader(w.Body.String()))
		seq := after
		ends := 0
		for scan.Scan() {
			var ev struct {
				Type    string
				Seq     int
				LastSeq int
				Status  string
			}
			must(json.Unmarshal(scan.Bytes(), &ev))
			if ev.Type == "end" {
				ends++
				if ev.Status != "completed" || ev.LastSeq != 3 {
					t.Fatalf("end: %+v", ev)
				}
			} else {
				seq++
				if ev.Seq != seq {
					t.Fatalf("event: %+v want seq %d", ev, seq)
				}
			}
		}
		must(scan.Err())
		if ends != 1 || seq != max(after, 3) {
			t.Fatalf("drain: %s", w.Body)
		}
	}
	if w := groupRequest(s, token, "GET", "/api/v1/discussions/d/events?after=-1", ""); w.Code != 400 {
		t.Fatalf("invalid cursor: %d", w.Code)
	}
	w := groupRequest(s, token, "PUT", "/api/v1/sessions/child/share", `{}`)
	if w.Code != 409 {
		t.Fatalf("private share: %d %s", w.Code, w.Body)
	}
	// Even a pre-existing token cannot expose a group child transcript.
	must(st.SetSessionShare(ctx, "child", "old-token", nil))
	for _, path := range []string{"/api/v1/shared/sessions/old-token", "/api/v1/shared/sessions/old-token/turns/t/events"} {
		w := groupRequest(s, "", "GET", path, "")
		if w.Code != 404 {
			t.Fatalf("public transcript: %d %s", w.Code, w.Body)
		}
	}
}

// A subscription remains attached when the initial durable page is empty.
func TestDiscussionEventsWaitForDurableCompletion(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "live-owner", "live-owner")
	ctx := t.Context()
	if err := st.CreateGroup(ctx, protocol.GroupConversation{ID: "live-g", OwnerUserID: u.ID, Status: "active", Version: 1}); err != nil {
		t.Fatal(err)
	}
	d, _, err := st.CreateDiscussion(ctx, protocol.Discussion{ID: "live-d", GroupID: "live-g", GroupVersion: 1, OwnerUserID: u.ID, Status: "running", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	w := &discussionStreamRecorder{ResponseRecorder: httptest.NewRecorder(), started: make(chan struct{})}
	req := httptest.NewRequest("GET", "/api/v1/discussions/live-d/events", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req = req.WithContext(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.Handler().ServeHTTP(w, req) }()
	select {
	case <-w.started:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not open")
	}
	d.Version++
	d.Status = "completed"
	d.LastSeq = 1
	if err := st.SaveDiscussion(ctx, d, d.Version-1, []protocol.DiscussionEvent{{DiscussionID: d.ID, Seq: 1, Type: "discussion_finished"}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not drain terminal log")
	}
	body := w.Body.String()
	if !strings.Contains(body, `"seq":1`) || !strings.Contains(body, `"type":"end"`) {
		t.Fatalf("stream: %s", body)
	}
}

type discussionStreamRecorder struct {
	*httptest.ResponseRecorder
	started chan struct{}
	once    sync.Once
}

func (w *discussionStreamRecorder) Flush() {
	w.ResponseRecorder.Flush()
	w.once.Do(func() { close(w.started) })
}

func TestDiscussionResumeSnapshots(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "resume-owner", "resume-owner")
	ctx := t.Context()
	if err := st.CreateGroup(ctx, protocol.GroupConversation{ID: "resume-g", OwnerUserID: u.ID, Status: "active", Version: 1}); err != nil {
		t.Fatal(err)
	}
	d, _, err := st.CreateDiscussion(ctx, protocol.Discussion{ID: "resume-d", GroupID: "resume-g", GroupVersion: 1, OwnerUserID: u.ID, Status: "pending", Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	d.Status = "interrupted"
	d.Version++
	if err := st.SaveDiscussion(ctx, d, d.Version-1, nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/discussions/resume-d", "/api/v1/groups/resume-g/discussions"} {
		w := groupRequest(s, token, "GET", path, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"canResume":true`) {
			t.Fatalf("resume snapshot: %d %s", w.Code, w.Body)
		}
	}
	d.Status = "completed"
	d.Version++
	if err := st.SaveDiscussion(ctx, d, d.Version-1, nil); err != nil {
		t.Fatal(err)
	}
	w := groupRequest(s, token, "POST", "/api/v1/discussions/resume-d/resume", "")
	if w.Code != 409 {
		t.Fatalf("completed discussion resume: %d %s", w.Code, w.Body)
	}
	w = groupRequest(s, token, "GET", "/api/v1/discussions/resume-d", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"canResume":false`) {
		t.Fatalf("completed snapshot: %d %s", w.Code, w.Body)
	}
}
