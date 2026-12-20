package project

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"agentregistry/internal/chatrunner"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

type testTurn struct {
	events   []protocol.Event
	end      chatrunner.EndState
	block    bool
	canceled chan struct{}
	once     sync.Once
}

func (t *testTurn) Recv(ctx context.Context, after int) (protocol.Event, bool, error) {
	if t.block {
		select {
		case <-t.canceled:
			return protocol.Event{}, false, nil
		case <-ctx.Done():
			return protocol.Event{}, false, ctx.Err()
		}
	}
	if after >= len(t.events) {
		return protocol.Event{}, false, nil
	}
	return t.events[after], true, nil
}
func (t *testTurn) Wait() chatrunner.EndState {
	if t.block {
		<-t.canceled
		return chatrunner.EndState{Status: protocol.EndCanceled}
	}
	return t.end
}
func (t *testTurn) Cancel() { t.once.Do(func() { close(t.canceled) }) }

func resultTurn(text string) *testTurn {
	return &testTurn{events: []protocol.Event{{Type: protocol.EventResult, Text: text}}, end: chatrunner.EndState{Status: protocol.EndDone}, canceled: make(chan struct{})}
}

func errorTurn(message string) *testTurn {
	return &testTurn{events: []protocol.Event{{Type: protocol.EventError, Text: message}}, end: chatrunner.EndState{Status: protocol.EndError, Error: message}, canceled: make(chan struct{})}
}

func asStartedTurn(t *testTurn, req chatrunner.Request) startedTurn {
	return startedTurn{TurnHandle: t, turnID: protocol.NewID("tn"), sessionID: req.SessionID}
}

type fakeGit struct {
	mu          sync.Mutex
	createCalls []string
	mergeCalls  []string
	verifyCalls []string
	conflictOn  string
	conflicted  bool
}

func (g *fakeGit) CreateTaskBranch(_ context.Context, _ protocol.ProjectRepository, _, branch string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.createCalls = append(g.createCalls, branch)
	return "base-sha", nil
}
func (g *fakeGit) InspectBranch(_ context.Context, _ protocol.ProjectRepository, _, branch string) (BranchInfo, error) {
	return BranchInfo{Branch: branch, CommitSHA: "task-sha", Ahead: 1, DiffSummary: " feature.txt | 2 ++", DiffPatch: "+feature"}, nil
}
func (g *fakeGit) RunChecks(_ context.Context, _ protocol.ProjectRepository, _ string) ([]protocol.TaskCheckResult, error) {
	return []protocol.TaskCheckResult{{Name: "unit", Command: "go test ./...", Passed: true, DurationMs: 5, StartedAt: protocol.Now()}}, nil
}
func (g *fakeGit) MergeBranch(_ context.Context, _ protocol.ProjectRepository, target, source string) (MergeResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mergeCalls = append(g.mergeCalls, source)
	if g.conflictOn == source && !g.conflicted {
		g.conflicted = true
		return MergeResult{Conflict: true, ConflictFiles: []string{"README.md"}}, nil
	}
	return MergeResult{Merged: true, CommitSHA: "merge-sha"}, nil
}
func (g *fakeGit) CreateVerifyBranch(_ context.Context, _ protocol.ProjectRepository, _, branch string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.verifyCalls = append(g.verifyCalls, branch)
	return "verify-sha", nil
}

type fakeDeploy struct {
	mu    sync.Mutex
	calls []DeploymentRequest
	err   error
}

func (d *fakeDeploy) Deploy(_ context.Context, env protocol.ProjectEnvironment, req DeploymentRequest) (DeploymentResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, req)
	if d.err != nil {
		return DeploymentResult{}, d.err
	}
	return DeploymentResult{DeploymentID: "dep-1", Status: protocol.DeploymentStatusReady, URL: env.VerifyURL}, nil
}

