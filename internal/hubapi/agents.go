package hubapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"zinta/internal/adapter"
	"zinta/internal/auth"
	"zinta/internal/protocol"
	"zinta/internal/store"
)

// maxBodyBytes caps every JSON request body (design §9.1).
const maxBodyBytes = 4 << 20

const maxAgentNameRunes = 64

// validateAgentName treats the name as a display name. It permits Unicode,
// spaces, punctuation, and mixed case; the only structural limits are a
// non-empty trimmed value and the database column width.
func validateAgentName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fmt.Errorf("%w: agent name is required", protocol.ErrBadRequest)
	}
	if utf8.RuneCountInString(name) > maxAgentNameRunes {
		return "", fmt.Errorf("%w: agent name exceeds %d characters", protocol.ErrBadRequest, maxAgentNameRunes)
	}
	return name, nil
}

// readJSON decodes a size-limited JSON body.
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return protocol.Error{Code: protocol.CodePayloadTooLarge, Message: "request body exceeds 4 MB"}
		}
		return fmt.Errorf("%w: invalid JSON body", protocol.ErrBadRequest)
	}
	return nil
}

// visible reports whether viewer may see the agent (design §7.1):
// public OR owner OR explicitly shared (design: user-sharing-design.md §3.1).
func (s *Server) visible(ctx context.Context, a protocol.Agent, viewer string) bool {
	if a.Visibility == protocol.VisibilityPublic || a.OwnerID == viewer {
		return true
	}
	ok, err := s.st.IsAgentSharedWith(ctx, a.ID, viewer)
	return err == nil && ok
}

// userOf returns the authenticated user (set by authUser).
func userOf(r *http.Request) protocol.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}

type createAgentRequest struct {
	Name        string               `json:"name"`
	Type        string               `json:"type"`
	Description string               `json:"description"`
	Visibility  string               `json:"visibility"`
	Conn        protocol.Conn        `json:"conn"`
	Policy      protocol.AgentPolicy `json:"policy"`
}

// handleCreateAgent implements POST /api/v1/agents (design §7.3).
func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req createAgentRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	name, err := validateAgentName(req.Name)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if len(req.Description) > 2048 {
		s.writeErr(w, r, fmt.Errorf("%w: description exceeds 2 KB", protocol.ErrBadRequest))
		return
	}
	if req.Visibility == "" {
		req.Visibility = protocol.VisibilityPrivate
	}
	if req.Visibility != protocol.VisibilityPrivate && req.Visibility != protocol.VisibilityPublic {
		s.writeErr(w, r, fmt.Errorf("%w: visibility must be private or public", protocol.ErrBadRequest))
		return
	}
	if err := req.Policy.Validate(); err != nil {
		s.writeErr(w, r, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err))
		return
	}
	if req.Conn.Mode == "" {
		req.Conn.Mode = protocol.ConnModeWS
	}
	switch req.Conn.Mode {
	case protocol.ConnModeWS:
		if req.Type == "" {
			s.writeErr(w, r, fmt.Errorf("%w: type is required", protocol.ErrBadRequest))
			return
		}
	case protocol.ConnModeHTTP:
		if req.Conn.Endpoint == "" {
			s.writeErr(w, r, fmt.Errorf("%w: conn.endpoint is required for http-direct", protocol.ErrBadRequest))
			return
		}
		// The endpoint doubles as the driver's baseUrl unless overridden.
		if req.Conn.Native == nil {
			req.Conn.Native = map[string]any{}
		}
		if _, ok := req.Conn.Native["baseUrl"]; !ok {
			req.Conn.Native["baseUrl"] = req.Conn.Endpoint
		}
		drv, err := adapter.Open(req.Type, adapter.Config{Raw: req.Conn.Native})
		if err != nil {
			s.writeErr(w, r, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err))
			return
		}
		if err := drv.Validate(adapter.Config{Raw: req.Conn.Native}); err != nil {
			s.writeErr(w, r, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err))
			return
		}
	default:
		s.writeErr(w, r, fmt.Errorf("%w: conn.mode must be ws-connector or http-direct", protocol.ErrBadRequest))
		return
	}

	n, err := s.st.CountAgentsByOwner(r.Context(), u.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if n >= s.maxAgentsPerUser {
		s.writeErr(w, r, fmt.Errorf("%w: agent quota (%d) reached", protocol.ErrQuotaExceeded, s.maxAgentsPerUser))
		return
	}

	now := protocol.Now()
	agent := protocol.Agent{
		ID:          protocol.NewID("ag"),
		Name:        name,
		OwnerID:     u.ID,
		OwnerName:   u.Name,
		Type:        req.Type,
		Description: req.Description,
		Visibility:  req.Visibility,
		Conn:        req.Conn,
		Policy:      req.Policy,
		Status:      protocol.StatusOffline,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.st.CreateAgent(r.Context(), agent); err != nil {
		// Re-check quota on conflict: a concurrent create may have exceeded the limit.
		if errors.Is(err, protocol.ErrConflict) {
			if cnt, cerr := s.st.CountAgentsByOwner(r.Context(), u.ID); cerr == nil && cnt >= s.maxAgentsPerUser {
				s.writeErr(w, r, fmt.Errorf("%w: agent quota (%d) reached", protocol.ErrQuotaExceeded, s.maxAgentsPerUser))
				return
			}
		}
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: now, UserID: u.ID, Action: protocol.AuditRegister, Target: agent.ID, IP: clientIP(r),
		Meta: map[string]any{"name": agent.Name, "type": agent.Type, "visibility": agent.Visibility},
	})
	writeJSON(w, http.StatusCreated, agent)
}

