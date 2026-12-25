package project

import (
	"context"
	"fmt"
	"strings"
	"time"

	"zinta/internal/chatrunner"
	"zinta/internal/protocol"
)

func dependenciesSucceeded(r *protocol.ProjectRequirement, task *protocol.ProjectTask) bool {
	if len(task.DependsOn) == 0 {
		return true
	}
	statuses := map[string]string{}
	for _, item := range r.Tasks {
		statuses[item.ID] = item.Status
	}
	for _, dep := range task.DependsOn {
		if statuses[dep] != protocol.TaskStatusSucceeded {
			return false
		}
	}
	return true
}

func allTasksSucceeded(tasks []protocol.ProjectTask) bool {
	if len(tasks) == 0 {
		return false
	}
	for _, t := range tasks {
		if t.Status != protocol.TaskStatusSucceeded {
			return false
		}
	}
	return true
}

func (s *Service) saveRequirementLocked(ctx context.Context, req *protocol.ProjectRequirement) error {
	old := req.Version
	req.Version++
	req.UpdatedAt = s.now()
	return s.st.SaveProjectRequirement(ctx, *req, old)
}

// advanceRequirement drives all state transitions that do not require waiting
// for a Turn. It is safe to call after every completion and user action.
func (s *Service) advanceRequirement(ctx context.Context, requirementID string) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	if s.advancing[requirementID] {
		s.advanceAgain[requirementID] = true
		s.mu.Unlock()
		return nil
	}
	s.advancing[requirementID] = true
	defer func() {
		s.advancing[requirementID] = false
		again := s.advanceAgain[requirementID]
		delete(s.advanceAgain, requirementID)
		s.mu.Unlock()
		if again {
			go func() { _ = s.advanceRequirement(context.Background(), requirementID) }()
		}
	}()
	for {
		req, group, err := s.loadOwnedRequirementLocked(ctx, requirementID)
		if err != nil || req.Terminal() || req.Status != protocol.RequirementStatusExecuting {
			return nil
		}
		promoted := false
		for i := range req.Tasks {
			task := &req.Tasks[i]
			if task.Status == protocol.TaskStatusPending && dependenciesSucceeded(&req, task) {
				task.Status = protocol.TaskStatusReady
				promoted = true
			}
		}
		if promoted {
			if err := s.saveRequirementLocked(ctx, &req); err != nil {
				return err
			}
			continue
		}

		settled := false
		for i := range req.Tasks {
			task := &req.Tasks[i]
			if task.Status != protocol.TaskStatusChecks || task.TurnActive || task.LeaderDecision == "" || task.ReviewerDecision == "" {
				continue
			}
			switch {
			case task.LeaderDecision == protocol.ReviewDecisionApprove && task.ReviewerDecision == protocol.ReviewDecisionApprove:
				task.Status = protocol.TaskStatusSucceeded
				task.ReviewStatus = "approved"
				task.BlockedReason = ""
				task.Error = ""
			case task.LeaderDecision == protocol.ReviewDecisionRework && task.ReviewerDecision == protocol.ReviewDecisionRework:
				leaderDecision, reviewerDecision := task.LeaderDecision, task.ReviewerDecision
				leaderNotes, reviewerNotes := task.LeaderNotes, task.ReviewerNotes
				leaderRisk := latestReviewRisk(&req, task.ID, protocol.ProjectRoleLeader)
				reviewerRisk := latestReviewRisk(&req, task.ID, protocol.ProjectRoleReviewer)
				task.Status = protocol.TaskStatusRework
				task.ReworkCount++
				task.LeaderDecision, task.ReviewerDecision = "", ""
				task.LeaderNotes, task.ReviewerNotes = "", ""
				task.ReviewStatus = "needs_rework"
				s.appendMessage(&req, protocol.ProjectRoleLeader, req.LeaderAgentID, protocol.ProjectRoleDeveloper, task.AssigneeAgentID, task.ID,
					formatReworkFeedback("审查要求返工", "", leaderDecision, leaderNotes, leaderRisk, reviewerDecision, reviewerNotes, reviewerRisk))
			default:
				task.Status = protocol.TaskStatusBlocked
				task.BlockedReason = "review_disagreement"
				req.Status = protocol.RequirementStatusBlocked
				req.BlockReason = "review_disagreement"
				s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, task.ID, "负责人与独立审查 Agent 意见不一致，等待人工裁决："+task.ID)
			}
			if err := s.saveRequirementLocked(ctx, &req); err != nil {
				return err
			}
			settled = true
			break
		}
		if settled {
			if req.Status == protocol.RequirementStatusBlocked {
				return nil
			}
			continue
		}

		if allTasksSucceeded(req.Tasks) {
			req.Status = protocol.RequirementStatusIntegrating
			req.Phase = protocol.ProjectPhaseIntegration
			if err := s.saveRequirementLocked(ctx, &req); err != nil {
				return err
			}
			go func() { _ = s.integrateRequirement(context.Background(), requirementID) }()
			return nil
		}

		started := false
		for i := range req.Tasks {
			task := &req.Tasks[i]
			if task.TurnActive || task.Status == protocol.TaskStatusBlocked || task.Status == protocol.TaskStatusRetrying || task.Status == protocol.TaskStatusSucceeded || task.Status == protocol.TaskStatusCanceled {
				continue
			}
			switch task.Status {
			case protocol.TaskStatusReady:
				if s.agentBusy[task.AssigneeAgentID] != "" {
					continue
				}
				stage := stageDeveloper
				if task.Kind == protocol.ProjectTaskKindConflictFix {
					stage = stageConflictFix
				}
				if err := s.startTaskTurnLocked(ctx, &req, group, task, stage); err != nil {
					task.Status = protocol.TaskStatusBlocked
					task.BlockedReason = "start_failed"
					task.Error = err.Error()
					s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleDeveloper, task.AssigneeAgentID, task.ID, "任务启动失败："+err.Error())
				}
				if err := s.saveRequirementLocked(ctx, &req); err != nil {
					return err
				}
				started = true
			case protocol.TaskStatusRework:
				if s.agentBusy[task.AssigneeAgentID] != "" {
					continue
				}
				if err := s.startTaskTurnLocked(ctx, &req, group, task, stageRework); err != nil {
					task.Status = protocol.TaskStatusBlocked
					task.BlockedReason = "rework_start_failed"
					task.Error = err.Error()
				}
				if err := s.saveRequirementLocked(ctx, &req); err != nil {
					return err
				}
				started = true
			case protocol.TaskStatusChecks:
				if task.LeaderDecision == "" {
					if s.agentBusy[req.LeaderAgentID] != "" {
						continue
					}
					if err := s.startReviewTurnLocked(ctx, &req, group, task, protocol.ProjectRoleLeader); err != nil {
						task.Status = protocol.TaskStatusBlocked
						task.BlockedReason = "leader_review_start_failed"
						task.Error = err.Error()
					}
				} else if task.ReviewerDecision == "" {
					reviewerID := ""
					for _, m := range group.Members {
						if m.Role == protocol.ProjectRoleReviewer {
							reviewerID = m.AgentID
							break
						}
					}
					if reviewerID == "" {
						task.Status = protocol.TaskStatusBlocked
						task.BlockedReason = "reviewer_missing"
						task.Error = "项目组缺少独立审查 Agent"
					} else if s.agentBusy[reviewerID] != "" {
						continue
					} else if err := s.startReviewTurnLocked(ctx, &req, group, task, protocol.ProjectRoleReviewer); err != nil {
						task.Status = protocol.TaskStatusBlocked
						task.BlockedReason = "reviewer_start_failed"
						task.Error = err.Error()
					}
				}
				if err := s.saveRequirementLocked(ctx, &req); err != nil {
					return err
				}
				started = true
			}
			if started {
				break
			}
		}
		if !started {
			return nil
		}
	}
}

