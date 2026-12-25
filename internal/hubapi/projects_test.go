package hubapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"zinta/internal/chatrunner"
	"zinta/internal/project"
	"zinta/internal/protocol"
	"zinta/internal/store"
)

func projectRequest(s *Server, token, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func seedProjectAgents(t *testing.T, st *store.MemStore, ownerID, typeName string) {
	t.Helper()
	for _, id := range []string{"leader", "dev", "reviewer"} {
		a := protocol.Agent{ID: id, Name: id, OwnerID: ownerID, Type: typeName, Status: protocol.StatusOnline}
		if err := st.CreateAgent(context.Background(), a); err != nil {
			t.Fatal(err)
		}
	}
}

func projectGroupBody() string {
	return `{
  "name":"Project One","description":"desc","workspaceRoot":"/work/team",
  "repositories":[{"id":"repo1","name":"repo","remoteUrl":"https://git.example/repo.git","defaultBranch":"main","integrationBranch":"main"}],
  "members":[
    {"agentId":"leader","role":"leader"},
    {"agentId":"dev","role":"developer","repositories":[{"repositoryId":"repo1","workspaceRoot":"/work/dev","projectSubpath":"repo"}]},
    {"agentId":"reviewer","role":"reviewer"}
  ]
}`
}

func TestProjectGroupAllowsCodexLeaderAndReviewer(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "project-codex-owner", "project-codex-owner")
	seedProjectAgents(t, st, u.ID, "codex")
	w := projectRequest(s, token, http.MethodPost, "/api/v1/project-groups", projectGroupBody())
	if w.Code != http.StatusCreated {
		t.Fatalf("create project group with codex leader/reviewer: %d %s", w.Code, w.Body)
	}
}

func TestProjectGroupCRUDValidationAndOwnership(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "project-owner", "project-owner")
	_, other := seedUser(t, st, "project-other", "project-other")
	seedProjectAgents(t, st, u.ID, "mock")

	if w := projectRequest(s, token, http.MethodPost, "/api/v1/project-groups", `{"name":"bad","repositories":[],"members":[]}`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid create: %d %s", w.Code, w.Body)
	}
	w := projectRequest(s, token, http.MethodPost, "/api/v1/project-groups", projectGroupBody())
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var g protocol.ProjectGroup
	if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	if g.ID == "" || g.OwnerUserID != u.ID || g.Status != protocol.ProjectGroupStatusActive || g.Members[0].Name != "leader" {
		t.Fatalf("group=%+v", g)
	}
	if g.WorkspaceRoot != "/work/team" {
		t.Fatalf("project workspace root=%q", g.WorkspaceRoot)
	}
	binding := g.Members[1].Repositories[0]
	if binding.WorkspaceRoot != "/work/dev" || binding.ProjectSubpath != "repo" || binding.WorktreePath != "/work/dev/repo" {
		t.Fatalf("normalized developer binding=%+v", binding)
	}
	path := "/api/v1/project-groups/" + g.ID
	for _, route := range []struct {
		method, path, body string
	}{
		{http.MethodGet, path, ""},
		{http.MethodPatch, path, fmt.Sprintf(`{"version":%d,"name":"stolen"}`, g.Version)},
		{http.MethodPost, path + "/archive", fmt.Sprintf(`{"version":%d}`, g.Version)},
		{http.MethodDelete, path, ""},
		{http.MethodGet, path + "/requirements", ""},
		{http.MethodPost, path + "/requirements", `{"prompt":"secret"}`},
	} {
		if w := projectRequest(s, other, route.method, route.path, route.body); w.Code != http.StatusNotFound {
			t.Fatalf("ownership %s: %d %s", route.path, w.Code, w.Body)
		}
		if w := projectRequest(s, "", route.method, route.path, route.body); w.Code != http.StatusUnauthorized {
			t.Fatalf("auth %s: %d", route.path, w.Code)
		}
	}
	w = projectRequest(s, token, http.MethodPatch, path, fmt.Sprintf(`{"version":%d,"name":"Renamed","workspaceRoot":"/work/team-2"}`, g.Version))
	if w.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	json.Unmarshal(w.Body.Bytes(), &g)
	if g.Name != "Renamed" || g.WorkspaceRoot != "/work/team-2" || g.Version != 2 || len(g.Members) != 3 {
		t.Fatalf("patched=%+v", g)
	}
	w = projectRequest(s, token, http.MethodGet, "/api/v1/project-groups", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), g.ID) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	w = projectRequest(s, token, http.MethodPost, path+"/archive", fmt.Sprintf(`{"version":%d}`, g.Version))
	if w.Code != http.StatusOK {
		t.Fatalf("archive: %d %s", w.Code, w.Body)
	}
	if w := projectRequest(s, token, http.MethodDelete, path, ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
}

