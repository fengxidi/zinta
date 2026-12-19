package hubapi

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

func groupError(code, message string) error { return protocol.Error{Code: code, Message: message} }

// validateDiscussionAgent reloads authorization and availability for every dispatch.
// Pure text discussions additionally require a verified tool/MCP isolation mode;
// tool-enabled discussions use the normal private-chat execution path instead.
func (s *Server) validateDiscussionAgent(ctx context.Context, userID string, agent protocol.Agent, allowTools bool) error {
	u, err := s.st.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.IsDisabled {
		return protocol.ErrForbidden
	}
	a, err := s.st.AgentByID(ctx, agent.ID)
	if err != nil {
		return err
	}
	if !s.visible(ctx, a, userID) {
		return protocol.ErrNotFound
	}
	if a.Status != protocol.StatusOnline {
		return groupError(protocol.CodeAgentOffline, "discussion member is offline")
	}
	if a.Conn.Mode == protocol.ConnModeWS && s.hub == nil {
		return groupError(protocol.CodeAgentOffline, "discussion member has no runner connection")
	}
	if err := s.requireReachable(a); err != nil {
		return err
	}
	if allowTools {
		if a.Conn.Mode == protocol.ConnModeHTTP && !adapter.Known(a.Type) {
			return groupError(protocol.CodeBadRequest, "agent type is not registered on this Hub")
		}
		return nil
	}
	if supported, reason := adapter.DiscussionSupport(a); !supported {
		return groupError(protocol.CodeBadRequest, reason)
	}
	if a.Conn.Mode == protocol.ConnModeWS && s.hub != nil {
		if supported, reason := s.hub.SupportsDiscussion(a); !supported {
			return groupError(protocol.CodeBadRequest, reason)
		}
	}
	return nil
}

func (s *Server) ownGroup(r *http.Request) (protocol.GroupConversation, error) {
	g, err := s.st.GroupByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return g, err
	}
	if g.OwnerUserID != userOf(r).ID {
		return protocol.GroupConversation{}, protocol.ErrNotFound
	}
	return g, nil
}

type groupInput struct {
	Name             *string                 `json:"name"`
	Members          *[]protocol.GroupMember `json:"members"`
	ModeratorAgentID *string                 `json:"moderatorAgentId"`
	MaxRounds        *int                    `json:"maxRounds"`
	TimeoutSeconds   *int                    `json:"timeoutSeconds"`
	AllowTools       *bool                   `json:"allowTools"`
	Version          int                     `json:"version"`
}

func applyGroupInput(g *protocol.GroupConversation, in groupInput) {
	if in.Name != nil {
		g.Name = strings.TrimSpace(*in.Name)
	}
	if in.Members != nil {
		g.Members = *in.Members
	}
	if in.ModeratorAgentID != nil {
		g.ModeratorAgentID = *in.ModeratorAgentID
	}
	if in.MaxRounds != nil {
		g.MaxRounds = *in.MaxRounds
	}
	if in.TimeoutSeconds != nil {
		g.TimeoutSeconds = *in.TimeoutSeconds
	}
	if in.AllowTools != nil {
		g.AllowTools = *in.AllowTools
	}
}

