package project

import (
	"context"
	"fmt"
	"strings"

	"zinta/internal/chatrunner"
	"zinta/internal/protocol"
)

const maxSolutionDocumentBytes = 64 << 10

const (
	stageClarification  = "[PROJECT_STAGE:clarification]"
	stageSolution       = "[PROJECT_STAGE:solution]"
	stagePlan           = "[PROJECT_STAGE:plan]"
	stageReworkPlan     = "[PROJECT_STAGE:rework-plan]"
	stageDeveloper      = "[PROJECT_STAGE:developer]"
	stageRework         = "[PROJECT_STAGE:rework]"
	stageConflictFix    = "[PROJECT_STAGE:conflict-fix]"
	stageLeaderReview   = "[PROJECT_STAGE:leader-review]"
	stageReviewerReview = "[PROJECT_STAGE:reviewer-review]"
)

func (s *Service) StartRequirement(ctx context.Context, user protocol.User, groupID, prompt, idempotencyKey string) (protocol.ProjectRequirement, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return protocol.ProjectRequirement{}, fmt.Errorf("%w: requirement prompt is required", protocol.ErrBadRequest)
	}
	if len(prompt) > 1<<20 {
		return protocol.ProjectRequirement{}, fmt.Errorf("%w: requirement prompt exceeds 1 MiB", protocol.ErrBadRequest)
	}
	if len(idempotencyKey) > 128 {
		return protocol.ProjectRequirement{}, fmt.Errorf("%w: idempotency key exceeds 128 bytes", protocol.ErrBadRequest)
	}
	s.mu.Lock()
	group, err := s.st.ProjectGroupByID(ctx, groupID)
	if err != nil {
		s.mu.Unlock()
		return protocol.ProjectRequirement{}, err
	}
	if group.OwnerUserID != user.ID {
		s.mu.Unlock()
		return protocol.ProjectRequirement{}, protocol.ErrNotFound
	}
	if group.Status == protocol.ProjectGroupStatusArchived {
		s.mu.Unlock()
		return protocol.ProjectRequirement{}, fmt.Errorf("%w: project group is archived", protocol.ErrConflict)
	}
	now := s.now()
	leaderID := ""
	for _, member := range group.Members {
		if member.Role == protocol.ProjectRoleLeader {
			leaderID = member.AgentID
			break
		}
	}
	req := protocol.ProjectRequirement{
		ID: protocol.NewID("req"), GroupID: group.ID, OwnerUserID: user.ID,
		IdempotencyKey: idempotencyKey, RequestHash: hashRequirement(group.ID, prompt),
		Title: truncateRunes(firstLine(prompt), 120), OriginalPrompt: prompt,
		Status: protocol.RequirementStatusClarifying, Phase: protocol.ProjectPhaseLeaderDiscussion,
		Tasks: []protocol.ProjectTask{}, Reviews: []protocol.ProjectReview{}, Deployments: []protocol.ProjectDeployment{},
		Version: 1, LeaderAgentID: leaderID, LastProgressAt: now, CreatedAt: now, UpdatedAt: now,
	}
	s.appendMessage(&req, protocol.ProjectRoleUser, user.ID, protocol.ProjectRoleLeader, leaderID, "", prompt)
	saved, replay, err := s.st.CreateProjectRequirement(ctx, req)
	if err != nil {
		s.mu.Unlock()
		return protocol.ProjectRequirement{}, err
	}
	if replay {
		s.mu.Unlock()
		return saved, nil
	}
	req = saved
	if err := s.startLeaderTurnLocked(ctx, &req, group, stageClarification, ""); err != nil {
		s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, "", "", "无法启动负责人澄清："+err.Error())
		req.Version++
		req.UpdatedAt = s.now()
		_ = s.st.SaveProjectRequirement(ctx, req, req.Version-1)
		s.mu.Unlock()
		return req, err
	}
	req.Version++
	req.UpdatedAt = s.now()
	if err := s.st.SaveProjectRequirement(ctx, req, req.Version-1); err != nil {
		s.mu.Unlock()
		return req, err
	}
	s.mu.Unlock()
	return req, nil
}

func (s *Service) SendUserMessage(ctx context.Context, user protocol.User, requirementID, content string) (protocol.ProjectRequirement, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return protocol.ProjectRequirement{}, fmt.Errorf("%w: message is required", protocol.ErrBadRequest)
	}
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		s.mu.Unlock()
		return req, err
	}
	if req.Terminal() {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: requirement is not waiting for discussion", protocol.ErrConflict)
	}
	if req.Status != protocol.RequirementStatusClarifying && req.Status != protocol.RequirementStatusSpecPending {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: requirement discussion is closed", protocol.ErrConflict)
	}
	s.appendMessage(&req, protocol.ProjectRoleUser, user.ID, protocol.ProjectRoleLeader, req.LeaderAgentID, "", content)
	req.Status = protocol.RequirementStatusClarifying
	req.Phase = protocol.ProjectPhaseLeaderDiscussion
	if req.LeaderTurnID == "" {
		if err := s.startLeaderTurnLocked(ctx, &req, group, stageClarification, ""); err != nil {
			s.mu.Unlock()
			return req, err
		}
	}
	req.Version++
	req.UpdatedAt = s.now()
	err = s.st.SaveProjectRequirement(ctx, req, req.Version-1)
	s.mu.Unlock()
	return req, err
}

