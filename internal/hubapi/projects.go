package hubapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"zinta/internal/protocol"
	"zinta/internal/store"
)

func (s *Server) RecoverProjects(ctx context.Context) error {
	if s.projects == nil {
		return nil
	}
	return s.projects.Recover(ctx)
}

func (s *Server) ownProjectGroup(r *http.Request) (protocol.ProjectGroup, error) {
	g, err := s.st.ProjectGroupByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return g, err
	}
	if g.OwnerUserID != userOf(r).ID {
		return protocol.ProjectGroup{}, protocol.ErrNotFound
	}
	return g, nil
}

func (s *Server) ownProjectRequirement(r *http.Request) (protocol.ProjectRequirement, error) {
	req, err := s.st.ProjectRequirementByID(r.Context(), r.PathValue("id"))
	if err != nil {
		return req, err
	}
	if req.OwnerUserID != userOf(r).ID {
		return protocol.ProjectRequirement{}, protocol.ErrNotFound
	}
	return req, nil
}

func (s *Server) handleCreateProjectGroup(w http.ResponseWriter, r *http.Request) {
	var g protocol.ProjectGroup
	if err := readJSON(w, r, &g); err != nil {
		s.writeErr(w, r, err)
		return
	}
	saved, err := s.projects.CreateGroup(r.Context(), userOf(r), g)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *Server) handleListProjectGroups(w http.ResponseWriter, r *http.Request) {
	page, err := s.st.ListProjectGroups(r.Context(), userOf(r).ID, queryLimit(r, store.DefaultLimit, store.MaxLimit), r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleGetProjectGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownProjectGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

type projectGroupPatch struct {
	Version       int                            `json:"version"`
	Name          *string                        `json:"name"`
	Description   *string                        `json:"description"`
	WorkspaceRoot *string                        `json:"workspaceRoot"`
	Repositories  *[]protocol.ProjectRepository  `json:"repositories"`
	Members       *[]protocol.ProjectMember      `json:"members"`
	Environments  *[]protocol.ProjectEnvironment `json:"environments"`
}

func (s *Server) handlePatchProjectGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownProjectGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in projectGroupPatch
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if in.Name != nil {
		g.Name = *in.Name
	}
	if in.Description != nil {
		g.Description = *in.Description
	}
	if in.WorkspaceRoot != nil {
		g.WorkspaceRoot = *in.WorkspaceRoot
	}
	if in.Repositories != nil {
		g.Repositories = *in.Repositories
	}
	if in.Members != nil {
		g.Members = *in.Members
	}
	if in.Environments != nil {
		g.Environments = *in.Environments
	}
	saved, err := s.projects.UpdateGroup(r.Context(), userOf(r), g, in.Version)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleArchiveProjectGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownProjectGroup(r)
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
	if in.Version != 0 && in.Version != g.Version {
		s.writeErr(w, r, fmt.Errorf("%w: project group version changed", protocol.ErrConflict))
		return
	}
	saved, err := s.projects.ArchiveGroup(r.Context(), userOf(r), g.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteProjectGroup(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownProjectGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	if err := s.projects.DeleteGroup(r.Context(), userOf(r), g.ID); err != nil {
		s.writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListProjectRequirements(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownProjectGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	page, err := s.st.ListProjectRequirements(r.Context(), g.ID, queryLimit(r, store.DefaultLimit, store.MaxLimit), r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleStartProjectRequirement(w http.ResponseWriter, r *http.Request) {
	g, err := s.ownProjectGroup(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		Prompt         string `json:"prompt"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if in.IdempotencyKey == "" {
		in.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	req, err := s.projects.StartRequirement(r.Context(), userOf(r), g.ID, in.Prompt, in.IdempotencyKey)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, req)
}

func (s *Server) handleGetProjectRequirement(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) handleProjectRequirementMessage(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		Content string `json:"content"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.SendUserMessage(r.Context(), userOf(r), req.ID, in.Content)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

func (s *Server) handleConfirmProjectSpec(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		Spec               string   `json:"spec"`
		AcceptanceCriteria []string `json:"acceptanceCriteria"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.ConfirmSpec(r.Context(), userOf(r), req.ID, in.Spec, in.AcceptanceCriteria)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

func (s *Server) handleConfirmProjectSolution(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		Document string `json:"document"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.ConfirmSolution(r.Context(), userOf(r), req.ID, in.Document)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

func (s *Server) handleUpdateProjectPlan(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		Summary string                          `json:"summary"`
		Agents  []protocol.ProjectAgentProposal `json:"agents"`
		Tasks   []protocol.ProjectTask          `json:"tasks"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.UpdatePlan(r.Context(), userOf(r), req.ID, in.Summary, in.Tasks, in.Agents)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRetryProjectPlan(w http.ResponseWriter, r *http.Request) {
	req, err := s.projects.RetryPlan(r.Context(), userOf(r), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, req)
}

func (s *Server) handleConfirmProjectPlan(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.ConfirmPlan(r.Context(), userOf(r), req.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

func (s *Server) handleProjectDisagreement(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		TaskID   string `json:"taskId"`
		Decision string `json:"decision"`
		Notes    string `json:"notes"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.ResolveDisagreement(r.Context(), userOf(r), req.ID, in.TaskID, in.Decision, in.Notes)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}

func (s *Server) handleVerifyProjectRequirement(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		Passed      bool     `json:"passed"`
		Notes       string   `json:"notes"`
		FailedItems []string `json:"failedItems"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.VerifyRequirement(r.Context(), userOf(r), req.ID, in.Passed, in.Notes, in.FailedItems)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleCancelProjectRequirement(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.CancelRequirement(r.Context(), userOf(r), req.ID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleCancelProjectTask(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.CancelTask(r.Context(), userOf(r), req.ID, r.PathValue("taskId"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleCancelProjectAttempt(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.CancelAttempt(r.Context(), userOf(r), req.ID, r.PathValue("taskId"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRetryProjectTask(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.RetryTask(r.Context(), userOf(r), req.ID, r.PathValue("taskId"))
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAssignProjectConflictFixer(w http.ResponseWriter, r *http.Request) {
	req, err := s.ownProjectRequirement(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	var in struct {
		AgentID string `json:"agentId"`
	}
	if err := readJSON(w, r, &in); err != nil {
		s.writeErr(w, r, err)
		return
	}
	updated, err := s.projects.AssignConflictFixer(r.Context(), userOf(r), req.ID, in.AgentID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, updated)
}