func (s *Service) startTaskTurnLocked(ctx context.Context, req *protocol.ProjectRequirement, group protocol.ProjectGroup, task *protocol.ProjectTask, stage string) error {
	worktree := ""
	worktreeRepoURL := ""
	worktreeRepoPath := ""
	worktreeBranch := ""
	business := group.ProjectType == protocol.ProjectTypeBusiness
	if business {
		inputRoot := strings.TrimSpace(group.WorkspaceRoot)
		if inputRoot == "" {
			return fmt.Errorf("%w: business project has no workspaceRoot", protocol.ErrConflict)
		}
		task.RepositoryID = ""
		task.BaseBranch = ""
		task.BranchName = ""
		task.WorktreePath = ""
		task.WorkDir = inputRoot
		if task.OutputDir == "" {
			task.OutputDir = "outputs/" + req.ID + "/" + task.ID
		}
		worktree = joinWorkspacePath(inputRoot, task.OutputDir)
		if worktree == "" {
			return fmt.Errorf("%w: business task output directory is invalid", protocol.ErrConflict)
		}
	} else {
		repo := findRepo(group, task.RepositoryID)
		if repo == nil {
			return fmt.Errorf("%w: task repository %q is missing", protocol.ErrConflict, task.RepositoryID)
		}
		var ok bool
		worktree, ok = findDeveloperWorktree(group, task.AssigneeAgentID, repo.ID)
		if !ok || worktree == "" {
			return fmt.Errorf("%w: developer %q has no worktree for %q", protocol.ErrConflict, task.AssigneeAgentID, repo.ID)
		}
		if task.BaseBranch == "" {
			task.BaseBranch = repo.IntegrationBranch
		}
		if task.BaseBranch == "" {
			task.BaseBranch = repo.DefaultBranch
		}
		if task.BranchName == "" {
			task.BranchName = "project/" + req.ID + "/" + task.ID
			if task.Kind == protocol.ProjectTaskKindConflictFix {
				task.BranchName = "project/" + req.ID + "/conflict-" + task.ID
			}
		}
		if _, err := s.git.CreateTaskBranch(ctx, *repo, task.BaseBranch, task.BranchName); err != nil {
			return err
		}
		worktreeRepoURL = repo.RemoteURL
		worktreeRepoPath = repo.LocalPath
		worktreeBranch = task.BranchName
	}
	agent, err := s.st.AgentByID(ctx, task.AssigneeAgentID)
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
	created := task.SessionID == ""
	sessionID, err := s.ensureProjectSession(ctx, req.OwnerUserID, agent.ID, task.SessionID, "项目开发 · "+task.Title)
	if err != nil {
		return err
	}
	if created {
		if err := s.linkSession(ctx, sessionID, req.ID); err != nil {
			return err
		}
	}
	task.SessionID = sessionID
	if !business {
		task.WorktreePath = worktree
	}
	task.Attempt++
	task.DeliverablePaths = nil
	task.ExecutionSummary = ""
	task.TurnActive = true
	task.WaitingApproval = false
	task.Status = protocol.TaskStatusRunning
	task.Error = ""
	task.BlockedReason = ""
	task.ProgressWarningAt = nil
	task.LastProgressAt = s.now()
	inbox := s.takeInbox(req, agent.ID, protocol.ProjectRoleDeveloper)
	prompt := developerPrompt(req, group, task, stage, inbox)
	turn, err := s.startTurnLocked(ctx, chatrunner.Request{
		User: user, Agent: agent, Prompt: prompt, SessionID: sessionID,
		Project: true, AllowTools: true, Workdir: worktree,
		WorktreeRepoURL: worktreeRepoURL, WorktreeRepoPath: worktreeRepoPath, WorktreeBranch: worktreeBranch,
		CollectArtifacts: business,
	}, req.ID, task.ID, turnKey(req.ID, task.ID), func(outcome turnOutcome) {
		s.finishDeveloperTurn(req.ID, task.ID, outcome)
	})
	if err != nil {
		task.TurnActive = false
		return err
	}
	task.TurnID = turn.turnID
	return nil
}

func reviewDecisionText(decision string) string {
	switch decision {
	case protocol.ReviewDecisionApprove:
		return "通过"
	case protocol.ReviewDecisionRework:
		return "要求返工"
	default:
		return decision
	}
}

func latestReviewRisk(req *protocol.ProjectRequirement, taskID, role string) string {
	for i := len(req.Reviews) - 1; i >= 0; i-- {
		review := req.Reviews[i]
		if review.TaskID == taskID && review.ReviewerRole == role {
			return strings.TrimSpace(review.Risk)
		}
	}
	return ""
}