func (s *Service) ConfirmSpec(ctx context.Context, user protocol.User, requirementID, spec string, criteria []string) (protocol.ProjectRequirement, error) {
	spec = strings.TrimSpace(spec)
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		s.mu.Unlock()
		return req, err
	}
	if req.LeaderTurnID != "" || req.Terminal() {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: requirement is not ready for spec confirmation", protocol.ErrConflict)
	}
	if req.Status != protocol.RequirementStatusClarifying && req.Status != protocol.RequirementStatusSpecPending {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: spec was already confirmed", protocol.ErrConflict)
	}
	if spec == "" {
		spec = latestLeaderMessage(req)
	}
	if spec == "" {
		spec = strings.TrimSpace(req.OriginalPrompt)
	}
	normalizedCriteria := make([]string, 0, len(criteria))
	for _, item := range criteria {
		if item = strings.TrimSpace(item); item != "" {
			normalizedCriteria = append(normalizedCriteria, item)
		}
	}
	req.Spec = spec
	req.AcceptanceCriteria = normalizedCriteria
	req.SolutionRequired = true
	req.Status = protocol.RequirementStatusSolutionPlanning
	req.Phase = protocol.ProjectPhaseLeaderSolution
	req.SolutionDocument = ""
	req.SolutionVersion = 0
	req.SolutionError = ""
	req.SolutionConfirmedAt = nil
	req.PlanError = ""
	req.PlanSummary = ""
	req.TeamProposals = nil
	req.Tasks = []protocol.ProjectTask{}
	req.BlockReason = ""
	if err := s.startLeaderTurnLocked(ctx, &req, group, stageSolution, ""); err != nil {
		req.SolutionError = err.Error()
		req.Status = protocol.RequirementStatusSolutionPending
	}
	req.Version++
	req.UpdatedAt = s.now()
	err = s.st.SaveProjectRequirement(ctx, req, req.Version-1)
	s.mu.Unlock()
	return req, err
}

func (s *Service) ConfirmSolution(ctx context.Context, user protocol.User, requirementID, document string) (protocol.ProjectRequirement, error) {
	document = strings.TrimSpace(document)
	s.mu.Lock()
	defer s.mu.Unlock()
	req, group, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		return req, err
	}
	if req.Status != protocol.RequirementStatusSolutionPending || req.LeaderTurnID != "" {
		return req, fmt.Errorf("%w: solution document is not ready for confirmation", protocol.ErrConflict)
	}
	if document == "" {
		return req, fmt.Errorf("%w: solution document is required", protocol.ErrBadRequest)
	}
	if len([]byte(document)) > maxSolutionDocumentBytes {
		return req, fmt.Errorf("%w: solution document exceeds 64 KiB", protocol.ErrBadRequest)
	}
	now := s.now()
	req.SolutionDocument = document
	req.SolutionVersion++
	req.SolutionConfirmedAt = &now
	req.SolutionError = ""
	req.PlanError = ""
	req.PlanSummary = ""
	req.TeamProposals = nil
	req.Tasks = []protocol.ProjectTask{}
	req.BlockReason = ""
	req.Status = protocol.RequirementStatusPlanning
	req.Phase = protocol.ProjectPhaseLeaderPlan
	if err := s.startLeaderTurnLocked(ctx, &req, group, stagePlan, ""); err != nil {
		req.PlanError = err.Error()
		req.Status = protocol.RequirementStatusPlanPending
	}
	req.Version++
	req.UpdatedAt = s.now()
	if err := s.st.SaveProjectRequirement(ctx, req, req.Version-1); err != nil {
		return req, err
	}
	return req, nil
}

func (s *Service) UpdatePlan(ctx context.Context, user protocol.User, requirementID, summary string, tasks []protocol.ProjectTask, proposals []protocol.ProjectAgentProposal) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, group, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		return req, err
	}
	if req.Status != protocol.RequirementStatusPlanPending || req.LeaderTurnID != "" {
		return req, fmt.Errorf("%w: requirement plan is not editable", protocol.ErrConflict)
	}
	if err := requireConfirmedSolution(req); err != nil {
		return req, err
	}
	normalized, normalizedProposals, err := s.normalizeAndValidatePlan(ctx, group, req.ID, tasks, proposals, false)
	if err != nil {
		return req, err
	}
	for i := range normalized {
		normalized[i].Status = protocol.TaskStatusPending
		normalized[i].TurnActive = false
		normalized[i].SolutionVersion = req.SolutionVersion
	}
	req.PlanSummary = strings.TrimSpace(summary)
	req.TeamProposals = normalizedProposals
	req.Tasks = normalized
	req.PlanError = ""
	req.Version++
	req.UpdatedAt = s.now()
	if err := s.st.SaveProjectRequirement(ctx, req, req.Version-1); err != nil {
		return req, err
	}
	return req, nil
}

