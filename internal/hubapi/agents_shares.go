package hubapi

import (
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
	_ = s.st.AppendAudit(r.Context(), protocol.AuditEntry{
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
	_ = s.st.AppendAudit(r.Context(), protocol.AuditEntry{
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