// formatReworkFeedback keeps both the leader review and the independent review
// in the message relayed to the developer. The leader owns the channel to the
// developer, so the reviewer's notes are carried inside the leader's message.
func formatReworkFeedback(heading, humanNotes, leaderDecision, leaderNotes, leaderRisk, reviewerDecision, reviewerNotes, reviewerRisk string) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(heading))
	wroteDetail := false
	if notes := strings.TrimSpace(humanNotes); notes != "" {
		b.WriteString("\n人工裁决说明：\n" + notes)
		wroteDetail = true
	}
	appendReview := func(label, decision, notes, risk string) {
		decision, notes, risk = strings.TrimSpace(decision), strings.TrimSpace(notes), strings.TrimSpace(risk)
		if decision == "" && notes == "" && risk == "" {
			return
		}
		b.WriteString("\n" + label)
		if decision != "" {
			b.WriteString("（" + reviewDecisionText(decision) + "）")
		}
		b.WriteString("：")
		if notes != "" {
			b.WriteString("\n" + notes)
		}
		if risk != "" {
			b.WriteString("\n主要风险：" + risk)
		}
		wroteDetail = true
	}
	appendReview("负责人审查", leaderDecision, leaderNotes, leaderRisk)
	appendReview("独立审查", reviewerDecision, reviewerNotes, reviewerRisk)
	if !wroteDetail {
		b.WriteString("\n请根据任务验收标准重新检查并修复问题。")
	}
	return strings.TrimSpace(b.String())
}

// reworkReviewEvidence rebuilds the latest review round for rework turns from
// the persisted review history. This guarantees the developer receives the
// complete review notes even if inbox truncation or legacy empty messages
// occurred.
func reworkReviewEvidence(req *protocol.ProjectRequirement, taskID string) string {
	var leader, reviewer, human *protocol.ProjectReview
	leaderIndex, reviewerIndex, humanIndex := -1, -1, -1
	for i := range req.Reviews {
		review := &req.Reviews[i]
		if review.TaskID != taskID {
			continue
		}
		switch review.ReviewerRole {
		case protocol.ProjectRoleLeader:
			leader, leaderIndex = review, i
		case protocol.ProjectRoleReviewer:
			reviewer, reviewerIndex = review, i
		case protocol.ProjectRoleUser:
			human, humanIndex = review, i
		}
	}
	if human != nil && (human.Decision != protocol.ReviewDecisionRework || humanIndex < leaderIndex || humanIndex < reviewerIndex) {
		human = nil
	}
	if leader == nil && reviewer == nil && human == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("本轮返工审查结果（必须逐项处理；修复并重新验证后再提交）：\n")
	appendReview := func(label string, review *protocol.ProjectReview) {
		if review == nil {
			return
		}
		b.WriteString(label)
		if review.Decision != "" {
			b.WriteString("（" + reviewDecisionText(review.Decision) + "）")
		}
		b.WriteString("：\n")
		if notes := strings.TrimSpace(review.Notes); notes != "" {
			b.WriteString(notes + "\n")
		} else {
			b.WriteString("（无补充说明）\n")
		}
		if risk := strings.TrimSpace(review.Risk); risk != "" {
			b.WriteString("主要风险：" + risk + "\n")
		}
	}
	appendReview("负责人审查", leader)
	appendReview("独立审查", reviewer)
	appendReview("人工裁决", human)
	return b.String()
}

func developerPrompt(req *protocol.ProjectRequirement, group protocol.ProjectGroup, task *protocol.ProjectTask, stage, inbox string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n项目需求：%s\n需求确认：\n%s\n验收标准：\n- %s\n", stage, req.Title, req.Spec, strings.Join(req.AcceptanceCriteria, "\n- "))
	if evidence := solutionDocumentEvidence(req); evidence != "" {
		b.WriteString(evidence)
	}
	business := group.ProjectType == protocol.ProjectTypeBusiness
	if business {
		fmt.Fprintf(&b, "当前任务 %s：%s\n说明：%s\n输入工作目录：%s\n输出目录：%s\n", task.ID, task.Title, task.Description, task.WorkDir, task.OutputDir)
	} else {
		fmt.Fprintf(&b, "当前任务 %s：%s\n说明：%s\n仓库：%s\n基线分支：%s\n任务分支：%s\n长期 worktree：%s\n", task.ID, task.Title, task.Description, task.RepositoryID, task.BaseBranch, task.BranchName, task.WorktreePath)
	}
	if len(task.AcceptanceCriteria) > 0 {
		b.WriteString("任务验收：\n- " + strings.Join(task.AcceptanceCriteria, "\n- ") + "\n")
	}
	if stage == stageRework {
		if evidence := reworkReviewEvidence(req, task.ID); evidence != "" {
			b.WriteString(evidence)
		}
	}
	if business {
		outputPath := joinWorkspacePath(group.WorkspaceRoot, task.OutputDir)
		fmt.Fprintf(&b, "当前是业务任务模式：输入工作目录为 %s，请只读取其中的业务数据和文档；不需要 Git、分支、commit 或 push。\n", task.WorkDir)
		fmt.Fprintf(&b, "本任务的独立输出目录为 %s；执行进程的当前目录已设为此目录。请只把本次任务创建的交付文件写入该目录，不要覆盖其他任务的输出，也不要修改输入目录中的文件。交付物类型按需求自行决定。\n", outputPath)
		b.WriteString("完成后请说明产出的文件路径、处理内容、结果和验证情况。\n")
	} else if task.BranchName == "" {
		b.WriteString("当前使用非 Git 普通目录模式：请直接在指定工作目录中完成实现、文档或数据处理并验证，不需要 git fetch、切换分支、commit 或 push。不要修改该工作目录之外的路径。\n")
		b.WriteString("完成后说明实际修改、产物和检查结果。\n")
	} else {
		repo := findRepo(group, task.RepositoryID)
		localRepository := repo != nil && strings.TrimSpace(repo.LocalPath) != "" && strings.TrimSpace(repo.RemoteURL) == ""
		if localRepository {
			if task.Kind == protocol.ProjectTaskKindConflictFix {
				b.WriteString("本任务是合并冲突修复。任务分支已在本地仓库创建；请在指定 worktree 中合并冲突来源分支，解决冲突、运行检查并提交，不需要 git fetch origin 或 push，不要直接修改集成分支。\n")
			}
			b.WriteString("请在指定的长期 worktree 中执行：任务分支已在本地仓库创建，直接 git switch 到任务分支（必要时使用 git checkout），完成实现和测试后本地 commit；不需要 git fetch origin 或 git push，不得 force-push，也不要修改集成分支。\n")
			b.WriteString("完成后说明实际修改、测试结果和提交 SHA。\n")
		} else {
			if task.Kind == protocol.ProjectTaskKindConflictFix {
				b.WriteString("本任务是合并冲突修复。拉取当前任务分支后合并冲突来源分支，在 worktree 内解决冲突、运行检查并 push 当前任务分支；不要直接修改集成分支。\n")
			}
			b.WriteString("请在指定的长期 worktree 中执行：git fetch origin，切换到任务分支（如本地不存在则从 origin 创建），完成实现和测试，提交并 push 到该任务分支；禁止 push 集成分支，禁止 force-push。\n")
			b.WriteString("完成后说明实际修改、测试结果和提交 SHA。\n")
		}
	}
	b.WriteString(messageBlockPrompt() + "\n")
	if inbox != "" {
		b.WriteString("未读消息：\n" + inbox + "\n")
	}
	return b.String()
}

