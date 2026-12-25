package protocol

import "time"

const (
	ProjectGroupStatusActive   = "active"
	ProjectGroupStatusArchived = "archived"
)

const (
	ProjectTypeSoftware = "software"
	ProjectTypeBusiness = "business"
)

const (
	ProjectRoleUser      = "user"
	ProjectRoleSystem    = "system"
	ProjectRoleLeader    = "leader"
	ProjectRoleDeveloper = "developer"
	ProjectRoleReviewer  = "reviewer"
)

const (
	RequirementStatusClarifying       = "clarifying"
	RequirementStatusSpecPending      = "spec_pending"
	RequirementStatusSolutionPlanning = "solution_planning"
	RequirementStatusSolutionPending  = "solution_pending"
	RequirementStatusPlanning         = "planning"
	RequirementStatusPlanPending      = "plan_pending"
	RequirementStatusExecuting        = "executing"
	RequirementStatusIntegrating      = "integrating"
	RequirementStatusDeploying        = "deploying"
	RequirementStatusVerifying        = "verifying"
	RequirementStatusAccepted         = "accepted"
	RequirementStatusRework           = "rework"
	RequirementStatusConflict         = "conflict"
	RequirementStatusBlocked          = "blocked"
	RequirementStatusCanceled         = "canceled"
)

const (
	ProjectPhaseLeaderDiscussion  = "leader_discussion"
	ProjectPhaseLeaderSolution    = "leader_solution"
	ProjectPhaseLeaderPlan        = "leader_plan"
	ProjectPhaseTaskExecution     = "task_execution"
	ProjectPhaseReview            = "review"
	ProjectPhaseIntegration       = "integration"
	ProjectPhaseDeployment        = "deployment"
	ProjectPhaseHumanVerification = "human_verification"
	ProjectPhaseDone              = "done"
)

const (
	ProjectTaskKindDevelopment = "development"
	ProjectTaskKindConflictFix = "conflict_fix"
)

const (
	TaskStatusPending        = "pending"
	TaskStatusReady          = "ready"
	TaskStatusAssigned       = "assigned"
	TaskStatusRunning        = "running"
	TaskStatusRetrying       = "retrying"
	TaskStatusChecks         = "checks"
	TaskStatusLeaderReview   = "leader_review"
	TaskStatusReviewerReview = "reviewer_review"
	TaskStatusRework         = "rework"
	TaskStatusSucceeded      = "succeeded"
	TaskStatusFailed         = "failed"
	TaskStatusStalled        = "stalled"
	TaskStatusBlocked        = "blocked"
	TaskStatusCanceled       = "canceled"
)

const (
	ReviewDecisionApprove = "approve"
	ReviewDecisionRework  = "rework"
)

const (
	DeploymentStatusRequested = "requested"
	DeploymentStatusReady     = "ready"
	DeploymentStatusFailed    = "failed"
	DeploymentStatusManual    = "manual"
)

type CheckCommand struct {
	Name           string   `json:"name"`
	Binary         string   `json:"binary"`
	Args           []string `json:"args,omitempty"`
	TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
}

type ProjectRepository struct {
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	RemoteURL         string         `json:"remoteUrl,omitempty"`
	LocalPath         string         `json:"localPath,omitempty"`
	DefaultBranch     string         `json:"defaultBranch"`
	IntegrationBranch string         `json:"integrationBranch"`
	Checks            []CheckCommand `json:"checks,omitempty"`
}

type RepoBinding struct {
	RepositoryID   string `json:"repositoryId"`
	WorkspaceRoot  string `json:"workspaceRoot,omitempty"`
	ProjectSubpath string `json:"projectSubpath,omitempty"`
	WorktreePath   string `json:"worktreePath"`
}