// RetryPlan re-parses the latest leader reply and, when needed, asks the leader
// to generate the plan again after a malformed response.
func (s *Service) RetryPlan(ctx context.Context, user protocol.User, requirementID string) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, group, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		return req, err
	}
	if req.Status != protocol.RequirementStatusPlanPending || req.LeaderTurnID != "" {
		return req, fmt.Errorf("%w: requirement plan is not retryable", protocol.ErrConflict)
	}
	if err := requireConfirmedSolution(req); err != nil {
		return req, err
	}
	if latest := latestLeaderMessage(req); latest != "" {
		if plan, parseErr := parsePlanResponse(latest); parseErr == nil {
			normalized, proposals, validateErr := s.normalizeAndValidatePlan(ctx, group, req.ID, plan.Tasks, plan.Agents, false)
			if validateErr == nil {
				for i := range normalized {
					normalized[i].Status = protocol.TaskStatusPending
					normalized[i].SolutionVersion = req.SolutionVersion
					normalized[i].LastProgressAt = s.now()
				}
				req.PlanSummary = strings.TrimSpace(plan.Summary)
				req.TeamProposals = proposals
				req.Tasks = normalized
				req.PlanError = ""
				req.BlockReason = ""
				req.Version++
				req.UpdatedAt = s.now()
				err = s.st.SaveProjectRequirement(ctx, req, req.Version-1)
				return req, err
			}
		}
	}
	req.PlanSummary = ""
	req.TeamProposals = []protocol.ProjectAgentProposal{}
	req.Tasks = []protocol.ProjectTask{}
	req.PlanError = ""
	req.Status = protocol.RequirementStatusPlanning
	req.Phase = protocol.ProjectPhaseLeaderPlan
	if err := s.startLeaderTurnLocked(ctx, &req, group, stagePlan, "上一次输出无法解析为计划 JSON。请严格只输出包含 summary、agents、tasks 的合法 JSON 对象，acceptanceCriteria 和 dependsOn 必须是字符串数组。"); err != nil {
		req.PlanError = err.Error()
		req.Status = protocol.RequirementStatusPlanPending
	}
	req.Version++
	req.UpdatedAt = s.now()
	err = s.st.SaveProjectRequirement(ctx, req, req.Version-1)
	return req, err
}

func (s *Service) ConfirmPlan(ctx context.Context, user protocol.User, requirementID string) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		s.mu.Unlock()
		return req, err
	}
	if req.Status != protocol.RequirementStatusPlanPending || req.LeaderTurnID != "" {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: requirement plan is not ready for confirmation", protocol.ErrConflict)
	}
	if err := requireConfirmedSolution(req); err != nil {
		s.mu.Unlock()
		return req, err
	}
	normalized, normalizedProposals, err := s.applyTeamProposalsLocked(ctx, &group, &req, req.TeamProposals)
	if err != nil {
		s.mu.Unlock()
		return req, err
	}
	for i := range normalized {
		normalized[i].Status = protocol.TaskStatusPending
		normalized[i].TurnActive = false
		normalized[i].Attempt = 0
		normalized[i].AutoRetries = 0
		normalized[i].ReworkCount = 0
		normalized[i].Error = ""
		normalized[i].BlockedReason = ""
		normalized[i].LeaderDecision = ""
		normalized[i].ReviewerDecision = ""
		normalized[i].ReviewStatus = ""
		normalized[i].SolutionVersion = req.SolutionVersion
		normalized[i].LastProgressAt = s.now()
	}
	req.Tasks = normalized
	req.TeamProposals = normalizedProposals
	req.Status = protocol.RequirementStatusExecuting
	req.Phase = protocol.ProjectPhaseTaskExecution
	req.BlockReason = ""
	req.Conflict = nil
	req.HumanVerification = nil
	req.MergedTaskIDs = nil
	req.VerifyBranches = nil
	req.VerifyCommits = nil
	req.Deployments = nil
	req.Version++
	req.UpdatedAt = s.now()
	if err := s.st.SaveProjectRequirement(ctx, req, req.Version-1); err != nil {
		s.mu.Unlock()
		return req, err
	}
	s.mu.Unlock()
	if err := s.advanceRequirement(context.Background(), req.ID); err != nil {
		return req, err
	}
	return req, nil
}

