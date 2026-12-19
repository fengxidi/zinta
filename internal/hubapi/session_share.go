package hubapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"agentregistry/internal/protocol"
)

// Session share links (design §7.1.7): an expiring, read-only URL that shows
// one conversation's turns and their persisted events without a token. They
// are meant for hand-offs ("look at what my agent did"), not for live chat.

const (
	defaultSessionShareTTL = 24 * time.Hour
	maxSessionShareTTL     = 30 * 24 * time.Hour
	minSessionShareTTL     = time.Minute
	// sharedTranscriptTurns caps how many turns one transcript fetch returns.
	sharedTranscriptTurns = 200
)

type sessionShareRequest struct {
	TTLSeconds int `json:"ttlSeconds,omitempty"`
}

type sessionShareInfo struct {
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Path      string     `json:"path"`
}

type sharedSessionView struct {
	Session sharedSessionSummary `json:"session"`
	Agent   sharedAgentRef       `json:"agent"`
	Turns   []sharedTurnView     `json:"turns"`
}

type sharedSessionSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Status    string    `json:"status"`
	Turns     int       `json:"turns"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type sharedAgentRef struct {
	Name string `json:"name"` // owner/name
	Type string `json:"type"`
}

type sharedTurnView struct {
	ID          string     `json:"id"`
	Seq         int        `json:"seq"`
	Status      string     `json:"status"`
	Prompt      string     `json:"prompt,omitempty"`
	Error       string     `json:"error,omitempty"`
	EventsCount int        `json:"eventsCount"`
	TextLen     int        `json:"textLen"`
	CreatedAt   time.Time  `json:"createdAt"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

// handleSessionShare implements PUT /api/v1/sessions/{id}/share.
func (s *Server) handleSessionShare(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	session, err := s.ownSession(r, u.ID, r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	private, err := s.st.DiscussionSession(r.Context(), session.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if private {
		s.writeErr(w, r, groupError(protocol.CodeConflict, "group discussion sessions cannot be shared"))
		return
	}
	var req sessionShareRequest
	if r.ContentLength > 0 {
		if err := readJSON(w, r, &req); err != nil {
			s.writeErr(w, r, err)
			return
		}
	}
	ttl := defaultSessionShareTTL
	if req.TTLSeconds > 0 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
		if ttl < minSessionShareTTL {
			ttl = minSessionShareTTL
		}
		if ttl > maxSessionShareTTL {
			ttl = maxSessionShareTTL
		}
	}
	token := newSessionShareToken()
	expires := protocol.Now().Add(ttl)
	if err := s.st.SetSessionShare(r.Context(), session.ID, token, &expires); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditShareAdded,
		Target: session.ID, IP: clientIP(r),
		Meta: map[string]any{"kind": "session", "expiresAt": expires},
	})
	writeJSON(w, http.StatusOK, sessionShareInfo{
		Token: token, ExpiresAt: &expires,
		Path: "/api/v1/shared/sessions/" + token,
	})
}

// handleSessionUnshare implements DELETE /api/v1/sessions/{id}/share.
func (s *Server) handleSessionUnshare(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	session, err := s.ownSession(r, u.ID, r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.st.SetSessionShare(r.Context(), session.ID, "", nil); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditShareRemoved,
		Target: session.ID, IP: clientIP(r), Meta: map[string]any{"kind": "session"},
	})
	w.WriteHeader(http.StatusNoContent)
}

// handleSharedSession implements GET /api/v1/shared/sessions/{token}.
func (s *Server) handleSharedSession(w http.ResponseWriter, r *http.Request) {
	session, err := s.sharedSession(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	agent, err := s.st.AgentByID(r.Context(), session.AgentID)
	if err != nil {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	page, err := s.st.ListTurns(r.Context(), session.ID, sharedTranscriptTurns, "")
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	name := agent.Name
	if owner, err := s.st.UserByID(r.Context(), agent.OwnerID); err == nil {
		name = owner.Name + "/" + agent.Name
	}
	view := sharedSessionView{
		Session: sharedSessionSummary{
			ID: session.ID, Title: session.Title, Status: session.Status,
			Turns: session.Turns, CreatedAt: session.CreatedAt, UpdatedAt: session.UpdatedAt,
		},
		Agent: sharedAgentRef{Name: name, Type: agent.Type},
		Turns: make([]sharedTurnView, 0, len(page.Items)),
	}
	for _, t := range page.Items {
		view.Turns = append(view.Turns, sharedTurnView{
			ID: t.ID, Seq: t.Seq, Status: t.Status, Prompt: t.PromptDigest,
			Error: t.Error, EventsCount: t.EventsCount, TextLen: t.TextLen,
			CreatedAt: t.CreatedAt, StartedAt: t.StartedAt, FinishedAt: t.FinishedAt,
		})
	}
	w.Header().Set("Cache-Control", "private, max-age=0, no-store")
	writeJSON(w, http.StatusOK, view)
}

// handleSharedSessionTurnEvents implements
// GET /api/v1/shared/sessions/{token}/turns/{id}/events (NDJSON replay).
func (s *Server) handleSharedSessionTurnEvents(w http.ResponseWriter, r *http.Request) {
	session, err := s.sharedSession(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	turn, err := s.st.TurnByID(r.Context(), r.PathValue("id"))
	if err != nil || turn.SessionID != session.ID {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	after := queryAfter(r)
	limit := queryLimit(r, defaultTurnEventsLimit, maxTurnEventsLimit)
	events, err := s.st.ListTurnEvents(r.Context(), turn.ID, after, limit)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("X-Accel-Buffering", "no")
	h.Set("Cache-Control", "private, max-age=0, no-store")
	h.Set("X-Turn-Id", turn.ID)
	h.Set("X-Session-Id", turn.SessionID)
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	for _, ev := range events {
		if err := enc.Encode(ev.Event()); err != nil {
			return
		}
	}
	// Only terminal turns get an end frame; a running turn is still producing
	// events, so the viewer polls with ?after=<last seq>.
	switch turn.Status {
	case protocol.TurnDone, protocol.TurnError, protocol.TurnCanceled, protocol.TurnTimeout:
		_ = enc.Encode(protocol.NewEndFrame(turn.ID, turn.SessionID, turn.Status, turn.Error))
	}
}

// ownSession loads a session and enforces ownership.
func (s *Server) ownSession(r *http.Request, userID, id string) (protocol.Session, error) {
	session, err := s.st.SessionByID(r.Context(), id)
	if err != nil || session.UserID != userID {
		return protocol.Session{}, protocol.ErrNotFound
	}
	return session, nil
}

// sharedSession resolves the share token in the path and its expiry.
func (s *Server) sharedSession(r *http.Request) (protocol.Session, error) {
	token := r.PathValue("token")
	if token == "" {
		return protocol.Session{}, protocol.ErrNotFound
	}
	session, err := s.st.SessionByShareToken(r.Context(), token)
	if err != nil {
		return protocol.Session{}, err
	}
	private, err := s.st.DiscussionSession(r.Context(), session.ID)
	if err != nil {
		return protocol.Session{}, err
	}
	if private {
		return protocol.Session{}, protocol.ErrNotFound
	}
	return session, nil
}

// newSessionShareToken returns an unguessable link token (ss_ + 128 bits).
func newSessionShareToken() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// crypto/rand never fails on supported platforms; fail closed anyway.
		panic(fmt.Sprintf("session share token: %v", err))
	}
	return "ss_" + hex.EncodeToString(buf[:])
}