type ProjectAgentProposal struct {
	ID              string `json:"id"`
	Role            string `json:"role"`
	ExistingAgentID string `json:"existingAgentId,omitempty"`
	Name            string `json:"name,omitempty"`
	Type            string `json:"type,omitempty"`
	Model           string `json:"model,omitempty"`
	Binary          string `json:"binary,omitempty"`
	Provider        string `json:"provider,omitempty"`
	Thinking        string `json:"thinking,omitempty"`
	ApprovalPolicy  string `json:"approvalPolicy,omitempty"`
	Description     string `json:"description,omitempty" gorm:"type:text"`
	RepositoryID    string `json:"repositoryId,omitempty"`
	ProjectSubpath  string `json:"projectSubpath,omitempty"`
	WorkspaceRoot   string `json:"workspaceRoot,omitempty"`
}

type ProjectMember struct {
	AgentID      string        `json:"agentId"`
	Name         string        `json:"name"`
	Role         string        `json:"role"`
	Repositories []RepoBinding `json:"repositories,omitempty"`
}

type ProjectEnvironment struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	WebhookURL string `json:"webhookUrl,omitempty"`
	VerifyURL  string `json:"verifyUrl,omitempty"`
}

type ProjectGroup struct {
	ID                  string               `json:"id" gorm:"primaryKey;size:64"`
	OwnerUserID         string               `json:"ownerUserId" gorm:"index;size:64"`
	Name                string               `json:"name"`
	Description         string               `json:"description" gorm:"type:text"`
	WorkspaceRoot       string               `json:"workspaceRoot,omitempty" gorm:"size:512"`
	ProjectType         string               `json:"projectType" gorm:"size:32;not null;default:software"`
	Status              string               `json:"status"`
	Repositories        []ProjectRepository  `json:"repositories" gorm:"serializer:json;type:longtext"`
	Members             []ProjectMember      `json:"members" gorm:"serializer:json;type:longtext"`
	Environments        []ProjectEnvironment `json:"environments" gorm:"serializer:json;type:longtext"`
	ActiveRequirementID string               `json:"activeRequirementId"`
	Version             int                  `json:"version"`
	CreatedAt           time.Time            `json:"createdAt"`
	UpdatedAt           time.Time            `json:"updatedAt"`
}

func (ProjectGroup) TableName() string { return "project_groups" }

type TaskCheckResult struct {
	Name       string    `json:"name"`
	Command    string    `json:"command"`
	ExitCode   int       `json:"exitCode"`
	Passed     bool      `json:"passed"`
	Output     string    `json:"output,omitempty"`
	DurationMs int64     `json:"durationMs"`
	StartedAt  time.Time `json:"startedAt"`
}

type ProjectTask struct {
	ID                 string            `json:"id"`
	Kind               string            `json:"kind"`
	Title              string            `json:"title"`
	Description        string            `json:"description" gorm:"type:text"`
	AcceptanceCriteria []string          `json:"acceptanceCriteria,omitempty"`
	RepositoryID       string            `json:"repositoryId,omitempty"`
	AssigneeAgentID    string            `json:"assigneeAgentId"`
	WorktreePath       string            `json:"worktreePath,omitempty"`
	WorkDir            string            `json:"workDir,omitempty" gorm:"size:512"`
	OutputDir          string            `json:"outputDir,omitempty" gorm:"size:512"`
	DeliverablePaths   []string          `json:"deliverablePaths,omitempty" gorm:"serializer:json;type:text"`
	ExecutionSummary   string            `json:"executionSummary,omitempty" gorm:"type:text"`
	SolutionVersion    int               `json:"solutionVersion,omitempty"`
	BaseBranch         string            `json:"baseBranch,omitempty"`
	BranchName         string            `json:"branchName,omitempty"`
	DependsOn          []string          `json:"dependsOn,omitempty"`
	Status             string            `json:"status"`
	Attempt            int               `json:"attempt"`
	AutoRetries        int               `json:"autoRetries"`
	ReworkCount        int               `json:"reworkCount"`
	SessionID          string            `json:"sessionId,omitempty"`
	TurnID             string            `json:"turnId,omitempty"`
	TurnActive         bool              `json:"turnActive,omitempty"`
	CommitSHA          string            `json:"commitSha,omitempty"`
	DiffSummary        string            `json:"diffSummary,omitempty" gorm:"type:text"`
	CheckResults       []TaskCheckResult `json:"checkResults,omitempty"`
	ReviewStatus       string            `json:"reviewStatus,omitempty"`
	LeaderDecision     string            `json:"leaderDecision,omitempty"`
	LeaderNotes        string            `json:"leaderNotes,omitempty" gorm:"type:text"`
	ReviewerDecision   string            `json:"reviewerDecision,omitempty"`
	ReviewerNotes      string            `json:"reviewerNotes,omitempty" gorm:"type:text"`
	BlockedReason      string            `json:"blockedReason,omitempty"`
	Error              string            `json:"error,omitempty" gorm:"type:text"`
	ConflictFiles      []string          `json:"conflictFiles,omitempty"`
	ProgressWarningAt  *time.Time        `json:"progressWarningAt,omitempty"`
	WaitingApproval    bool              `json:"waitingApproval,omitempty"`
	LastProgressAt     time.Time         `json:"lastProgressAt"`
	CreatedAt          time.Time         `json:"createdAt"`
	UpdatedAt          time.Time         `json:"updatedAt"`
}

