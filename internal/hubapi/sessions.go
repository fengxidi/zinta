package hubapi

import (
	"fmt"
	"net/http"

	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

type createSessionRequest struct {
	AgentID         string `json:"agentId"`
	NativeSessionID string `json:"nativeSessionId,omitempty"`
	Title           string `json:"title,omitempty"`
	NativeHistory   bool   `json:"nativeHistory,omitempty"`
}

// handleCreateSession implements POST /api/v1/sessions.
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req createSessionRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if req.AgentID == "" {
		s.writeErr(w, r, fmt.Errorf("%w: agentId is required", protocol.ErrBadRequest))
		return
	}
	agent, err := s.st.AgentByID(r.Context(), req.AgentID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if !s.visible(r.Context(), agent, u.ID) {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	now := protocol.Now()
	session := protocol.Session{
		ID:              protocol.NewID("cs"),
		AgentID:         agent.ID,
		UserID:          u.ID,
		NativeSessionID: req.NativeSessionID,
		NativeHistory:   req.NativeHistory,
		Title:           req.Title,
		Status:          protocol.SessionActive,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.st.CreateSession(r.Context(), session); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, session)
}

// handleListSessions implements GET /api/v1/sessions.
func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	q := r.URL.Query()
	limit := store.DefaultLimit
	if q.Get("limit") != "" {
		limit = atoiOr(q.Get("limit"), store.DefaultLimit)
	}
	page, err := s.st.ListSessions(r.Context(), u.ID, q.Get("agent"), limit, q.Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleGetSession implements GET /api/v1/sessions/{id}.
func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	session, err := s.st.SessionByID(r.Context(), r.PathValue("id"))
	if err != nil || session.UserID != u.ID {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, session)
}

// handleCloseSession implements POST /api/v1/sessions/{id}/close. Closing is
// the pause semantic: the session stays listed (with status "closed"), keeps
// its transcript and refuses further turns.
func (s *Server) handleCloseSession(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	session, err := s.st.SessionByID(r.Context(), r.PathValue("id"))
	if err != nil || session.UserID != u.ID {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	if err := s.st.CloseSession(r.Context(), session.ID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	session.Status = protocol.SessionClosed
	writeJSON(w, http.StatusOK, session)
}

// handleDeleteSession implements DELETE /api/v1/sessions/{id}: the destructive
// counterpart of close. It refuses to delete while a turn is running so the
// transcript cannot disappear mid-write (design §7.1.6).
func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	session, err := s.st.SessionByID(r.Context(), r.PathValue("id"))
	if err != nil || session.UserID != u.ID {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	if s.chat.Busy(session.ID) {
		s.writeErr(w, r, fmt.Errorf("%w: session has a running turn; stop it first", protocol.ErrBusy))
		return
	}
	if err := s.st.DeleteSession(r.Context(), session.ID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditSessionDeleted,
		Target: session.ID, IP: clientIP(r),
		Meta: map[string]any{"agent": session.AgentID},
	})
	w.WriteHeader(http.StatusNoContent)
}