func (s *Service) finishDeveloperTurn(requirementID, taskID string, outcome turnOutcome) {
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirementLocked(context.Background(), requirementID)
	if err != nil || req.Terminal() {
		s.mu.Unlock()
		return
	}
	task := findTask(&req, taskID)
	if task == nil || task.Status == protocol.TaskStatusCanceled || (task.Status == protocol.TaskStatusBlocked && task.BlockedReason == "attempt_canceled") || (task.Status == protocol.TaskStatusRetrying && task.BlockedReason == "auto_retry") {
		s.mu.Unlock()
		return
	}
	task.TurnActive = false
	task.TurnID = ""
	task.WaitingApproval = false
	task.ProgressWarningAt = nil
	task.LastProgressAt = s.now()
	req.LastProgressAt = s.now()
	if strings.TrimSpace(outcome.Text) != "" {
		task.ExecutionSummary = strings.TrimSpace(outcome.Text)
		s.appendMessage(&req, protocol.ProjectRoleDeveloper, task.AssigneeAgentID, protocol.ProjectRoleLeader, req.LeaderAgentID, task.ID, outcome.Text)
		s.appendDeveloperMessages(&req, group, task.AssigneeAgentID, task.ID, outcome.Text)
	}
	if outcome.Status != protocol.EndDone {
		message := outcome.Error
		if message == "" {
			message = "执行未完成：" + outcome.Status
		}
		task.Error = message
		delay, retry := s.scheduleAutoRetryLocked(&req, task, message)
		_ = s.saveRequirementLocked(context.Background(), &req)
		if retry {
			s.scheduleRetryAfter(requirementID, task.ID, delay)
		}
		s.mu.Unlock()
		return
	}
	task.DeliverablePaths = append([]string(nil), outcome.Deliverables...)
	task.Status = protocol.TaskStatusChecks
	task.ReviewStatus = "awaiting_checks"
	task.LeaderDecision, task.ReviewerDecision = "", ""
	task.LeaderNotes, task.ReviewerNotes = "", ""
	task.Error = ""
	task.BlockedReason = ""
	_ = s.saveRequirementLocked(context.Background(), &req)
	s.mu.Unlock()
	go func() { _ = s.checkAndReview(context.Background(), requirementID, taskID) }()
}

func (s *Service) checkAndReview(ctx context.Context, requirementID, taskID string) error {
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirementLocked(ctx, requirementID)
	s.mu.Unlock()
	if err != nil || req.Terminal() {
		return err
	}
	task := findTask(&req, taskID)
	if task == nil || task.Status != protocol.TaskStatusChecks || task.TurnActive {
		return nil
	}
	var info BranchInfo
	var checks []protocol.TaskCheckResult
	if group.ProjectType == protocol.ProjectTypeBusiness {
		info = BranchInfo{DiffSummary: "业务任务输出目录: " + task.OutputDir}
		checks = []protocol.TaskCheckResult{}
	} else {
		repo := findRepo(group, task.RepositoryID)
		if repo == nil {
			return s.blockTask(requirementID, taskID, "repository_missing", "任务仓库不存在")
		}
		var err error
		info, err = s.git.InspectBranch(ctx, *repo, task.BaseBranch, task.BranchName)
		if err != nil {
			return s.failTaskInfrastructure(requirementID, taskID, "branch_unavailable", err.Error())
		}
		checks, err = s.git.RunChecks(ctx, *repo, task.BranchName)
		if err != nil {
			return s.failTaskInfrastructure(requirementID, taskID, "checks_failed", err.Error())
		}
	}
	s.mu.Lock()
	req, _, err = s.loadOwnedRequirementLocked(ctx, requirementID)
	if err != nil || req.Terminal() {
		s.mu.Unlock()
		return err
	}
	task = findTask(&req, taskID)
	if task == nil || task.Status != protocol.TaskStatusChecks {
		s.mu.Unlock()
		return nil
	}
	task.CommitSHA = info.CommitSHA
	task.DiffSummary = info.DiffSummary
	task.CheckResults = checks
	task.LastProgressAt = s.now()
	checkPassed := true
	for _, check := range checks {
		if !check.Passed {
			checkPassed = false
			break
		}
	}
	if !checkPassed {
		task.Status = protocol.TaskStatusRework
		task.ReworkCount++
		task.ReviewStatus = "checks_failed"
		task.Error = "自动检查未通过"
		task.LeaderDecision, task.ReviewerDecision = "", ""
		s.appendMessage(&req, protocol.ProjectRoleLeader, req.LeaderAgentID, protocol.ProjectRoleDeveloper, task.AssigneeAgentID, task.ID, "自动检查未通过，请修复："+task.DiffSummary)
		_ = s.saveRequirementLocked(ctx, &req)
		s.mu.Unlock()
		return s.advanceRequirement(context.Background(), requirementID)
	}
	task.Status = protocol.TaskStatusChecks
	task.ReviewStatus = "checks_passed"
	task.Error = ""
	task.BlockedReason = ""
	_ = s.saveRequirementLocked(ctx, &req)
	s.mu.Unlock()
	return s.advanceRequirement(context.Background(), requirementID)
}