func (s *Service) applyTeamProposalsLocked(ctx context.Context, group *protocol.ProjectGroup, req *protocol.ProjectRequirement, proposals []protocol.ProjectAgentProposal) ([]protocol.ProjectTask, []protocol.ProjectAgentProposal, error) {
	proposalToAgent := map[string]string{}
	changed := false
	for i := range proposals {
		proposal := &proposals[i]
		if proposal.ExistingAgentID == "" {
			return nil, nil, fmt.Errorf("%w: team proposal %q must be created before confirming the plan", protocol.ErrConflict, proposal.ID)
		}
		agent, err := s.st.AgentByID(ctx, proposal.ExistingAgentID)
		if err != nil {
			return nil, nil, err
		}
		if agent.OwnerID != group.OwnerUserID {
			return nil, nil, protocol.ErrNotFound
		}
		if agent.Status != protocol.StatusOnline {
			return nil, nil, fmt.Errorf("%w: proposed agent %q is offline", protocol.ErrOffline, agent.Name)
		}
		if s.opts.ValidateAgent != nil {
			if err := s.opts.ValidateAgent(ctx, group.OwnerUserID, agent.ID, true); err != nil {
				return nil, nil, err
			}
		}
		proposal.Name = agent.Name
		proposalToAgent[proposal.ID] = agent.ID
		switch proposal.Role {
		case protocol.ProjectRoleReviewer:
			if existing := findMember(*group, agent.ID); existing != nil {
				if existing.Role != protocol.ProjectRoleReviewer {
					return nil, nil, fmt.Errorf("%w: proposed reviewer %q already has role %q", protocol.ErrConflict, agent.ID, existing.Role)
				}
				continue
			}
			if existingReviewer := findMemberByRole(*group, protocol.ProjectRoleReviewer); existingReviewer != nil {
				return nil, nil, fmt.Errorf("%w: project group already has reviewer %q", protocol.ErrConflict, existingReviewer.AgentID)
			}
			group.Members = append(group.Members, protocol.ProjectMember{AgentID: agent.ID, Name: agent.Name, Role: protocol.ProjectRoleReviewer})
			changed = true
		case protocol.ProjectRoleDeveloper:
			if group.ProjectType == protocol.ProjectTypeBusiness {
				if existing := findMember(*group, agent.ID); existing != nil {
					if existing.Role != protocol.ProjectRoleDeveloper {
						return nil, nil, fmt.Errorf("%w: proposed developer %q already has role %q", protocol.ErrBadRequest, proposal.ID, existing.Role)
					}
					continue
				}
				group.Members = append(group.Members, protocol.ProjectMember{AgentID: agent.ID, Name: agent.Name, Role: protocol.ProjectRoleDeveloper})
				changed = true
				continue
			}
			repo := findRepo(*group, proposal.RepositoryID)
			if repo == nil {
				return nil, nil, fmt.Errorf("%w: proposal %q references unknown repository %q", protocol.ErrBadRequest, proposal.ID, proposal.RepositoryID)
			}
			if _, ok := findDeveloperWorktree(*group, agent.ID, repo.ID); ok {
				continue
			}
			workspaceRoot := normalizeWorkspaceRoot(proposal.WorkspaceRoot)
			if workspaceRoot == "" {
				workspaceRoot = normalizeWorkspaceRoot(group.WorkspaceRoot)
			}
			if workspaceRoot == "" {
				return nil, nil, fmt.Errorf("%w: developer proposal %q needs a workspaceRoot", protocol.ErrBadRequest, proposal.ID)
			}
			subpath, err := normalizeProjectSubpath(proposal.ProjectSubpath)
			if err != nil {
				return nil, nil, fmt.Errorf("%w: developer proposal %q: %v", protocol.ErrBadRequest, proposal.ID, err)
			}
			group.Members = append(group.Members, protocol.ProjectMember{
				AgentID: agent.ID, Name: agent.Name, Role: protocol.ProjectRoleDeveloper,
				Repositories: []protocol.RepoBinding{{RepositoryID: repo.ID, WorkspaceRoot: workspaceRoot, ProjectSubpath: subpath, WorktreePath: joinWorkspacePath(workspaceRoot, subpath)}},
			})
			changed = true
		case protocol.ProjectRoleLeader:
			return nil, nil, fmt.Errorf("%w: leader cannot be auto-created; it must be selected or created by a human", protocol.ErrBadRequest)
		default:
			return nil, nil, fmt.Errorf("%w: proposal %q has unsupported role %q", protocol.ErrBadRequest, proposal.ID, proposal.Role)
		}
	}
	if changed {
		if err := s.normalizeAndValidateGroup(ctx, group); err != nil {
			return nil, nil, err
		}
		group.Version++
		group.UpdatedAt = s.now()
		if err := s.st.SaveProjectGroup(ctx, *group, group.Version-1); err != nil {
			return nil, nil, err
		}
	}
	if err := validateGroupReadyForExecution(*group); err != nil {
		return nil, nil, err
	}
	for i := range req.Tasks {
		if agentID := proposalToAgent[req.Tasks[i].AssigneeAgentID]; agentID != "" {
			req.Tasks[i].AssigneeAgentID = agentID
		}
	}
	normalized, normalizedProposals, err := s.normalizeAndValidatePlan(ctx, *group, req.ID, req.Tasks, proposals, true)
	if err != nil {
		return nil, nil, err
	}
	return normalized, normalizedProposals, nil
}