type apiProjectTurn struct {
	text string
}

func (t *apiProjectTurn) Recv(_ context.Context, after int) (protocol.Event, bool, error) {
	if after > 0 {
		return protocol.Event{}, false, nil
	}
	return protocol.Event{Type: protocol.EventResult, Text: t.text}, true, nil
}
func (t *apiProjectTurn) Wait() chatrunner.EndState {
	return chatrunner.EndState{Status: protocol.EndDone}
}
func (t *apiProjectTurn) Cancel() {}

type apiProjectGit struct{}

func (g *apiProjectGit) CreateTaskBranch(context.Context, protocol.ProjectRepository, string, string) (string, error) {
	return "base-sha", nil
}
func (g *apiProjectGit) InspectBranch(_ context.Context, _ protocol.ProjectRepository, _, branch string) (project.BranchInfo, error) {
	return project.BranchInfo{Branch: branch, CommitSHA: "task-sha", Ahead: 1, DiffSummary: "diff", DiffPatch: "+diff"}, nil
}
func (g *apiProjectGit) RunChecks(context.Context, protocol.ProjectRepository, string) ([]protocol.TaskCheckResult, error) {
	return []protocol.TaskCheckResult{{Name: "unit", Passed: true}}, nil
}
func (g *apiProjectGit) MergeBranch(context.Context, protocol.ProjectRepository, string, string) (project.MergeResult, error) {
	return project.MergeResult{Merged: true, CommitSHA: "merge-sha"}, nil
}
func (g *apiProjectGit) CreateVerifyBranch(context.Context, protocol.ProjectRepository, string, string) (string, error) {
	return "verify-sha", nil
}

type apiProjectDeploy struct{}

func (d *apiProjectDeploy) Deploy(_ context.Context, env protocol.ProjectEnvironment, _ project.DeploymentRequest) (project.DeploymentResult, error) {
	return project.DeploymentResult{DeploymentID: "dep-1", Status: protocol.DeploymentStatusReady, URL: env.VerifyURL}, nil
}

func apiProjectStarter(_ context.Context, req chatrunner.Request) (project.TurnExecution, error) {
	text := "ok"
	switch {
	case strings.Contains(req.Prompt, "[PROJECT_STAGE:solution]"):
		text = "# Overall Solution\nUse one repository boundary and shared checks."
	case strings.Contains(req.Prompt, "[PROJECT_STAGE:plan]"):
		text = "```json\n" + `{"summary":"one task","tasks":[{"id":"T1","title":"Build","description":"Implement it","repositoryId":"repo1","assigneeAgentId":"dev","dependsOn":[],"acceptanceCriteria":["tests"]}]}` + "\n```"
	case strings.Contains(req.Prompt, "[PROJECT_STAGE:leader-review]"), strings.Contains(req.Prompt, "[PROJECT_STAGE:reviewer-review]"):
		text = `{"decision":"approve","notes":"ok"}`
	}
	return project.TurnExecution{Handle: &apiProjectTurn{text: text}, TurnID: protocol.NewID("tn"), SessionID: req.SessionID}, nil
}

