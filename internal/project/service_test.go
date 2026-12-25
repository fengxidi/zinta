package project

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"zinta/internal/chatrunner"
	"zinta/internal/protocol"
	"zinta/internal/store"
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
	mu           sync.Mutex
	inspectCalls int
	createCalls  []string
	mergeCalls   []string
	verifyCalls  []string
	conflictOn   string
	conflicted   bool
}

func (g *fakeGit) CreateTaskBranch(_ context.Context, _ protocol.ProjectRepository, _, branch string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.createCalls = append(g.createCalls, branch)
	return "base-sha", nil
}
func (g *fakeGit) InspectBranch(_ context.Context, _ protocol.ProjectRepository, _, branch string) (BranchInfo, error) {
	g.mu.Lock()
	g.inspectCalls++
	g.mu.Unlock()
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
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]"):
			text = "# 整体方案\n统一接口、边界和验证约定。"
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
	f.confirmSolution(req.ID)
	return f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
}

func (f *serviceFixture) confirmSolution(id string) protocol.ProjectRequirement {
	f.t.Helper()
	f.waitRequirement(id, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSolutionPending && r.LeaderTurnID == ""
	})
	confirmed, err := f.svc.ConfirmSolution(context.Background(), f.user, id, "# 整体方案\n统一接口、边界和验证约定。")
	if err != nil {
		f.t.Fatalf("confirm overall solution: %v", err)
	}
	if confirmed.SolutionVersion == 0 || confirmed.SolutionConfirmedAt == nil {
		f.t.Fatalf("solution confirmation metadata missing: %+v", confirmed)
	}
	return confirmed
}

func TestSolutionDocumentFlowAndPromptInjection(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	doc := "# Overall Solution\nKeep the API stable and split read/write paths."
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.mu.Unlock()
		if strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]") && !strings.Contains(req.Prompt, "补充要求：") {
			// The first solution turn must be Markdown, not plan JSON.
			return asStartedTurn(resultTurn(doc), req), nil
		}
		return f.start(context.Background(), req)
	}
	req, err := f.svc.StartRequirement(ctx, f.user, f.group.ID, "build feature", "solution-flow")
	if err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build a feature", []string{"workspace API remains compatible"}); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSolutionPending && r.LeaderTurnID == "" && r.SolutionDocument != ""
	})
	if !req.SolutionRequired || req.SolutionDocument != doc || req.SolutionVersion != 0 {
		t.Fatalf("solution draft = %+v", req)
	}
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err == nil {
		t.Fatal("plan accepted before solution confirmation")
	}
	confirmed, err := f.svc.ConfirmSolution(ctx, f.user, req.ID, doc+"\nHuman decision: use repository boundaries.")
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.SolutionVersion != 1 || confirmed.SolutionConfirmedAt == nil {
		t.Fatalf("confirmed solution metadata = %+v", confirmed)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
	if req.Tasks[0].SolutionVersion != 1 {
		t.Fatalf("task solution version = %d", req.Tasks[0].SolutionVersion)
	}
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool { return r.Status == protocol.RequirementStatusVerifying })

	f.mu.Lock()
	requests := append([]chatrunner.Request(nil), f.requests...)
	f.mu.Unlock()
	var solutionReq, planReq, developerReq, reviewerReq *chatrunner.Request
	for i := range requests {
		r := &requests[i]
		switch {
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:solution]"):
			solutionReq = r
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:plan]"):
			planReq = r
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:developer]"):
			developerReq = r
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:reviewer-review]"):
			reviewerReq = r
		}
	}
	if solutionReq == nil || !strings.Contains(solutionReq.Prompt, "只输出 Markdown") || strings.Contains(solutionReq.Prompt, "只输出一个 JSON 对象") {
		t.Fatalf("solution prompt = %+v", solutionReq)
	}
	for name, request := range map[string]*chatrunner.Request{"plan": planReq, "developer": developerReq, "reviewer": reviewerReq} {
		if request == nil || !strings.Contains(request.Prompt, "Human decision: use repository boundaries.") || !strings.Contains(request.Prompt, "整体方案文档") {
			t.Fatalf("%s prompt missing confirmed solution: %+v", name, request)
		}
	}
}