type serviceFixture struct {
	t        *testing.T
	st       *store.MemStore
	svc      *Service
	user     protocol.User
	group    protocol.ProjectGroup
	git      *fakeGit
	deploy   *fakeDeploy
	agents   map[string]protocol.Agent
	mu       sync.Mutex
	nowMu    sync.Mutex
	requests []chatrunner.Request
	start    func(context.Context, chatrunner.Request) (startedTurn, error)
	now      time.Time
}

func newServiceFixture(t *testing.T) *serviceFixture {
	t.Helper()
	ctx := context.Background()
	st := store.NewMem()
	user := protocol.User{ID: "u1", Name: "alice", CreatedAt: protocol.Now()}
	if err := st.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	f := &serviceFixture{t: t, st: st, user: user, agents: map[string]protocol.Agent{}, git: &fakeGit{}, deploy: &fakeDeploy{}, now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)}
	for _, id := range []string{"leader", "dev", "dev2", "reviewer"} {
		a := protocol.Agent{ID: id, Name: id, OwnerID: user.ID, Type: "mock", Conn: protocol.Conn{Mode: protocol.ConnModeHTTP}, Status: protocol.StatusOnline, CreatedAt: protocol.Now(), UpdatedAt: protocol.Now()}
		if err := st.CreateAgent(ctx, a); err != nil {
			t.Fatal(err)
		}
		f.agents[id] = a
	}
	f.svc = New(st, nil, Options{
		Git: f.git, Deploy: f.deploy, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		ProgressWarning: time.Minute, StallThreshold: 2 * time.Minute,
		RetryBackoff: []time.Duration{time.Hour, time.Hour}, Now: func() time.Time {
			f.nowMu.Lock()
			defer f.nowMu.Unlock()
			return f.now
		},
	})
	f.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.mu.Unlock()
		text := "ok"
		switch {
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:clarification]"):
			text = "请确认功能范围和验收标准。"
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]"):
			text = "```json\n" + `{"summary":"one task","tasks":[{"id":"T1","title":"Implement feature","description":"Implement it","repositoryId":"repo1","assigneeAgentId":"dev","dependsOn":[],"acceptanceCriteria":["go test ./..."]}]}` + "\n```"
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:developer]"):
			text = "implemented\n```project-messages\n[{\"toAgentId\":\"dev2\",\"content\":\"API ready\"},{\"toAgentId\":\"reviewer\",\"content\":\"bypass reviewer\"}]\n```"
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:leader-review]"):
			text = `{"decision":"approve","notes":"leader ok"}`
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:reviewer-review]"):
			text = `{"decision":"approve","notes":"reviewer ok"}`
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:conflict-fix]"):
			text = "conflict resolved"
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:rework-plan]"):
			text = "```json\n" + `{"summary":"rework","tasks":[{"id":"T1","title":"Rework feature","description":"Fix failed verification","repositoryId":"repo1","assigneeAgentId":"dev","dependsOn":[],"acceptanceCriteria":["verify again"]}]}` + "\n```"
		}
		return asStartedTurn(resultTurn(text), req), nil
	}
	f.svc.start = f.start
	g, err := f.svc.CreateGroup(ctx, user, protocol.ProjectGroup{
		Name: "Project One", Description: "desc",
		Repositories: []protocol.ProjectRepository{{ID: "repo1", Name: "repo", RemoteURL: "https://git.example/repo.git", DefaultBranch: "main", IntegrationBranch: "main", Checks: []protocol.CheckCommand{{Name: "unit", Binary: "go", Args: []string{"test", "./..."}}}}},
		Members: []protocol.ProjectMember{
			{AgentID: "leader", Role: protocol.ProjectRoleLeader},
			{AgentID: "dev", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{{RepositoryID: "repo1", WorktreePath: "/work/dev/repo"}}},
			{AgentID: "dev2", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{{RepositoryID: "repo1", WorktreePath: "/work/dev2/repo"}}},
			{AgentID: "reviewer", Role: protocol.ProjectRoleReviewer},
		},
		Environments: []protocol.ProjectEnvironment{{ID: "preview", Name: "Preview", WebhookURL: "https://deploy.example/hook", VerifyURL: "https://preview.example"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.group = g
	return f
}

func (f *serviceFixture) currentNow() time.Time {
	f.nowMu.Lock()
	defer f.nowMu.Unlock()
	return f.now
}

func (f *serviceFixture) setNow(at time.Time) {
	f.nowMu.Lock()
	f.now = at
	f.nowMu.Unlock()
}

func (f *serviceFixture) waitRequirement(id string, predicate func(protocol.ProjectRequirement) bool) protocol.ProjectRequirement {
	f.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		req, err := f.st.ProjectRequirementByID(context.Background(), id)
		if err == nil && predicate(req) {
			return req
		}
		if time.Now().After(deadline) {
			if err != nil {
				f.t.Fatalf("requirement wait: %v", err)
			}
			f.t.Fatalf("condition not reached; status=%s phase=%s tasks=%+v messages=%+v", req.Status, req.Phase, req.Tasks, req.Messages)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (f *serviceFixture) startConfirmedRequirement(prompt string) protocol.ProjectRequirement {
	f.t.Helper()
	ctx := context.Background()
	req, err := f.svc.StartRequirement(ctx, f.user, f.group.ID, prompt, "idem-"+prompt)
	if err != nil {
		f.t.Fatal(err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build a feature", []string{"go test ./..."}); err != nil {
		f.t.Fatal(err)
	}
	return f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
}

func TestRequirementLifecycleDispatchesReviewsAndDeploys(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	req, err := f.svc.StartRequirement(ctx, f.user, f.group.ID, "build feature", "idem-feature")
	if err != nil {
		t.Fatal(err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.SendUserMessage(ctx, f.user, req.ID, "补充：必须有测试"); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == "" && len(r.Messages) >= 4
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build a feature", []string{"go test ./..."}); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
	if req.Tasks[0].BranchName != "project/"+req.ID+"/T1" {
		t.Fatalf("task branch = %q", req.Tasks[0].BranchName)
	}
	req, err = f.svc.UpdatePlan(ctx, f.user, req.ID, "edited plan", []protocol.ProjectTask{{ID: "T1", Title: "Implement feature", Description: "Edited description", RepositoryID: "repo1", AssigneeAgentID: "dev", AcceptanceCriteria: []string{"go test ./..."}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusVerifying })
	if len(req.Tasks) != 1 || req.Tasks[0].Status != protocol.TaskStatusSucceeded || req.Tasks[0].CommitSHA != "task-sha" {
		t.Fatalf("task = %+v", req.Tasks)
	}
	if len(req.Deployments) != 1 || req.Deployments[0].Status != protocol.DeploymentStatusReady || req.Deployments[0].URL != "https://preview.example" {
		t.Fatalf("deployments=%+v", req.Deployments)
	}
	if len(f.git.verifyCalls) != 1 || len(f.deploy.calls) != 1 {
		t.Fatalf("verify=%v deploy=%v", f.git.verifyCalls, f.deploy.calls)
	}
	var devReq, leaderReq, reviewerReq *chatrunner.Request
	f.mu.Lock()
	for i := range f.requests {
		r := &f.requests[i]
		switch r.Agent.ID {
		case "dev":
			devReq = r
		case "leader":
			if strings.Contains(r.Prompt, "[PROJECT_STAGE:leader-review]") {
				leaderReq = r
			}
		case "reviewer":
			reviewerReq = r
		}
	}
	f.mu.Unlock()
	if devReq == nil || devReq.Workdir != "/work/dev/repo" || !devReq.Project || !devReq.AllowTools || devReq.Discussion {
		t.Fatalf("developer request=%+v", devReq)
	}
	if leaderReq == nil || !leaderReq.Project || !leaderReq.Discussion || leaderReq.AllowTools {
		t.Fatalf("leader review request=%+v", leaderReq)
	}
	if reviewerReq == nil || !reviewerReq.Project || !reviewerReq.Discussion || reviewerReq.AllowTools {
		t.Fatalf("reviewer request=%+v", reviewerReq)
	}
	foundDevMessage := false
	for _, msg := range req.Messages {
		if msg.FromAgentID == "dev" && msg.ToAgentID == "dev2" && msg.Content == "API ready" {
			foundDevMessage = true
		}
	}
	if !foundDevMessage {
		t.Fatalf("developer message missing: %+v", req.Messages)
	}
	for _, msg := range req.Messages {
		if msg.FromAgentID == "dev" && msg.ToAgentID == "reviewer" {
			t.Fatalf("developer bypassed reviewer boundary: %+v", msg)
		}
	}
	if _, err := f.svc.VerifyRequirement(ctx, f.user, req.ID, true, "verified", nil); err != nil {
		t.Fatal(err)
	}
	accepted := f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusAccepted })
	if accepted.HumanVerification == nil || !accepted.HumanVerification.Passed {
		t.Fatalf("verification=%+v", accepted.HumanVerification)
	}
	group, err := f.st.ProjectGroupByID(ctx, f.group.ID)
	if err != nil || group.ActiveRequirementID != "" {
		t.Fatalf("group active=%q err=%v", group.ActiveRequirementID, err)
	}
}

func TestPlanValidationAndReviewDisagreementRequireHuman(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	req := f.startConfirmedRequirement("disagreement")
	badTasks := []protocol.ProjectTask{
		{ID: "A", Title: "A", RepositoryID: "repo1", AssigneeAgentID: "dev", DependsOn: []string{"B"}},
		{ID: "B", Title: "B", RepositoryID: "repo1", AssigneeAgentID: "dev2", DependsOn: []string{"A"}},
	}
	if _, err := f.svc.UpdatePlan(ctx, f.user, req.ID, "cycle", badTasks, nil); err == nil {
		t.Fatal("dependency cycle accepted")
	}
	if _, err := f.svc.UpdatePlan(ctx, f.user, req.ID, "no binding", []protocol.ProjectTask{{ID: "A", Title: "A", RepositoryID: "repo2", AssigneeAgentID: "dev"}}, nil); err == nil {
		t.Fatal("unknown repository accepted")
	}
	// Switch the reviewer to a rework decision while the leader approves.
	f.svc.start = func(_ context.Context, r chatrunner.Request) (startedTurn, error) {
		if strings.Contains(r.Prompt, "[PROJECT_STAGE:reviewer-review]") {
			return asStartedTurn(resultTurn(`{"decision":"rework","notes":"fix edge case"}`), r), nil
		}
		return f.start(context.Background(), r)
	}
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	blocked := f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusBlocked })
	if blocked.BlockReason != "review_disagreement" || blocked.Tasks[0].BlockedReason != "review_disagreement" {
		t.Fatalf("blocked=%+v task=%+v", blocked, blocked.Tasks[0])
	}
	if _, err := f.svc.ResolveDisagreement(ctx, f.user, req.ID, "T1", protocol.ReviewDecisionApprove, "human accepts"); err != nil {
		t.Fatal(err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusVerifying })
}

func TestConflictFixerIsHumanSelectedAndUsesDifferentAgent(t *testing.T) {
	f := newServiceFixture(t)
	f.git.conflictOn = "project/[req]/T1" // replaced after requirement id is known below
	ctx := context.Background()
	req := f.startConfirmedRequirement("conflict")
	f.git.mu.Lock()
	f.git.conflictOn = "project/" + req.ID + "/T1"
	f.git.mu.Unlock()
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusConflict })
	if req.Conflict == nil || req.Conflict.OriginalTaskID != "T1" || len(req.Conflict.ConflictFiles) != 1 {
		t.Fatalf("conflict=%+v", req.Conflict)
	}
	if _, err := f.svc.AssignConflictFixer(ctx, f.user, req.ID, "dev"); err == nil {
		t.Fatal("original developer was allowed to fix the conflict")
	}
	if _, err := f.svc.AssignConflictFixer(ctx, f.user, req.ID, "dev2"); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusVerifying })
	if req.Conflict != nil || len(req.Tasks) != 2 {
		t.Fatalf("post-fix requirement=%+v", req)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for _, call := range f.requests {
		if call.Agent.ID == "dev2" && call.Workdir == "/work/dev2/repo" && strings.Contains(call.Prompt, "[PROJECT_STAGE:conflict-fix]") {
			found = true
		}
	}
	if !found {
		t.Fatal("conflict fixer turn missing")
	}
}

func TestMonitorAndCancelRequirement(t *testing.T) {
	f := newServiceFixture(t)
	f.svc.opts.ProgressWarning = time.Minute
	f.svc.opts.StallThreshold = 2 * time.Minute
	blocking := &testTurn{block: true, canceled: make(chan struct{}), end: chatrunner.EndState{Status: protocol.EndCanceled}}
	f.svc.start = func(_ context.Context, r chatrunner.Request) (startedTurn, error) {
		if strings.Contains(r.Prompt, "[PROJECT_STAGE:developer]") {
			return asStartedTurn(blocking, r), nil
		}
		return f.start(context.Background(), r)
	}
	ctx := context.Background()
	req := f.startConfirmedRequirement("slow task")
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return len(r.Tasks) == 1 && r.Tasks[0].Status == protocol.TaskStatusRunning && r.Tasks[0].TurnActive
	})
	f.setNow(f.currentNow().Add(2 * time.Minute))
	if err := f.svc.MonitorOnce(ctx); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Tasks[0].AutoRetries == 1 && r.Tasks[0].Status == protocol.TaskStatusRetrying
	})
	select {
	case <-blocking.canceled:
	default:
		t.Fatal("stalled turn was not canceled")
	}
	if req.Tasks[0].ProgressWarningAt == nil {
		t.Fatal("warning timestamp missing")
	}
	if _, err := f.svc.CancelRequirement(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusCanceled })
	if req.Tasks[0].Status != protocol.TaskStatusCanceled {
		t.Fatalf("task not canceled: %+v", req.Tasks[0])
	}
	group, _ := f.st.ProjectGroupByID(ctx, f.group.ID)
	if group.ActiveRequirementID != "" {
		t.Fatalf("group still active: %q", group.ActiveRequirementID)
	}
}