func (s *Service) ResolveDisagreement(ctx context.Context, user protocol.User, requirementID, taskID, decision, notes string) (protocol.ProjectRequirement, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	if decision != protocol.ReviewDecisionApprove && decision != protocol.ReviewDecisionRework {
		return protocol.ProjectRequirement{}, fmt.Errorf("%w: decision must be approve or rework", protocol.ErrBadRequest)
	}
	s.mu.Lock()
	req, _, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		s.mu.Unlock()
		return req, err
	}
	if req.Status != protocol.RequirementStatusBlocked || req.BlockReason != "review_disagreement" {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: requirement has no review disagreement", protocol.ErrConflict)
	}
	task := findTask(&req, taskID)
	if task == nil || task.BlockedReason != "review_disagreement" {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: task has no review disagreement", protocol.ErrConflict)
	}
	req.Reviews = append(req.Reviews, protocol.ProjectReview{
		ID: protocol.NewID("rv"), TaskID: task.ID, ReviewerAgentID: user.ID, ReviewerRole: protocol.ProjectRoleUser,
		Decision: decision, Notes: strings.TrimSpace(notes), CreatedAt: s.now(),
	})
	if decision == protocol.ReviewDecisionApprove {
		task.LeaderDecision = protocol.ReviewDecisionApprove
		task.ReviewerDecision = protocol.ReviewDecisionApprove
		task.ReviewStatus = "human_approved"
		task.Status = protocol.TaskStatusSucceeded
		task.BlockedReason = ""
		task.Error = ""
	} else {
		leaderDecision, reviewerDecision := task.LeaderDecision, task.ReviewerDecision
		leaderNotes, reviewerNotes := task.LeaderNotes, task.ReviewerNotes
		leaderRisk := latestReviewRisk(&req, task.ID, protocol.ProjectRoleLeader)
		reviewerRisk := latestReviewRisk(&req, task.ID, protocol.ProjectRoleReviewer)
		task.Status = protocol.TaskStatusRework
		task.ReworkCount++
		task.LeaderDecision = ""
		task.ReviewerDecision = ""
		task.LeaderNotes, task.ReviewerNotes = "", ""
		task.ReviewStatus = ""
		task.BlockedReason = ""
		s.appendMessage(&req, protocol.ProjectRoleLeader, req.LeaderAgentID, protocol.ProjectRoleDeveloper, task.AssigneeAgentID, task.ID,
			formatReworkFeedback("人工裁决要求返工", notes, leaderDecision, leaderNotes, leaderRisk, reviewerDecision, reviewerNotes, reviewerRisk))
	}
	req.Status = protocol.RequirementStatusExecuting
	req.Phase = protocol.ProjectPhaseTaskExecution
	req.BlockReason = ""
	req.Version++
	req.UpdatedAt = s.now()
	if err := s.st.SaveProjectRequirement(ctx, req, req.Version-1); err != nil {
		s.mu.Unlock()
		return req, err
	}
	s.mu.Unlock()
	if err := s.advanceRequirement(context.Background(), req.ID); err != nil {
		return req, err
	}
	return req, nil
}

func (s *Service) VerifyRequirement(ctx context.Context, user protocol.User, requirementID string, passed bool, notes string, failedItems []string) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		s.mu.Unlock()
		return req, err
	}
	if req.Status != protocol.RequirementStatusVerifying {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: requirement is not waiting for verification", protocol.ErrConflict)
	}
	verification := &protocol.HumanVerification{Passed: passed, Notes: strings.TrimSpace(notes), FailedItems: append([]string(nil), failedItems...), At: s.now()}
	req.HumanVerification = verification
	if passed {
		s.appendMessage(&req, protocol.ProjectRoleUser, user.ID, protocol.ProjectRoleLeader, req.LeaderAgentID, "", "人工验证通过："+strings.TrimSpace(notes))
		req.Status = protocol.RequirementStatusAccepted
		req.Phase = protocol.ProjectPhaseDone
		req.BlockReason = ""
		req.Version++
		req.UpdatedAt = s.now()
		err = s.st.SaveProjectRequirement(ctx, req, req.Version-1)
		s.mu.Unlock()
		return req, err
	}
	summary := "人工验证未通过：" + strings.TrimSpace(notes)
	if len(failedItems) > 0 {
		summary += "\n失败项：" + strings.Join(failedItems, "；")
	}
	s.appendMessage(&req, protocol.ProjectRoleUser, user.ID, protocol.ProjectRoleLeader, req.LeaderAgentID, "", summary)
	req.Status = protocol.RequirementStatusRework
	req.Phase = protocol.ProjectPhaseLeaderPlan
	req.BlockReason = ""
	if err := s.startLeaderTurnLocked(ctx, &req, group, stageReworkPlan, summary); err != nil {
		req.BlockReason = "rework_plan_start_failed"
		req.Status = protocol.RequirementStatusBlocked
	}
	req.Version++
	req.UpdatedAt = s.now()
	err = s.st.SaveProjectRequirement(ctx, req, req.Version-1)
	s.mu.Unlock()
	return req, err
}