func TestRetryProjectPlanReparsesOrRegeneratesPlan(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	planCalls := 0
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		switch {
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]"):
			return asStartedTurn(resultTurn("# Overall plan\nKeep one contract."), req), nil
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]"):
			planCalls++
			if planCalls == 1 {
				return asStartedTurn(resultTurn("not valid json"), req), nil
			}
			return asStartedTurn(resultTurn("```json\n"+`{"summary":"regenerated","tasks":[{"id":"T1","title":"Implement","description":"Do it","repositoryId":"repo1","assigneeAgentId":"dev","dependsOn":[],"acceptanceCriteria":["works"]}]}`+"\n```"), req), nil
		}
		return f.start(ctx, req)
	}
	req, err := f.svc.StartRequirement(ctx, f.user, f.group.ID, "build feature", "retry-plan")
	if err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build it", []string{"works"}); err != nil {
		t.Fatal(err)
	}
	f.confirmSolution(req.ID)
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError != ""
	})
	req, err = f.svc.RetryPlan(ctx, f.user, req.ID)
	if err != nil {
		t.Fatalf("RetryPlan: %v", err)
	}
	if planCalls < 2 {
		f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
			return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
		})
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
	if planCalls != 2 {
		t.Fatalf("plan calls=%d", planCalls)
	}
}

func TestRetryPlanAllowsLegacyRequirementWithoutSolution(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		if strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]") {
			return asStartedTurn(resultTurn("```json\n"+`{"summary":"legacy retry","tasks":[{"id":"T1","title":"Legacy task","description":"Do it","repositoryId":"repo1","assigneeAgentId":"dev","dependsOn":[],"acceptanceCriteria":["works"]}]}`+"\n```"), req), nil
		}
		return f.start(ctx, req)
	}
	now := f.currentNow()
	req := protocol.ProjectRequirement{
		ID: "req-legacy-plan", GroupID: f.group.ID, OwnerUserID: f.user.ID,
		IdempotencyKey: "legacy-plan", RequestHash: "legacy-hash", Title: "Legacy", OriginalPrompt: "legacy",
		Spec: "legacy", Status: protocol.RequirementStatusPlanPending, Phase: protocol.ProjectPhaseLeaderPlan,
		PlanError: "legacy parse error", LeaderAgentID: "leader", Version: 1, LastProgressAt: now, CreatedAt: now, UpdatedAt: now,
		Tasks: []protocol.ProjectTask{},
	}
	if _, _, err := f.st.CreateProjectRequirement(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RetryPlan(ctx, f.user, req.ID); err != nil {
		t.Fatalf("legacy RetryPlan: %v", err)
	}
	got := f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
	if got.SolutionRequired || got.SolutionVersion != 0 || got.SolutionDocument != "" {
		t.Fatalf("legacy requirement unexpectedly required a solution: %+v", got)
	}
}

func TestConfirmSolutionValidatesDocument(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		if strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]") {
			return asStartedTurn(resultTurn("# Draft"), req), nil
		}
		return f.start(context.Background(), req)
	}
	req, err := f.svc.StartRequirement(ctx, f.user, f.group.ID, "build feature", "solution-validation")
	if err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build it", []string{"works"}); err != nil {
		t.Fatal(err)
	}
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSolutionPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSolution(ctx, f.user, req.ID, "  "); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("empty solution accepted: %v", err)
	}
	if _, err := f.svc.ConfirmSolution(ctx, f.user, req.ID, strings.Repeat("x", (64<<10)+1)); err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Fatalf("oversized solution accepted: %v", err)
	}
	if _, err := f.svc.ConfirmSolution(ctx, f.user, req.ID, "# Confirmed"); err != nil {
		t.Fatal(err)
	}
}

