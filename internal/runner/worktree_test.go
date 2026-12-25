package runner

import (
	"context"
	"encoding/json"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"zinta/internal/adapter"
	"zinta/internal/protocol"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init", "-b", "main", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "README.md")
	runTestGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "initial")
}

func TestPrepareRunnerWorktreeFromLocalRepository(t *testing.T) {
	ctx := context.Background()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, repo)
	runTestGit(t, repo, "branch", "task-1")
	worktree := filepath.Join(t.TempDir(), "agents", "luca")
	if err := prepareRunnerWorktree(ctx, worktree, repo, "", "task-1"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(worktree)
	if err != nil || !info.IsDir() {
		t.Fatalf("worktree was not created: %v", err)
	}
	if branch := runTestGit(t, worktree, "rev-parse", "--abbrev-ref", "HEAD"); branch != "task-1" {
		t.Fatalf("worktree branch = %q", branch)
	}
}

func TestPrepareRunnerWorktreeFromRemoteRepository(t *testing.T) {
	ctx := context.Background()
	remote := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", remote).CombinedOutput(); err != nil {
		t.Fatalf("git init bare: %v\n%s", err, out)
	}
	seed := filepath.Join(t.TempDir(), "seed")
	if err := os.MkdirAll(seed, 0o700); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, seed)
	runTestGit(t, seed, "remote", "add", "origin", remote)
	runTestGit(t, seed, "push", "origin", "main")
	runTestGit(t, seed, "branch", "task-1")
	runTestGit(t, seed, "push", "origin", "task-1")

	worktree := filepath.Join(t.TempDir(), "agents", "luca")
	if err := prepareRunnerWorktree(ctx, worktree, "", remote, "task-1"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(worktree); err != nil || !info.IsDir() {
		t.Fatalf("cloned worktree was not created: %v", err)
	}
	if branch := runTestGit(t, worktree, "rev-parse", "--abbrev-ref", "HEAD"); branch != "task-1" {
		t.Fatalf("cloned worktree branch = %q", branch)
	}
}

func TestRunnerPreparesMissingWorktreeBeforeAdapterStarts(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, repo)
	runTestGit(t, repo, "branch", "task-integration")
	worktree := filepath.Join(t.TempDir(), "agents", "luca")

	typeName := protocol.NewID("worktree-test")
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return &worktreeTestDriver{}, nil })
	agent := protocol.Agent{Name: "luca", Type: typeName, Conn: protocol.Conn{Mode: protocol.ConnModeWS}}
	upgrader := websocket.Upgrader{}
	connected := make(chan *websocket.Conn, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/runner/agents", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(protocol.RunnerClaims{Agents: []protocol.Agent{agent}})
	})
	mux.HandleFunc("/ws/runner", func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		connected <- ws
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	r, err := New(Config{HubURL: server.URL, Key: "test", StateDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() { _ = r.connectAndServe(ctx) }()
	ws := <-connected
	t.Cleanup(func() { _ = ws.Close() })

	if err := ws.WriteJSON(protocol.Frame{
		Type: protocol.FrameExecute, RequestID: "rq-worktree", AgentName: agent.Name,
		Prompt: "run task", Workdir: worktree, WorktreeRepoPath: repo, WorktreeBranch: "task-integration",
	}); err != nil {
		t.Fatal(err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var f protocol.Frame
		if err := ws.ReadJSON(&f); err != nil {
			t.Fatalf("read end: %v", err)
		}
		if f.Type != protocol.FrameEnd {
			continue
		}
		if f.Kind != protocol.EndKindTurn {
			t.Fatalf("end = %+v", f)
		}
		break
	}
	if info, err := os.Stat(worktree); err != nil || !info.IsDir() {
		t.Fatalf("runner did not prepare worktree before adapter start: %v", err)
	}
}

type worktreeTestDriver struct{}

func (d *worktreeTestDriver) Name() string                  { return "worktree-test" }
func (d *worktreeTestDriver) Validate(adapter.Config) error { return nil }
func (d *worktreeTestDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (d *worktreeTestDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true}
}
func (d *worktreeTestDriver) ChatStream(ctx context.Context, cfg adapter.Config, _ adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	return func(yield func(adapter.Event) bool) {
		if info, err := os.Stat(cfg.String("workdir", "")); err != nil || !info.IsDir() {
			yield(adapter.Event{Type: protocol.EventError, Text: "workdir missing at adapter start"})
			return
		}
		yield(adapter.Event{Type: protocol.EventResult, Text: "ok"})
	}, nil
}
