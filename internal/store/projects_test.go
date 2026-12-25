package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"zinta/internal/protocol"
)

func seedProjectGroup(t *testing.T, s Store, id string) protocol.ProjectGroup {
	t.Helper()
	ctx := context.Background()
	if _, err := s.UserByID(ctx, "owner"); errors.Is(err, protocol.ErrNotFound) {
		discussionOK(t, s.CreateUser(ctx, protocol.User{ID: "owner", Name: "owner"}))
	}
	for _, agentID := range []string{"leader", "dev", "reviewer"} {
		if _, err := s.AgentByID(ctx, agentID); errors.Is(err, protocol.ErrNotFound) {
			discussionOK(t, s.CreateAgent(ctx, protocol.Agent{ID: agentID, OwnerID: "owner", Name: agentID, Type: "mock", Status: protocol.StatusOnline, Visibility: protocol.VisibilityPrivate}))
		}
	}
	now := protocol.Now()
	g := protocol.ProjectGroup{
		ID: id, OwnerUserID: "owner", Name: "Project " + id, Description: "desc", WorkspaceRoot: "/work/team", Status: protocol.ProjectGroupStatusActive, Version: 1, CreatedAt: now, UpdatedAt: now,
		Repositories: []protocol.ProjectRepository{{ID: "repo1", Name: "repo", RemoteURL: "https://git.example/repo.git", DefaultBranch: "main", IntegrationBranch: "main", Checks: []protocol.CheckCommand{{Name: "test", Binary: "go", Args: []string{"test", "./..."}}}}},
		Members:      []protocol.ProjectMember{{AgentID: "leader", Name: "Leader", Role: protocol.ProjectRoleLeader}, {AgentID: "dev", Name: "Dev", Role: protocol.ProjectRoleDeveloper, Repositories: []protocol.RepoBinding{{RepositoryID: "repo1", WorktreePath: "/work/dev/repo"}}}, {AgentID: "reviewer", Name: "Reviewer", Role: protocol.ProjectRoleReviewer}},
		Environments: []protocol.ProjectEnvironment{{ID: "preview", Name: "Preview", VerifyURL: "https://verify.example"}},
	}
	if err := s.CreateProjectGroup(ctx, g); err != nil {
		t.Fatal(err)
	}
	return g
}

func seedProjectRequirement(id, groupID string) protocol.ProjectRequirement {
	now := protocol.Now()
	return protocol.ProjectRequirement{
		ID: id, GroupID: groupID, OwnerUserID: "owner", IdempotencyKey: "key-" + id, RequestHash: "hash-" + id,
		Title: "Requirement", OriginalPrompt: "Build feature", Spec: "Spec", AcceptanceCriteria: []string{"works"}, Status: protocol.RequirementStatusClarifying, Phase: protocol.ProjectPhaseLeaderDiscussion, Version: 1,
		LeaderAgentID: "leader", LastProgressAt: now, CreatedAt: now, UpdatedAt: now,
		Tasks: []protocol.ProjectTask{{ID: "t1", Kind: protocol.ProjectTaskKindDevelopment, Title: "Task", RepositoryID: "repo1", AssigneeAgentID: "dev", Status: protocol.TaskStatusPending}},
	}
}