func TestBusinessProjectRunsWithoutGitAndCollectsDeliverables(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	business, err := f.svc.CreateGroup(ctx, f.user, protocol.ProjectGroup{
		Name: "Business Project", Description: "report work", ProjectType: protocol.ProjectTypeBusiness,
		WorkspaceRoot: "/work/business",
		Members: []protocol.ProjectMember{
			{AgentID: "leader", Role: protocol.ProjectRoleLeader},
			{AgentID: "dev", Role: protocol.ProjectRoleDeveloper},
			{AgentID: "reviewer", Role: protocol.ProjectRoleReviewer},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.group = business
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.mu.Unlock()
		turn := resultTurn("done")
		switch {
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:clarification]"):
			turn = resultTurn("Please confirm the business requirement.")
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]"):
			turn = resultTurn("# Business delivery plan\nAll reports use totals from the source workbook.")
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]"):
			turn = resultTurn("```json\n" + `{"summary":"business plan","tasks":[{"id":"T1","title":"Create report","description":"Create report.xlsx from sales data","assigneeAgentId":"dev","dependsOn":[],"acceptanceCriteria":["report.xlsx exists"]}]}` + "\n```")
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:developer]"):
			turn = resultTurn("report.xlsx created")
			turn.end.Artifacts = []string{"report.xlsx"}
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:leader-review]"):
			turn = resultTurn(`{"decision":"approve","notes":"leader ok"}`)
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:reviewer-review]"):
			turn = resultTurn(`{"decision":"approve","notes":"reviewer ok"}`)
		}
		return asStartedTurn(turn, req), nil
	}
	req, err := f.svc.StartRequirement(ctx, f.user, business.ID, "Prepare the sales report", "business-1")
	if err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Prepare a sales report", []string{"report.xlsx exists"}); err != nil {
		t.Fatal(err)
	}
	f.confirmSolution(req.ID)
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
	task := req.Tasks[0]
	wantOutputDir := "outputs/" + req.ID + "/T1"
	if task.WorkDir != "/work/business" || task.OutputDir != wantOutputDir || task.WorktreePath != "" || task.BranchName != "" || task.RepositoryID != "" {
		t.Fatalf("normalized business task=%+v", task)
	}
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusVerifying
	})
	task = req.Tasks[0]
	if len(task.DeliverablePaths) != 1 || task.DeliverablePaths[0] != "report.xlsx" {
		t.Fatalf("deliverable paths=%+v", task.DeliverablePaths)
	}

	f.mu.Lock()
	requests := append([]chatrunner.Request(nil), f.requests...)
	f.mu.Unlock()
	var developerReq, leaderReview, reviewerReview *chatrunner.Request
	for i := range requests {
		r := &requests[i]
		switch {
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:developer]"):
			developerReq = r
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:leader-review]"):
			leaderReview = r
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:reviewer-review]"):
			reviewerReview = r
		}
	}
	if developerReq == nil || developerReq.Workdir != "/work/business/"+wantOutputDir || !developerReq.CollectArtifacts {
		t.Fatalf("developer request=%+v", developerReq)
	}
	if leaderReview == nil || reviewerReview == nil {
		t.Fatalf("missing review requests: leader=%v reviewer=%v", leaderReview, reviewerReview)
	}
	if leaderReview.Workdir != "" || reviewerReview.Workdir != "" {
		t.Fatalf("business reviewers must not receive workdir: leader=%q reviewer=%q", leaderReview.Workdir, reviewerReview.Workdir)
	}
	if !strings.Contains(reviewerReview.Prompt, "report.xlsx") || !strings.Contains(reviewerReview.Prompt, "不需要访问文件系统") ||
		!strings.Contains(reviewerReview.Prompt, "Create report.xlsx from sales data") || !strings.Contains(reviewerReview.Prompt, "report.xlsx created") {
		t.Fatalf("reviewer prompt missing task/result/manifest evidence:\n%s", reviewerReview.Prompt)
	}
	f.git.mu.Lock()
	gitCalls := f.git.inspectCalls + len(f.git.createCalls) + len(f.git.mergeCalls) + len(f.git.verifyCalls)
	f.git.mu.Unlock()
	if gitCalls != 0 {
		t.Fatalf("business flow called Git %d times", gitCalls)
	}
}

