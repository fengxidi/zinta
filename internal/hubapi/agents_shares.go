package hubapi

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"

	"agentregistry/internal/protocol"
)

// Agent sharing endpoints (design: user-sharing-design.md §3.3). All are
// owner-only: sharing is an ownership action, never delegated to admins.

// handleListShares implements GET /api/v1/agents/{id}/shares.
func (s *Server) handleListShares(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	agent, err := s.st.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if agent.OwnerID != u.ID {
		s.writeErr(w, r, protocol.ErrForbidden)
		return
	}
	if agent.Visibility == "public" {
		s.writeErr(w, r, fmt.Errorf("%w: public agents do not use sharing", protocol.ErrBadRequest))
		return
	}
	shares, err := s.st.ListAgentShares(r.Context(), agent.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": shares})
}

// handleAddShare implements PUT /api/v1/agents/{id}/shares/{username}.
func (s *Server) handleAddShare(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	agent, err := s.st.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if agent.OwnerID != u.ID {
		s.writeErr(w, r, protocol.ErrForbidden)
		return
	}
	if agent.Visibility == "public" {
		s.writeErr(w, r, fmt.Errorf("%w: public agents do not use sharing", protocol.ErrBadRequest))
		return
	}
	target, err := s.st.UserByName(r.Context(), r.PathValue("username"))
	if err != nil {
		s.writeErr(w, r, fmt.Errorf("%w: user %q", protocol.ErrNotFound, r.PathValue("username")))
		return
	}
	if target.ID == u.ID {
		s.writeErr(w, r, fmt.Errorf("%w: cannot share an agent with its owner", protocol.ErrBadRequest))
		return
	}
	if err := s.st.AddAgentShare(r.Context(), agent.ID, target.ID, protocol.Now()); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditShareAdded, Target: agent.ID, IP: clientIP(r),
		Meta: map[string]any{"agent": agent.Name, "sharedWith": target.Name},
	})
	s.respondShares(w, r, agent.ID)
}

// handleRemoveShare implements DELETE /api/v1/agents/{id}/shares/{username}.
func (s *Server) handleRemoveShare(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	agent, err := s.st.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if agent.OwnerID != u.ID {
		s.writeErr(w, r, protocol.ErrForbidden)
		return
	}
	target, err := s.st.UserByName(r.Context(), r.PathValue("username"))
	if err != nil {
		s.writeErr(w, r, fmt.Errorf("%w: user %q", protocol.ErrNotFound, r.PathValue("username")))
		return
	}
	if err := s.st.RemoveAgentShare(r.Context(), agent.ID, target.ID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditShareRemoved, Target: agent.ID, IP: clientIP(r),
		Meta: map[string]any{"agent": agent.Name, "removedUser": target.Name},
	})
	s.respondShares(w, r, agent.ID)
}

// respondShares writes the updated share list (both mutations return it, so
// the panel can refresh without a second round-trip).
func (s *Server) respondShares(w http.ResponseWriter, r *http.Request, agentID string) {
	shares, err := s.st.ListAgentShares(r.Context(), agentID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": shares})
}

// handleGenerateShareLink implements PUT /api/v1/agents/{id}/share-link.
// Generates (or regenerates) a unique invite token for the agent.
func (s *Server) handleGenerateShareLink(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	agent, err := s.st.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if agent.OwnerID != u.ID {
		s.writeErr(w, r, protocol.ErrForbidden)
		return
	}
	if agent.Visibility == "public" {
		s.writeErr(w, r, fmt.Errorf("%w: public agents do not use sharing", protocol.ErrBadRequest))
		return
	}
	token := generateShareToken()
	agent.ShareToken = token
	if err := s.st.UpdateAgent(r.Context(), agent); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditShareAdded, Target: agent.ID, IP: clientIP(r),
		Meta: map[string]any{"agent": agent.Name, "action": "generate-link"},
	})
	writeJSON(w, http.StatusOK, map[string]any{"shareToken": token})
}

// handleDeleteShareLink implements DELETE /api/v1/agents/{id}/share-link.
func (s *Server) handleDeleteShareLink(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	agent, err := s.st.AgentByID(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if agent.OwnerID != u.ID {
		s.writeErr(w, r, protocol.ErrForbidden)
		return
	}
	agent.ShareToken = ""
	if err := s.st.UpdateAgent(r.Context(), agent); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shareToken": ""})
}

// handleAcceptShare implements POST /api/v1/shares/{token}/accept.
// Any authenticated user can call this to gain access to the agent.
func (s *Server) handleAcceptShare(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	token := r.PathValue("token")
	agent, err := s.st.AgentByShareToken(r.Context(), token)
	if err != nil {
		s.writeErr(w, r, fmt.Errorf("%w: invalid or expired share link", protocol.ErrNotFound))
		return
	}
	if agent.OwnerID == u.ID {
		s.writeErr(w, r, fmt.Errorf("%w: you are the owner of this agent", protocol.ErrBadRequest))
		return
	}
	if err := s.st.AddAgentShare(r.Context(), agent.ID, u.ID, protocol.Now()); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditShareAdded, Target: agent.ID, IP: clientIP(r),
		Meta: map[string]any{"agent": agent.Name, "action": "accept-link"},
	})
	writeJSON(w, http.StatusOK, map[string]any{"agentId": agent.ID, "agentName": agent.Name})
}

func generateShareToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("hubapi: crypto/rand: %v", err))
	}
	return "sh_" + hex.EncodeToString(b)
}
