package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// prepareRunnerWorktree creates a missing task worktree before an adapter is
// started. Existing directories are left untouched so a long-lived worktree is
// never replaced by the Hub.
func prepareRunnerWorktree(ctx context.Context, workdir, repoPath, remoteURL, branch string) error {
	workdir = strings.TrimSpace(workdir)
	if workdir == "" {
		return nil
	}
	workdir = expandRunnerHome(workdir)
	if abs, err := filepath.Abs(workdir); err == nil {
		workdir = abs
	}
	if info, err := os.Stat(workdir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("worktree path %q is not a directory", workdir)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	repoPath = strings.TrimSpace(repoPath)
	remoteURL = strings.TrimSpace(remoteURL)
	branch = strings.TrimSpace(branch)
	if repoPath == "" && remoteURL == "" {
		return nil
	}
	if err := validateRunnerBranch(branch); err != nil {
		return err
	}
	if repoPath != "" {
		repoPath = expandRunnerHome(repoPath)
		if abs, err := filepath.Abs(repoPath); err == nil {
			repoPath = abs
		}
		if !runnerIsGitRepo(ctx, repoPath) {
			return fmt.Errorf("local repository %q is not a Git repository on this Runner", repoPath)
		}
		if err := os.MkdirAll(filepath.Dir(workdir), 0o700); err != nil {
			return err
		}
		if out, err := runnerGit(ctx, repoPath, "worktree", "add", workdir, branch); err != nil {
			return fmt.Errorf("create local worktree: %w: %s", err, out)
		}
		return nil
	}

	if strings.HasPrefix(remoteURL, "-") {
		return fmt.Errorf("invalid remote repository URL")
	}
	parent := filepath.Dir(workdir)
	if runnerIsGitRepo(ctx, parent) {
		// If this path already has the branch locally, attach a linked
		// worktree. Otherwise fetch the task branch from the configured remote
		// into the existing clone and create a local branch at FETCH_HEAD.
		if _, err := runnerGit(ctx, parent, "show-ref", "--verify", "refs/heads/"+branch); err == nil {
			if out, err := runnerGit(ctx, parent, "worktree", "add", workdir, branch); err != nil {
				return fmt.Errorf("create linked worktree: %w: %s", err, out)
			}
			return nil
		}
		if out, err := runnerGit(ctx, parent, "fetch", remoteURL, "refs/heads/"+branch); err != nil {
			return fmt.Errorf("fetch task branch for worktree: %w: %s", err, out)
		}
		if out, err := runnerGit(ctx, parent, "worktree", "add", "-b", branch, workdir, "FETCH_HEAD"); err != nil {
			return fmt.Errorf("create linked worktree: %w: %s", err, out)
		}
		return nil
	}

	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	if out, err := runnerGit(ctx, "", "clone", "--branch", branch, remoteURL, workdir); err != nil {
		return fmt.Errorf("clone task repository for worktree: %w: %s", err, out)
	}
	return nil
}

func expandRunnerHome(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return path
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func validateRunnerBranch(branch string) error {
	if branch == "" || strings.HasPrefix(branch, "-") || strings.Contains(branch, "..") || strings.ContainsAny(branch, " \t\r\n") {
		return fmt.Errorf("invalid worktree branch %q", branch)
	}
	return nil
}

func runnerIsGitRepo(ctx context.Context, dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = runnerGit(ctx, dir, "rev-parse", "--git-dir")
	return err == nil
}

func runnerGit(ctx context.Context, dir string, args ...string) (string, error) {
	full := make([]string, 0, len(args)+9)
	if dir != "" {
		full = append(full, "-C", dir)
	}
	full = append(full, "-c", "core.hooksPath=/dev/null", "-c", "user.name=Zinta", "-c", "user.email=project-groups@zinta.local")
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	text := strings.TrimSpace(out.String())
	if err != nil {
		return text, err
	}
	return text, nil
}
