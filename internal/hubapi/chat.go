package hubapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"agentregistry/internal/auth"
	"agentregistry/internal/chatrunner"
	"agentregistry/internal/protocol"
)

// maxPromptBytes caps one prompt (design §9.1).
const maxPromptBytes = 1 << 20

type messageRequest struct {
	Prompt      string                `json:"prompt"`
	SessionID   string                `json:"sessionId,omitempty"`
	Attachments []protocol.Attachment `json:"attachments,omitempty"`
}

const maxAttachments = 12

// validatePrompt enforces the §9.1 rules.
func validatePrompt(p string) error {
	return validatePromptText(p, true)
}

func validatePromptText(p string, required bool) error {
	if required && strings.TrimSpace(p) == "" {
		return fmt.Errorf("%w: prompt is required", protocol.ErrBadRequest)
	}
	if len(p) > maxPromptBytes {
		return fmt.Errorf("%w: prompt exceeds 1 MB", protocol.ErrBadRequest)
	}
	if !utf8.ValidString(p) {
		return fmt.Errorf("%w: prompt is not valid UTF-8", protocol.ErrBadRequest)
	}
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("%w: prompt contains NUL bytes", protocol.ErrBadRequest)
	}
	return nil
}

func validateMessage(prompt string, attachments []protocol.Attachment) error {
	if err := validatePromptText(prompt, len(attachments) == 0); err != nil {
		return err
	}
	if len(attachments) > maxAttachments {
		return fmt.Errorf("%w: at most %d attachments are allowed", protocol.ErrBadRequest, maxAttachments)
	}
	for i, attachment := range attachments {
		name := strings.TrimSpace(attachment.Name)
		path := strings.TrimSpace(attachment.Path)
		if path == "" {
			return fmt.Errorf("%w: attachment %d path is required", protocol.ErrBadRequest, i+1)
		}
		if len(name) > 255 || len(path) > 4096 || len(attachment.MimeType) > 128 {
			return fmt.Errorf("%w: attachment %d metadata is too long", protocol.ErrBadRequest, i+1)
		}
		if strings.ContainsRune(name, 0) || strings.ContainsRune(path, 0) || strings.ContainsRune(attachment.MimeType, 0) {
			return fmt.Errorf("%w: attachment %d contains NUL bytes", protocol.ErrBadRequest, i+1)
		}
		if attachment.Kind != "" && attachment.Kind != "image" && attachment.Kind != "file" {
			return fmt.Errorf("%w: attachment %d kind must be image or file", protocol.ErrBadRequest, i+1)
		}
		if attachment.Size < 0 {
			return fmt.Errorf("%w: attachment %d size is invalid", protocol.ErrBadRequest, i+1)
		}
	}
	return nil
}

// requestMCPBinding returns a copy of the request-scoped MCP binding. The
// binding carries the current user's bearer token and must never be persisted.
func requestMCPBinding(r *http.Request) *protocol.MCPBinding {
	binding, ok := auth.MCPBindingFrom(r.Context())
	if !ok || binding.URL == "" {
		return nil
	}
	copy := binding
	return &copy
}

// requireReachable makes sure a ws-connector agent has a live runner.
func (s *Server) requireReachable(agent protocol.Agent) error {
	if agent.Status == protocol.StatusDisabled {
		return fmt.Errorf("%w: agent is disabled", protocol.ErrOffline)
	}
	if agent.Conn.Mode == protocol.ConnModeWS && !s.hub.Online(agent.ID) {
		return fmt.Errorf("%w: agent %q has no runner connection", protocol.ErrOffline, agent.Name)
	}
	return nil
}