func TestProjectRequirementDiscussionPlanAndCancelAPI(t *testing.T) {
	st := store.NewMem()
	ps := project.New(st, nil, project.Options{TurnStarter: apiProjectStarter, Git: &apiProjectGit{}, Deploy: &apiProjectDeploy{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	s := New(st, nil, nil, Options{ProjectService: ps, WorkspaceRoot: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	defer s.Close()
	u, token := seedUser(t, st, "api-owner", "api-owner")
	seedProjectAgents(t, st, u.ID, "mock")
	w := projectRequest(s, token, http.MethodPost, "/api/v1/project-groups", projectGroupBody())
	if w.Code != http.StatusCreated {
		t.Fatalf("group: %d %s", w.Code, w.Body)
	}
	var g protocol.ProjectGroup
	json.Unmarshal(w.Body.Bytes(), &g)
	w = projectRequest(s, token, http.MethodPost, "/api/v1/project-groups/"+g.ID+"/requirements", `{"prompt":"Build a feature","idempotencyKey":"req-1"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("start requirement: %d %s", w.Code, w.Body)
	}
	var req protocol.ProjectRequirement
	json.Unmarshal(w.Body.Bytes(), &req)
	waitAPI := func(predicate func(protocol.ProjectRequirement) bool) protocol.ProjectRequirement {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			got, err := st.ProjectRequirementByID(context.Background(), req.ID)
			if err == nil && predicate(got) {
				return got
			}
			if time.Now().After(deadline) {
				t.Fatalf("requirement wait status=%s turn=%s messages=%d", got.Status, got.LeaderTurnID, len(got.Messages))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	req = waitAPI(func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == ""
	})
	if w := projectRequest(s, token, http.MethodPost, "/api/v1/project-requirements/"+req.ID+"/messages", `{"content":"补充测试要求"}`); w.Code != http.StatusAccepted {
		t.Fatalf("message: %d %s", w.Code, w.Body)
	}
	waitAPI(func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSpecPending && r.LeaderTurnID == "" && len(r.Messages) >= 4
	})
	if w := projectRequest(s, token, http.MethodPost, "/api/v1/project-requirements/"+req.ID+"/confirm-spec", `{"spec":"Build it","acceptanceCriteria":["tests pass"]}`); w.Code != http.StatusAccepted {
		t.Fatalf("confirm spec: %d %s", w.Code, w.Body)
	}
	req = waitAPI(func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusSolutionPending && r.LeaderTurnID == ""
	})
	if w := projectRequest(s, token, http.MethodPost, "/api/v1/project-requirements/"+req.ID+"/confirm-solution", `{"document":"# Confirmed Solution\nKeep the API stable."}`); w.Code != http.StatusAccepted {
		t.Fatalf("confirm solution: %d %s", w.Code, w.Body)
	}
	req = waitAPI(func(r protocol.ProjectRequirement) bool {
		return r.Status == protocol.RequirementStatusPlanPending && r.PlanError == "" && len(r.Tasks) == 1
	})
	if w := projectRequest(s, token, http.MethodPut, "/api/v1/project-requirements/"+req.ID+"/plan", `{"summary":"edited","tasks":[{"id":"T1","title":"Edited","description":"Do it","repositoryId":"repo1","assigneeAgentId":"dev","acceptanceCriteria":["tests"]}]}`); w.Code != http.StatusOK {
		t.Fatalf("put plan: %d %s", w.Code, w.Body)
	}
	if w := projectRequest(s, token, http.MethodPost, "/api/v1/project-requirements/"+req.ID+"/confirm-plan", `{}`); w.Code != http.StatusAccepted {
		t.Fatalf("confirm plan: %d %s", w.Code, w.Body)
	}
	if w := projectRequest(s, token, http.MethodPost, "/api/v1/project-requirements/"+req.ID+"/cancel", `{}`); w.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	canceled, _ := st.ProjectRequirementByID(context.Background(), req.ID)
	if canceled.Status != protocol.RequirementStatusCanceled {
		t.Fatalf("status=%s", canceled.Status)
	}
}

func TestProjectVerificationEndpoint(t *testing.T) {
	s, st := newTestServer(t)
	defer s.Close()
	u, token := seedUser(t, st, "verify-owner", "verify-owner")
	now := protocol.Now()
	g := protocol.ProjectGroup{ID: "pg-verify", OwnerUserID: u.ID, Name: "P", Status: protocol.ProjectGroupStatusActive, Version: 1, CreatedAt: now, UpdatedAt: now, Members: []protocol.ProjectMember{{AgentID: "leader", Role: protocol.ProjectRoleLeader}, {AgentID: "dev", Role: protocol.ProjectRoleDeveloper}, {AgentID: "reviewer", Role: protocol.ProjectRoleReviewer}}, Repositories: []protocol.ProjectRepository{{ID: "r1", Name: "r", RemoteURL: "x", DefaultBranch: "main", IntegrationBranch: "main"}}}
	if err := st.CreateProjectGroup(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	r := protocol.ProjectRequirement{ID: "req-verify", GroupID: g.ID, OwnerUserID: u.ID, Title: "R", Status: protocol.RequirementStatusVerifying, Phase: protocol.ProjectPhaseHumanVerification, Version: 1, CreatedAt: now, UpdatedAt: now, LastProgressAt: now}
	if _, _, err := st.CreateProjectRequirement(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	w := projectRequest(s, token, http.MethodPost, "/api/v1/project-requirements/req-verify/verify", `{"passed":true,"notes":"works"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("verify: %d %s", w.Code, w.Body)
	}
	got, _ := st.ProjectRequirementByID(context.Background(), r.ID)
	if got.Status != protocol.RequirementStatusAccepted || got.HumanVerification == nil || !got.HumanVerification.Passed {
		t.Fatalf("verified=%+v", got)
	}
}
