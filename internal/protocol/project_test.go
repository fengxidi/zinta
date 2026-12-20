package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestProjectGroupJSONContract(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	g := ProjectGroup{
		ID: "pg1", OwnerUserID: "u1", Name: "New Project", Description: "desc", WorkspaceRoot: "/work/team", Status: ProjectGroupStatusActive, Version: 1, CreatedAt: now, UpdatedAt: now,
		Repositories: []ProjectRepository{{ID: "r1", Name: "repo", RemoteURL: "https://git.example/repo.git", DefaultBranch: "main", IntegrationBranch: "main"}},
		Members:      []ProjectMember{{AgentID: "a1", Name: "Lead", Role: ProjectRoleLeader}, {AgentID: "a2", Name: "Dev", Role: ProjectRoleDeveloper, Repositories: []RepoBinding{{RepositoryID: "r1", WorkspaceRoot: "/work/ag-dev", ProjectSubpath: "obs-pdp", WorktreePath: "/work/ag-dev/obs-pdp"}}}, {AgentID: "a3", Name: "Reviewer", Role: ProjectRoleReviewer}},
		Environments: []ProjectEnvironment{{ID: "e1", Name: "Preview", WebhookURL: "https://deploy.example/hook", VerifyURL: "https://verify.example"}},
	}
	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "ownerUserId", "name", "workspaceRoot", "status", "repositories", "members", "environments", "version"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("missing project group key %q: %s", key, raw)
		}
	}
	binding := g.Members[1].Repositories[0]
	if binding.WorkspaceRoot != "/work/ag-dev" || binding.ProjectSubpath != "obs-pdp" || binding.WorktreePath != "/work/ag-dev/obs-pdp" {
		t.Fatalf("repo binding lost: %+v", binding)
	}
	for _, key := range []string{"workspaceRoot", "projectSubpath", "worktreePath"} {
		if !strings.Contains(string(raw), `"`+key+`"`) {
			t.Fatalf("missing repo binding key %q: %s", key, raw)
		}
	}
}

func TestProjectRequirementJSONContractAndTerminalStatus(t *testing.T) {
	now := time.Now().UTC()
	r := ProjectRequirement{
		ID: "req1", GroupID: "pg1", OwnerUserID: "u1", Title: "Feature", OriginalPrompt: "Build it", Spec: "Scope", AcceptanceCriteria: []string{"works"}, Status: RequirementStatusVerifying, Version: 2,
		TeamProposals: []ProjectAgentProposal{{ID: "new-dev", Role: ProjectRoleDeveloper, Name: "obs-dev", Type: "codex", Description: "负责开发", RepositoryID: "r1", ProjectSubpath: "repo"}},
		Tasks:         []ProjectTask{{ID: "t1", Kind: ProjectTaskKindDevelopment, Title: "Task", RepositoryID: "r1", AssigneeAgentID: "a2", BranchName: "project/req1/t1", DependsOn: []string{}, AcceptanceCriteria: []string{"passes"}, Status: TaskStatusReviewerReview, Attempt: 1, CheckResults: []TaskCheckResult{{Name: "tests", Passed: true}}}},
		Messages:      []ProjectMessage{{ID: "m1", FromRole: ProjectRoleDeveloper, FromAgentID: "a2", ToRole: ProjectRoleDeveloper, ToAgentID: "a4", Content: "API ready", CreatedAt: now}},
		Reviews:       []ProjectReview{{ID: "rv1", TaskID: "t1", ReviewerRole: ProjectRoleLeader, Decision: ReviewDecisionApprove, Notes: "ok", CreatedAt: now}},
		Deployments:   []ProjectDeployment{{ID: "dep1", EnvironmentID: "e1", RepositoryID: "r1", Branch: "project/req1/verify", Status: DeploymentStatusReady, URL: "https://verify.example"}},
		LeaderAgentID: "a1",
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"acceptanceCriteria", "teamProposals", "tasks", "messages", "reviews", "deployments", "leaderAgentId"} {
		if !json.Valid(raw) || !containsJSONKey(raw, want) {
			t.Fatalf("missing %q in %s", want, raw)
		}
	}
	if r.Terminal() {
		t.Fatal("verifying must remain active until human acceptance")
	}
	for _, status := range []string{RequirementStatusClarifying, RequirementStatusPlanning, RequirementStatusExecuting, RequirementStatusIntegrating, RequirementStatusDeploying, RequirementStatusVerifying, RequirementStatusRework, RequirementStatusConflict} {
		if (ProjectRequirement{Status: status}).Terminal() {
			t.Fatalf("%s must not be terminal", status)
		}
	}
	for _, status := range []string{RequirementStatusAccepted, RequirementStatusCanceled} {
		if !(ProjectRequirement{Status: status}).Terminal() {
			t.Fatalf("%s must be terminal", status)
		}
	}
}

func containsJSONKey(raw []byte, key string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	_, ok := m[key]
	return ok
}

func TestProjectGroupCapabilityDefaultsEnabled(t *testing.T) {
	if !DefaultHubCapabilities().ProjectGroups {
		t.Fatal("project groups capability must default true")
	}
}

func TestProjectRepositoryLocalPathJSON(t *testing.T) {
	repo := ProjectRepository{ID: "local", Name: "local", LocalPath: "/data/repos/local", DefaultBranch: "main", IntegrationBranch: "main"}
	raw, err := json.Marshal(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !containsJSONKey(raw, "localPath") || strings.Contains(string(raw), `"remoteUrl":"`) {
		t.Fatalf("local repository JSON=%s", raw)
	}
}