func TestPlanAssignsUniqueWorktreeForAnotherDeveloperOnSameRepo(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	group, err := f.svc.CreateGroup(ctx, f.user, protocol.ProjectGroup{
		Name: "Same Repo", WorkspaceRoot: "/work/team",
		Repositories: []protocol.ProjectRepository{{ID: "repo-1", Name: "luca", RemoteURL: "https://git.example/luca.git", DefaultBranch: "main", IntegrationBranch: "main"}},
		Members: []protocol.ProjectMember{
			{AgentID: "leader", Role: protocol.ProjectRoleLeader},
			{AgentID: "dev", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{{RepositoryID: "repo-1", WorkspaceRoot: "/work/team", ProjectSubpath: "luca", WorktreePath: "/work/team/luca"}}},
			{AgentID: "reviewer", Role: protocol.ProjectRoleReviewer},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		switch {
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]"):
			return asStartedTurn(resultTurn("# Overall plan"), req), nil
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]"):
			return asStartedTurn(resultTurn("```json\n"+`{"summary":"two devs","agents":[{"id":"new-dev","role":"developer","existingAgentId":"dev2","repositoryId":"repo-1","projectSubpath":"luca","workspaceRoot":"/work/team"}],"tasks":[{"id":"T1","title":"Analyze","description":"Do it","repositoryId":"repo-1","assigneeAgentId":"new-dev","dependsOn":[],"acceptanceCriteria":["works"]}]}`+"\n```"), req), nil
		}
		return f.start(ctx, req)
	}
	req, err := f.svc.StartRequirement(ctx, f.user, group.ID, "analyze luca", "same-repo-worktree")
	if err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Analyze finance data", []string{"works"}); err != nil {
		t.Fatal(err)
	}
	f.confirmSolution(req.ID)
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
	if len(req.TeamProposals) != 1 || req.TeamProposals[0].ProjectSubpath == "luca" {
		t.Fatalf("proposal worktree was not disambiguated: %+v", req.TeamProposals)
	}
	if req.Tasks[0].WorktreePath == "/work/team/luca" {
		t.Fatalf("task reused existing worktree: %+v", req.Tasks[0])
	}
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatalf("confirm plan with disambiguated worktree: %v", err)
	}
	updated, err := f.st.ProjectGroupByID(ctx, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	first, ok1 := findDeveloperWorktree(updated, "dev", "repo-1")
	second, ok2 := findDeveloperWorktree(updated, "dev2", "repo-1")
	if !ok1 || !ok2 || first == second {
		t.Fatalf("expected distinct worktrees, got dev=%q ok=%v dev2=%q ok=%v", first, ok1, second, ok2)
	}
}