func (s *Service) startReviewTurnLocked(ctx context.Context, req *protocol.ProjectRequirement, group protocol.ProjectGroup, task *protocol.ProjectTask, role string) error {
	agentID := ""
	sessionID := ""
	if role == protocol.ProjectRoleLeader {
		agentID = req.LeaderAgentID
		sessionID = req.LeaderSessionID
		task.Status = protocol.TaskStatusLeaderReview
	} else {
		for _, m := range group.Members {
			if m.Role == protocol.ProjectRoleReviewer {
				agentID = m.AgentID
				break
			}
		}
		sessionID = req.ReviewerSessionID
		task.Status = protocol.TaskStatusReviewerReview
	}
	if agentID == "" {
		return fmt.Errorf("%w: project reviewer is missing", protocol.ErrConflict)
	}
	agent, err := s.st.AgentByID(ctx, agentID)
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
	created := sessionID == ""
	sessionID, err = s.ensureProjectSession(ctx, req.OwnerUserID, agentID, sessionID, "项目审查 · "+req.Title)
	if err != nil {
		return err
	}
	if created {
		if err := s.linkSession(ctx, sessionID, req.ID); err != nil {
			return err
		}
	}
	if role == protocol.ProjectRoleLeader {
		req.LeaderSessionID = sessionID
	} else {
		req.ReviewerSessionID = sessionID
	}
	business := group.ProjectType == protocol.ProjectTypeBusiness
	var repo *protocol.ProjectRepository
	diff := BranchInfo{}
	if business {
		diff = BranchInfo{DiffSummary: "业务任务输出目录: " + task.OutputDir}
	} else {
		repo = findRepo(group, task.RepositoryID)
		if repo == nil {
			return fmt.Errorf("%w: task repository missing", protocol.ErrConflict)
		}
		var inspectErr error
		diff, inspectErr = s.git.InspectBranch(ctx, *repo, task.BaseBranch, task.BranchName)
		if inspectErr != nil {
			return inspectErr
		}
	}
	inbox := s.takeInbox(req, agentID, role)
	prompt := reviewPrompt(req, group, task, repo, diff, checksSummary(task.CheckResults), role, inbox)
	task.TurnActive = true
	task.WaitingApproval = false
	task.ProgressWarningAt = nil
	task.LastProgressAt = s.now()
	turn, err := s.startTurnLocked(ctx, chatrunner.Request{
		User: user, Agent: agent, Prompt: prompt, SessionID: sessionID,
		Project: true, AllowTools: true, Workdir: "",
	}, req.ID, task.ID, turnKey(req.ID, task.ID), func(outcome turnOutcome) {
		s.finishReviewTurn(req.ID, task.ID, role, outcome)
	})
	if err != nil {
		task.TurnActive = false
		task.Status = protocol.TaskStatusChecks
		return err
	}
	task.TurnID = turn.turnID
	return nil
}

func reviewPrompt(req *protocol.ProjectRequirement, group protocol.ProjectGroup, task *protocol.ProjectTask, repo *protocol.ProjectRepository, diff BranchInfo, checks, role, inbox string) string {
	taskKind := ""
	if role == protocol.ProjectRoleLeader {
		taskKind = stageLeaderReview
	} else {
		taskKind = stageReviewerReview
	}
	roleRule := "你是项目负责人，负责审查任务结果。"
	if role == protocol.ProjectRoleReviewer {
		roleRule = "你是独立审查 Agent。只向负责人提交审查结论，不能直接联系执行 Agent；发现返工必须写清原因。"
	}
	evidence := ""
	if group.ProjectType == protocol.ProjectTypeBusiness {
		var deliverables strings.Builder
		if len(task.DeliverablePaths) == 0 {
			deliverables.WriteString("（未发现输出文件）")
		} else {
			for _, path := range task.DeliverablePaths {
				deliverables.WriteString("- " + path + "\n")
			}
		}
		if task.ExecutionSummary == "" {
			evidence = fmt.Sprintf("当前是业务任务模式，没有 Git 分支或 diff。审查不需要访问文件系统，也不需要与执行 Agent 共享目录。\n任务输出目录（相对输入工作目录）：%s\n实际交付物清单（Runner 扫描）：\n%s", task.OutputDir, deliverables.String())
		} else {
			evidence = fmt.Sprintf("当前是业务任务模式，没有 Git 分支或 diff。审查不需要访问文件系统，也不需要与执行 Agent 共享目录。\n任务输出目录（相对输入工作目录）：%s\n执行结果：\n%s\n实际交付物清单（Runner 扫描）：\n%s", task.OutputDir, task.ExecutionSummary, deliverables.String())
		}
	} else if repo == nil || task.BranchName == "" {
		evidence = fmt.Sprintf("工作目录：%s\n当前为非 Git 普通目录模式，无分支、commit 和 Git Diff；请结合任务结果与工作目录内容进行只读审查，不要修改文件。\n", task.WorktreePath)
	} else {
		evidence = fmt.Sprintf("仓库：%s，分支：%s，commit：%s，领先基线：%d\nDiff 摘要：\n%s\nDiff 内容：\n%s\n", repo.ID, task.BranchName, diff.CommitSHA, diff.Ahead, diff.DiffSummary, diff.DiffPatch)
	}
	taskCriteria := strings.Join(task.AcceptanceCriteria, "；")
	if taskCriteria == "" {
		taskCriteria = "无额外任务验收标准"
	}
	solution := solutionDocumentEvidence(req)
	return fmt.Sprintf(`%s
%s
需求：%s
需求确认：%s
验收标准：%s
%s任务：%s %s
任务说明：%s
任务验收：%s
%s检查结果：%s
未读消息：
%s
请只输出 JSON：{"decision":"approve|rework","notes":"审查说明","risk":"主要风险"}。不要写代码，不要假定未展示的证据。`,
		taskKind, roleRule, req.Title, req.Spec, strings.Join(req.AcceptanceCriteria, "；"), solution, task.ID, task.Title, task.Description, taskCriteria,
		evidence, checks, inbox)
}

func checksSummary(results []protocol.TaskCheckResult) string {
	if len(results) == 0 {
		return "无配置检查"
	}
	var lines []string
	for _, r := range results {
		state := "通过"
		if !r.Passed {
			state = "失败"
		}
		lines = append(lines, fmt.Sprintf("%s:%s(exit=%d)", r.Name, state, r.ExitCode))
	}
	return strings.Join(lines, "；")
}