func (s *Server) validateGroup(r *http.Request, g *protocol.GroupConversation, members bool) error {
	if g.Name == "" || len(g.Name) > 256 || !utf8.ValidString(g.Name) || strings.ContainsRune(g.Name, 0) {
		return groupError(protocol.CodeBadRequest, "name must contain 1–256 UTF-8 bytes without NUL")
	}
	if g.MaxRounds < 1 || g.MaxRounds > 2 {
		return groupError(protocol.CodeBadRequest, "maxRounds must be 1 or 2")
	}
	if g.TimeoutSeconds < 60 || g.TimeoutSeconds > 1800 {
		return groupError(protocol.CodeBadRequest, "timeoutSeconds must be between 60 and 1800")
	}
	if len(g.Members) < 2 || len(g.Members) > 4 {
		return groupError(protocol.CodeBadRequest, "groups require 2–4 distinct members")
	}
	seen := make(map[string]bool)
	for i := range g.Members {
		m := &g.Members[i]
		if m.AgentID == "" || seen[m.AgentID] {
			return groupError(protocol.CodeBadRequest, "members must have distinct agentId values")
		}
		seen[m.AgentID] = true
		if len(m.Role) > 1024 || !utf8.ValidString(m.Role) || strings.ContainsRune(m.Role, 0) {
			return groupError(protocol.CodeBadRequest, "role exceeds 1024 bytes or contains invalid text")
		}
		if members {
			a, err := s.st.AgentByID(r.Context(), m.AgentID)
			if err != nil {
				return err
			}
			if err := s.validateDiscussionAgent(r.Context(), g.OwnerUserID, a, g.AllowTools); err != nil {
				return err
			}
			m.Name = a.Name // never accept client-provided agent name snapshots
		}
	}
	if !seen[g.ModeratorAgentID] {
		return groupError(protocol.CodeBadRequest, "moderator must be a member")
	}
	return nil
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var in groupInput
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	now := protocol.Now()
	g := protocol.GroupConversation{ID: protocol.NewID("grp"), OwnerUserID: userOf(r).ID, Status: "active", MaxRounds: 2, TimeoutSeconds: 900, Version: 1, CreatedAt: now, UpdatedAt: now}
	applyGroupInput(&g, in)
	if in.ModeratorAgentID == nil && len(g.Members) > 0 {
		g.ModeratorAgentID = g.Members[0].AgentID
	}
	if err := s.validateGroup(r, &g, true); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.st.CreateGroup(r.Context(), g); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	page, err := s.st.ListGroups(r.Context(), userOf(r).ID, queryLimit(r, store.DefaultLimit, store.MaxLimit), r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}
func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}
func (s *Server) handlePatchGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in groupInput
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if in.Version != g.Version {
		s.writeErr(w, r, groupError(protocol.CodeConflict, "group version changed"))
		return
	}
	config := in.Members != nil || in.ModeratorAgentID != nil || in.MaxRounds != nil || in.TimeoutSeconds != nil || in.AllowTools != nil
	if g.Status == "archived" || (config && g.ActiveDiscussionID != "") {
		s.writeErr(w, r, groupError(protocol.CodeConflict, "group configuration cannot change while archived or discussing"))
		return
	}
	// Copy the member slice: memory-backed stores may return shared values.
	g.Members = append([]protocol.GroupMember(nil), g.Members...)
	applyGroupInput(&g, in)
	if err := s.validateGroup(r, &g, config); err != nil {
		s.writeErr(w, r, err)
		return
	}
	g.Version = in.Version + 1
	g.UpdatedAt = protocol.Now()
	if err := s.st.UpdateGroup(r.Context(), g, in.Version); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}
func (s *Server) handleArchiveGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if in.Version != g.Version || g.ActiveDiscussionID != "" {
		s.writeErr(w, r, groupError(protocol.CodeConflict, "group version changed or discussion is active"))
		return
	}
	g.Status = "archived"
	g.Version = in.Version + 1
	g.UpdatedAt = protocol.Now()
	if err := s.st.UpdateGroup(r.Context(), g, in.Version); err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// handleDeleteGroup permanently removes the group and all of its group-owned
// discussion history. The store checks again under lock so a discussion that
// starts after the UI's refresh can never be deleted mid-flight.
func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.st.DeleteGroup(r.Context(), g.ID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: userOf(r).ID, Action: protocol.AuditGroupDeleted,
		Target: g.ID, IP: clientIP(r),
		Meta: map[string]any{"name": g.Name},
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGroupCapabilities(w http.ResponseWriter, r *http.Request) {
	type capability struct {
		AgentID        string `json:"agentId"`
		Supported      bool   `json:"supported"`
		Reason         string `json:"reason"`
		ToolsSupported bool   `json:"toolsSupported"`
		ToolsReason    string `json:"toolsReason"`
	}
	items := []capability{}
	for cursor := ""; ; {
		page, err := s.st.ListAgents(r.Context(), store.AgentFilter{ViewerID: userOf(r).ID, Limit: store.MaxLimit, Cursor: cursor})
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		for _, a := range page.Items {
			supported, reason := adapter.DiscussionSupport(a)
			// Static support is enough for an offline agent: the UI separately
			// explains that it must be online. A connected runner, however, must
			// explicitly advertise the discussion safety capability.
			if supported && a.Conn.Mode == protocol.ConnModeWS && s.hub != nil && s.hub.Online(a.ID) {
				if runnerSupported, runnerReason := s.hub.SupportsDiscussion(a); !runnerSupported {
					supported, reason = false, runnerReason
				}
			}
			toolsSupported := a.Status != protocol.StatusDisabled &&
				(a.Conn.Mode != protocol.ConnModeHTTP || adapter.Known(a.Type))
			toolsReason := ""
			if a.Status == protocol.StatusDisabled {
				toolsReason = "Agent 已禁用"
			} else if !toolsSupported {
				toolsReason = "当前 Hub 未注册该 HTTP Agent 类型"
			}
			items = append(items, capability{a.ID, supported, reason, toolsSupported, toolsReason})
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
