package project

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"zinta/internal/protocol"
)

const maxDiffBytes = 256 << 10
const maxCheckOutputBytes = 64 << 10

type BranchInfo struct {
	Branch      string
	CommitSHA   string
	Ahead       int
	DiffSummary string
	DiffPatch   string
	BaseBranch  string
}

type MergeResult struct {
	Merged        bool
	Conflict      bool
	ConflictFiles []string
	CommitSHA     string
}

// GitManager owns all repository-side actions performed on behalf of project
// requirements. Developers push task branches; this interface never reads an
// Agent's local worktree.
type GitManager interface {
	CreateTaskBranch(ctx context.Context, repo protocol.ProjectRepository, baseBranch, branch string) (string, error)
	InspectBranch(ctx context.Context, repo protocol.ProjectRepository, baseBranch, branch string) (BranchInfo, error)
	RunChecks(ctx context.Context, repo protocol.ProjectRepository, branch string) ([]protocol.TaskCheckResult, error)
	MergeBranch(ctx context.Context, repo protocol.ProjectRepository, targetBranch, sourceBranch string) (MergeResult, error)
	CreateVerifyBranch(ctx context.Context, repo protocol.ProjectRepository, targetBranch, verifyBranch string) (string, error)
}

// CommandGit implements GitManager with the system git binary. It maintains a
// private integration clone under WorkspaceRoot/repos and runs checks in
// detached temporary worktrees with repository hooks disabled.
type CommandGit struct {
	WorkspaceRoot string
	CheckTimeout  time.Duration

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func NewCommandGit(root string) *CommandGit {
	return &CommandGit{WorkspaceRoot: root, locks: map[string]*sync.Mutex{}}
}

func (g *CommandGit) repoLock(id string) *sync.Mutex {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.locks == nil {
		g.locks = map[string]*sync.Mutex{}
	}
	lock := g.locks[id]
	if lock == nil {
		lock = &sync.Mutex{}
		g.locks[id] = lock
	}
	return lock
}

func (g *CommandGit) root() string {
	if strings.TrimSpace(g.WorkspaceRoot) == "" {
		return filepath.Join(os.TempDir(), "zinta-projects")
	}
	return g.WorkspaceRoot
}

func (g *CommandGit) repoPath(id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(g.root(), "repos", hex.EncodeToString(sum[:8]))
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	full := make([]string, 0, len(args)+4)
	if dir != "" {
		full = append(full, "-C", dir)
	}
	// Repository hooks are untrusted code and must not execute during Hub-side
	// branch, merge or verification operations.
	full = append(full, "-c", "core.hooksPath=/dev/null", "-c", "user.name=Zinta", "-c", "user.email=project-groups@zinta.local")
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	return cmd
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := gitCommand(ctx, dir, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	text := strings.TrimSpace(out.String())
	if err != nil {
		if text == "" {
			text = err.Error()
		}
		return text, fmt.Errorf("git %s: %s", strings.Join(args, " "), text)
	}
	return text, nil
}

func validateGitBranch(branch string) error {
	if strings.TrimSpace(branch) == "" || strings.HasPrefix(branch, "-") || strings.Contains(branch, "..") || strings.ContainsAny(branch, " \t\r\n") {
		return fmt.Errorf("%w: invalid branch name %q", protocol.ErrBadRequest, branch)
	}
	cmd := exec.Command("git", "check-ref-format", "--branch", branch)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: invalid branch name %q: %s", protocol.ErrBadRequest, branch, strings.TrimSpace(string(out)))
	}
	return nil
}

func (g *CommandGit) ensureRepository(ctx context.Context, repo protocol.ProjectRepository) (string, error) {
	if strings.TrimSpace(repo.ID) == "" {
		return "", fmt.Errorf("%w: repository id is required", protocol.ErrBadRequest)
	}
	if strings.TrimSpace(repo.RemoteURL) == "" && strings.TrimSpace(repo.LocalPath) != "" {
		return localRepositoryPath(ctx, repo.LocalPath)
	}
	if strings.TrimSpace(repo.RemoteURL) == "" {
		return "", fmt.Errorf("%w: repository remoteUrl or localPath is required", protocol.ErrBadRequest)
	}
	path := g.repoPath(repo.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(path, ".git")); errors.Is(err, os.ErrNotExist) {
		if out, err := runGit(ctx, "", "clone", repo.RemoteURL, path); err != nil {
			return "", fmt.Errorf("clone repository: %w: %s", err, out)
		}
	} else if err != nil {
		return "", err
	} else if _, err := runGit(ctx, path, "remote", "set-url", "origin", repo.RemoteURL); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, path, "fetch", "--prune", "origin"); err != nil {
		return "", err
	}
	return path, nil
}

