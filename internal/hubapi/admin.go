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
	_ = s.st.AppendAudit(r.Context(), protocol.AuditEntry{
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
	_ = s.st.AppendAudit(r.Context(), protocol.AuditEntry{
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
