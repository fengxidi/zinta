package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"agentregistry/internal/protocol"
)

func (s *Service) normalizeAndValidateGroup(ctx context.Context, g *protocol.ProjectGroup) error {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" || len(g.Name) > 256 || !utf8.ValidString(g.Name) {
		return fmt.Errorf("%w: project group name must contain 1–256 UTF-8 bytes", protocol.ErrBadRequest)
	}
	if strings.ContainsRune(g.WorkspaceRoot, '\x00') {
		return fmt.Errorf("%w: project group workspaceRoot cannot contain NUL", protocol.ErrBadRequest)
	}
	g.WorkspaceRoot = normalizeWorkspaceRoot(g.WorkspaceRoot)
	if g.Status != protocol.ProjectGroupStatusActive && g.Status != protocol.ProjectGroupStatusArchived {
		return fmt.Errorf("%w: invalid project group status", protocol.ErrBadRequest)
	}
	repos := map[string]protocol.ProjectRepository{}
	for i := range g.Repositories {
		repo := &g.Repositories[i]
		repo.ID = strings.TrimSpace(repo.ID)
		if repo.ID == "" {
			repo.ID = protocol.NewID("repo")
		}
		repo.Name = strings.TrimSpace(repo.Name)
		repo.RemoteURL = strings.TrimSpace(repo.RemoteURL)
		if _, dup := repos[repo.ID]; dup {
			return fmt.Errorf("%w: duplicate repository id %q", protocol.ErrBadRequest, repo.ID)
		}
		if repo.Name == "" {
			return fmt.Errorf("%w: repository name is required", protocol.ErrBadRequest)
		}
		repo.RemoteURL = strings.TrimSpace(repo.RemoteURL)
		repo.LocalPath = strings.TrimSpace(repo.LocalPath)
		if (repo.RemoteURL == "") == (repo.LocalPath == "") {
			return fmt.Errorf("%w: repository must provide exactly one of remoteUrl or localPath", protocol.ErrBadRequest)
		}
		if repo.DefaultBranch == "" {
			repo.DefaultBranch = "main"
		}
		if repo.IntegrationBranch == "" {
			repo.IntegrationBranch = repo.DefaultBranch
		}
		if err := validateGitBranch(repo.DefaultBranch); err != nil {
			return err
		}
		if err := validateGitBranch(repo.IntegrationBranch); err != nil {
			return err
		}
		repos[repo.ID] = *repo
	}
	if len(repos) == 0 {
		return fmt.Errorf("%w: at least one repository is required", protocol.ErrBadRequest)
	}

	leaders, reviewers, developers := 0, 0, 0
	agentRoles := map[string]string{}
	developerBindings := map[string]bool{}
	developerWorkspaceRoots := map[string]string{}
	developerWorktreePaths := map[string]string{}
	for i := range g.Members {
		m := &g.Members[i]
		m.AgentID = strings.TrimSpace(m.AgentID)
		if m.AgentID == "" {
			return fmt.Errorf("%w: project member agentId is required", protocol.ErrBadRequest)
		}
		if previous, ok := agentRoles[m.AgentID]; ok {
			if previous != m.Role || m.Role != protocol.ProjectRoleDeveloper {
				return fmt.Errorf("%w: agent %q cannot hold multiple or duplicate project roles", protocol.ErrBadRequest, m.AgentID)
			}
		} else {
			agentRoles[m.AgentID] = m.Role
		}
		agent, err := s.st.AgentByID(ctx, m.AgentID)
		if err != nil {
			return err
		}
		m.Name = agent.Name
		switch m.Role {
		case protocol.ProjectRoleLeader:
			if s.opts.ValidateAgent != nil {
				if err := s.opts.ValidateAgent(ctx, g.OwnerUserID, m.AgentID, false); err != nil {
					return err
				}
			}
			leaders++
			if len(m.Repositories) > 0 {
				return fmt.Errorf("%w: leader cannot have developer worktrees", protocol.ErrBadRequest)
			}
		case protocol.ProjectRoleReviewer:
			if s.opts.ValidateAgent != nil {
				if err := s.opts.ValidateAgent(ctx, g.OwnerUserID, m.AgentID, false); err != nil {
					return err
				}
			}
			reviewers++
			if len(m.Repositories) > 0 {
				return fmt.Errorf("%w: reviewer cannot have developer worktrees", protocol.ErrBadRequest)
			}
		case protocol.ProjectRoleDeveloper:
			if s.opts.ValidateAgent != nil {
				if err := s.opts.ValidateAgent(ctx, g.OwnerUserID, m.AgentID, true); err != nil {
					return err
				}
			}
			developers++
			if len(m.Repositories) != 1 {
				return fmt.Errorf("%w: each developer assignment must bind exactly one repository", protocol.ErrBadRequest)
			}
			binding := m.Repositories[0]
			binding.RepositoryID = strings.TrimSpace(binding.RepositoryID)
			if _, ok := repos[binding.RepositoryID]; !ok {
				return fmt.Errorf("%w: developer %q references unknown repository %q", protocol.ErrBadRequest, m.AgentID, binding.RepositoryID)
			}
			if err := normalizeDeveloperBinding(&binding); err != nil {
				return fmt.Errorf("%w: developer %q repository %q: %v", protocol.ErrBadRequest, m.AgentID, binding.RepositoryID, err)
			}
			key := m.AgentID + "\x00" + binding.RepositoryID
			if developerBindings[key] {
				return fmt.Errorf("%w: developer %q has duplicate repository binding %q", protocol.ErrBadRequest, m.AgentID, binding.RepositoryID)
			}
			developerBindings[key] = true
			if binding.WorkspaceRoot != "" {
				if root, ok := developerWorkspaceRoots[m.AgentID]; ok && root != binding.WorkspaceRoot {
					return fmt.Errorf("%w: developer %q must use one workspaceRoot across repository assignments", protocol.ErrBadRequest, m.AgentID)
				}
				developerWorkspaceRoots[m.AgentID] = binding.WorkspaceRoot
			}
			if owner, ok := developerWorktreePaths[binding.WorktreePath]; ok {
				return fmt.Errorf("%w: worktree path %q is already assigned to %s", protocol.ErrBadRequest, binding.WorktreePath, owner)
			}
			developerWorktreePaths[binding.WorktreePath] = m.AgentID + "/" + binding.RepositoryID
			m.Repositories[0] = binding
		default:
			return fmt.Errorf("%w: unsupported project role %q", protocol.ErrBadRequest, m.Role)
		}
	}
	if leaders != 1 {
		return fmt.Errorf("%w: project group requires exactly one leader", protocol.ErrBadRequest)
	}
	if reviewers > 1 {
		return fmt.Errorf("%w: project group can have at most one reviewer", protocol.ErrBadRequest)
	}
	_ = developers
	if len(g.Environments) == 0 {
		return fmt.Errorf("%w: at least one deployment environment is required", protocol.ErrBadRequest)
	}
	seenEnvs := map[string]bool{}
	for i := range g.Environments {
		env := &g.Environments[i]
		env.ID = strings.TrimSpace(env.ID)
		if env.ID == "" {
			env.ID = protocol.NewID("env")
		}
		if seenEnvs[env.ID] {
			return fmt.Errorf("%w: duplicate environment id %q", protocol.ErrBadRequest, env.ID)
		}
		seenEnvs[env.ID] = true
		env.Name = strings.TrimSpace(env.Name)
		env.WebhookURL = strings.TrimSpace(env.WebhookURL)
		env.VerifyURL = strings.TrimSpace(env.VerifyURL)
		if env.Name == "" || (env.WebhookURL == "" && env.VerifyURL == "") {
			return fmt.Errorf("%w: environment needs a name and a webhookUrl or verifyUrl", protocol.ErrBadRequest)
		}
	}
	return nil
}