func TestPlanAddsConfirmableDeveloperProposalForExistingDeveloperInAnotherRepo(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	group, err := f.svc.CreateGroup(ctx, f.user, protocol.ProjectGroup{
		Name: "Multi Repo", WorkspaceRoot: "/work/multi",
		Repositories: []protocol.ProjectRepository{
			{ID: "repo-1", Name: "one", RemoteURL: "https://git.example/one.git", DefaultBranch: "main", IntegrationBranch: "main"},
			{ID: "repo-2", Name: "two", RemoteURL: "https://git.example/two.git", DefaultBranch: "main", IntegrationBranch: "main"},
		},
		Members: []protocol.ProjectMember{
			{AgentID: "leader", Role: protocol.ProjectRoleLeader},
			{AgentID: "dev", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{{RepositoryID: "repo-1", WorkspaceRoot: "/work/multi", ProjectSubpath: "one", WorktreePath: "/work/multi/one"}}},
			{AgentID: "reviewer", Role: protocol.ProjectRoleReviewer},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		switch {
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]"):
			return asStartedTurn(resultTurn("# Overall plan"), req), nil
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]"):
			return asStartedTurn(resultTurn("```json\n"+`{"summary":"cross repo","tasks":[{"id":"task-1-contracts","title":"Contracts","description":"Work in repo two","repositoryId":"repo-2","assigneeAgentId":"dev","dependsOn":[],"acceptanceCriteria":["works"]}]}`+"\n```"), req), nil
		}
		return f.start(ctx, req)
	}
	req, err := f.svc.StartRequirement(ctx, f.user, group.ID, "build cross repo feature", "cross-repo")
	if err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build it", []string{"works"}); err != nil {
		t.Fatal(err)
	}
	f.confirmSolution(req.ID)
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
	if len(req.TeamProposals) != 1 || req.TeamProposals[0].ExistingAgentID != "dev" || req.TeamProposals[0].RepositoryID != "repo-2" {
		t.Fatalf("auto proposal = %+v", req.TeamProposals)
	}
	if req.Tasks[0].AssigneeAgentID != "dev" || req.Tasks[0].WorktreePath != "/work/multi/repo-2" {
		t.Fatalf("task = %+v", req.Tasks[0])
	}
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatalf("confirm plan with auto proposal: %v", err)
	}
	updated, err := f.st.ProjectGroupByID(ctx, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findDeveloperWorktree(updated, "dev", "repo-2"); !ok {
		t.Fatalf("auto proposal was not applied: %+v", updated.Members)
	}
}

func TestPlanValidationFailureKeepsParsedTasksForManualEdit(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	f.svc.start = func(_ context.Context, req chatrunner.Request) (startedTurn, error) {
		switch {
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]"):
			return asStartedTurn(resultTurn("# Overall plan"), req), nil
		case strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]"):
			return asStartedTurn(resultTurn("```json\n"+`{"summary":"needs edit","tasks":[{"id":"T1","title":"Fix assignee","description":"Manual edit needed","repositoryId":"repo1","assigneeAgentId":"not-an-agent","dependsOn":[],"acceptanceCriteria":["works"]}]}`+"\n```"), req), nil
		}
		return f.start(ctx, req)
	}
	req, err := f.svc.StartRequirement(ctx, f.user, f.group.ID, "build feature", "manual-edit")
	if err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if _, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "Build it", []string{"works"}); err != nil {
		t.Fatal(err)
	}
	f.confirmSolution(req.ID)
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError != ""
	})
	if len(req.Tasks) != 1 || req.Tasks[0].ID != "T1" || req.Tasks[0].AssigneeAgentID != "not-an-agent" {
		t.Fatalf("parsed tasks were discarded on validation failure: %+v", req.Tasks)
	}
	if _, err := f.svc.UpdatePlan(ctx, f.user, req.ID, "manual", []protocol.ProjectTask{{
		ID: "T1", Title: "Fix assignee", Description: "Manual edit needed", RepositoryID: "repo1", AssigneeAgentID: "dev", AcceptanceCriteria: []string{"works"},
	}}, nil); err != nil {
		t.Fatalf("manual edit after validation failure: %v", err)
	}
}

