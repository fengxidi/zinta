package project

import (
	"context"
	"fmt"
	"time"

	"zinta/internal/protocol"
)

func timePtr(t time.Time) *time.Time { return &t }

// RunMonitor runs periodic inactivity detection until ctx is canceled.
func (s *Service) RunMonitor(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.MonitorOnce(ctx); err != nil {
				s.opts.Logger.Warn("project: monitor failed", "error", err)
			}
		}
	}
}

func (s *Service) retryDelay(retry int) time.Duration {
	if len(s.opts.RetryBackoff) == 0 {
		return 0
	}
	idx := retry - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(s.opts.RetryBackoff) {
		idx = len(s.opts.RetryBackoff) - 1
	}
	return s.opts.RetryBackoff[idx]
}

// MonitorOnce applies progress warnings and hard-stall handling. Waiting for
// human input, approvals or dependencies is never considered a stall.
func (s *Service) MonitorOnce(ctx context.Context) error {
	s.mu.Lock()
	reqs, err := s.st.ActiveProjectRequirements(ctx)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	now := s.now()
	type retryEntry struct {
		requirementID string
		taskID        string
		delay         time.Duration
	}
	delays := map[string]retryEntry{}
	for i := range reqs {
		req := reqs[i]
		changed := false
		if req.LeaderTurnID != "" && !req.WaitingApproval {
			last := req.LastProgressAt
			if last.IsZero() {
				last = req.UpdatedAt
			}
			age := now.Sub(last)
			if age >= s.opts.StallThreshold {
				s.cancelLiveTurnLocked(turnKey(req.ID, ""))
				req.LeaderTurnID = ""
				req.WaitingApproval = false
				req.ProgressWarningAt = timePtr(now)
				switch req.Status {
				case protocol.RequirementStatusPlanning:
					req.Status = protocol.RequirementStatusPlanPending
					req.Phase = protocol.ProjectPhaseLeaderPlan
					req.PlanError = "负责人长时间无进展，规划已停止；可编辑计划或重新确认需求"
				case protocol.RequirementStatusClarifying:
					req.Status = protocol.RequirementStatusSpecPending
					req.Phase = protocol.ProjectPhaseLeaderDiscussion
				default:
					req.Status = protocol.RequirementStatusBlocked
					req.BlockReason = "leader_stalled"
				}
				s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, "", "负责人长时间无进展，当前 Turn 已停止，等待人工处理。")
				changed = true
			} else if age >= s.opts.ProgressWarning && req.ProgressWarningAt == nil {
				req.ProgressWarningAt = timePtr(now)
				s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, "", "负责人长时间无进展，已发出预警。")
				changed = true
			}
		}
		for j := range req.Tasks {
			task := &req.Tasks[j]
			if !task.TurnActive || task.WaitingApproval {
				continue
			}
			last := task.LastProgressAt
			if last.IsZero() {
				last = req.LastProgressAt
			}
			age := now.Sub(last)
			switch {
			case age >= s.opts.StallThreshold:
				s.cancelLiveTurnLocked(turnKey(req.ID, task.ID))
				task.TurnActive = false
				task.WaitingApproval = false
				task.LastProgressAt = now
				if task.ProgressWarningAt == nil {
					task.ProgressWarningAt = timePtr(now)
				}
				delay, retry := s.scheduleAutoRetryLocked(&req, task, "任务长时间无进展，已停止当前尝试")
				if retry {
					delays[req.ID+":"+task.ID] = retryEntry{requirementID: req.ID, taskID: task.ID, delay: delay}
				}
				changed = true
			case age >= s.opts.ProgressWarning && task.ProgressWarningAt == nil:
				task.ProgressWarningAt = timePtr(now)
				s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, task.ID, "任务长时间无进展，已发出预警。")
				changed = true
			}
		}
		if changed {
			req.LastProgressAt = now
			req.Version++
			req.UpdatedAt = now
			if err := s.st.SaveProjectRequirement(ctx, req, req.Version-1); err != nil {
				s.mu.Unlock()
				return err
			}
		}
	}
	s.mu.Unlock()
	for _, entry := range delays {
		s.scheduleRetryAfter(entry.requirementID, entry.taskID, entry.delay)
	}
	return nil
}