func (s *Service) finishReviewTurn(requirementID, taskID, role string, outcome turnOutcome) {
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirementLocked(context.Background(), requirementID)
	if err != nil || req.Terminal() {
		s.mu.Unlock()
		return
	}
	task := findTask(&req, taskID)
	if task == nil {
		s.mu.Unlock()
		return
	}
	task.TurnActive = false
	task.TurnID = ""
	task.WaitingApproval = false
	task.ProgressWarningAt = nil
	task.LastProgressAt = s.now()
	if outcome.Status != protocol.EndDone {
		task.Status = protocol.TaskStatusBlocked
		task.BlockedReason = "review_failed"
		task.Error = outcome.Error
		req.Status = protocol.RequirementStatusBlocked
		req.BlockReason = "review_failed"
		s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, taskID, "审查 Turn 失败："+outcome.Error)
		_ = s.saveRequirementLocked(context.Background(), &req)
		s.mu.Unlock()
		return
	}
	review, err := parseReviewResponse(outcome.Text)
	if err != nil {
		task.Status = protocol.TaskStatusBlocked
		task.BlockedReason = "review_invalid"
		task.Error = err.Error()
		req.Status = protocol.RequirementStatusBlocked
		req.BlockReason = "review_invalid"
		s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, taskID, "无法解析审查结论："+err.Error())
		_ = s.saveRequirementLocked(context.Background(), &req)
		s.mu.Unlock()
		return
	}
	reviewerID := req.LeaderAgentID
	if role == protocol.ProjectRoleReviewer {
		for _, member := range group.Members {
			if member.Role == protocol.ProjectRoleReviewer {
				reviewerID = member.AgentID
				break
			}
		}
		if req.LeaderAgentID != "" {
			// The independent reviewer communicates only with the leader.
			s.appendMessage(&req, protocol.ProjectRoleReviewer, reviewerID, protocol.ProjectRoleLeader, req.LeaderAgentID, taskID, review.Decision+": "+review.Notes)
		}
	}
	if role == protocol.ProjectRoleLeader {
		task.LeaderDecision = review.Decision
		task.LeaderNotes = review.Notes
		task.ReviewStatus = "leader_" + review.Decision
	} else {
		task.ReviewerDecision = review.Decision
		task.ReviewerNotes = review.Notes
		task.ReviewStatus = "reviewer_" + review.Decision
	}
	req.Reviews = append(req.Reviews, protocol.ProjectReview{
		ID: protocol.NewID("rv"), TaskID: taskID, ReviewerAgentID: reviewerID, ReviewerRole: role,
		Decision: review.Decision, Notes: review.Notes, Risk: review.Risk, CreatedAt: s.now(),
	})
	task.Status = protocol.TaskStatusChecks
	_ = s.saveRequirementLocked(context.Background(), &req)
	s.mu.Unlock()
	_ = s.advanceRequirement(context.Background(), requirementID)
}

func (s *Service) scheduleAutoRetryLocked(req *protocol.ProjectRequirement, task *protocol.ProjectTask, message string) (time.Duration, bool) {
	if task.AutoRetries >= s.opts.AutoRetryLimit {
		task.Status = protocol.TaskStatusBlocked
		task.BlockedReason = "retry_exhausted"
		task.Error = message
		s.appendMessage(req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, task.ID, "任务自动重试耗尽："+message)
		return 0, false
	}
	task.AutoRetries++
	task.Status = protocol.TaskStatusRetrying
	task.BlockedReason = "auto_retry"
	task.Error = message
	delay := time.Duration(0)
	idx := task.AutoRetries - 1
	if idx < len(s.opts.RetryBackoff) {
		delay = s.opts.RetryBackoff[idx]
	} else if len(s.opts.RetryBackoff) > 0 {
		delay = s.opts.RetryBackoff[len(s.opts.RetryBackoff)-1]
	}
	s.appendMessage(req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleDeveloper, task.AssigneeAgentID, task.ID, "任务将在退避后自动重试："+message)
	return delay, true
}

func (s *Service) scheduleRetryAfter(requirementID, taskID string, delay time.Duration) {
	key := requirementID + ":" + taskID
	if timer := s.timers[key]; timer != nil {
		timer.Stop()
	}
	s.timers[key] = time.AfterFunc(delay, func() {
		s.mu.Lock()
		delete(s.timers, key)
		req, _, err := s.loadOwnedRequirementLocked(context.Background(), requirementID)
		if err == nil && !req.Terminal() {
			if task := findTask(&req, taskID); task != nil && task.Status == protocol.TaskStatusRetrying {
				task.Status = protocol.TaskStatusReady
				task.BlockedReason = ""
				_ = s.saveRequirementLocked(context.Background(), &req)
			}
		}
		s.mu.Unlock()
		_ = s.advanceRequirement(context.Background(), requirementID)
	})
}

func (s *Service) failTaskInfrastructure(requirementID, taskID, reason, message string) error {
	s.mu.Lock()
	req, _, err := s.loadOwnedRequirementLocked(context.Background(), requirementID)
	if err != nil || req.Terminal() {
		s.mu.Unlock()
		return err
	}
	task := findTask(&req, taskID)
	if task == nil {
		s.mu.Unlock()
		return protocol.ErrNotFound
	}
	task.Status = protocol.TaskStatusBlocked
	task.BlockedReason = reason
	task.Error = message
	task.TurnActive = false
	s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, taskID, message)
	err = s.saveRequirementLocked(context.Background(), &req)
	s.mu.Unlock()
	return err
}

func (s *Service) blockTask(requirementID, taskID, reason, message string) error {
	return s.failTaskInfrastructure(requirementID, taskID, reason, message)
}