func localMode(repo protocol.ProjectRepository) bool {
	return strings.TrimSpace(repo.RemoteURL) == "" && strings.TrimSpace(repo.LocalPath) != ""
}

func localDirectoryPath(raw string) (string, error) {
	path := strings.TrimSpace(raw)
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(path)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("%w: local repository path is not a directory: %s", protocol.ErrBadRequest, path)
	}
	return path, nil
}

func localRepositoryPath(ctx context.Context, raw string) (string, error) {
	path, err := localDirectoryPath(raw)
	if err != nil {
		return "", err
	}
	if _, err := runGit(ctx, path, "rev-parse", "--git-dir"); err != nil {
		return "", fmt.Errorf("%w: local path is not a Git repository: %s", protocol.ErrBadRequest, path)
	}
	return path, nil
}

// localPlainMode reports whether a local repository path is a normal directory
// rather than a Git working tree. Business data and document tasks run directly
// in that directory without branch or merge operations.
func localPlainMode(ctx context.Context, repo protocol.ProjectRepository) (bool, error) {
	if !localMode(repo) {
		return false, nil
	}
	path, err := localDirectoryPath(repo.LocalPath)
	if err != nil {
		return false, err
	}
	if _, err := runGit(ctx, path, "rev-parse", "--git-dir"); err != nil {
		return true, nil
	}
	return false, nil
}

func repoBranchRef(repo protocol.ProjectRepository, branch string) string {
	if localMode(repo) {
		return "refs/heads/" + branch
	}
	return "refs/remotes/origin/" + branch
}

func branchCheckedOut(ctx context.Context, path, branch string) (bool, error) {
	out, err := runGit(ctx, path, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	needle := "branch refs/heads/" + branch
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == needle {
			return true, nil
		}
	}
	return false, nil
}

func (g *CommandGit) CreateTaskBranch(ctx context.Context, repo protocol.ProjectRepository, baseBranch, branch string) (string, error) {
	if err := validateGitBranch(branch); err != nil {
		return "", err
	}
	base := baseBranch
	if base == "" {
		base = repo.IntegrationBranch
	}
	if base == "" {
		base = repo.DefaultBranch
	}
	if err := validateGitBranch(base); err != nil {
		return "", err
	}
	lock := g.repoLock(repo.ID)
	lock.Lock()
	defer lock.Unlock()
	if plain, err := localPlainMode(ctx, repo); err != nil {
		return "", err
	} else if plain {
		return "", nil
	}
	path, err := g.ensureRepository(ctx, repo)
	if err != nil {
		return "", err
	}
	if localMode(repo) {
		if sha, verifyErr := runGit(ctx, path, "rev-parse", "--verify", "refs/heads/"+branch); verifyErr == nil {
			return sha, nil
		}
		baseSHA, err := g.ensureBaseSHA(ctx, path, repo, base)
		if err != nil {
			return "", err
		}
		if _, err := runGit(ctx, path, "update-ref", "refs/heads/"+branch, baseSHA); err != nil {
			return "", err
		}
		return baseSHA, nil
	}
	if out, err := runGit(ctx, path, "ls-remote", "--heads", "origin", "refs/heads/"+branch); err == nil && strings.TrimSpace(out) != "" {
		fields := strings.Fields(out)
		if len(fields) > 0 {
			return fields[0], nil
		}
	}
	baseSHA, err := g.ensureBaseSHA(ctx, path, repo, base)
	if err != nil {
		return "", err
	}
	if _, err := runGit(ctx, path, "push", "origin", baseSHA+":refs/heads/"+branch); err != nil {
		return "", err
	}
	_, _ = runGit(ctx, path, "fetch", "origin", branch)
	return baseSHA, nil
}