func (s *Service) CancelAttempt(ctx context.Context, user protocol.User, requirementID, taskID string) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, _, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		return req, err
	}
	task := findTask(&req, taskID)
	if task == nil {
		return req, protocol.ErrNotFound
	}
	if !task.TurnActive {
		return req, fmt.Errorf("%w: task has no active attempt", protocol.ErrConflict)
	}
	task.Status = protocol.TaskStatusBlocked
	task.BlockedReason = "attempt_canceled"
	task.Error = "人工取消了当前尝试"
	task.TurnActive = false
	task.WaitingApproval = false
	task.LastProgressAt = s.now()
	s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, user.ID, taskID, "人工取消了当前任务尝试，分支和工作目录保留。")
	s.cancelLiveTurnLocked(turnKey(req.ID, taskID))
	if err := s.saveRequirementLocked(ctx, &req); err != nil {
		return req, err
	}
	return req, nil
}

func (s *Service) CancelTask(ctx context.Context, user protocol.User, requirementID, taskID string) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, _, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		return req, err
	}
	if req.Terminal() {
		return req, fmt.Errorf("%w: requirement is terminal", protocol.ErrConflict)
	}
	task := findTask(&req, taskID)
	if task == nil {
		return req, protocol.ErrNotFound
	}
	if task.Status == protocol.TaskStatusSucceeded || task.Status == protocol.TaskStatusCanceled {
		return req, fmt.Errorf("%w: task is already terminal", protocol.ErrConflict)
	}
	if task.TurnActive {
		s.cancelLiveTurnLocked(turnKey(req.ID, taskID))
	}
	task.Status = protocol.TaskStatusCanceled
	task.TurnActive = false
	task.WaitingApproval = false
	task.BlockedReason = "canceled"
	task.Error = "人工取消任务"
	task.LastProgressAt = s.now()
	for i := range req.Tasks {
		dependent := &req.Tasks[i]
		if dependent.ID == task.ID || dependent.Status == protocol.TaskStatusSucceeded || dependent.Status == protocol.TaskStatusCanceled {
			continue
		}
		for _, dep := range dependent.DependsOn {
			if dep == task.ID {
				dependent.Status = protocol.TaskStatusBlocked
				dependent.BlockedReason = "dependency_canceled"
				dependent.Error = "依赖任务已取消"
			}
		}
	}
	s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, user.ID, taskID, "人工取消了任务 "+taskID)
	if err := s.saveRequirementLocked(ctx, &req); err != nil {
		return req, err
	}
	return req, nil
}

func (s *Service) CancelRequirement(ctx context.Context, user protocol.User, requirementID string) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req, _, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		return req, err
	}
	if req.Terminal() {
		return req, nil
	}
	req.Status = protocol.RequirementStatusCanceled
	req.Phase = protocol.ProjectPhaseDone
	req.BlockReason = ""
	req.LeaderTurnID = ""
	req.WaitingApproval = false
	s.cancelLiveTurnLocked(turnKey(req.ID, ""))
	for i := range req.Tasks {
		task := &req.Tasks[i]
		if task.Status == protocol.TaskStatusSucceeded || task.Status == protocol.TaskStatusCanceled {
			continue
		}
		if task.TurnActive {
			s.cancelLiveTurnLocked(turnKey(req.ID, task.ID))
		}
		task.Status = protocol.TaskStatusCanceled
		task.TurnActive = false
		task.WaitingApproval = false
		task.BlockedReason = "canceled"
		task.Error = "人工取消需求"
	}
	s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleUser, user.ID, "", "人工取消了整个需求，已推送分支保留用于审计。")
	if err := s.saveRequirementLocked(ctx, &req); err != nil {
		return req, err
	}
	return req, nil
}

