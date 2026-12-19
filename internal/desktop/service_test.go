package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agentregistry/internal/store"
)

func TestLoadConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := `{"mode":"local","dataDir":"` + filepath.ToSlash(t.TempDir()) + `","listen":"127.0.0.1:0"}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != ModeLocal || cfg.Listen != "127.0.0.1:0" || cfg.HistoryStorage != HistoryStorageSQLite {
		t.Fatalf("config = %+v", cfg)
	}

	bad := Config{Mode: ModeLocal, DataDir: t.TempDir(), Listen: "0.0.0.0:7788"}
	if err := bad.Validate(); err == nil {
		t.Fatal("non-loopback local listen should be rejected")
	}
	bad.HistoryStorage = "unknown"
	bad.Listen = "127.0.0.1:0"
	if err := bad.Validate(); err == nil {
		t.Fatal("unknown history storage should be rejected")
	}
}

func TestBootstrapLocalCredentialsReusesSecrets(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.OpenSQLite(ctx, filepath.Join(dir, "agentregistry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	first, err := bootstrapLocalCredentials(ctx, st, dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := bootstrapLocalCredentials(ctx, st, dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.UserToken != second.UserToken || first.RunnerKey != second.RunnerKey || first.AdminToken != second.AdminToken {
		t.Fatalf("credentials changed between boots: first=%+v second=%+v", first, second)
	}
	for _, name := range []string{"admin-token", "desktop-token", "runner-key"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("%s mode = %04o, want 0600", name, mode)
		}
	}
}

func TestLocalDesktopService(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	cfg := Config{Mode: ModeLocal, DataDir: t.TempDir(), Listen: "127.0.0.1:0"}
	go func() {
		err := Run(ctx, cfg, pw, slog.New(slog.NewTextHandler(io.Discard, nil)))
		_ = pw.CloseWithError(err)
		done <- err
	}()

	ready := waitReady(t, pr)
	if ready.Event != "ready" || ready.Mode != ModeLocal || ready.URL == "" || ready.Token == "" || ready.ControlSocket == "" {
		t.Fatalf("ready event = %+v", ready)
	}

	resp, err := http.Get(ready.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, ready.URL+"/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+ready.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auth/me status = %d", resp.StatusCode)
	}
	var me struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	if me.Name != "local" {
		t.Fatalf("local user = %q", me.Name)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(ready.ControlSocket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("runner control socket %s did not appear", ready.ControlSocket)
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("service exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("service did not stop")
	}
}

func TestRemoteRunnerDesktopService(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	cfg := Config{
		Mode:      ModeRemoteRunner,
		DataDir:   t.TempDir(),
		HubURL:    "http://127.0.0.1:1",
		RunnerKey: "agt_runner_test_key",
	}
	go func() {
		done <- Run(ctx, cfg, pw, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()

	ready := waitReady(t, pr)
	if ready.Mode != ModeRemoteRunner || ready.ControlSocket == "" || ready.URL != "" || ready.Token != "" {
		t.Fatalf("remote ready event = %+v", ready)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("remote runner exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("remote runner did not stop")
	}
}

func waitReady(t *testing.T, r io.Reader) Ready {
	t.Helper()
	type result struct {
		ready Ready
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := bufio.NewReader(r).ReadBytes('\n')
		if err != nil {
			ch <- result{err: err}
			return
		}
		var ready Ready
		if err := json.Unmarshal(line, &ready); err != nil {
			ch <- result{err: err}
			return
		}
		ch <- result{ready: ready}
	}()
	select {
	case got := <-ch:
		if got.err != nil {
			t.Fatalf("read ready line: %v", got.err)
		}
		return got.ready
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ready line")
		return Ready{}
	}
}
