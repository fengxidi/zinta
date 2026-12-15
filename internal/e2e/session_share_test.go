package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// TestSessionShareTranscript: an owner can mint an expiring read-only link,
// an anonymous visitor can read the transcript and replay events through it,
// and revoking or expiring the link closes access (design §7.1.7).
func TestSessionShareTranscript(t *testing.T) {
	h := newHarness(t)
	ag := h.startSlowRunner("shared", 1)

	var meta client.StreamMeta
	var answer strings.Builder
	_, err := h.client.StreamAgentMessage(h.ctx, ag.ID, "hello shared world", "", func(ev protocol.Event) error {
		if ev.Type == protocol.EventText {
			answer.WriteString(ev.Text)
		}
		return nil
	}, &meta)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if meta.SessionID == "" || meta.TurnID == "" {
		t.Fatalf("hub did not expose turn/session headers: %+v", meta)
	}

	share, err := h.client.ShareSession(h.ctx, meta.SessionID, time.Hour)
	if err != nil {
		t.Fatalf("share: %v", err)
	}
	if !strings.HasPrefix(share.Token, "ss_") || share.Path == "" || share.ExpiresAt == nil {
		t.Fatalf("unexpected share info: %+v", share)
	}

	// Anonymous transcript fetch: no Authorization header at all.
	body, status := h.getPublic(t, share.Path)
	if status != http.StatusOK {
		t.Fatalf("public transcript status = %d, body %s", status, body)
	}
	var view struct {
		Session struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Status string `json:"status"`
			Turns  int    `json:"turns"`
		} `json:"session"`
		Agent struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"agent"`
		Turns []struct {
			ID     string `json:"id"`
			Seq    int    `json:"seq"`
			Status string `json:"status"`
			Prompt string `json:"prompt"`
		} `json:"turns"`
	}
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("decode transcript: %v (%s)", err, body)
	}
	if view.Session.ID != meta.SessionID || view.Session.Turns != 1 {
		t.Fatalf("transcript session = %+v", view.Session)
	}
	if view.Agent.Name != "alice/shared" || view.Agent.Type != "mock" {
		t.Fatalf("transcript agent = %+v", view.Agent)
	}
	if len(view.Turns) != 1 || view.Turns[0].ID != meta.TurnID || view.Turns[0].Status != protocol.TurnDone {
		t.Fatalf("transcript turns = %+v", view.Turns)
	}
	if !strings.HasPrefix(view.Turns[0].Prompt, "hello shared world") {
		t.Fatalf("turn prompt = %q", view.Turns[0].Prompt)
	}
	// The transcript must never leak adapter config or owner keys.
	for _, leak := range []string{"delayMs", "conn", "shareToken", "nativeSessionId"} {
		if strings.Contains(body, leak) {
			t.Fatalf("transcript leaked %q: %s", leak, body)
		}
	}

	// Anonymous NDJSON replay of the turn's persisted events.
	eventsBody, status := h.getPublic(t, share.Path+"/turns/"+meta.TurnID+"/events")
	if status != http.StatusOK {
		t.Fatalf("public events status = %d", status)
	}
	var lastLine string
	sc := bufio.NewScanner(strings.NewReader(eventsBody))
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) != "" {
			lastLine = sc.Text()
		}
	}
	if !strings.Contains(lastLine, `"type":"end"`) || !strings.Contains(lastLine, `"status":"done"`) {
		t.Fatalf("replay did not end with a done end frame: %q", lastLine)
	}

	// A non-owner cannot revoke (or even see) the link through the owner API.
	bob, bobToken := h.seedKey("bob", protocol.ScopeUser)
	_ = bob
	bobClient := client.New(h.srv.URL, bobToken)
	if err := bobClient.UnshareSession(context.Background(), meta.SessionID); err == nil {
		t.Fatal("non-owner revoke succeeded")
	}

	// Expiry: past the expiry instant the link is gone (410) rather than
	// silently serving stale data.
	past := time.Now().Add(-time.Minute)
	if err := h.store.SetSessionShare(h.ctx, meta.SessionID, share.Token, &past); err != nil {
		t.Fatal(err)
	}
	if _, status := h.getPublic(t, share.Path); status != http.StatusGone {
		t.Fatalf("expired link status = %d, want 410", status)
	}

	// Revoke → 404.
	fresh, err := h.client.ShareSession(h.ctx, meta.SessionID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.client.UnshareSession(h.ctx, meta.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, status := h.getPublic(t, fresh.Path); status != http.StatusNotFound {
		t.Fatalf("revoked link status = %d, want 404", status)
	}
}

// getPublic performs an unauthenticated GET and returns body + status.
func (h *harness) getPublic(t *testing.T, path string) (string, int) {
	t.Helper()
	resp, err := http.Get(h.srv.URL + path)
	if err != nil {
		t.Fatalf("public get %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body), resp.StatusCode
}