type ProjectMessage struct {
	ID          string     `json:"id"`
	FromRole    string     `json:"fromRole"`
	FromAgentID string     `json:"fromAgentId,omitempty"`
	ToRole      string     `json:"toRole,omitempty"`
	ToAgentID   string     `json:"toAgentId,omitempty"`
	TaskID      string     `json:"taskId,omitempty"`
	Content     string     `json:"content" gorm:"type:text"`
	CreatedAt   time.Time  `json:"createdAt"`
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
}

type ProjectReview struct {
	ID              string    `json:"id"`
	TaskID          string    `json:"taskId,omitempty"`
	ReviewerAgentID string    `json:"reviewerAgentId,omitempty"`
	ReviewerRole    string    `json:"reviewerRole"`
	Decision        string    `json:"decision"`
	Notes           string    `json:"notes,omitempty" gorm:"type:text"`
	Risk            string    `json:"risk,omitempty" gorm:"type:text"`
	CreatedAt       time.Time `json:"createdAt"`
}

type ProjectDeployment struct {
	ID              string    `json:"id"`
	EnvironmentID   string    `json:"environmentId"`
	EnvironmentName string    `json:"environmentName,omitempty"`
	RepositoryID    string    `json:"repositoryId,omitempty"`
	Branch          string    `json:"branch"`
	CommitSHA       string    `json:"commitSha,omitempty"`
	DeploymentID    string    `json:"deploymentId,omitempty"`
	Status          string    `json:"status"`
	URL             string    `json:"url,omitempty"`
	Error           string    `json:"error,omitempty" gorm:"type:text"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type ProjectConflict struct {
	RepositoryID   string    `json:"repositoryId"`
	TargetBranch   string    `json:"targetBranch"`
	SourceBranches []string  `json:"sourceBranches"`
	ConflictFiles  []string  `json:"conflictFiles,omitempty"`
	OriginalTaskID string    `json:"originalTaskId,omitempty"`
	FixerAgentID   string    `json:"fixerAgentId,omitempty"`
	FixTaskID      string    `json:"fixTaskId,omitempty"`
	FixBranch      string    `json:"fixBranch,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
}

type HumanVerification struct {
	Passed      bool      `json:"passed"`
	Notes       string    `json:"notes,omitempty" gorm:"type:text"`
	FailedItems []string  `json:"failedItems,omitempty"`
	At          time.Time `json:"at"`
}