func TestProjectGroupAndRequirementLifecycle(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		g := seedProjectGroup(t, s, "pg1")

		got, err := s.ProjectGroupByID(ctx, g.ID)
		discussionOK(t, err)
		got.Repositories[0].Checks[0].Args[0] = "mutated"
		got.Members[1].Repositories[0].WorktreePath = "/bad"
		again, err := s.ProjectGroupByID(ctx, g.ID)
		discussionOK(t, err)
		if again.WorkspaceRoot != "/work/team" || again.Repositories[0].Checks[0].Args[0] != "test" || again.Members[1].Repositories[0].WorktreePath != "/work/dev/repo" {
			t.Fatal("project group read aliases nested slices")
		}

		update := again
		update.Name = "Renamed"
		update.Version = 2
		discussionOK(t, s.SaveProjectGroup(ctx, update, 1))
		stale := update
		stale.Name = "Stale"
		stale.Version = 2
		discussionWantConflict(t, s.SaveProjectGroup(ctx, stale, 1))

		r := seedProjectRequirement("req1", g.ID)
		created, replay, err := s.CreateProjectRequirement(ctx, r)
		discussionOK(t, err)
		if replay || created.ID != r.ID {
			t.Fatalf("unexpected create replay=%v id=%s", replay, created.ID)
		}
		claimed, err := s.ProjectGroupByID(ctx, g.ID)
		discussionOK(t, err)
		if claimed.ActiveRequirementID != r.ID {
			t.Fatalf("group active requirement = %q", claimed.ActiveRequirementID)
		}
		replayed, replay, err := s.CreateProjectRequirement(ctx, r)
		discussionOK(t, err)
		if !replay || replayed.ID != r.ID {
			t.Fatalf("idempotent replay = %v %s", replay, replayed.ID)
		}
		conflict := r
		conflict.RequestHash = "different"
		_, _, err = s.CreateProjectRequirement(ctx, conflict)
		discussionWantConflict(t, err)
		second := seedProjectRequirement("req2", g.ID)
		_, _, err = s.CreateProjectRequirement(ctx, second)
		discussionWantConflict(t, err)
		discussionWantConflict(t, s.DeleteProjectGroup(ctx, g.ID))

		updated := created
		updated.Status = protocol.RequirementStatusAccepted
		updated.Version = 2
		discussionOK(t, s.SaveProjectRequirement(ctx, updated, 1))
		released, err := s.ProjectGroupByID(ctx, g.ID)
		discussionOK(t, err)
		if released.ActiveRequirementID != "" {
			t.Fatalf("terminal requirement kept active slot: %q", released.ActiveRequirementID)
		}
		rows, err := s.ListProjectRequirements(ctx, g.ID, 10, "")
		discussionOK(t, err)
		if len(rows.Items) != 1 || rows.Items[0].ID != r.ID {
			t.Fatalf("requirements = %+v", rows.Items)
		}
		discussionOK(t, s.DeleteProjectGroup(ctx, g.ID))
		if _, err := s.ProjectRequirementByID(ctx, r.ID); !errors.Is(err, protocol.ErrNotFound) {
			t.Fatalf("requirement survived group delete: %v", err)
		}
	})
}

func TestProjectRequirementCloneAndPagination(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		seedProjectGroup(t, s, "pg1")
		first := seedProjectRequirement("req1", "pg1")
		first.Messages = []protocol.ProjectMessage{{ID: "m1", Content: "hello"}}
		first.Tasks[0].DependsOn = []string{"a"}
		first.Tasks[0].AcceptanceCriteria = []string{"ok"}
		if _, _, err := s.CreateProjectRequirement(ctx, first); err != nil {
			t.Fatal(err)
		}
		got, err := s.ProjectRequirementByID(ctx, first.ID)
		discussionOK(t, err)
		got.Messages[0].Content = "mutated"
		got.Tasks[0].DependsOn[0] = "b"
		got.Tasks[0].AcceptanceCriteria[0] = "bad"
		again, err := s.ProjectRequirementByID(ctx, first.ID)
		discussionOK(t, err)
		if again.Messages[0].Content != "hello" || again.Tasks[0].DependsOn[0] != "a" || again.Tasks[0].AcceptanceCriteria[0] != "ok" {
			t.Fatal("requirement read aliases nested slices")
		}
		page, err := s.ListProjectGroups(ctx, "owner", 1, "")
		discussionOK(t, err)
		if len(page.Items) != 1 || page.NextCursor != "" {
			t.Fatalf("group page = %+v", page)
		}
	})
}

func TestProjectRequirementClonesBusinessDeliverables(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		seedProjectGroup(t, s, "pg-business")
		r := seedProjectRequirement("req-business", "pg-business")
		r.Tasks[0].WorkDir = "/work/business"
		r.Tasks[0].OutputDir = "outputs/req-business/t1"
		r.Tasks[0].DeliverablePaths = []string{"report.xlsx", "charts/a.png"}
		if _, _, err := s.CreateProjectRequirement(ctx, r); err != nil {
			t.Fatal(err)
		}
		got, err := s.ProjectRequirementByID(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Tasks[0].WorkDir != "/work/business" || got.Tasks[0].OutputDir != "outputs/req-business/t1" || len(got.Tasks[0].DeliverablePaths) != 2 {
			t.Fatalf("business task = %+v", got.Tasks[0])
		}
		got.Tasks[0].DeliverablePaths[0] = "mutated"
		again, err := s.ProjectRequirementByID(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if again.Tasks[0].DeliverablePaths[0] != "report.xlsx" {
			t.Fatal("requirement read aliases deliverable paths")
		}
	})
}

