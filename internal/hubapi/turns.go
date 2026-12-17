package hubapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// Replay limits for GET /api/v1/turns/{id}/events.
const (
	defaultTurnEventsLimit = 5000
	maxTurnEventsLimit     = 20000
)

// ownTurn loads a turn and its session, returning ErrNotFound unless the
// session belongs to the caller.
func (s *Server) ownTurn(ctx context.Context, userID, turnID string) (protocol.Turn, protocol.Session, error) {
	turn, err := s.st.TurnByID(ctx, turnID)
	if err != nil {
		return protocol.Turn{}, protocol.Session{}, err
	}
	session, err := s.st.SessionByID(ctx, turn.SessionID)
	if err != nil {
		return protocol.Turn{}, protocol.Session{}, err
	}
	if session.UserID != userID {
		return protocol.Turn{}, protocol.Session{}, fmt.Errorf("%w: turn %q", protocol.ErrNotFound, turnID)
	}
	return turn, session, nil
}

// handleGetTurn implements GET /api/v1/turns/{id}.
func (s *Server) handleGetTurn(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	turn, _, err := s.ownTurn(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, turn)
}

// handleSessionTurns implements GET /api/v1/sessions/{id}/turns.
func (s *Server) handleSessionTurns(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	session, err := s.st.SessionByID(r.Context(), r.PathValue("id"))
	if err != nil || session.UserID != u.ID {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	page, err := s.st.ListTurns(r.Context(), session.ID,
		queryLimit(r, store.DefaultLimit, store.MaxLimit), r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleCancelTurn implements POST /api/v1/turns/{id}/cancel (design §7.1.5).
func (s *Server) handleCancelTurn(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	turnID := r.PathValue("id")
	if err := s.chat.Cancel(r.Context(), u.ID, turnID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"turnId": turnID, "status": "canceling"})
}

type approvalDecisionRequest struct {
	Decision protocol.ApprovalDecision `json:"decision"`
	Scope    string                    `json:"scope,omitempty"`
}

// handleDecideApproval implements
// POST /api/v1/turns/{id}/approvals/{approvalId}. The decision is forwarded
// through the runner channel; the adapter stays blocked until the native agent
// acknowledges it.
func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	turnID := r.PathValue("id")
	approvalID := r.PathValue("approvalId")
	var req approvalDecisionRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if !req.Decision.Valid() {
		s.writeErr(w, r, fmt.Errorf("%w: decision must be accept, acceptForSession, decline, or cancel", protocol.ErrBadRequest))
		return
	}
	switch req.Decision {
	case protocol.ApprovalAccept:
		if req.Scope == "" {
			req.Scope = "once"
		}
		if req.Scope != "once" && req.Scope != "session" {
			s.writeErr(w, r, fmt.Errorf("%w: scope must be once or session", protocol.ErrBadRequest))
			return
		}
	case protocol.ApprovalAcceptForSession:
		req.Scope = "session"
	default:
		req.Scope = ""
	}
	if err := s.chat.DecideApproval(r.Context(), u.ID, turnID, approvalID, req.Decision, req.Scope); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{
		"turnId": turnID, "approvalId": approvalID, "status": "delivered",
	})
}

// handleTurnEvents implements GET /api/v1/turns/{id}/events?after=&limit=.
//
// A running turn is served from the live in-memory log (so a client that lost
// its first connection can re-attach), a finished one from the persisted
// turn_events rows. The response is NDJSON: the replayed events followed by
// one end frame. When len(events) == limit more events may exist; clients
// continue from after=<last seq> (design §7.1.4).
func (s *Server) handleTurnEvents(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	turnID := r.PathValue("id")
	turn, session, err := s.ownTurn(r.Context(), u.ID, turnID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	after := queryAfter(r)
	limit := queryLimit(r, defaultTurnEventsLimit, maxTurnEventsLimit)

	if stream, ok := s.chat.Attach(turnID); ok {
		s.writeTurnStream(w, r, stream, after)
		return
	}

	events, err := s.st.ListTurnEvents(r.Context(), turnID, after, limit)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("X-Accel-Buffering", "no")
	h.Set("X-Turn-Id", turn.ID)
	h.Set("X-Session-Id", turn.SessionID)
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	for _, ev := range events {
		if err := enc.Encode(ev.Event()); err != nil {
			return
		}
	}
	if len(events) < limit {
		status, msg := turn.Status, turn.Error
		switch status {
		case protocol.TurnDone, protocol.TurnError, protocol.TurnCanceled, protocol.TurnTimeout:
		default:
			// No live stream and no terminal state: the turn died with a
			// previous hub process.
			status, msg = protocol.EndError, "turn is no longer running"
		}
		_ = enc.Encode(protocol.NewEndFrame(turn.ID, session.ID, status, msg))
	}
}

// queryLimit parses ?limit= clamped to [1, max], falling back to def.
func queryLimit(r *http.Request, def, max int) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

// queryAfter parses ?after= as a non-negative event cursor.
func queryAfter(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("after"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}