func (s *Service) RetryTask(ctx context.Context, user protocol.User, requirementID, taskID string) (protocol.ProjectRequirement, error) {
	s.mu.Lock()
	req, _, err := s.loadOwnedRequirement(ctx, user.ID, requirementID)
	if err != nil {
		s.mu.Unlock()
		return req, err
	}
	if req.Terminal() {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: requirement is terminal", protocol.ErrConflict)
	}
	task := findTask(&req, taskID)
	if task == nil {
		s.mu.Unlock()
		return req, protocol.ErrNotFound
	}
	if task.TurnActive || !isRetryableTaskStatus(task.Status) {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: task is not retryable", protocol.ErrConflict)
	}
	if task.BlockedReason == "review_disagreement" {
		s.mu.Unlock()
		return req, fmt.Errorf("%w: use disagreement resolution for this task", protocol.ErrConflict)
	}
	reviewRetry := task.BlockedReason == "review_failed" || task.BlockedReason == "review_invalid" || task.BlockedReason == "leader_review_start_failed" || task.BlockedReason == "reviewer_start_failed"
	if reviewRetry {
		task.Status = protocol.TaskStatusChecks
		if task.BlockedReason == "leader_review_start_failed" {
			task.LeaderDecision, task.LeaderNotes = "", ""
		}
		if task.BlockedReason == "reviewer_start_failed" {
			task.ReviewerDecision, task.ReviewerNotes = "", ""
		}
	} else {
		task.Status = protocol.TaskStatusPending
		task.AutoRetries = 0
		task.LeaderDecision, task.ReviewerDecision = "", ""
		task.LeaderNotes, task.ReviewerNotes = "", ""
		task.ReviewStatus = ""
	}
	task.TurnActive = false
	task.WaitingApproval = false
	task.BlockedReason = ""
	task.Error = ""
	task.ProgressWarningAt = nil
	task.LastProgressAt = s.now()
	req.Status = protocol.RequirementStatusExecuting
	req.Phase = protocol.ProjectPhaseTaskExecution
	req.BlockReason = ""
	s.appendMessage(&req, protocol.ProjectRoleUser, user.ID, protocol.ProjectRoleLeader, req.LeaderAgentID, taskID, "人工要求继续/重试任务 "+taskID)
	if err := s.saveRequirementLocked(ctx, &req); err != nil {
		s.mu.Unlock()
		return req, err
	}
	s.mu.Unlock()
	_ = s.advanceRequirement(context.Background(), req.ID)
	return req, nil
}

func isRetryableTaskStatus(status string) bool {
	switch status {
	case protocol.TaskStatusBlocked, protocol.TaskStatusFailed, protocol.TaskStatusStalled, protocol.TaskStatusCanceled, protocol.TaskStatusRetrying:
		return true
	default:
		return false
	}
}

// Recover marks in-flight project turns interrupted after a Hub restart. It
// never re-executes external model calls or tools automatically.
func (s *Service) Recover(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	reqs, err := s.st.ActiveProjectRequirements(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, req := range reqs {
		changed := false
		if req.LeaderTurnID != "" {
			req.LeaderTurnID = ""
			req.WaitingApproval = false
			req.ProgressWarningAt = nil
			s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, "", "Hub 重启，负责人当前 Turn 已中断。")
			switch req.Status {
			case protocol.RequirementStatusSolutionPlanning:
				req.Status = protocol.RequirementStatusSolutionPending
				req.Phase = protocol.ProjectPhaseLeaderSolution
				req.SolutionError = "Hub 重启，整体方案生成未完成；可人工编辑方案后确认"
			case protocol.RequirementStatusPlanning:
				req.Status = protocol.RequirementStatusPlanPending
				req.Phase = protocol.ProjectPhaseLeaderPlan
				req.PlanError = "Hub 重启，规划未完成；可重新确认需求或人工编辑计划"
			case protocol.RequirementStatusClarifying:
				req.Status = protocol.RequirementStatusSpecPending
				req.Phase = protocol.ProjectPhaseLeaderDiscussion
			default:
				req.Status = protocol.RequirementStatusBlocked
				req.BlockReason = "hub_restarted"
			}
			changed = true
		}
		for i := range req.Tasks {
			task := &req.Tasks[i]
			if !task.TurnActive {
				continue
			}
			task.TurnActive = false
			task.WaitingApproval = false
			task.Status = protocol.TaskStatusStalled
			task.BlockedReason = "hub_restarted"
			task.Error = "Hub 重启，未自动重新执行"
			task.LastProgressAt = now
			s.appendMessage(&req, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, req.LeaderAgentID, task.ID, "Hub 重启，任务执行已中断，未自动重新执行。")
			changed = true
		}
		if changed {
			req.LastProgressAt = now
			req.Version++
			req.UpdatedAt = now
			if err := s.st.SaveProjectRequirement(ctx, req, req.Version-1); err != nil {
				return err
			}
		}
	}
	return nil
}