func TestAutomaticRetryStopsAfterTwoAttempts(t *testing.T) {
	f := newServiceFixture(t)
	f.svc.opts.RetryBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	f.svc.start = func(_ context.Context, r chatrunner.Request) (startedTurn, error) {
		if strings.Contains(r.Prompt, "[PROJECT_STAGE:developer]") {
			return asStartedTurn(errorTurn("transient failure"), r), nil
		}
		return f.start(context.Background(), r)
	}
	ctx := context.Background()
	req := f.startConfirmedRequirement("retry task")
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return len(r.Tasks) == 1 && r.Tasks[0].Status == protocol.TaskStatusBlocked && r.Tasks[0].BlockedReason == "retry_exhausted"
	})
	if req.Tasks[0].AutoRetries != 2 || req.Tasks[0].Attempt != 3 {
		t.Fatalf("retry counters auto=%d attempt=%d", req.Tasks[0].AutoRetries, req.Tasks[0].Attempt)
	}
}

func TestRecoverMarksInterruptedProjectTurnsWithoutRestart(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	now := f.currentNow()
	req := protocol.ProjectRequirement{
		ID: "req-recover", GroupID: f.group.ID, OwnerUserID: f.user.ID, Title: "Recover", Status: protocol.RequirementStatusExecuting, Phase: protocol.ProjectPhaseTaskExecution, Version: 1,
		LeaderTurnID: "leader-turn", Tasks: []protocol.ProjectTask{{ID: "T1", Title: "Task", Description: "d", RepositoryID: "repo1", AssigneeAgentID: "dev", Status: protocol.TaskStatusRunning, TurnID: "task-turn", TurnActive: true}}, LastProgressAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if _, _, err := f.st.CreateProjectRequirement(ctx, req); err != nil {
		t.Fatal(err)
	}
	before := len(f.requests)
	if err := f.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := f.st.ProjectRequirementByID(ctx, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LeaderTurnID != "" || got.Tasks[0].TurnActive || got.Tasks[0].Status != protocol.TaskStatusStalled || got.Tasks[0].BlockedReason != "hub_restarted" {
		t.Fatalf("recovery result=%+v", got)
	}
	f.mu.Lock()
	after := len(f.requests)
	f.mu.Unlock()
	if after != before {
		t.Fatalf("recovery restarted %d turns", after-before)
	}
}

func TestProjectGroupWorkspaceRootIsEditableDeveloperDefault(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	g := f.group
	g.WorkspaceRoot = "/work/team/"
	g.Members = append([]protocol.ProjectMember(nil), g.Members...)
	g.Members[1].Repositories = []protocol.RepoBinding{{RepositoryID: "repo1", WorkspaceRoot: "/work/agent-custom", ProjectSubpath: "repo"}}
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err != nil {
		t.Fatalf("custom developer workspace root rejected: %v", err)
	}
	if g.WorkspaceRoot != "/work/team" {
		t.Fatalf("normalized project workspace root=%q", g.WorkspaceRoot)
	}
	binding := g.Members[1].Repositories[0]
	if binding.WorkspaceRoot != "/work/agent-custom" || binding.WorktreePath != "/work/agent-custom/repo" {
		t.Fatalf("developer binding=%+v", binding)
	}
}

func TestLeaderOnlyGroupConfirmsProposedTeamBeforeDispatch(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	group, err := f.svc.CreateGroup(ctx, f.user, protocol.ProjectGroup{
		Name: "Leader Only", WorkspaceRoot: "/work/team",
		Repositories: []protocol.ProjectRepository{{ID: "repo1", Name: "repo", RemoteURL: "https://git.example/repo.git", DefaultBranch: "main", IntegrationBranch: "main"}},
		Members:      []protocol.ProjectMember{{AgentID: "leader", Role: protocol.ProjectRoleLeader}},
		Environments: []protocol.ProjectEnvironment{{ID: "preview", Name: "Preview", VerifyURL: "https://preview.example"}},
	})
	if err != nil {
		t.Fatalf("leader-only group rejected: %v", err)
	}
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		if strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]") {
			return asStartedTurn(resultTurn(`{"summary":"team and plan","agents":[{"id":"dev-proposal","role":"developer","existingAgentId":"dev","repositoryId":"repo1","projectSubpath":"repo"},{"id":"reviewer-proposal","role":"reviewer","existingAgentId":"reviewer"}],"tasks":[{"id":"T1","title":"Implement feature","description":"Implement it","repositoryId":"repo1","assigneeAgentId":"dev-proposal","dependsOn":[],"acceptanceCriteria":["go test ./..."]}]}`), req), nil
		}
		return f.start(context.Background(), req)
	}
	req, err := f.svc.StartRequirement(ctx, f.user, group.ID, "build feature", "leader-only-feature")
	if err != nil {
		t.Fatal(err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build a feature", []string{"go test ./..."}); err != nil {
		t.Fatal(err)
	}
	plan := f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.TeamProposals) == 2
	})
	if plan.Tasks[0].AssigneeAgentID != "dev" {
		t.Fatalf("proposal assignee was not resolved: %+v", plan.Tasks[0])
	}
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatalf("confirm proposed team: %v", err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusVerifying })
	updated, err := f.st.ProjectGroupByID(ctx, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findDeveloperWorktree(updated, "dev", "repo1"); !ok {
		t.Fatalf("proposed developer was not added: %+v", updated.Members)
	}
	if findMemberByRole(updated, protocol.ProjectRoleReviewer) == nil {
		t.Fatalf("proposed reviewer was not added: %+v", updated.Members)
	}
}