// handleListAgents implements GET /api/v1/agents (design §7.1, §7.1.1).
func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	q := r.URL.Query()
	f := store.AgentFilter{
		ViewerID: u.ID,
		Type:     q.Get("type"),
		Status:   q.Get("status"),
	}
	if owner := q.Get("owner"); owner != "" {
		if owner == "me" {
			f.OwnerID = u.ID
		} else if ou, err := s.st.UserByName(r.Context(), owner); err == nil {
			f.OwnerID = ou.ID
		} else if err != nil {
			// Unknown owner: an empty result beats an error for discover.
			writeJSON(w, http.StatusOK, protocol.Page[protocol.Agent]{Items: []protocol.Agent{}})
			return
		}
	}
	if lim := q.Get("limit"); lim != "" {
		f.Limit = atoiOr(lim, store.DefaultLimit)
	}
	f.Cursor = q.Get("cursor")

	page, err := s.st.ListAgents(r.Context(), f)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.decorateAgents(r, page.Items, u)
	writeJSON(w, http.StatusOK, page)
}

// decorateAgents fills owner names and strips owner-only fields for others.
func (s *Server) decorateAgents(r *http.Request, agents []protocol.Agent, viewer protocol.User) {
	// Collect unique owner IDs that need name resolution.
	needNames := map[string]bool{}
	for _, a := range agents {
		if a.OwnerID != viewer.ID && a.OwnerName == "" {
			needNames[a.OwnerID] = true
		}
	}
	names := map[string]string{}
	if len(needNames) > 0 {
		ids := make([]string, 0, len(needNames))
		for id := range needNames {
			ids = append(ids, id)
		}
		if users, err := s.st.UsersByIDs(r.Context(), ids); err == nil {
			for id, u := range users {
				names[id] = u.Name
			}
		}
	}
	for i := range agents {
		a := &agents[i]
		if a.OwnerID == viewer.ID {
			a.OwnerName = viewer.Name
		} else if name, ok := names[a.OwnerID]; ok {
			a.OwnerName = name
		}
		if a.OwnerID != viewer.ID {
			agents[i] = a.Sanitized()
		}
	}
}

// handleGetAgent implements GET /api/v1/agents/{id}.
func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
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
	list := []protocol.Agent{agent}
	s.decorateAgents(r, list, u)
	writeJSON(w, http.StatusOK, list[0])
}

