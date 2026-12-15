package hubapi

import (
	"fmt"
	"net/http"

	"agentregistry/internal/auth"
	"agentregistry/internal/protocol"
)

type createKeyRequest struct {
	Name  string `json:"name"`
	Scope string `json:"scope,omitempty"` // "user" (default) or "runner"
	// Scopes narrows the MCP tool surface of a user key (design §8.1).
	// Empty keeps full access.
	Scopes []string `json:"scopes,omitempty"`
}

type createKeyResponse struct {
	Key   protocol.APIKey `json:"key"`
	Token string          `json:"token"` // plaintext, shown exactly once
}

// normalizeScopes validates and de-duplicates requested MCP tool scopes.
// Runner keys never accept MCP tool scopes.
func normalizeScopes(scopes []string, scope string) ([]string, error) {
	if len(scopes) == 0 {
		return nil, nil
	}
	if scope != protocol.ScopeUser {
		return nil, fmt.Errorf("%w: runner keys cannot carry MCP tool scopes", protocol.ErrBadRequest)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if !protocol.ValidMCPToolScope(s) {
			return nil, fmt.Errorf("%w: unknown scope %q (allowed: mcp:read, mcp:chat)", protocol.ErrBadRequest, s)
		}
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out, nil
}

// handleCreateKey implements POST /api/v1/api-keys (self-service).
func (s *Server) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if u.ID == "u-admin" {
		s.writeErr(w, r, fmt.Errorf("%w: the admin token cannot mint API keys; create a user first", protocol.ErrBadRequest))
		return
	}
	var req createKeyRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if req.Name == "" || len(req.Name) > 64 {
		s.writeErr(w, r, fmt.Errorf("%w: key name is required (max 64 bytes)", protocol.ErrBadRequest))
		return
	}
	scope := protocol.ScopeUser
	if req.Scope == protocol.ScopeRunner {
		scope = protocol.ScopeRunner
	}
	scopes, err := normalizeScopes(req.Scopes, scope)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	plain, hash := auth.NewToken()
	key := protocol.APIKey{
		ID:        protocol.NewID("k"),
		UserID:    u.ID,
		Name:      req.Name,
		TokenHash: hash,
		Scope:     scope,
		Scopes:    scopes,
		CreatedAt: protocol.Now(),
	}
	if err := s.st.CreateAPIKey(r.Context(), key); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditKeyCreated, Target: key.ID,
		IP: clientIP(r), Meta: map[string]any{"name": key.Name, "scopes": scopes},
	})
	writeJSON(w, http.StatusCreated, createKeyResponse{Key: key, Token: plain})
}

// handleListKeys implements GET /api/v1/api-keys.
func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	keys, err := s.st.ListAPIKeys(r.Context(), u.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.Page[protocol.APIKey]{Items: keys})
}

// handleDeleteKey implements DELETE /api/v1/api-keys/{id}.
func (s *Server) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id := r.PathValue("id")
	if err := s.st.DeleteAPIKey(r.Context(), id, u.ID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditKeyDeleted, Target: id, IP: clientIP(r),
	})
	w.WriteHeader(http.StatusNoContent)
}