func (s *Service) startLeaderTurnLocked(ctx context.Context, req *protocol.ProjectRequirement, group protocol.ProjectGroup, stage, extra string) error {
	leader := findMember(group, req.LeaderAgentID)
	if leader == nil || leader.Role != protocol.ProjectRoleLeader {
		return fmt.Errorf("%w: leader %q is not in the project group", protocol.ErrConflict, req.LeaderAgentID)
	}
	if s.agentBusy[leader.AgentID] != "" {
		return fmt.Errorf("%w: leader is busy", protocol.ErrBusy)
	}
	agent, err := s.st.AgentByID(ctx, leader.AgentID)
	if err != nil {
		return err
	}
	if agent.Status != protocol.StatusOnline {
		return protocol.ErrOffline
	}
	if s.opts.ValidateAgent != nil {
		if err := s.opts.ValidateAgent(ctx, req.OwnerUserID, agent.ID, true); err != nil {
			return err
		}
	}
	user, err := s.st.UserByID(ctx, req.OwnerUserID)
	if err != nil {
		return err
	}
	sessionID := req.LeaderSessionID
	created := sessionID == ""
	sessionID, err = s.ensureProjectSession(ctx, req.OwnerUserID, leader.AgentID, sessionID, "项目负责人 · "+req.Title)
	if err != nil {
		return err
	}
	if created {
		if err := s.linkSession(ctx, sessionID, req.ID); err != nil {
			return err
		}
	}
	req.LeaderSessionID = sessionID
	prompt := s.leaderPrompt(req, group, stage, extra)
	req.LastProgressAt = s.now()
	req.WaitingApproval = false
	req.ProgressWarningAt = nil
	turn, err := s.startTurnLocked(ctx, chatrunner.Request{
		User: user, Agent: agent, Prompt: prompt, SessionID: sessionID,
		Project: true, AllowTools: true, Workdir: "",
	}, req.ID, "", turnKey(req.ID, ""), func(outcome turnOutcome) {
		s.finishLeaderTurn(req.ID, stage, outcome)
	})
	if err != nil {
		return err
	}
	req.LeaderTurnID = turn.turnID
	return nil
}

func (s *Service) finishLeaderTurn(requirementID, stage string, outcome turnOutcome) {
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirementLocked(context.Background(), requirementID)
	if err != nil || req.Terminal() {
		s.mu.Unlock()
		return
	}
	req.LeaderTurnID = ""
	req.WaitingApproval = false
	req.ProgressWarningAt = nil
	req.LastProgressAt = s.now()
	if outcome.Error != "" {
		s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, "", "负责人执行错误："+outcome.Error)
	}
	if strings.TrimSpace(outcome.Text) != "" {
		s.appendMessage(&req, protocol.ProjectRoleLeader, req.LeaderAgentID, protocol.ProjectRoleUser, "", "", outcome.Text)
	}
	switch stage {
	case stageClarification:
		req.Status = protocol.RequirementStatusSpecPending
		req.Phase = protocol.ProjectPhaseLeaderDiscussion
		if hasUndeliveredFor(&req, req.LeaderAgentID, protocol.ProjectRoleLeader) {
			if err := s.startLeaderTurnLocked(context.Background(), &req, group, stageClarification, ""); err != nil {
				s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, "", "无法继续处理补充消息："+err.Error())
			}
		}
	case stageSolution:
		req.Status = protocol.RequirementStatusSolutionPending
		req.Phase = protocol.ProjectPhaseLeaderSolution
		if outcome.Status != protocol.EndDone {
			req.SolutionError = "负责人方案编写未完成：" + outcome.Error
			break
		}
		document := strings.TrimSpace(outcome.Text)
		if document == "" {
			req.SolutionError = "负责人未返回整体方案文档"
			break
		}
		req.SolutionDocument = document
		req.SolutionError = ""
	case stagePlan, stageReworkPlan:
		req.Status = protocol.RequirementStatusPlanPending
		req.Phase = protocol.ProjectPhaseLeaderPlan
		if outcome.Status != protocol.EndDone {
			req.PlanError = "负责人规划未完成：" + outcome.Error
			break
		}
		plan, parseErr := parsePlanResponse(outcome.Text)
		if parseErr != nil {
			req.PlanError = parseErr.Error()
			break
		}
		normalized, normalizedProposals, validateErr := s.normalizeAndValidatePlan(context.Background(), group, req.ID, plan.Tasks, plan.Agents, false)
		if validateErr != nil {
			// Keep the parsed proposal editable so a human can repair a bad
			// assignee, dependency, or repository reference instead of starting
			// over from an empty plan editor.
			req.PlanSummary = strings.TrimSpace(plan.Summary)
			req.TeamProposals = plan.Agents
			req.Tasks = plan.Tasks
			req.PlanError = validateErr.Error()
			break
		}
		for i := range normalized {
			normalized[i].Status = protocol.TaskStatusPending
			normalized[i].SolutionVersion = req.SolutionVersion
			normalized[i].LastProgressAt = s.now()
		}
		req.PlanSummary = strings.TrimSpace(plan.Summary)
		req.TeamProposals = normalizedProposals
		req.Tasks = normalized
		req.PlanError = ""
		req.BlockReason = ""
	}
	req.Version++
	req.UpdatedAt = s.now()
	if err := s.st.SaveProjectRequirement(context.Background(), req, req.Version-1); err != nil {
		s.opts.Logger.Error("project: save leader completion failed", "requirement", requirementID, "error", err)
	}
	s.mu.Unlock()
}

func (s *Service) loadOwnedRequirementLocked(ctx context.Context, requirementID string) (protocol.ProjectRequirement, protocol.ProjectGroup, error) {
	req, err := s.st.ProjectRequirementByID(ctx, requirementID)
	if err != nil {
		return req, protocol.ProjectGroup{}, err
	}
	group, err := s.st.ProjectGroupByID(ctx, req.GroupID)
	return req, group, err
}