func normalizeDeveloperBinding(binding *protocol.RepoBinding) error {
	binding.WorkspaceRoot = strings.TrimSpace(binding.WorkspaceRoot)
	binding.ProjectSubpath = strings.TrimSpace(binding.ProjectSubpath)
	binding.WorktreePath = strings.TrimSpace(binding.WorktreePath)
	if binding.WorkspaceRoot == "" && binding.ProjectSubpath == "" {
		if binding.WorktreePath == "" {
			return fmt.Errorf("a worktreePath or workspaceRoot with projectSubpath is required")
		}
		return nil
	}
	if binding.WorkspaceRoot == "" {
		return fmt.Errorf("workspaceRoot is required when projectSubpath is set")
	}
	if strings.ContainsRune(binding.WorkspaceRoot, '\x00') {
		return fmt.Errorf("workspaceRoot cannot contain NUL")
	}
	binding.WorkspaceRoot = normalizeWorkspaceRoot(binding.WorkspaceRoot)
	if binding.ProjectSubpath == "" {
		return fmt.Errorf("projectSubpath is required when workspaceRoot is set")
	}
	subpath, err := normalizeProjectSubpath(binding.ProjectSubpath)
	if err != nil {
		return err
	}
	binding.ProjectSubpath = subpath
	binding.WorktreePath = joinWorkspacePath(binding.WorkspaceRoot, subpath)
	if binding.WorktreePath == "" {
		return fmt.Errorf("workspaceRoot and projectSubpath must produce a worktreePath")
	}
	return nil
}

func normalizeWorkspaceRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" || root == "/" || root == "\\" || (len(root) == 3 && root[1] == ':' && (root[2] == '/' || root[2] == '\\')) {
		return root
	}
	return strings.TrimRight(root, "/\\")
}

func normalizeProjectSubpath(raw string) (string, error) {
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("projectSubpath cannot contain NUL")
	}
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if strings.HasPrefix(normalized, "/") || isWindowsDrivePath(normalized) {
		return "", fmt.Errorf("projectSubpath must be a relative path")
	}
	normalized = strings.TrimRight(normalized, "/")
	if normalized == "" {
		return "", fmt.Errorf("projectSubpath cannot be empty")
	}
	parts := strings.Split(normalized, "/")
	for _, part := range parts {
		if part == "" {
			return "", fmt.Errorf("projectSubpath cannot contain empty segments")
		}
		if part == "." || part == ".." {
			return "", fmt.Errorf("projectSubpath cannot contain . or .. segments")
		}
	}
	return strings.Join(parts, "/"), nil
}

func isWindowsDrivePath(value string) bool {
	if len(value) < 2 || value[1] != ':' {
		return false
	}
	c := value[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func joinWorkspacePath(root, subpath string) string {
	root = strings.TrimSpace(root)
	subpath = strings.TrimSpace(subpath)
	if root == "" {
		return subpath
	}
	if subpath == "" {
		return root
	}
	sep := "/"
	if strings.Contains(root, "\\") && !strings.Contains(root, "/") {
		sep = "\\"
	}
	if strings.HasSuffix(root, "/") || strings.HasSuffix(root, "\\") {
		return root + strings.ReplaceAll(subpath, "/", sep)
	}
	return root + sep + strings.ReplaceAll(subpath, "/", sep)
}

func validateNoDependencyCycle(tasks []protocol.ProjectTask) error {
	byID := map[string]protocol.ProjectTask{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	state := map[string]int{} // 0 unvisited, 1 visiting, 2 done
	var visit func(string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			return fmt.Errorf("%w: task dependency cycle at %q", protocol.ErrBadRequest, id)
		case 2:
			return nil
		}
		state[id] = 1
		for _, dep := range byID[id].DependsOn {
			if _, ok := byID[dep]; !ok {
				return fmt.Errorf("%w: task %q depends on unknown task %q", protocol.ErrBadRequest, id, dep)
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for id := range byID {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

func validateGroupReadyForExecution(g protocol.ProjectGroup) error {
	leaders, reviewers, developers := 0, 0, 0
	for _, member := range g.Members {
		switch member.Role {
		case protocol.ProjectRoleLeader:
			leaders++
		case protocol.ProjectRoleReviewer:
			reviewers++
		case protocol.ProjectRoleDeveloper:
			developers++
		}
	}
	if leaders != 1 || reviewers != 1 || developers < 1 {
		return fmt.Errorf("%w: project group needs one leader, one reviewer and at least one developer before execution", protocol.ErrBadRequest)
	}
	return nil
}

func normalizeTeamProposals(g protocol.ProjectGroup, proposals []protocol.ProjectAgentProposal) ([]protocol.ProjectAgentProposal, error) {
	repos := map[string]protocol.ProjectRepository{}
	for _, repo := range g.Repositories {
		repos[repo.ID] = repo
	}
	existingMembers := map[string]bool{}
	existingReviewerID := ""
	for _, member := range g.Members {
		existingMembers[member.AgentID] = true
		if member.Role == protocol.ProjectRoleReviewer {
			existingReviewerID = member.AgentID
		}
	}
	out := make([]protocol.ProjectAgentProposal, len(proposals))
	seenIDs := map[string]bool{}
	proposalDeveloperRefs := map[string]bool{}
	reviewerProposals := 0
	for i, proposal := range proposals {
		proposal.ID = strings.TrimSpace(proposal.ID)
		if proposal.ID == "" {
			proposal.ID = fmt.Sprintf("agent-%d", i+1)
		}
		if seenIDs[proposal.ID] {
			return nil, fmt.Errorf("%w: duplicate team proposal id %q", protocol.ErrBadRequest, proposal.ID)
		}
		if existingMembers[proposal.ID] {
			return nil, fmt.Errorf("%w: team proposal id %q conflicts with an existing project member", protocol.ErrBadRequest, proposal.ID)
		}
		seenIDs[proposal.ID] = true
		proposal.Role = strings.TrimSpace(proposal.Role)
		proposal.ExistingAgentID = strings.TrimSpace(proposal.ExistingAgentID)
		proposal.Name = strings.TrimSpace(proposal.Name)
		proposal.Type = strings.TrimSpace(proposal.Type)
		proposal.Model = strings.TrimSpace(proposal.Model)
		proposal.Binary = strings.TrimSpace(proposal.Binary)
		proposal.Provider = strings.TrimSpace(proposal.Provider)
		proposal.Thinking = strings.TrimSpace(proposal.Thinking)
		proposal.ApprovalPolicy = strings.TrimSpace(proposal.ApprovalPolicy)
		proposal.Description = strings.TrimSpace(proposal.Description)
		proposal.RepositoryID = strings.TrimSpace(proposal.RepositoryID)
		proposal.ProjectSubpath = strings.TrimSpace(proposal.ProjectSubpath)
		proposal.WorkspaceRoot = normalizeWorkspaceRoot(proposal.WorkspaceRoot)
		switch proposal.Role {
		case protocol.ProjectRoleDeveloper:
			if proposal.ExistingAgentID == "" {
				if proposal.Name == "" {
					proposal.Name = fmt.Sprintf("%s-%d", protocol.ProjectRoleDeveloper, i+1)
				}
				if proposal.Type == "" {
					return nil, fmt.Errorf("%w: new developer proposal %q requires an agent type", protocol.ErrBadRequest, proposal.ID)
				}
			}
			repo, ok := repos[proposal.RepositoryID]
			if !ok || proposal.RepositoryID == "" {
				return nil, fmt.Errorf("%w: developer proposal %q references unknown repository %q", protocol.ErrBadRequest, proposal.ID, proposal.RepositoryID)
			}
			if binding, ok := findDeveloperBinding(g, proposal.ExistingAgentID, proposal.RepositoryID); ok {
				if proposal.ProjectSubpath == "" {
					proposal.ProjectSubpath = binding.ProjectSubpath
				}
				if proposal.WorkspaceRoot == "" {
					proposal.WorkspaceRoot = binding.WorkspaceRoot
				}
			}
			if proposal.ProjectSubpath == "" {
				proposal.ProjectSubpath = repo.ID
			}
			subpath, err := normalizeProjectSubpath(proposal.ProjectSubpath)
			if err != nil {
				return nil, fmt.Errorf("%w: developer proposal %q: %v", protocol.ErrBadRequest, proposal.ID, err)
			}
			proposal.ProjectSubpath = subpath
			if proposal.WorkspaceRoot == "" {
				proposal.WorkspaceRoot = normalizeWorkspaceRoot(g.WorkspaceRoot)
			}
			if proposal.WorkspaceRoot == "" {
				return nil, fmt.Errorf("%w: developer proposal %q requires workspaceRoot or project workspaceRoot", protocol.ErrBadRequest, proposal.ID)
			}
			ref := proposal.ExistingAgentID
			if ref == "" {
				ref = proposal.ID
			}
			key := ref + "\x00" + proposal.RepositoryID
			if proposalDeveloperRefs[key] {
				return nil, fmt.Errorf("%w: developer proposal %q duplicates a developer assignment for repository %q", protocol.ErrBadRequest, proposal.ID, proposal.RepositoryID)
			}
			proposalDeveloperRefs[key] = true
		case protocol.ProjectRoleReviewer:
			reviewerProposals++
			if reviewerProposals > 1 {
				return nil, fmt.Errorf("%w: project group can have at most one reviewer proposal", protocol.ErrBadRequest)
			}
			if existingReviewerID != "" && proposal.ExistingAgentID != existingReviewerID {
				return nil, fmt.Errorf("%w: project group already has reviewer %q; reuse it instead of proposing another reviewer", protocol.ErrBadRequest, existingReviewerID)
			}
			if proposal.RepositoryID != "" || proposal.ProjectSubpath != "" {
				return nil, fmt.Errorf("%w: reviewer proposal %q cannot have repository bindings", protocol.ErrBadRequest, proposal.ID)
			}
			if proposal.ExistingAgentID == "" {
				if proposal.Name == "" {
					proposal.Name = fmt.Sprintf("%s-%d", protocol.ProjectRoleReviewer, i+1)
				}
				if proposal.Type == "" {
					return nil, fmt.Errorf("%w: new reviewer proposal %q requires an agent type", protocol.ErrBadRequest, proposal.ID)
				}
			}
			if proposal.WorkspaceRoot == "" {
				proposal.WorkspaceRoot = normalizeWorkspaceRoot(g.WorkspaceRoot)
			}
		case protocol.ProjectRoleLeader:
			return nil, fmt.Errorf("%w: leader cannot be auto-created; it must be selected or created by a human", protocol.ErrBadRequest)
		default:
			return nil, fmt.Errorf("%w: team proposal %q has unsupported role %q", protocol.ErrBadRequest, proposal.ID, proposal.Role)
		}
		out[i] = proposal
	}
	return out, nil
}

func (s *Service) normalizeAndValidatePlan(_ context.Context, g protocol.ProjectGroup, requirementID string, tasks []protocol.ProjectTask, proposals []protocol.ProjectAgentProposal, requireProvisioned bool) ([]protocol.ProjectTask, []protocol.ProjectAgentProposal, error) {
	if len(tasks) == 0 {
		return nil, nil, fmt.Errorf("%w: plan must contain at least one task", protocol.ErrBadRequest)
	}
	repos := map[string]protocol.ProjectRepository{}
	for _, repo := range g.Repositories {
		repos[repo.ID] = repo
	}
	normalizedProposals, err := normalizeTeamProposals(g, proposals)
	if err != nil {
		return nil, nil, err
	}
	for _, proposal := range normalizedProposals {
		if requireProvisioned && proposal.ExistingAgentID == "" {
			return nil, nil, fmt.Errorf("%w: team proposal %q must be created before confirming the plan", protocol.ErrConflict, proposal.ID)
		}
	}
	developerWorktrees := map[string]string{}
	for _, member := range g.Members {
		if member.Role != protocol.ProjectRoleDeveloper {
			continue
		}
		for _, binding := range member.Repositories {
			developerWorktrees[member.AgentID+"\x00"+binding.RepositoryID] = binding.WorktreePath
		}
	}
	proposalByID := map[string]protocol.ProjectAgentProposal{}
	for _, proposal := range normalizedProposals {
		if proposal.Role != protocol.ProjectRoleDeveloper {
			continue
		}
		proposalByID[proposal.ID] = proposal
		workspaceRoot := normalizeWorkspaceRoot(proposal.WorkspaceRoot)
		worktreePath := joinWorkspacePath(workspaceRoot, proposal.ProjectSubpath)
		if proposal.ExistingAgentID != "" {
			key := proposal.ExistingAgentID + "\x00" + proposal.RepositoryID
			if _, exists := developerWorktrees[key]; !exists {
				developerWorktrees[key] = worktreePath
			}
		}
		developerWorktrees[proposal.ID+"\x00"+proposal.RepositoryID] = worktreePath
	}
	out := make([]protocol.ProjectTask, len(tasks))
	ids := map[string]bool{}
	for i, task := range tasks {
		task.ID = strings.TrimSpace(task.ID)
		if task.ID == "" {
			task.ID = fmt.Sprintf("T%d", i+1)
		}
		if ids[task.ID] {
			return nil, nil, fmt.Errorf("%w: duplicate task id %q", protocol.ErrBadRequest, task.ID)
		}
		ids[task.ID] = true
		if task.Kind == "" {
			task.Kind = protocol.ProjectTaskKindDevelopment
		}
		if task.Kind != protocol.ProjectTaskKindDevelopment && task.Kind != protocol.ProjectTaskKindConflictFix {
			return nil, nil, fmt.Errorf("%w: unsupported task kind %q", protocol.ErrBadRequest, task.Kind)
		}
		task.Title = strings.TrimSpace(task.Title)
		task.Description = strings.TrimSpace(task.Description)
		if task.Title == "" || task.Description == "" {
			return nil, nil, fmt.Errorf("%w: task %q needs title and description", protocol.ErrBadRequest, task.ID)
		}
		repo, ok := repos[task.RepositoryID]
		if !ok || (strings.TrimSpace(repo.RemoteURL) == "" && strings.TrimSpace(repo.LocalPath) == "") {
			return nil, nil, fmt.Errorf("%w: task %q references unavailable repository %q", protocol.ErrBadRequest, task.ID, task.RepositoryID)
		}
		task.AssigneeAgentID = strings.TrimSpace(task.AssigneeAgentID)
		if proposal, ok := proposalByID[task.AssigneeAgentID]; ok && proposal.ExistingAgentID != "" {
			task.AssigneeAgentID = proposal.ExistingAgentID
		}
		worktreePath, bindingOK := developerWorktrees[task.AssigneeAgentID+"\x00"+repo.ID]
		if !bindingOK {
			return nil, nil, fmt.Errorf("%w: task %q assignee %q is not a project developer or developer proposal for repository %q", protocol.ErrBadRequest, task.ID, task.AssigneeAgentID, repo.ID)
		}
		if task.BaseBranch == "" {
			task.BaseBranch = repo.IntegrationBranch
		}
		if task.BaseBranch == "" {
			task.BaseBranch = repo.DefaultBranch
		}
		if task.BranchName == "" && task.Kind == protocol.ProjectTaskKindDevelopment {
			task.BranchName = "project/" + requirementID + "/" + task.ID
		}
		task.RepositoryID = repo.ID
		task.WorktreePath = worktreePath
		out[i] = task
	}
	if err := validateNoDependencyCycle(out); err != nil {
		return nil, nil, err
	}
	return out, normalizedProposals, nil
}

func findDeveloperBinding(g protocol.ProjectGroup, agentID, repositoryID string) (protocol.RepoBinding, bool) {
	if agentID == "" {
		return protocol.RepoBinding{}, false
	}
	for _, member := range g.Members {
		if member.AgentID != agentID || member.Role != protocol.ProjectRoleDeveloper {
			continue
		}
		for _, binding := range member.Repositories {
			if binding.RepositoryID == repositoryID {
				return binding, true
			}
		}
	}
	return protocol.RepoBinding{}, false
}

func findDeveloperWorktree(g protocol.ProjectGroup, agentID, repositoryID string) (string, bool) {
	binding, ok := findDeveloperBinding(g, agentID, repositoryID)
	if !ok {
		return "", false
	}
	return binding.WorktreePath, true
}

type planResponse struct {
	Summary string                          `json:"summary"`
	Agents  []protocol.ProjectAgentProposal `json:"agents,omitempty"`
	Tasks   []protocol.ProjectTask          `json:"tasks"`
}

func extractJSONObject(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if idx := strings.Index(text, "```"); idx >= 0 {
		rest := text[idx+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			candidate := strings.TrimSpace(rest[:end])
			if strings.HasPrefix(candidate, "{") && json.Valid([]byte(candidate)) {
				return candidate, true
			}
		}
	}
	start := strings.IndexByte(text, '{')
	end := strings.LastIndexByte(text, '}')
	if start >= 0 && end > start {
		candidate := text[start : end+1]
		if json.Valid([]byte(candidate)) {
			return candidate, true
		}
	}
	return "", false
}

func parsePlanResponse(text string) (planResponse, error) {
	raw, ok := extractJSONObject(text)
	if !ok {
		return planResponse{}, errors.New("负责人回复中没有可解析的 JSON 计划")
	}
	var plan planResponse
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		return planResponse{}, fmt.Errorf("解析计划 JSON: %w", err)
	}
	if len(plan.Tasks) == 0 {
		return planResponse{}, errors.New("计划中没有任务")
	}
	return plan, nil
}

type reviewResponse struct {
	Decision string `json:"decision"`
	Notes    string `json:"notes"`
	Risk     string `json:"risk"`
}

func parseReviewResponse(text string) (reviewResponse, error) {
	raw, ok := extractJSONObject(text)
	if !ok {
		return reviewResponse{}, errors.New("审查回复中没有可解析的 JSON 结论")
	}
	var out reviewResponse
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return out, fmt.Errorf("解析审查结论: %w", err)
	}
	out.Decision = strings.ToLower(strings.TrimSpace(out.Decision))
	if out.Decision != protocol.ReviewDecisionApprove && out.Decision != protocol.ReviewDecisionRework {
		return out, fmt.Errorf("无效审查结论 %q", out.Decision)
	}
	return out, nil
}
