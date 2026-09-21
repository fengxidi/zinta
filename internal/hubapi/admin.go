package hubapi

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"agentregistry/internal/auth"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// ---- admin endpoints (admin-token only) ----

type adminUserRequest struct {
	Name string `json:"name"`
}

type adminUserResponse struct {
	User  protocol.User `json:"user"`
	Token string        `json:"token"` // plaintext, shown exactly once
}

// handleAdminCreateUser implements POST /api/v1/admin/users (design §9.3).
func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req adminUserRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 64 {
		s.writeErr(w, r, fmt.Errorf("%w: user name is required (max 64 bytes)", protocol.ErrBadRequest))
		return
	}
	user := protocol.User{
		ID:        protocol.NewID("u"),
		Name:      req.Name,
		CreatedAt: protocol.Now(),
	}
	if err := s.st.CreateUser(r.Context(), user); err != nil {
		s.writeErr(w, r, err)
		return
	}
	plain, hash := auth.NewToken()
	key := protocol.APIKey{
		ID:        protocol.NewID("k"),
		UserID:    user.ID,
		Name:      "default",
		TokenHash: hash,
		Scope:     protocol.ScopeUser,
		CreatedAt: protocol.Now(),
	}
	if err := s.st.CreateAPIKey(r.Context(), key); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: "u-admin", Action: protocol.AuditKeyCreated, Target: key.ID,
		Meta: map[string]any{"user": user.Name},
	})
	writeJSON(w, http.StatusCreated, adminUserResponse{User: user, Token: plain})
}

type adminRunnerKeyRequest struct {
	User   string `json:"user,omitempty"`   // by name
	UserID string `json:"userId,omitempty"` // or by id
}

// handleAdminCreateRunnerKey implements POST /api/v1/admin/runner-keys (design §4).
func (s *Server) handleAdminCreateRunnerKey(w http.ResponseWriter, r *http.Request) {
	var req adminRunnerKeyRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	var (
		user protocol.User
		err  error
	)
	switch {
	case req.UserID != "":
		user, err = s.st.UserByID(r.Context(), req.UserID)
	case req.User != "":
		user, err = s.st.UserByName(r.Context(), req.User)
	default:
		s.writeErr(w, r, fmt.Errorf("%w: user or userId is required", protocol.ErrBadRequest))
		return
	}
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	plain, hash := auth.NewRunnerToken()
	key := protocol.APIKey{
		ID:        protocol.NewID("k"),
		UserID:    user.ID,
		Name:      "runner",
		TokenHash: hash,
		Scope:     protocol.ScopeRunner,
		CreatedAt: protocol.Now(),
	}
	if err := s.st.CreateAPIKey(r.Context(), key); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: "u-admin", Action: protocol.AuditKeyCreated, Target: key.ID,
		Meta: map[string]any{"user": user.Name, "scope": protocol.ScopeRunner},
	})
	writeJSON(w, http.StatusCreated, createKeyResponse{Key: key, Token: plain})
}

// handleAdminRunners implements GET /api/v1/admin/runners (design §7.2.4).
func (s *Server) handleAdminRunners(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"runners": s.hub.Metrics()})
}

// HubMetrics is the aggregated hub view (design §15.2).
type HubMetrics struct {
	UptimeSeconds  int64     `json:"uptimeSeconds"`
	RunnersOnline  int       `json:"runnersOnline"`
	AgentsOnline   int       `json:"agentsOnline"`
	TurnsTotal     int64     `json:"turnsTotal"`
	TurnsFailed    int64     `json:"turnsFailed"`
	TurnsActive    int64     `json:"turnsActive"`
	ActiveSessions int64     `json:"activeSessions"`
	LastErrorAt    time.Time `json:"-"`
}

// handleAdminMetrics implements GET /api/v1/admin/metrics.
func (s *Server) handleAdminMetrics(w http.ResponseWriter, r *http.Request) {
	m := HubMetrics{
		UptimeSeconds: int64(time.Since(s.startedAt).Seconds()),
		RunnersOnline: len(s.hub.Metrics()),
		TurnsTotal:    s.turnsTotal.Load(),
		TurnsFailed:   s.turnsFailed.Load(),
		TurnsActive:   s.turnsActive.Load(),
	}
	page, err := s.st.ListAgents(r.Context(), store.AgentFilter{
		ViewerID: "", Status: protocol.StatusOnline, Limit: store.MaxLimit,
	})
	if err == nil {
		m.AgentsOnline = len(page.Items)
	}
	// Use CountAgentsByStatus for accurate count when available.
	if n, err := s.st.CountAgentsByStatus(r.Context(), protocol.StatusOnline); err == nil {
		m.AgentsOnline = n
	}
	writeJSON(w, http.StatusOK, m)
}