func (s *Service) leaderPrompt(req *protocol.ProjectRequirement, group protocol.ProjectGroup, stage, extra string) string {
	inbox := s.takeInbox(req, req.LeaderAgentID, protocol.ProjectRoleLeader)
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n你是项目负责人 %s。项目：%s。项目说明：%s。统一工作目录：%s。\n", stage, req.LeaderAgentID, group.Name, group.Description, group.WorkspaceRoot)
	fmt.Fprintf(&b, "仓库：\n%s\n现有团队成员：\n%s\n", repoSummary(group), teamSummary(group))
	switch stage {
	case stageClarification:
		b.WriteString("现在与人类讨论需求。只澄清目标、范围、约束和验收标准，不要创建任务；等待人类确认。\n")
		b.WriteString("原始需求：\n" + req.OriginalPrompt + "\n")
	case stageSolution:
		b.WriteString("需求已由人确认。请先编写一份整体方案文档，供所有后续 Agent 共同遵循；这一阶段不要拆分任务、不要提出团队提案、不要输出 JSON。\n")
		b.WriteString("只输出 Markdown 整体方案文档。文档应简洁、可执行，并明确必须保持一致的边界、接口、数据口径、文件约定、验证方式和风险。\n")
		if group.ProjectType == protocol.ProjectTypeBusiness {
			b.WriteString("业务项目建议章节：输入资料与口径；字段、指标和业务规则；清洗/计算规则；交付物结构与命名；任务输出边界；质量检查；异常处理与风险。\n")
		} else {
			b.WriteString("软件项目建议章节：目标与非目标；模块和职责边界；接口/协议/数据模型；仓库与目录约定；集成与并行边界；测试策略；风险。\n")
		}
		fmt.Fprintf(&b, "已确认需求：\n%s\n验收标准：\n%s\n", req.Spec, strings.Join(req.AcceptanceCriteria, "\n- "))
	case stagePlan:
		b.WriteString("需求已由人确认，整体方案也已由人确认。请生成“团队 + 任务计划”提案。可以复用现有 Agent，也可以提议创建新的开发 Agent 或独立审查 Agent；不能创建负责人。所有新 Agent 只是提案，必须由人确认后才会真正创建。\n")
		b.WriteString(teamCoveragePrompt(group))
		b.WriteString("新 Agent 可用类型：claudecode, codex, opencode, pi, omp, acp。模型可留空或填写，人工确认时从 Runner 列表选择或修改；binary 可留空使用类型默认值；approvalPolicy 可为 ask/ai/never；description 用于说明该 Agent 的职责。\n")
		fmt.Fprintf(&b, "已确认需求：\n%s\n验收标准：\n%s\n", req.Spec, strings.Join(req.AcceptanceCriteria, "\n- "))
		if evidence := solutionDocumentEvidence(req); evidence != "" {
			b.WriteString(evidence)
		}
		if extra != "" {
			b.WriteString("补充要求：\n" + extra + "\n")
		}
		if group.ProjectType == protocol.ProjectTypeBusiness {
			b.WriteString("这是业务任务项目：不使用 Git 仓库、分支或 worktree。请按业务需求拆分任务，每个任务指定执行 Agent；交付物类型不写死（可以是表格、文档、报告、图片或其他文件）。必须只输出一个 JSON 对象，字段 summary、agents、tasks。agents 每项包含 id,role(developer|reviewer),existingAgentId(复用已有 Agent 时填写),name,type,model,binary,approvalPolicy,description；不要填写 repositoryId/projectSubpath。tasks 每项包含 id,title,description,assigneeAgentId,dependsOn（字符串数组）,acceptanceCriteria（字符串数组）；每个任务会在独立输出目录中创建文件，不要要求 Git 分支。assigneeAgentId 必须是现有项目开发 Agent 的准确 ID，或 agents 中的 developer 提案 id；不能使用负责人或独立审查 Agent 执行任务。不能创建第二个负责人，项目组最多一个独立审查 Agent。禁止依赖环。\n")
		} else {
			b.WriteString("必须只输出一个 JSON 对象，字段 summary、agents、tasks。agents 每项包含 id,role(developer|reviewer),existingAgentId(复用已有 Agent 时填写),name,type,model,binary,approvalPolicy,description；developer 条目还必须包含 repositoryId,projectSubpath,workspaceRoot，reviewer 条目不要填写 repositoryId/projectSubpath。tasks 每项包含 id,title,description,repositoryId,assigneeAgentId,dependsOn（字符串数组）,acceptanceCriteria（字符串数组）。assigneeAgentId 必须是现有项目开发 Agent 的准确 ID，或 agents 中的 developer 提案 id。现有开发 Agent 只能执行 teamSummary 中已绑定给它的仓库；如果要让现有 Agent 负责尚未绑定的仓库，必须在 agents 中提出 role=developer、existingAgentId=该 Agent ID、repositoryId=目标仓库的提案，并让任务引用该提案 id。不能使用负责人或独立审查 Agent 执行任务。不能创建第二个负责人，项目组最多一个独立审查 Agent。禁止依赖环。\n")
		}
	case stageReworkPlan:
		b.WriteString("人工验证未通过。请根据失败信息重新制定返工团队与任务计划，仍必须先由人确认。\n")
		if evidence := solutionDocumentEvidence(req); evidence != "" {
			b.WriteString(evidence)
		}
		if extra != "" {
			b.WriteString("人工验证反馈：\n" + extra + "\n")
		}
		b.WriteString(teamCoveragePrompt(group))
		b.WriteString("仍只输出 summary、agents、tasks JSON 计划。assigneeAgentId 必须使用现有项目开发 Agent 的准确 ID，或 agents 中的 developer 提案 id；不能使用负责人或独立审查 Agent。\n")
	}
	if inbox != "" {
		b.WriteString("未读消息：\n" + inbox + "\n")
	}
	return b.String()
}