func TestProjectRequirementClonesSolutionDocument(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		seedProjectGroup(t, s, "pg-solution")
		r := seedProjectRequirement("req-solution", "pg-solution")
		confirmed := protocol.Now()
		r.SolutionDocument = "# Overall solution\nshared contract"
		r.SolutionVersion = 1
		r.SolutionConfirmedAt = &confirmed
		if _, _, err := s.CreateProjectRequirement(ctx, r); err != nil {
			t.Fatal(err)
		}
		got, err := s.ProjectRequirementByID(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.SolutionDocument != r.SolutionDocument || got.SolutionVersion != 1 || got.SolutionConfirmedAt == nil {
			t.Fatalf("solution document lost: %+v", got)
		}
		got.SolutionDocument = "mutated"
		if got.SolutionConfirmedAt != nil {
			*got.SolutionConfirmedAt = confirmed.Add(time.Hour)
		}
		again, err := s.ProjectRequirementByID(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if again.SolutionDocument != r.SolutionDocument || again.SolutionConfirmedAt == nil || !again.SolutionConfirmedAt.Equal(confirmed) {
			t.Fatal("requirement read aliases solution document metadata")
		}
	})
}

func TestProjectSessionReferences(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		seedProjectGroup(t, s, "pg1")
		r := seedProjectRequirement("req1", "pg1")
		if _, _, err := s.CreateProjectRequirement(ctx, r); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateSession(ctx, protocol.Session{ID: "ps1", AgentID: "dev", UserID: "owner"}); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.ProjectSession(ctx, "ps1"); err != nil || ok {
			t.Fatalf("before link ok=%v err=%v", ok, err)
		}
		before, err := s.ListSessions(ctx, "owner", "dev", 10, "")
		discussionOK(t, err)
		if len(before.Items) != 1 || before.Items[0].ID != "ps1" {
			t.Fatalf("private session list before link=%+v", before.Items)
		}
		discussionOK(t, s.LinkProjectSession(ctx, "ps1", r.ID))
		if ok, err := s.ProjectSession(ctx, "ps1"); err != nil || !ok {
			t.Fatalf("after link ok=%v err=%v", ok, err)
		}
		after, err := s.ListSessions(ctx, "owner", "dev", 10, "")
		discussionOK(t, err)
		if len(after.Items) != 0 {
			t.Fatalf("project session leaked into private session list: %+v", after.Items)
		}
		discussionOK(t, s.SaveProjectRequirement(ctx, func() protocol.ProjectRequirement {
			x := r
			x.Status = protocol.RequirementStatusCanceled
			x.Version = 2
			return x
		}(), 1))
		discussionOK(t, s.DeleteProjectGroup(ctx, "pg1"))
		if ok, err := s.ProjectSession(ctx, "ps1"); err != nil || ok {
			t.Fatalf("after group delete ok=%v err=%v", ok, err)
		}
	})
}

func TestProjectSessionStaysDurableWithEphemeralConversations(t *testing.T) {
	ctx := context.Background()
	base, err := OpenSQLite(ctx, filepath.Join(t.TempDir(), "project.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	s := WithEphemeralConversations(base)
	seedProjectGroup(t, s, "pg1")
	r := seedProjectRequirement("req1", "pg1")
	if _, _, err := s.CreateProjectRequirement(ctx, r); err != nil {
		t.Fatal(err)
	}
	sess := protocol.Session{ID: "ps1", AgentID: "dev", UserID: "owner", Status: protocol.SessionActive}
	if err := CreateScopedSession(ctx, s, sess); err != nil {
		t.Fatal(err)
	}
	discussionOK(t, s.LinkProjectSession(ctx, sess.ID, r.ID))
	if ok, err := base.ProjectSession(ctx, sess.ID); err != nil || !ok {
		t.Fatalf("project session should be durable and linked: ok=%v err=%v", ok, err)
	}
	if _, err := base.SessionByID(ctx, sess.ID); err != nil {
		t.Fatalf("project session should be durable: %v", err)
	}
}