// handleAdminAudit implements GET /api/v1/admin/audit (design §15.3).
func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := store.DefaultLimit
	if q.Get("limit") != "" {
		limit = atoiOr(q.Get("limit"), store.DefaultLimit)
	}
	page, err := s.st.ListAudit(r.Context(), limit, q.Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// ---- runner-key endpoints ----

// handleRunnerAgents implements GET /api/v1/runner/agents: the runner's own
// claim set with full connection config (design §7.3). Runner keys only ever
// see their owner's records.
func (s *Server) handleRunnerAgents(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFrom(r.Context())
	if !ok {
		s.writeErr(w, r, protocol.ErrUnauthorized)
		return
	}
	agents, err := s.st.ListOwnAgents(r.Context(), u.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.RunnerClaims{Agents: agents})
}

// ---- user management (design: user-sharing-design.md §2) ----

// handleAdminListUsers implements GET /api/v1/admin/users.
func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := store.DefaultLimit
	if q.Get("limit") != "" {
		limit = atoiOr(q.Get("limit"), store.DefaultLimit)
	}
	page, err := s.st.ListUsers(r.Context(), limit, q.Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	views := make([]protocol.AdminUserView, 0, len(page.Items))
	if len(page.Items) > 0 {
		ownerIDs := make([]string, len(page.Items))
		for i, u := range page.Items {
			ownerIDs[i] = u.ID
		}
		agentCounts, err := s.st.BatchCountAgentsByOwner(r.Context(), ownerIDs)
		if err != nil {
			s.log.Warn("batch count agents failed", "err", err)
			agentCounts = map[string]int{}
		}
		keyCounts, err := s.st.BatchCountAPIKeysByUser(r.Context(), ownerIDs)
		if err != nil {
			s.log.Warn("batch count keys failed", "err", err)
			keyCounts = map[string]int{}
		}
		for _, u := range page.Items {
			views = append(views, protocol.AdminUserView{
				User:       u,
				AgentCount: agentCounts[u.ID],
				KeyCount:   keyCounts[u.ID],
			})
		}
	}
	writeJSON(w, http.StatusOK, protocol.Page[protocol.AdminUserView]{Items: views, NextCursor: page.NextCursor})
}

// handleAdminUpdateUser implements PATCH /api/v1/admin/users/{id}: enable or
// disable an account. Disabling revokes authentication immediately; the
// account's agents keep serving (design: user-sharing-design.md §2.2).
func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disabled *bool `json:"disabled"`
	}
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if req.Disabled == nil {
		s.writeErr(w, r, fmt.Errorf("%w: disabled is required", protocol.ErrBadRequest))
		return
	}
	id := r.PathValue("id")
	if err := s.st.SetUserDisabled(r.Context(), id, *req.Disabled); err != nil {
		s.writeErr(w, r, err)
		return
	}
	user, err := s.st.UserByID(r.Context(), id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: "u-admin", Action: protocol.AuditUserDisabled, Target: id,
		Meta: map[string]any{"user": user.Name, "disabled": *req.Disabled},
	})
	writeJSON(w, http.StatusOK, user)
}

// handleAdminDeleteUser implements DELETE /api/v1/admin/users/{id}. Accounts
// owning agents need ?force=1: the delete then cascades to keys, agents,
// shares and sessions (all FKs are ON DELETE CASCADE).
func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	user, err := s.st.UserByID(r.Context(), id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	owned, err := s.st.CountAgentsByOwner(r.Context(), id)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	if owned > 0 && !force {
		s.writeErr(w, r, fmt.Errorf("%w: user owns %d agent(s); use ?force=1 to cascade", protocol.ErrConflict, owned))
		return
	}
	if err := s.st.DeleteUser(r.Context(), id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: "u-admin", Action: protocol.AuditUserDeleted, Target: id,
		Meta: map[string]any{"user": user.Name, "agents": owned, "force": force},
	})
	w.WriteHeader(http.StatusNoContent)
}

// ---- credential overview (design: user-sharing-design.md §2.4) ----

// handleAdminListKeys implements GET /api/v1/admin/api-keys. It returns key
// metadata only — tokens are structurally absent (store keeps hashes, the
// APIKey DTO never serializes TokenHash).
func (s *Server) handleAdminListKeys(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := store.DefaultLimit
	if q.Get("limit") != "" {
		limit = atoiOr(q.Get("limit"), store.DefaultLimit)
	}
	var userID string
	if name := q.Get("user"); name != "" {
		u, err := s.st.UserByName(r.Context(), name)
		if err != nil {
			s.writeErr(w, r, fmt.Errorf("%w: user %q", protocol.ErrNotFound, name))
			return
		}
		userID = u.ID
	}
	page, err := s.st.ListAllAPIKeys(r.Context(), userID, limit, q.Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleAdminDeleteKey implements DELETE /api/v1/admin/api-keys/{id}: revoke
// any key regardless of owner (credential hygiene).
func (s *Server) handleAdminDeleteKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.st.DeleteAnyAPIKey(r.Context(), id); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: "u-admin", Action: protocol.AuditKeyDeleted, Target: id,
		Meta: map[string]any{"by": "admin"},
	})
	w.WriteHeader(http.StatusNoContent)
}