func teamCoveragePrompt(group protocol.ProjectGroup) string {
	var b strings.Builder
	if findMemberByRole(group, protocol.ProjectRoleReviewer) == nil {
		b.WriteString("当前项目组没有独立审查 Agent。agents 中必须包含且仅包含一个 reviewer 提案，可复用现有 Agent 或创建新的审查 Agent；不能因为任务简单而省略。\n")
	}
	if findMemberByRole(group, protocol.ProjectRoleDeveloper) == nil {
		b.WriteString("当前项目组没有开发 Agent。agents 中必须至少包含一个 developer 提案，任务的 assigneeAgentId 必须引用对应的现有 Agent ID 或 developer 提案 id。\n")
	}
	return b.String()
}

func requireConfirmedSolution(req protocol.ProjectRequirement) error {
	// Requirements created before the solution-document workflow have no
	// SolutionRequired marker. Keep their existing plan/rework path usable.
	if !req.SolutionRequired {
		return nil
	}
	if req.SolutionVersion <= 0 || strings.TrimSpace(req.SolutionDocument) == "" || req.SolutionConfirmedAt == nil {
		return fmt.Errorf("%w: overall solution document must be confirmed before planning", protocol.ErrConflict)
	}
	return nil
}

func solutionDocumentEvidence(req *protocol.ProjectRequirement) string {
	doc := strings.TrimSpace(req.SolutionDocument)
	if doc == "" {
		return ""
	}
	return fmt.Sprintf("已确认整体方案文档（v%d，必须遵守；不得自行修改）：\n%s\n", req.SolutionVersion, doc)
}

func findMember(g protocol.ProjectGroup, agentID string) *protocol.ProjectMember {
	for i := range g.Members {
		if g.Members[i].AgentID == agentID {
			return &g.Members[i]
		}
	}
	return nil
}

func findMemberByRole(g protocol.ProjectGroup, role string) *protocol.ProjectMember {
	for i := range g.Members {
		if g.Members[i].Role == role {
			return &g.Members[i]
		}
	}
	return nil
}

func findRepo(g protocol.ProjectGroup, id string) *protocol.ProjectRepository {
	for i := range g.Repositories {
		if g.Repositories[i].ID == id {
			return &g.Repositories[i]
		}
	}
	return nil
}

func findTask(r *protocol.ProjectRequirement, id string) *protocol.ProjectTask {
	for i := range r.Tasks {
		if r.Tasks[i].ID == id {
			return &r.Tasks[i]
		}
	}
	return nil
}

func latestLeaderMessage(req protocol.ProjectRequirement) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		msg := req.Messages[i]
		if msg.FromRole == protocol.ProjectRoleLeader {
			if content := strings.TrimSpace(msg.Content); content != "" {
				return content
			}
		}
	}
	return ""
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func repoSummary(g protocol.ProjectGroup) string {
	var lines []string
	for _, r := range g.Repositories {
		lines = append(lines, fmt.Sprintf("- %s (%s) 远程=%s 集成分支=%s", r.ID, r.Name, r.RemoteURL, r.IntegrationBranch))
	}
	return strings.Join(lines, "\n")
}

func teamSummary(g protocol.ProjectGroup) string {
	var lines []string
	for _, member := range g.Members {
		line := fmt.Sprintf("- %s %s (%s)", member.Role, member.Name, member.AgentID)
		if member.Role == protocol.ProjectRoleDeveloper && len(member.Repositories) > 0 {
			var repos []string
			for _, binding := range member.Repositories {
				repos = append(repos, binding.RepositoryID+":"+binding.WorktreePath)
			}
			line += " 仓库=" + strings.Join(repos, ", ")
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "（暂无）"
	}
	return strings.Join(lines, "\n")
}

func developerSummary(g protocol.ProjectGroup) string {
	var lines []string
	for _, m := range g.Members {
		if m.Role != protocol.ProjectRoleDeveloper {
			continue
		}
		var repos []string
		for _, binding := range m.Repositories {
			repos = append(repos, binding.RepositoryID+":"+binding.WorktreePath)
		}
		lines = append(lines, fmt.Sprintf("- %s (%s) 仓库=%s", m.AgentID, m.Name, strings.Join(repos, ", ")))
	}
	return strings.Join(lines, "\n")
}