type ProjectRequirement struct {
	ID                  string                 `json:"id" gorm:"primaryKey;size:64"`
	GroupID             string                 `json:"groupId" gorm:"index;index:idx_project_req_idempotency,priority:2;size:64"`
	OwnerUserID         string                 `json:"ownerUserId" gorm:"index;index:idx_project_req_idempotency,priority:1;size:64"`
	IdempotencyKey      string                 `json:"-" gorm:"index:idx_project_req_idempotency,priority:3;size:128"`
	RequestHash         string                 `json:"-" gorm:"size:64"`
	Title               string                 `json:"title"`
	OriginalPrompt      string                 `json:"originalPrompt" gorm:"type:longtext"`
	Spec                string                 `json:"spec" gorm:"type:longtext"`
	AcceptanceCriteria  []string               `json:"acceptanceCriteria,omitempty" gorm:"serializer:json;type:text"`
	SolutionRequired    bool                   `json:"solutionRequired,omitempty" gorm:"not null;default:false"`
	SolutionDocument    string                 `json:"solutionDocument,omitempty" gorm:"type:longtext"`
	SolutionVersion     int                    `json:"solutionVersion,omitempty"`
	SolutionError       string                 `json:"solutionError,omitempty" gorm:"type:text"`
	SolutionConfirmedAt *time.Time             `json:"solutionConfirmedAt,omitempty"`
	Status              string                 `json:"status"`
	Phase               string                 `json:"phase"`
	Version             int                    `json:"version"`
	PlanSummary         string                 `json:"planSummary,omitempty" gorm:"type:text"`
	PlanError           string                 `json:"planError,omitempty" gorm:"type:text"`
	BlockReason         string                 `json:"blockReason,omitempty" gorm:"type:text"`
	TeamProposals       []ProjectAgentProposal `json:"teamProposals,omitempty" gorm:"serializer:json;type:longtext"`
	Tasks               []ProjectTask          `json:"tasks" gorm:"serializer:json;type:longtext"`
	Messages            []ProjectMessage       `json:"messages" gorm:"serializer:json;type:longtext"`
	Reviews             []ProjectReview        `json:"reviews" gorm:"serializer:json;type:longtext"`
	Deployments         []ProjectDeployment    `json:"deployments" gorm:"serializer:json;type:longtext"`
	MergedTaskIDs       []string               `json:"mergedTaskIds,omitempty" gorm:"serializer:json;type:text"`
	VerifyBranches      map[string]string      `json:"verifyBranches,omitempty" gorm:"serializer:json;type:text"`
	VerifyCommits       map[string]string      `json:"verifyCommits,omitempty" gorm:"serializer:json;type:text"`
	Conflict            *ProjectConflict       `json:"conflict,omitempty" gorm:"serializer:json;type:text"`
	HumanVerification   *HumanVerification     `json:"humanVerification,omitempty" gorm:"serializer:json;type:text"`
	LeaderAgentID       string                 `json:"leaderAgentId" gorm:"size:32"`
	LeaderSessionID     string                 `json:"leaderSessionId,omitempty" gorm:"size:32"`
	LeaderTurnID        string                 `json:"leaderTurnId,omitempty" gorm:"index;size:32"`
	ReviewerSessionID   string                 `json:"reviewerSessionId,omitempty" gorm:"size:32"`
	ProgressWarningAt   *time.Time             `json:"progressWarningAt,omitempty"`
	WaitingApproval     bool                   `json:"waitingApproval,omitempty"`
	LastProgressAt      time.Time              `json:"lastProgressAt"`
	CreatedAt           time.Time              `json:"createdAt"`
	UpdatedAt           time.Time              `json:"updatedAt"`
}

func (ProjectRequirement) TableName() string { return "project_requirements" }

// Terminal reports whether the requirement no longer occupies the group's active slot.
func (r ProjectRequirement) Terminal() bool {
	return r.Status == RequirementStatusAccepted || r.Status == RequirementStatusCanceled
}

func (r ProjectRequirement) Active() bool { return !r.Terminal() }