func (g *CommandGit) ensureBaseSHA(ctx context.Context, path string, repo protocol.ProjectRepository, base string) (string, error) {
	ref := repoBranchRef(repo, base)
	if sha, err := runGit(ctx, path, "rev-parse", "--verify", ref); err == nil {
		return sha, nil
	}
	if count, err := runGit(ctx, path, "rev-list", "--all", "--count"); err == nil && strings.TrimSpace(count) == "0" {
		sha, initErr := createEmptyBaseCommit(ctx, path, base)
		if initErr != nil {
			return "", initErr
		}
		if localMode(repo) {
			return sha, nil
		}
		if _, err := runGit(ctx, path, "push", "origin", sha+":refs/heads/"+base); err != nil {
			return "", fmt.Errorf("initialize remote base branch %q: %w", base, err)
		}
		if _, err := runGit(ctx, path, "fetch", "origin", base); err != nil {
			return "", err
		}
		return runGit(ctx, path, "rev-parse", "--verify", ref)
	}
	available := ""
	if out, err := runGit(ctx, path, "for-each-ref", "--format=%(refname:short)", "refs/heads/"); err == nil {
		available = strings.Join(strings.Fields(out), ", ")
	}
	if available != "" {
		return "", fmt.Errorf("base branch %q unavailable; available branches: %s", base, available)
	}
	return "", fmt.Errorf("base branch %q unavailable", base)
}

func createEmptyBaseCommit(ctx context.Context, path, base string) (string, error) {
	empty, err := os.CreateTemp("", "zinta-empty-tree-*")
	if err != nil {
		return "", err
	}
	emptyPath := empty.Name()
	if closeErr := empty.Close(); closeErr != nil {
		_ = os.Remove(emptyPath)
		return "", closeErr
	}
	defer os.Remove(emptyPath)
	tree, err := runGit(ctx, path, "hash-object", "-t", "tree", emptyPath)
	if err != nil {
		return "", err
	}
	commit, err := runGit(ctx, path, "commit-tree", strings.TrimSpace(tree), "-m", "chore: initialize repository")
	if err != nil {
		return "", err
	}
	commit = strings.TrimSpace(commit)
	if _, err := runGit(ctx, path, "update-ref", "refs/heads/"+base, commit); err != nil {
		return "", err
	}
	return commit, nil
}

func (g *CommandGit) InspectBranch(ctx context.Context, repo protocol.ProjectRepository, baseBranch, branch string) (BranchInfo, error) {
	if plain, err := localPlainMode(ctx, repo); err != nil {
		return BranchInfo{}, err
	} else if plain {
		return BranchInfo{DiffSummary: "非 Git 普通目录模式：任务直接在本地目录执行", BaseBranch: baseBranch}, nil
	}
	if err := validateGitBranch(branch); err != nil {
		return BranchInfo{}, err
	}
	base := baseBranch
	if base == "" {
		base = repo.IntegrationBranch
	}
	if base == "" {
		base = repo.DefaultBranch
	}
	lock := g.repoLock(repo.ID)
	lock.Lock()
	defer lock.Unlock()
	path, err := g.ensureRepository(ctx, repo)
	if err != nil {
		return BranchInfo{}, err
	}
	sha, err := runGit(ctx, path, "rev-parse", "--verify", repoBranchRef(repo, branch))
	if err != nil {
		return BranchInfo{}, fmt.Errorf("%w: task branch %q is not pushed", protocol.ErrConflict, branch)
	}
	baseSHA, err := runGit(ctx, path, "rev-parse", "--verify", repoBranchRef(repo, base))
	if err != nil {
		return BranchInfo{}, fmt.Errorf("%w: base branch %q unavailable", protocol.ErrConflict, base)
	}
	aheadText, err := runGit(ctx, path, "rev-list", "--count", baseSHA+".."+sha)
	if err != nil {
		return BranchInfo{}, err
	}
	ahead, _ := strconv.Atoi(strings.TrimSpace(aheadText))
	summary, err := runGit(ctx, path, "diff", "--stat", baseSHA+"..."+sha)
	if err != nil {
		return BranchInfo{}, err
	}
	patch, err := runGit(ctx, path, "diff", "--no-ext-diff", "--unified=3", baseSHA+"..."+sha)
	if err != nil {
		return BranchInfo{}, err
	}
	return BranchInfo{Branch: branch, CommitSHA: sha, Ahead: ahead, DiffSummary: summary, DiffPatch: truncateUTF8(patch, maxDiffBytes), BaseBranch: base}, nil
}

func truncateUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := s[:limit]
	for len(cut) > 0 && cut[len(cut)-1]&0xC0 == 0x80 {
		cut = cut[:len(cut)-1]
	}
	return cut + "\n…[输出已截断]"
}

func (g *CommandGit) RunChecks(ctx context.Context, repo protocol.ProjectRepository, branch string) ([]protocol.TaskCheckResult, error) {
	if plain, err := localPlainMode(ctx, repo); err != nil {
		return nil, err
	} else if plain {
		return []protocol.TaskCheckResult{}, nil
	}
	if err := validateGitBranch(branch); err != nil {
		return nil, err
	}
	lock := g.repoLock(repo.ID)
	lock.Lock()
	defer lock.Unlock()
	path, err := g.ensureRepository(ctx, repo)
	if err != nil {
		return nil, err
	}
	sha, err := runGit(ctx, path, "rev-parse", "--verify", repoBranchRef(repo, branch))
	if err != nil {
		return nil, fmt.Errorf("%w: task branch %q is not pushed", protocol.ErrConflict, branch)
	}
	if len(repo.Checks) == 0 {
		return []protocol.TaskCheckResult{}, nil
	}
	tmpRoot := filepath.Join(g.root(), "tmp")
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		return nil, err
	}
	checkDir, err := os.MkdirTemp(tmpRoot, "check-*")
	if err != nil {
		return nil, err
	}
	_ = os.Remove(checkDir)
	if _, err := runGit(ctx, path, "worktree", "add", "--detach", checkDir, sha); err != nil {
		return nil, err
	}
	defer func() {
		_, _ = runGit(context.Background(), path, "worktree", "remove", "--force", checkDir)
		_ = os.RemoveAll(checkDir)
		_, _ = runGit(context.Background(), path, "worktree", "prune")
	}()
	results := make([]protocol.TaskCheckResult, 0, len(repo.Checks))
	for _, check := range repo.Checks {
		started := protocol.Now()
		if strings.TrimSpace(check.Binary) == "" {
			results = append(results, protocol.TaskCheckResult{Name: check.Name, Passed: false, Output: "检查命令为空", StartedAt: started})
			continue
		}
		timeout := time.Duration(check.TimeoutSeconds) * time.Second
		if timeout <= 0 {
			timeout = g.CheckTimeout
		}
		if timeout <= 0 {
			timeout = 5 * time.Minute
		}
		checkCtx, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(checkCtx, check.Binary, check.Args...)
		cmd.Dir = checkDir
		output, runErr := cmd.CombinedOutput()
		cancel()
		passed := runErr == nil
		exitCode := 0
		if runErr != nil {
			exitCode = -1
			var exitErr *exec.ExitError
			if errors.As(runErr, &exitErr) {
				exitCode = exitErr.ExitCode()
			}
			if checkCtx.Err() == context.DeadlineExceeded {
				output = append(output, []byte("\n检查超时")...)
			}
		}
		command := strings.Join(append([]string{check.Binary}, check.Args...), " ")
		results = append(results, protocol.TaskCheckResult{
			Name: check.Name, Command: command, ExitCode: exitCode, Passed: passed,
			Output:     truncateUTF8(strings.TrimSpace(string(output)), maxCheckOutputBytes),
			DurationMs: time.Since(started).Milliseconds(), StartedAt: started,
		})
	}
	return results, nil
}