func TestDeveloperPromptLocalRepositorySkipsRemoteFetchAndPush(t *testing.T) {
	f := newServiceFixture(t)
	group := f.group
	group.Repositories = []protocol.ProjectRepository{{
		ID: "repo1", Name: "luca", LocalPath: "/home/zhengguo/work/agent/luca", DefaultBranch: "main", IntegrationBranch: "main",
	}}
	req := protocol.ProjectRequirement{ID: "req-local", Title: "Luca", Spec: "Build Luca", LeaderAgentID: "leader"}
	task := protocol.ProjectTask{
		ID: "T1", Title: "Implement", Description: "Do it", RepositoryID: "repo1", AssigneeAgentID: "dev",
		BaseBranch: "main", BranchName: "project/req-local/T1", WorktreePath: "/home/zhengguo/work/agent/luca/ag-dev",
		AcceptanceCriteria: []string{"works"},
	}
	prompt := developerPrompt(&req, group, &task, stageDeveloper, "")
	if strings.Contains(prompt, "：git fetch origin，") || strings.Contains(prompt, "push 到该任务分支") {
		t.Fatalf("local repository prompt still requires remote fetch/push:\n%s", prompt)
	}
	if !strings.Contains(prompt, "任务分支已在本地仓库创建") {
		t.Fatalf("local repository prompt missing local branch instruction:\n%s", prompt)
	}
}

func TestNormalizeTeamProposalsDropsReviewerRepositoryBindings(t *testing.T) {
	group := protocol.ProjectGroup{
		ProjectType: protocol.ProjectTypeSoftware, WorkspaceRoot: "/work/team",
		Repositories: []protocol.ProjectRepository{{ID: "repo1", Name: "repo", RemoteURL: "https://git.example/repo.git", DefaultBranch: "main", IntegrationBranch: "main"}},
	}
	got, err := normalizeTeamProposals(group, []protocol.ProjectAgentProposal{{
		ID: "proposal-reviewer", Role: protocol.ProjectRoleReviewer, ExistingAgentID: "reviewer",
		RepositoryID: "repo1", ProjectSubpath: "repo",
	}})
	if err != nil {
		t.Fatalf("normalize reviewer proposal: %v", err)
	}
	if len(got) != 1 || got[0].RepositoryID != "" || got[0].ProjectSubpath != "" {
		t.Fatalf("reviewer binding was not normalized: %+v", got)
	}
}