type patchAgentRequest struct {
	Name        *string               `json:"name"`
	Description *string               `json:"description"`
	Visibility  *string               `json:"visibility"`
	Conn        *protocol.Conn        `json:"conn"`
	Policy      *protocol.AgentPolicy `json:"policy"`
}

// handlePatchAgent implements PATCH /api/v1/agents/{id} (owner only).
func (s *Server) handlePatchAgent(w http.ResponseWriter, r *http.Request) {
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
	var req patchAgentRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if req.Name != nil {
		name, err := validateAgentName(*req.Name)
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		agent.Name = name
	}
	if req.Description != nil {
		if len(*req.Description) > 2048 {
			s.writeErr(w, r, fmt.Errorf("%w: description exceeds 2 KB", protocol.ErrBadRequest))
			return
		}
		agent.Description = *req.Description
	}
	if req.Visibility != nil {
		if *req.Visibility != protocol.VisibilityPrivate && *req.Visibility != protocol.VisibilityPublic {
			s.writeErr(w, r, fmt.Errorf("%w: visibility must be private or public", protocol.ErrBadRequest))
			return
		}
		agent.Visibility = *req.Visibility
	}
	if req.Policy != nil {
		if err := req.Policy.Validate(); err != nil {
			s.writeErr(w, r, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err))
			return
		}
		agent.Policy = *req.Policy
	}
	if req.Conn != nil {
		if req.Conn.Mode != "" && req.Conn.Mode != agent.Conn.Mode {
			s.writeErr(w, r, fmt.Errorf("%w: conn.mode is immutable; re-register instead", protocol.ErrBadRequest))
			return
		}
		if req.Conn.Native != nil {
			agent.Conn.Native = req.Conn.Native
		}
		if req.Conn.Endpoint != "" {
			agent.Conn.Endpoint = req.Conn.Endpoint
		}
	}
	agent.UpdatedAt = protocol.Now()
	if err := s.st.UpdateAgent(r.Context(), agent); err != nil {
		s.writeErr(w, r, err)
		return
	}
	list := []protocol.Agent{agent}
	s.decorateAgents(r, list, u)
	writeJSON(w, http.StatusOK, list[0])
}

// handleDeleteAgent implements DELETE /api/v1/agents/{id} (design §7.1).
func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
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
	active, err := s.st.CountActiveSessionsByAgent(r.Context(), agent.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	if active > 0 && !force {
		s.writeErr(w, r, fmt.Errorf("%w: %d active session(s); use ?force=1 to cascade", protocol.ErrConflict, active))
		return
	}
	if err := s.st.DeleteAgent(r.Context(), agent.ID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditUnregister, Target: agent.ID, IP: clientIP(r),
		Meta: map[string]any{"name": agent.Name, "force": force},
	})
	w.WriteHeader(http.StatusNoContent)
}

// handleCheckAgent implements POST /api/v1/agents/{id}/check (owner only).
func (s *Server) handleCheckAgent(w http.ResponseWriter, r *http.Request) {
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

	ok, detail := s.liveCheck(r, agent)
	check := &protocol.LastCheck{At: protocol.Now(), OK: ok, Detail: detail}
	agent.LastCheck = check
	agent.UpdatedAt = check.At
	if err := s.st.UpdateAgent(r.Context(), agent); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, check)
}

// liveCheck probes the agent depending on its connection mode.
func (s *Server) liveCheck(r *http.Request, agent protocol.Agent) (bool, string) {
	if agent.Conn.Mode == protocol.ConnModeHTTP {
		drv, err := adapter.Open(agent.Type, adapter.Config{Raw: agent.Conn.Native})
		if err != nil {
			return false, err.Error()
		}
		info, err := drv.Detect(r.Context(), adapter.Config{Raw: agent.Conn.Native})
		if err != nil {
			return false, err.Error()
		}
		return true, info.Detail
	}
	return s.hub.Check(r.Context(), agent)
}

// atoiOr parses s using strconv.Atoi, falling back to def.
func atoiOr(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 1_000_000 {
		return def
	}
	return n
}