func (g *CommandGit) MergeBranch(ctx context.Context, repo protocol.ProjectRepository, targetBranch, sourceBranch string) (MergeResult, error) {
	if plain, err := localPlainMode(ctx, repo); err != nil {
		return MergeResult{}, err
	} else if plain {
		return MergeResult{Merged: true}, nil
	}
	if err := validateGitBranch(targetBranch); err != nil {
		return MergeResult{}, err
	}
	if err := validateGitBranch(sourceBranch); err != nil {
		return MergeResult{}, err
	}
	lock := g.repoLock(repo.ID)
	lock.Lock()
	defer lock.Unlock()
	path, err := g.ensureRepository(ctx, repo)
	if err != nil {
		return MergeResult{}, err
	}
	targetSHA, err := runGit(ctx, path, "rev-parse", "--verify", repoBranchRef(repo, targetBranch))
	if err != nil {
		return MergeResult{}, fmt.Errorf("%w: target branch %q unavailable", protocol.ErrConflict, targetBranch)
	}
	sourceSHA, err := runGit(ctx, path, "rev-parse", "--verify", repoBranchRef(repo, sourceBranch))
	if err != nil {
		return MergeResult{}, fmt.Errorf("%w: source branch %q is not pushed", protocol.ErrConflict, sourceBranch)
	}
	if localMode(repo) {
		checkedOut, err := branchCheckedOut(ctx, path, targetBranch)
		if err != nil {
			return MergeResult{}, err
		}
		if checkedOut {
			return MergeResult{}, fmt.Errorf("%w: integration branch %q is checked out in a local worktree; switch that worktree or configure a remote URL", protocol.ErrConflict, targetBranch)
		}
	}
	tmpRoot := filepath.Join(g.root(), "tmp")
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		return MergeResult{}, err
	}
	mergeDir, err := os.MkdirTemp(tmpRoot, "merge-*")
	if err != nil {
		return MergeResult{}, err
	}
	_ = os.Remove(mergeDir)
	if _, err := runGit(ctx, path, "worktree", "add", "--detach", mergeDir, targetSHA); err != nil {
		return MergeResult{}, err
	}
	defer func() {
		_, _ = runGit(context.Background(), path, "worktree", "remove", "--force", mergeDir)
		_ = os.RemoveAll(mergeDir)
		_, _ = runGit(context.Background(), path, "worktree", "prune")
	}()
	if out, err := runGit(ctx, mergeDir, "merge", "--no-ff", "--no-edit", sourceSHA); err != nil {
		files, _ := runGit(ctx, mergeDir, "diff", "--name-only", "--diff-filter=U")
		_, _ = runGit(ctx, mergeDir, "merge", "--abort")
		conflictFiles := splitNonEmptyLines(files)
		if len(conflictFiles) > 0 {
			return MergeResult{Conflict: true, ConflictFiles: conflictFiles}, nil
		}
		return MergeResult{}, fmt.Errorf("merge failed: %w: %s", err, out)
	}
	mergedSHA, err := runGit(ctx, mergeDir, "rev-parse", "HEAD")
	if err != nil {
		return MergeResult{}, err
	}
	if localMode(repo) {
		if _, err := runGit(ctx, path, "update-ref", "refs/heads/"+targetBranch, mergedSHA, targetSHA); err != nil {
			return MergeResult{}, err
		}
	} else {
		if _, err := runGit(ctx, mergeDir, "push", "origin", mergedSHA+":refs/heads/"+targetBranch); err != nil {
			return MergeResult{}, err
		}
		_, _ = runGit(ctx, path, "fetch", "origin", targetBranch)
	}
	return MergeResult{Merged: true, CommitSHA: mergedSHA}, nil
}

func (g *CommandGit) CreateVerifyBranch(ctx context.Context, repo protocol.ProjectRepository, targetBranch, verifyBranch string) (string, error) {
	if plain, err := localPlainMode(ctx, repo); err != nil {
		return "", err
	} else if plain {
		return "", nil
	}
	if err := validateGitBranch(verifyBranch); err != nil {
		return "", err
	}
	lock := g.repoLock(repo.ID)
	lock.Lock()
	defer lock.Unlock()
	path, err := g.ensureRepository(ctx, repo)
	if err != nil {
		return "", err
	}
	sha, err := runGit(ctx, path, "rev-parse", "--verify", repoBranchRef(repo, targetBranch))
	if err != nil {
		return "", fmt.Errorf("%w: target branch %q unavailable", protocol.ErrConflict, targetBranch)
	}
	if localMode(repo) {
		if _, err := runGit(ctx, path, "update-ref", "refs/heads/"+verifyBranch, sha); err != nil {
			return "", err
		}
	} else if _, err := runGit(ctx, path, "push", "origin", sha+":refs/heads/"+verifyBranch); err != nil {
		return "", err
	}
	if !localMode(repo) {
		_, _ = runGit(ctx, path, "fetch", "origin", verifyBranch)
	}
	return sha, nil
}

func splitNonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