func TestParsePlanAcceptsStringAcceptanceCriteria(t *testing.T) {
	plan, err := parsePlanResponse(`{"summary":"plan","tasks":[{"id":"task-1","title":"Implement","description":"Do it","repositoryId":"repo-1","assigneeAgentId":"dev","dependsOn":"task-0, task-00","acceptanceCriteria":"all tests pass"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Tasks) != 1 || len(plan.Tasks[0].AcceptanceCriteria) != 1 || plan.Tasks[0].AcceptanceCriteria[0] != "all tests pass" {
		t.Fatalf("plan=%+v", plan)
	}
	if len(plan.Tasks[0].DependsOn) != 2 || plan.Tasks[0].DependsOn[0] != "task-0" || plan.Tasks[0].DependsOn[1] != "task-00" {
		t.Fatalf("dependsOn=%+v", plan.Tasks[0].DependsOn)
	}
}

func TestConfirmSpecFallsBackToLeaderReplyAndAllowsEmptyCriteria(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	req, err := f.svc.StartRequirement(ctx, f.user, f.group.ID, "build feature", "spec-fallback")
	if err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	confirmed, err := f.svc.ConfirmSpec(ctx, f.user, req.ID, "", nil)
	if err != nil {
		t.Fatalf("confirm empty spec: %v", err)
	}
	if confirmed.Spec != "请确认功能范围和验收标准。" || len(confirmed.AcceptanceCriteria) != 0 {
		t.Fatalf("confirmed spec=%q criteria=%+v", confirmed.Spec, confirmed.AcceptanceCriteria)
	}
	if confirmed.Status != protocol.RequirementStatusSolutionPlanning && confirmed.Status != protocol.RequirementStatusSolutionPending {
		t.Fatalf("confirm spec did not enter solution stage: status=%q phase=%q", confirmed.Status, confirmed.Phase)
	}
	f.confirmSolution(req.ID)
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == ""
	})
}

func TestSendUserMessageQueuesWhileLeaderTurnIsRunning(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	now := f.currentNow()
	req := protocol.ProjectRequirement{
		ID: protocol.NewID("req"), GroupID: f.group.ID, OwnerUserID: f.user.ID,
		IdempotencyKey: "queued-message", RequestHash: "hash", Title: "queued", OriginalPrompt: "initial",
		Status: protocol.RequirementStatusClarifying, Phase: protocol.ProjectPhaseLeaderDiscussion,
		Version: 1, LeaderAgentID: "leader", LeaderTurnID: "tn-running",
		Tasks: []protocol.ProjectTask{}, Reviews: []protocol.ProjectReview{}, Deployments: []protocol.ProjectDeployment{},
		LastProgressAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if _, _, err := f.st.CreateProjectRequirement(ctx, req); err != nil {
		t.Fatal(err)
	}
	saved, err := f.svc.SendUserMessage(ctx, f.user, req.ID, "补充说明")
	if err != nil {
		t.Fatalf("queue supplemental message: %v", err)
	}
	if len(saved.Messages) != 1 || saved.Messages[0].Content != "补充说明" || saved.LeaderTurnID != "tn-running" {
		t.Fatalf("queued requirement=%+v", saved)
	}
}

func TestRequirementWithoutDeploymentEnvironmentSkipsDeployment(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	g := f.group
	g.Environments = nil
	updated, err := f.svc.UpdateGroup(ctx, f.user, g, g.Version)
	if err != nil {
		t.Fatal(err)
	}
	f.group = updated
	req := f.startConfirmedRequirement("no deployment")
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusVerifying
	})
	if req.Phase != protocol.ProjectPhaseHumanVerification {
		t.Fatalf("phase=%q", req.Phase)
	}
	if len(req.Deployments) != 0 || len(f.deploy.calls) != 0 {
		t.Fatalf("deployments=%+v calls=%+v", req.Deployments, f.deploy.calls)
	}
	if req.VerifyBranches["repo1"] != "project/"+req.ID+"/verify" {
		t.Fatalf("verify branches=%+v", req.VerifyBranches)
	}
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
	f.confirmSolution(req.ID)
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
	if devReq.WorktreeRepoURL != "https://git.example/repo.git" || devReq.WorktreeRepoPath != "" || devReq.WorktreeBranch != "project/"+req.ID+"/T1" {
		t.Fatalf("developer worktree preparation metadata=%+v", devReq)
	}
	if leaderReq == nil || !leaderReq.Project || leaderReq.Discussion || !leaderReq.AllowTools {
		t.Fatalf("leader review request=%+v", leaderReq)
	}
	if reviewerReq == nil || !reviewerReq.Project || reviewerReq.Discussion || !reviewerReq.AllowTools {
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

func TestReworkFeedbackIsDeliveredToDeveloperPromptAndMessage(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	leaderRounds, reviewerRounds := 0, 0
	f.svc.start = func(_ context.Context, r chatrunner.Request) (startedTurn, error) {
		switch {
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:leader-review]"):
			f.mu.Lock()
			f.requests = append(f.requests, r)
			leaderRounds++
			round := leaderRounds
			f.mu.Unlock()
			text := `{"decision":"approve","notes":"leader ok"}`
			if round == 1 {
				text = `{"decision":"rework","notes":"负责人意见：修复边界校验","risk":"边界风险"}`
			}
			return asStartedTurn(resultTurn(text), r), nil
		case strings.Contains(r.Prompt, "[PROJECT_STAGE:reviewer-review]"):
			f.mu.Lock()
			f.requests = append(f.requests, r)
			reviewerRounds++
			round := reviewerRounds
			f.mu.Unlock()
			text := `{"decision":"approve","notes":"reviewer ok"}`
			if round == 1 {
				text = `{"decision":"rework","notes":"独立审查意见：补充回归测试","risk":"遗漏风险"}`
			}
			return asStartedTurn(resultTurn(text), r), nil
		default:
			return f.start(context.Background(), r)
		}
	}
	req := f.startConfirmedRequirement("rework feedback")
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err != nil {
		t.Fatal(err)
	}
	req = f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusVerifying
	})
	f.mu.Lock()
	var reworkPrompt string
	for _, call := range f.requests {
		if call.Agent.ID == "dev" && strings.Contains(call.Prompt, "[PROJECT_STAGE:rework]") {
			reworkPrompt = call.Prompt
		}
	}
	f.mu.Unlock()
	if reworkPrompt == "" {
		t.Fatal("missing developer rework turn")
	}
	for _, want := range []string{"负责人意见：修复边界校验", "独立审查意见：补充回归测试", "边界风险", "遗漏风险"} {
		if !strings.Contains(reworkPrompt, want) {
			t.Fatalf("rework prompt missing %q:\n%s", want, reworkPrompt)
		}
	}
	foundMessage := false
	for _, msg := range req.Messages {
		if msg.TaskID == "T1" && msg.ToRole == protocol.ProjectRoleDeveloper &&
			strings.Contains(msg.Content, "负责人意见：修复边界校验") &&
			strings.Contains(msg.Content, "独立审查意见：补充回归测试") {
			foundMessage = true
			break
		}
	}
	if !foundMessage {
		t.Fatalf("rework message missing review feedback: %+v", req.Messages)
	}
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

func TestRecoverMarksInterruptedSolutionTurnPending(t *testing.T) {
	f := newServiceFixture(t)
	ctx := context.Background()
	now := f.currentNow()
	req := protocol.ProjectRequirement{
		ID: "req-solution-recover", GroupID: f.group.ID, OwnerUserID: f.user.ID, Title: "Recover solution",
		Status: protocol.RequirementStatusSolutionPlanning, Phase: protocol.ProjectPhaseLeaderSolution,
		Version: 1, LeaderAgentID: "leader", LeaderTurnID: "leader-turn", LastProgressAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if _, _, err := f.st.CreateProjectRequirement(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := f.st.ProjectRequirementByID(ctx, req.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != protocol.RequirementStatusSolutionPending || got.Phase != protocol.ProjectPhaseLeaderSolution || got.LeaderTurnID != "" || !strings.Contains(got.SolutionError, "Hub 重启") {
		t.Fatalf("recovered solution requirement = %+v", got)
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
	f.confirmSolution(req.ID)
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
	f.confirmSolution(req.ID)
	f.waitRequirement(req.ID, func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.TeamProposals) == 1
	})
	if _, err := f.svc.ConfirmPlan(ctx, f.user, req.ID); err == nil || !strings.Contains(err.Error(), "must be created") {
		t.Fatalf("unprovisioned proposal accepted: %v", err)
	}
}

func TestLeaderPromptRequiresReviewerWhenProjectHasNone(t *testing.T) {
	f := newServiceFixture(t)
	group := f.group
	group.Members = group.Members[:0:0]
	for _, member := range f.group.Members {
		if member.Role != protocol.ProjectRoleReviewer {
			group.Members = append(group.Members, member)
		}
	}
	req := protocol.ProjectRequirement{
		ID: "req-prompt", GroupID: group.ID, Title: "Prompt test", Spec: "Build it",
		AcceptanceCriteria: []string{"works"}, LeaderAgentID: "leader",
	}
	prompt := f.svc.leaderPrompt(&req, group, stagePlan, "")
	if !strings.Contains(prompt, "agents 中必须包含且仅包含一个 reviewer 提案") {
		t.Fatalf("leader prompt did not require a reviewer proposal:\n%s", prompt)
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
	g.Members = validMembers(protocol.RepoBinding{RepositoryID: "repo1", WorkspaceRoot: "/work/ag-dev/", ProjectSubpath: "."})
	if err := f.svc.normalizeAndValidateGroup(ctx, &g); err != nil {
		t.Fatalf("root project subpath rejected: %v", err)
	}
	if got := g.Members[2].Repositories[0].WorktreePath; got != "/work/ag-dev" {
		t.Fatalf("root project subpath worktree=%q", got)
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
