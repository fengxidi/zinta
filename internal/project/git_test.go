package project

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentregistry/internal/protocol"
)

func testGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func seedRemoteRepository(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	bare := filepath.Join(root, "remote.git")
	work := filepath.Join(root, "seed")
	if out, err := exec.Command("git", "init", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("init bare: %v %s", err, out)
	}
	if out, err := exec.Command("git", "init", work).CombinedOutput(); err != nil {
		t.Fatalf("init seed: %v %s", err, out)
	}
	testGit(t, work, "config", "user.email", "test@example.com")
	testGit(t, work, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(work, "README.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testGit(t, work, "add", "README.md")
	testGit(t, work, "commit", "-m", "initial")
	testGit(t, work, "branch", "-M", "main")
	testGit(t, work, "remote", "add", "origin", bare)
	testGit(t, work, "push", "-u", "origin", "main")
	return bare, root
}

func seedLocalRepository(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "local-repo")
	if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("init local repo: %v %s", err, out)
	}
	testGit(t, root, "config", "user.email", "test@example.com")
	testGit(t, root, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testGit(t, root, "add", "README.md")
	testGit(t, root, "commit", "-m", "initial")
	testGit(t, root, "branch", "-M", "main")
	testGit(t, root, "branch", "develop")
	return root
}

func pushDeveloperCommit(t *testing.T, bare, branch, file, content string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "dev")
	if out, err := exec.Command("git", "clone", bare, dir).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
	testGit(t, dir, "config", "user.email", "dev@example.com")
	testGit(t, dir, "config", "user.name", "Dev")
	if out, err := exec.Command("git", "-C", dir, "checkout", "-B", branch, "origin/"+branch).CombinedOutput(); err != nil {
		t.Fatalf("checkout %s: %v %s", branch, err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	testGit(t, dir, "add", file)
	testGit(t, dir, "commit", "-m", "implement "+file)
	testGit(t, dir, "push", "origin", branch)
}

func TestCommandGitTaskBranchChecksMergeAndVerifyBranch(t *testing.T) {
	bare, _ := seedRemoteRepository(t)
	repo := protocol.ProjectRepository{
		ID: "repo1", Name: "repo", RemoteURL: bare, DefaultBranch: "main", IntegrationBranch: "main",
		Checks: []protocol.CheckCommand{{Name: "readme", Binary: "sh", Args: []string{"-c", "test -f README.md"}}},
	}
	git := &CommandGit{WorkspaceRoot: t.TempDir()}
	ctx := context.Background()
	taskBranch := "project/req1/t1"
	if _, err := git.CreateTaskBranch(ctx, repo, "main", taskBranch); err != nil {
		t.Fatal(err)
	}
	pushDeveloperCommit(t, bare, taskBranch, "feature.txt", "feature\n")
	info, err := git.InspectBranch(ctx, repo, "main", taskBranch)
	if err != nil {
		t.Fatal(err)
	}
	if info.CommitSHA == "" || info.Ahead != 1 || !strings.Contains(info.DiffSummary, "feature.txt") || !strings.Contains(info.DiffPatch, "+feature") {
		t.Fatalf("branch info=%+v", info)
	}
	checks, err := git.RunChecks(ctx, repo, taskBranch)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 1 || !checks[0].Passed {
		t.Fatalf("checks=%+v", checks)
	}
	merge, err := git.MergeBranch(ctx, repo, "main", taskBranch)
	if err != nil {
		t.Fatal(err)
	}
	if !merge.Merged || merge.Conflict || merge.CommitSHA == "" {
		t.Fatalf("merge=%+v", merge)
	}
	verifyBranch := "project/req1/verify"
	sha, err := git.CreateVerifyBranch(ctx, repo, "main", verifyBranch)
	if err != nil {
		t.Fatal(err)
	}
	if sha != merge.CommitSHA {
		t.Fatalf("verify sha=%s merge=%s", sha, merge.CommitSHA)
	}
	refs := testGit(t, bare, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if !strings.Contains(refs, verifyBranch) || !strings.Contains(refs, taskBranch) {
		t.Fatalf("remote refs=%s", refs)
	}
}

func TestCommandGitReportsMergeConflictAndLeavesTargetUnchanged(t *testing.T) {
	bare, _ := seedRemoteRepository(t)
	repo := protocol.ProjectRepository{ID: "r1", Name: "repo", RemoteURL: bare, DefaultBranch: "main", IntegrationBranch: "main"}
	git := &CommandGit{WorkspaceRoot: t.TempDir()}
	ctx := context.Background()
	for _, branch := range []string{"project/req1/a", "project/req1/b"} {
		if _, err := git.CreateTaskBranch(ctx, repo, "main", branch); err != nil {
			t.Fatal(err)
		}
	}
	pushDeveloperCommit(t, bare, "project/req1/a", "README.md", "from a\n")
	pushDeveloperCommit(t, bare, "project/req1/b", "README.md", "from b\n")
	first, err := git.MergeBranch(ctx, repo, "main", "project/req1/a")
	if err != nil || !first.Merged {
		t.Fatalf("first merge=%+v err=%v", first, err)
	}
	before := testGit(t, bare, "rev-parse", "refs/heads/main")
	conflict, err := git.MergeBranch(ctx, repo, "main", "project/req1/b")
	if err != nil {
		t.Fatal(err)
	}
	if conflict.Merged || !conflict.Conflict || len(conflict.ConflictFiles) != 1 || conflict.ConflictFiles[0] != "README.md" {
		t.Fatalf("conflict=%+v", conflict)
	}
	after := testGit(t, bare, "rev-parse", "refs/heads/main")
	if after != before {
		t.Fatalf("failed merge changed target: %s -> %s", before, after)
	}
}

func TestCommandGitLocalRepositoryPath(t *testing.T) {
	localPath := seedLocalRepository(t)
	repo := protocol.ProjectRepository{
		ID: "local1", Name: "local", LocalPath: localPath, DefaultBranch: "develop", IntegrationBranch: "develop",
		Checks: []protocol.CheckCommand{{Name: "feature", Binary: "sh", Args: []string{"-c", "test -f feature.txt"}}},
	}
	git := &CommandGit{WorkspaceRoot: t.TempDir()}
	ctx := context.Background()
	taskBranch := "project/req1/t1"
	if _, err := git.CreateTaskBranch(ctx, repo, "develop", taskBranch); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(t.TempDir(), "dev-worktree")
	if out, err := exec.Command("git", "-C", localPath, "worktree", "add", worktree, taskBranch).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v %s", err, out)
	}
	testGit(t, worktree, "config", "user.email", "dev@example.com")
	testGit(t, worktree, "config", "user.name", "Dev")
	if err := os.WriteFile(filepath.Join(worktree, "feature.txt"), []byte("local feature\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testGit(t, worktree, "add", "feature.txt")
	testGit(t, worktree, "commit", "-m", "local implementation")
	info, err := git.InspectBranch(ctx, repo, "develop", taskBranch)
	if err != nil {
		t.Fatal(err)
	}
	if info.Ahead != 1 || !strings.Contains(info.DiffSummary, "feature.txt") {
		t.Fatalf("local branch info=%+v", info)
	}
	checks, err := git.RunChecks(ctx, repo, taskBranch)
	if err != nil || len(checks) != 1 || !checks[0].Passed {
		t.Fatalf("local checks=%+v err=%v", checks, err)
	}
	merge, err := git.MergeBranch(ctx, repo, "develop", taskBranch)
	if err != nil || !merge.Merged || merge.CommitSHA == "" {
		t.Fatalf("local merge=%+v err=%v", merge, err)
	}
	verify, err := git.CreateVerifyBranch(ctx, repo, "develop", "project/req1/verify")
	if err != nil || verify != merge.CommitSHA {
		t.Fatalf("local verify=%q merge=%q err=%v", verify, merge.CommitSHA, err)
	}
	if got := testGit(t, localPath, "rev-parse", "refs/heads/develop"); got != merge.CommitSHA {
		t.Fatalf("local develop=%s merge=%s", got, merge.CommitSHA)
	}
	if got := testGit(t, localPath, "rev-parse", "refs/heads/project/req1/verify"); got != merge.CommitSHA {
		t.Fatalf("local verify ref=%s", got)
	}
}