func (s *Service) integrateRequirement(ctx context.Context, requirementID string) error {
	s.mu.Lock()
	if s.integrating[requirementID] {
		s.mu.Unlock()
		return nil
	}
	s.integrating[requirementID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.integrating, requirementID)
		s.mu.Unlock()
	}()

	req, group, err := s.loadOwnedRequirementLocked(ctx, requirementID)
	if err != nil {
		return err
	}
	if req.Terminal() || req.Status != protocol.RequirementStatusIntegrating {
		return nil
	}
	if group.ProjectType == protocol.ProjectTypeBusiness {
		_, _, err = s.mutateProjectRequirement(ctx, requirementID, func(current *protocol.ProjectRequirement, _ *protocol.ProjectGroup) (bool, error) {
			if current.Terminal() {
				return false, nil
			}
			for _, task := range current.Tasks {
				if task.Status == protocol.TaskStatusSucceeded {
					current.MergedTaskIDs = appendUniqueIDs(current.MergedTaskIDs, task.ID)
				}
			}
			current.Conflict = nil
			current.Status = protocol.RequirementStatusVerifying
			current.Phase = protocol.ProjectPhaseHumanVerification
			current.BlockReason = ""
			s.appendMessage(current, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, "", "", "任务已完成，等待人工功能验证。")
			return true, nil
		})
		return err
	}
	merged := map[string]bool{}
	for _, id := range req.MergedTaskIDs {
		merged[id] = true
	}
	if req.Conflict != nil && req.Conflict.FixTaskID != "" {
		fixTask := findTask(&req, req.Conflict.FixTaskID)
		if fixTask == nil || fixTask.Status != protocol.TaskStatusSucceeded {
			return nil
		}
		conflict := *req.Conflict
		repo := findRepo(group, conflict.RepositoryID)
		if repo == nil {
			return s.markRequirementBlocked(requirementID, "repository_missing", "冲突仓库不存在")
		}
		result, err := s.git.MergeBranch(ctx, *repo, conflict.TargetBranch, conflict.FixBranch)
		if err != nil {
			return s.markRequirementBlocked(requirementID, "merge_failed", err.Error())
		}
		if result.Conflict {
			return s.updateConflict(requirementID, conflict.OriginalTaskID, conflict.FixBranch, result.ConflictFiles)
		}
		_, _, err = s.mutateProjectRequirement(ctx, requirementID, func(current *protocol.ProjectRequirement, _ *protocol.ProjectGroup) (bool, error) {
			if current.Terminal() {
				return false, nil
			}
			current.MergedTaskIDs = appendUniqueIDs(current.MergedTaskIDs, conflict.OriginalTaskID, conflict.FixTaskID)
			current.Conflict = nil
			return true, nil
		})
		if err != nil {
			return err
		}
		merged[conflict.OriginalTaskID] = true
		merged[conflict.FixTaskID] = true
	}

	for {
		req, group, err = s.loadOwnedRequirementLocked(ctx, requirementID)
		if err != nil {
			return err
		}
		if req.Terminal() || req.Status != protocol.RequirementStatusIntegrating {
			return nil
		}
		var next *protocol.ProjectTask
		for i := range req.Tasks {
			task := &req.Tasks[i]
			if task.Kind == protocol.ProjectTaskKindDevelopment && task.Status == protocol.TaskStatusSucceeded && !merged[task.ID] {
				next = task
				break
			}
		}
		if next == nil {
			break
		}
		repo := findRepo(group, next.RepositoryID)
		if repo == nil {
			return s.markRequirementBlocked(requirementID, "repository_missing", "任务仓库不存在")
		}
		target := repo.IntegrationBranch
		if target == "" {
			target = repo.DefaultBranch
		}
		result, err := s.git.MergeBranch(ctx, *repo, target, next.BranchName)
		if err != nil {
			return s.markRequirementBlocked(requirementID, "merge_failed", err.Error())
		}
		if result.Conflict {
			return s.updateConflict(requirementID, next.ID, next.BranchName, result.ConflictFiles)
		}
		_, _, err = s.mutateProjectRequirement(ctx, requirementID, func(current *protocol.ProjectRequirement, _ *protocol.ProjectGroup) (bool, error) {
			if current.Terminal() {
				return false, nil
			}
			current.MergedTaskIDs = appendUniqueIDs(current.MergedTaskIDs, next.ID)
			return true, nil
		})
		if err != nil {
			return err
		}
		merged[next.ID] = true
	}

	req, group, err = s.loadOwnedRequirementLocked(ctx, requirementID)
	if err != nil || req.Terminal() {
		return err
	}
	usedRepos := map[string]protocol.ProjectRepository{}
	for _, task := range req.Tasks {
		if repo := findRepo(group, task.RepositoryID); repo != nil {
			usedRepos[repo.ID] = *repo
		}
	}
	verifyBranch := "project/" + req.ID + "/verify"
	verifyBranches := map[string]string{}
	verifyCommits := map[string]string{}
	for id, repo := range usedRepos {
		target := repo.IntegrationBranch
		if target == "" {
			target = repo.DefaultBranch
		}
		sha, err := s.git.CreateVerifyBranch(ctx, repo, target, verifyBranch)
		if err != nil {
			return s.markRequirementBlocked(requirementID, "verify_branch_failed", err.Error())
		}
		if sha == "" {
			continue
		}
		verifyBranches[id] = verifyBranch
		verifyCommits[id] = sha
	}
	hasEnvironments := len(group.Environments) > 0
	_, _, err = s.mutateProjectRequirement(ctx, requirementID, func(current *protocol.ProjectRequirement, _ *protocol.ProjectGroup) (bool, error) {
		if current.Terminal() {
			return false, nil
		}
		current.VerifyBranches = verifyBranches
		current.VerifyCommits = verifyCommits
		if hasEnvironments {
			current.Status = protocol.RequirementStatusDeploying
			current.Phase = protocol.ProjectPhaseDeployment
		} else {
			current.Status = protocol.RequirementStatusVerifying
			current.Phase = protocol.ProjectPhaseHumanVerification
			current.BlockReason = ""
			if len(verifyBranches) > 0 {
				s.appendMessage(current, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, "", "", "分支已合并并创建验证分支，等待人工功能验证。")
			} else {
				s.appendMessage(current, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, "", "", "任务已完成，等待人工功能验证。")
			}
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	if !hasEnvironments {
		return nil
	}
	var deployments []protocol.ProjectDeployment
	var deployErr error
	for _, env := range group.Environments {
		for repoID, branch := range verifyBranches {
			result, err := s.deploy.Deploy(ctx, env, DeploymentRequest{
				GroupID: group.ID, RequirementID: req.ID, RepositoryID: repoID, Branch: branch, CommitSHA: verifyCommits[repoID],
			})
			deployment := protocol.ProjectDeployment{
				ID: protocol.NewID("dep"), EnvironmentID: env.ID, EnvironmentName: env.Name,
				RepositoryID: repoID, Branch: branch, CommitSHA: verifyCommits[repoID], CreatedAt: s.now(), UpdatedAt: s.now(),
			}
			if err != nil {
				deployment.Status = protocol.DeploymentStatusFailed
				deployment.Error = err.Error()
				deployments = append(deployments, deployment)
				deployErr = err
				break
			}
			deployment.Status = result.Status
			deployment.DeploymentID = result.DeploymentID
			deployment.URL = result.URL
			deployment.Error = result.Message
			deployments = append(deployments, deployment)
		}
		if deployErr != nil {
			break
		}
	}
	msg := "部署已完成，等待人工功能验证。"
	if deployErr != nil {
		msg = "部署失败：" + deployErr.Error()
	}
	_, _, err = s.mutateProjectRequirement(ctx, requirementID, func(current *protocol.ProjectRequirement, _ *protocol.ProjectGroup) (bool, error) {
		if current.Terminal() {
			return false, nil
		}
		current.Deployments = append(current.Deployments, deployments...)
		if deployErr != nil {
			current.Status = protocol.RequirementStatusBlocked
			current.BlockReason = "deployment_failed"
			s.appendMessage(current, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, current.LeaderAgentID, "", msg)
		} else {
			current.Status = protocol.RequirementStatusVerifying
			current.Phase = protocol.ProjectPhaseHumanVerification
			current.BlockReason = ""
			s.appendMessage(current, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, "", "", msg)
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	return deployErr
}

func (s *Service) mutateProjectRequirement(ctx context.Context, requirementID string, fn func(*protocol.ProjectRequirement, *protocol.ProjectGroup) (bool, error)) (protocol.ProjectRequirement, protocol.ProjectGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, group, err := s.loadOwnedRequirementLocked(ctx, requirementID)
	if err != nil {
		return req, group, err
	}
	changed, err := fn(&req, &group)
	if err != nil {
		return req, group, err
	}
	if !changed {
		return req, group, nil
	}
	if err := s.saveRequirementLocked(ctx, &req); err != nil {
		return req, group, err
	}
	return req, group, nil
}

func appendUniqueIDs(ids []string, extra ...string) []string {
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	out := append([]string(nil), ids...)
	for _, id := range extra {
		if id != "" && !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	return out
}

func (s *Service) markRequirementBlocked(requirementID, reason, message string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, _, err := s.loadOwnedRequirementLocked(context.Background(), requirementID)
	if err != nil {
		return err
	}
	req.Status = protocol.RequirementStatusBlocked
	req.BlockReason = reason
	s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, "", message)
	return s.saveRequirementLocked(context.Background(), &req)
}

func (s *Service) updateConflict(requirementID, originalTaskID, sourceBranch string, files []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, _, err := s.loadOwnedRequirementLocked(context.Background(), requirementID)
	if err != nil {
		return err
	}
	task := findTask(&req, originalTaskID)
	if task == nil {
		return protocol.ErrNotFound
	}
	target := ""
	if req.Conflict != nil && req.Conflict.TargetBranch != "" {
		target = req.Conflict.TargetBranch
	}
	if target == "" {
		target = task.BaseBranch
	}
	req.Conflict = &protocol.ProjectConflict{RepositoryID: task.RepositoryID, TargetBranch: target, SourceBranches: []string{sourceBranch}, ConflictFiles: append([]string(nil), files...), OriginalTaskID: originalTaskID, CreatedAt: s.now()}
	req.Status = protocol.RequirementStatusConflict
	req.Phase = protocol.ProjectPhaseIntegration
	req.BlockReason = "merge_conflict"
	s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, "", originalTaskID, "合并冲突："+strings.Join(files, ", ")+"。等待人工指定其他 Agent 修复。")
	return s.saveRequirementLocked(context.Background(), &req)
}

func (s *Service) AssignConflictFixer(ctx context.Context, user protocol.User, requirementID, agentID string) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	req, group, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		s.mu.Unlock()
		return req, err
	}
	if req.Status != protocol.RequirementStatusConflict || req.Conflict == nil {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: requirement has no merge conflict", protocol.ErrConflict)
	}
	member := findMember(group, agentID)
	if member == nil || member.Role != protocol.ProjectRoleDeveloper {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: conflict fixer must be a project developer", protocol.ErrBadRequest)
	}
	if original := findTask(&req, req.Conflict.OriginalTaskID); original != nil && original.AssigneeAgentID == agentID {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: original task developer cannot fix its own merge conflict", protocol.ErrConflict)
	}
	worktree, ok := findDeveloperWorktree(group, agentID, req.Conflict.RepositoryID)
	if !ok || worktree == "" {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: fixer has no worktree for conflict repository", protocol.ErrConflict)
	}
	count := 0
	for _, task := range req.Tasks {
		if task.Kind == protocol.ProjectTaskKindConflictFix {
			count++
		}
	}
	fixID := fmt.Sprintf("CF%d", count+1)
	branch := "project/" + req.ID + "/conflict-" + fixID
	fixTask := protocol.ProjectTask{
		ID: fixID, Kind: protocol.ProjectTaskKindConflictFix, Title: "解决合并冲突", Description: "合并 " + strings.Join(req.Conflict.SourceBranches, ", ") + " 到 " + req.Conflict.TargetBranch + "，解决冲突文件：" + strings.Join(req.Conflict.ConflictFiles, ", "),
		RepositoryID: req.Conflict.RepositoryID, AssigneeAgentID: agentID, WorktreePath: worktree,
		BaseBranch: req.Conflict.TargetBranch, BranchName: branch, Status: protocol.TaskStatusPending, LastProgressAt: s.now(), CreatedAt: s.now(), UpdatedAt: s.now(),
	}
	req.Tasks = append(req.Tasks, fixTask)
	req.Conflict.FixerAgentID = agentID
	req.Conflict.FixTaskID = fixID
	req.Conflict.FixBranch = branch
	req.Status = protocol.RequirementStatusExecuting
	req.Phase = protocol.ProjectPhaseTaskExecution
	req.BlockReason = ""
	s.appendMessage(&req, protocol.ProjectRoleUser, user.ID, protocol.ProjectRoleLeader, req.LeaderAgentID, fixID, "人工指定 "+agentID+" 修复合并冲突")
	if err := s.saveRequirementLocked(ctx, &req); err != nil {
		s.mu.Unlock()
		return req, err
	}
	s.mu.Unlock()
	_ = s.advanceRequirement(context.Background(), req.ID)
	return req, nil
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		if m[k] {
			out = append(out, k)
		}
	}
	return out
}
