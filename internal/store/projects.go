package store

import (
	"fmt"
	"time"

	"zinta/internal/protocol"
)

func cloneCheckCommands(in []protocol.CheckCommand) []protocol.CheckCommand {
	out := make([]protocol.CheckCommand, len(in))
	for i, c := range in {
		out[i] = c
		out[i].Args = append([]string(nil), c.Args...)
	}
	return out
}

func cloneProjectGroup(g protocol.ProjectGroup) protocol.ProjectGroup {
	out := g
	if out.ProjectType == "" {
		out.ProjectType = protocol.ProjectTypeSoftware
	}
	out.Repositories = make([]protocol.ProjectRepository, len(g.Repositories))
	for i, repo := range g.Repositories {
		out.Repositories[i] = repo
		out.Repositories[i].Checks = cloneCheckCommands(repo.Checks)
	}
	out.Members = make([]protocol.ProjectMember, len(g.Members))
	for i, member := range g.Members {
		out.Members[i] = member
		out.Members[i].Repositories = append([]protocol.RepoBinding(nil), member.Repositories...)
	}
	out.Environments = append([]protocol.ProjectEnvironment(nil), g.Environments...)
	return out
}

func cloneProjectTask(t protocol.ProjectTask) protocol.ProjectTask {
	out := t
	out.AcceptanceCriteria = append([]string(nil), t.AcceptanceCriteria...)
	out.DeliverablePaths = append([]string(nil), t.DeliverablePaths...)
	out.DependsOn = append([]string(nil), t.DependsOn...)
	out.ConflictFiles = append([]string(nil), t.ConflictFiles...)
	out.CheckResults = make([]protocol.TaskCheckResult, len(t.CheckResults))
	for i, result := range t.CheckResults {
		out.CheckResults[i] = result
	}
	return out
}

func cloneProjectRequirement(r protocol.ProjectRequirement) protocol.ProjectRequirement {
	out := r
	out.AcceptanceCriteria = append([]string(nil), r.AcceptanceCriteria...)
	if r.SolutionConfirmedAt != nil {
		at := *r.SolutionConfirmedAt
		out.SolutionConfirmedAt = &at
	}
	out.TeamProposals = append([]protocol.ProjectAgentProposal(nil), r.TeamProposals...)
	out.Tasks = make([]protocol.ProjectTask, len(r.Tasks))
	for i, task := range r.Tasks {
		out.Tasks[i] = cloneProjectTask(task)
	}
	out.Messages = make([]protocol.ProjectMessage, len(r.Messages))
	for i, msg := range r.Messages {
		out.Messages[i] = msg
		if msg.DeliveredAt != nil {
			at := *msg.DeliveredAt
			out.Messages[i].DeliveredAt = &at
		}
	}
	out.Reviews = append([]protocol.ProjectReview(nil), r.Reviews...)
	out.Deployments = append([]protocol.ProjectDeployment(nil), r.Deployments...)
	out.MergedTaskIDs = append([]string(nil), r.MergedTaskIDs...)
	out.VerifyBranches = make(map[string]string, len(r.VerifyBranches))
	for k, v := range r.VerifyBranches {
		out.VerifyBranches[k] = v
	}
	out.VerifyCommits = make(map[string]string, len(r.VerifyCommits))
	for k, v := range r.VerifyCommits {
		out.VerifyCommits[k] = v
	}
	if r.Conflict != nil {
		conflict := *r.Conflict
		conflict.SourceBranches = append([]string(nil), r.Conflict.SourceBranches...)
		conflict.ConflictFiles = append([]string(nil), r.Conflict.ConflictFiles...)
		out.Conflict = &conflict
	}
	if r.HumanVerification != nil {
		verification := *r.HumanVerification
		verification.FailedItems = append([]string(nil), r.HumanVerification.FailedItems...)
		out.HumanVerification = &verification
	}
	return out
}

func validateProjectGroupSave(old, g protocol.ProjectGroup, expected int) error {
	if old.Version != expected || g.Version != expected+1 {
		return discussionConflict("project group version changed")
	}
	if old.OwnerUserID != g.OwnerUserID {
		return discussionConflict("project group ownership is immutable")
	}
	if g.Status != protocol.ProjectGroupStatusActive && g.Status != protocol.ProjectGroupStatusArchived {
		return discussionConflict("invalid project group status")
	}
	return nil
}

func validateProjectRequirementSave(old, r protocol.ProjectRequirement, expected int) error {
	if old.Version != expected || r.Version != expected+1 {
		return discussionConflict("project requirement version changed")
	}
	if old.GroupID != r.GroupID || old.OwnerUserID != r.OwnerUserID || old.IdempotencyKey != r.IdempotencyKey || old.RequestHash != r.RequestHash {
		return discussionConflict("project requirement identity is immutable")
	}
	return nil
}

func projectGroupPageKey(g protocol.ProjectGroup) (time.Time, string) { return g.CreatedAt, g.ID }
func projectRequirementPageKey(r protocol.ProjectRequirement) (time.Time, string) {
	return r.CreatedAt, r.ID
}

func projectRequirementConflict(reason string) error {
	return fmt.Errorf("%w: %s", protocol.ErrConflict, reason)
}