func TestConfirmPlanRejectsUnprovisionedNewAgentProposal(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	group, err := f.svc.CreateGroup(ctx, f.user, protocol.ProjectGroup{
		Name: "Leader Only", WorkspaceRoot: "/work/team",
		Repositories: []protocol.ProjectRepository{{ID: "repo1", Name: "repo", RemoteURL: "https://git.example/repo.git", DefaultBranch: "main", IntegrationBranch: "main"}},
		Members:      []protocol.ProjectMember{{AgentID: "leader", Role: protocol.ProjectRoleLeader}},
		Environments: []protocol.ProjectEnvironment{{ID: "preview", Name: "Preview", VerifyURL: "https://preview.example"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		if strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]") {
			return asStartedTurn(resultTurn(`{"summary":"new agent","agents":[{"id":"new-dev","role":"developer","name":"obs-dev","type":"codex","model":"gpt-5","description":"Developer for repo","repositoryId":"repo1","projectSubpath":"repo"}],"tasks":[{"id":"T1","title":"Implement feature","description":"Implement it","repositoryId":"repo1","assigneeAgentId":"new-dev","dependsOn":[],"acceptanceCriteria":["go test ./..."]}]}`), req), nil
		}
		return f.start(context.Background(), req)
	}
	req, err := f.svc.StartRequirement(ctx, f.user, group.ID, "build feature", "unprovisioned-feature")
	if err != nil {
		t.Fatal(err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build a feature", []string{"go test ./..."}); err != nil {
		t.Fatal(err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.TeamProposals) == 1
	})
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err == nil || !strings.Contains(err.Error(), "must be created") {
		t.Fatalf("unprovisioned proposal accepted: %v", err)
	}
}

func TestTeamProposalCannotAutoCreateLeader(t *testing.T) {
	f := newServiceFixture(t)
	_, err := normalizeTeamProposals(f.group, []protocol.ProjectAgentProposal{{ID: "new-leader", Role: protocol.ProjectRoleLeader, Name: "second-leader", Type: "codex"}})
	if err == nil || !strings.Contains(err.Error(), "leader cannot be auto-created") {
		t.Fatalf("leader proposal accepted: %v", err)
	}
}

func TestProjectGroupAcceptsRemoteURLOrLocalPathExclusively(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	g := f.group
	g.Repositories = append([]protocol.ProjectRepository(nil), g.Repositories...)
	local := seedLocalRepository(t)
	g.Repositories[0].RemoteURL = ""
	g.Repositories[0].LocalPath = local
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err != nil {
		t.Fatalf("local path repository rejected: %v", err)
	}
	g.Repositories[0].LocalPath = ""
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err == nil {
		t.Fatal("repository with neither remoteUrl nor localPath accepted")
	}
	g.Repositories[0].RemoteURL = "https://git.example/repo.git"
	g.Repositories[0].LocalPath = local
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err == nil {
		t.Fatal("repository with both remoteUrl and localPath accepted")
	}
}

func TestDeveloperAssignmentsAreOneRepositoryAndMayBeAddedByHuman(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	g := f.group
	g.Repositories = []protocol.ProjectRepository{
		{ID: "repo1", Name: "one", RemoteURL: "https://git.example/one.git", DefaultBranch: "main", IntegrationBranch: "main"},
		{ID: "repo2", Name: "two", RemoteURL: "https://git.example/two.git", DefaultBranch: "main", IntegrationBranch: "main"},
	}
	g.Members = []protocol.ProjectMember{
		{AgentID: "leader", Role: protocol.ProjectRoleLeader},
		{AgentID: "dev", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{{RepositoryID: "repo1", WorkspaceRoot: "/work/ag-dev/", ProjectSubpath: "one"}}},
		{AgentID: "dev", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{{RepositoryID: "repo2", WorkspaceRoot: "/work/ag-dev", ProjectSubpath: "two"}}},
		{AgentID: "reviewer", Role: protocol.ProjectRoleReviewer},
	}
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err != nil {
		t.Fatalf("same developer with two human-added repository assignments rejected: %v", err)
	}
	if got := g.Members[1].Repositories[0].WorkspaceRoot; got != "/work/ag-dev" {
		t.Fatalf("normalized workspace root=%q", got)
	}
	if got := g.Members[1].Repositories[0].WorktreePath; got != "/work/ag-dev/one" {
		t.Fatalf("computed worktree path=%q", got)
	}
	if got := g.Members[2].Repositories[0].WorktreePath; got != "/work/ag-dev/two" {
		t.Fatalf("computed second worktree path=%q", got)
	}
	g.Members = []protocol.ProjectMember{
		{AgentID: "leader", Role: protocol.ProjectRoleLeader},
		{AgentID: "dev", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{{RepositoryID: "repo1", WorktreePath: "/work/dev/repo1"}, {RepositoryID: "repo2", WorktreePath: "/work/dev/repo2"}}},
		{AgentID: "reviewer", Role: protocol.ProjectRoleReviewer},
	}
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err == nil {
		t.Fatal("single developer row with multiple repository bindings was accepted")
	}
}

func TestDeveloperWorkspaceRootAndProjectSubpathValidation(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	base := f.group
	base.Repositories = []protocol.ProjectRepository{
		{ID: "repo1", Name: "one", RemoteURL: "https://git.example/one.git", DefaultBranch: "main", IntegrationBranch: "main"},
		{ID: "repo2", Name: "two", RemoteURL: "https://git.example/two.git", DefaultBranch: "main", IntegrationBranch: "main"},
	}
	validMembers := func(bindings ...protocol.RepoBinding) []protocol.ProjectMember {
		members := []protocol.ProjectMember{
			{AgentID: "leader", Role: protocol.ProjectRoleLeader},
			{AgentID: "reviewer", Role: protocol.ProjectRoleReviewer},
		}
		for _, binding := range bindings {
			members = append(members, protocol.ProjectMember{AgentID: "dev", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{binding}})
		}
		return members
	}

	g := base
	g.Members = validMembers(protocol.RepoBinding{RepositoryID: "repo1", WorkspaceRoot: "/work/ag-dev/", ProjectSubpath: "component/one"})
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err != nil {
		t.Fatalf("valid workspace root and subpath rejected: %v", err)
	}
	if got := g.Members[2].Repositories[0].WorktreePath; got != "/work/ag-dev/component/one" {
		t.Fatalf("computed nested worktree path=%q", got)
	}

	g = base
	g.Members = validMembers(protocol.RepoBinding{RepositoryID: "repo1", WorktreePath: "/work/legacy/repo"})
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err != nil {
		t.Fatalf("legacy worktreePath rejected: %v", err)
	}

	g = base
	g.Members = validMembers(
		protocol.RepoBinding{RepositoryID: "repo1", WorkspaceRoot: "/work/ag-dev", ProjectSubpath: "one"},
		protocol.RepoBinding{RepositoryID: "repo2", WorkspaceRoot: "/work/other-root", ProjectSubpath: "two"},
	)
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err == nil || !strings.Contains(err.Error(), "workspaceRoot") {
		t.Fatalf("different workspace roots for one agent accepted: %v", err)
	}

	for _, subpath := range []string{"../escape", "/absolute", "C:\\absolute", "C:relative", "nested/../../escape", "nested//empty", ""} {
		g = base
		g.Members = validMembers(protocol.RepoBinding{RepositoryID: "repo1", WorkspaceRoot: "/work/ag-dev", ProjectSubpath: subpath})
		if err := f.svc.normalizeAndValidateGroup(ctx, &g); err == nil {
			t.Fatalf("unsafe projectSubpath %q accepted", subpath)
		}
	}

	g = base
	g.Members = validMembers(
		protocol.RepoBinding{RepositoryID: "repo1", WorkspaceRoot: "/work/ag-dev", ProjectSubpath: "same"},
		protocol.RepoBinding{RepositoryID: "repo2", WorkspaceRoot: "/work/ag-dev", ProjectSubpath: "same"},
	)
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err == nil || !strings.Contains(err.Error(), "already assigned") {
		t.Fatalf("duplicate worktree path accepted: %v", err)
	}
}