// handleAgentMessages implements POST /api/v1/agents/{id}/messages.
func (s *Server) handleAgentMessages(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	agent, err := s.st.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if !s.visible(r.Context(), agent, u.ID) {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	var req messageRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := validateMessage(req.Prompt, req.Attachments); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.requireReachable(agent); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if s.rateLimitTurn(w, r, u.ID) {
		return
	}
	s.startTurn(w, r, chatrunner.Request{
		User: u, Agent: agent, Prompt: req.Prompt, Attachments: req.Attachments, SessionID: req.SessionID, IP: clientIP(r),
		MCP: requestMCPBinding(r),
	})
}

// handleSessionMessages implements POST /api/v1/sessions/{id}/messages.
func (s *Server) handleSessionMessages(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	session, err := s.st.SessionByID(r.Context(), r.PathValue("id"))
	if err != nil || session.UserID != u.ID {
		s.writeErr(w, r, protocol.ErrNotFound)
		return
	}
	if session.Status != protocol.SessionActive {
		s.writeErr(w, r, fmt.Errorf("%w: session %q", protocol.ErrSessionClosed, session.ID))
		return
	}
	agent, err := s.st.AgentByID(r.Context(), session.AgentID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	// "Shared" agents must stay visible for the session to continue; a revoked
	// share makes further turns fail immediately (design: user-sharing-design.md §3.4).
	if !s.visible(r.Context(), agent, u.ID) {
		s.writeErr(w, r, protocol.ErrForbidden)
		return
	}
	var req messageRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := validateMessage(req.Prompt, req.Attachments); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.requireReachable(agent); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if s.rateLimitTurn(w, r, u.ID) {
		return
	}
	s.startTurn(w, r, chatrunner.Request{
		User: u, Agent: agent, Prompt: req.Prompt, Attachments: req.Attachments, SessionID: session.ID, IP: clientIP(r),
		MCP: requestMCPBinding(r),
	})
}

// maxIdempotencyKeyLen bounds the Idempotency-Key header (design §7.1.6).
const maxIdempotencyKeyLen = 128

// startTurn starts a turn and mirrors it. A repeated Idempotency-Key replays
// the turn the first request started (X-Idempotent-Replay: true) instead of
// starting another one (design §7.1.6).
func (s *Server) startTurn(w http.ResponseWriter, r *http.Request, req chatrunner.Request) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if len(key) > maxIdempotencyKeyLen {
		s.writeErr(w, r, fmt.Errorf("%w: Idempotency-Key exceeds %d bytes", protocol.ErrBadRequest, maxIdempotencyKeyLen))
		return
	}
	req.IdempotencyKey = key
	stream, replayed, err := s.chat.Start(r.Context(), req)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("X-Idempotent-Replay", "true")
	}
	s.writeTurnStream(w, r, stream, 0)
}

// writeTurnStream relays events as NDJSON from seq after and terminates with
// exactly one end frame (design §7.1.3). A client disconnect only stops this
// mirror: the turn keeps running durably and can be replayed from
// GET /api/v1/turns/{id}/events.
func (s *Server) writeTurnStream(w http.ResponseWriter, r *http.Request, stream *chatrunner.Stream, after int) {
	s.turnsTotal.Add(1)
	s.turnsActive.Add(1)
	defer s.turnsActive.Add(-1)

	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("X-Accel-Buffering", "no")
	h.Set("X-Turn-Id", stream.TurnID)
	h.Set("X-Session-Id", stream.SessionID)
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	flush := func() {
		if flusher != nil {
			flusher.Flush()
		}
	}
	flush()

	for {
		ev, ok, err := stream.Recv(r.Context(), after)
		if err != nil {
			// The caller is gone; the turn survives (design §7.1.4).
			return
		}
		if !ok {
			break
		}
		if err := enc.Encode(ev); err != nil {
			return
		}
		after++
		flush()
	}

	state := stream.Wait()
	if state.Status == protocol.EndError || state.Status == protocol.EndTimeout {
		s.turnsFailed.Add(1)
	}
	_ = enc.Encode(protocol.NewEndFrame(stream.TurnID, stream.SessionID, state.Status, state.Error))
	flush()
}
