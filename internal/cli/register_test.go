package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// TestRegisterWorkdirFlag checks the explicit per-agent startup directory is
// sent to the Hub and wins over the older generic config spelling.
func TestRegisterWorkdirFlag(t *testing.T) {
	var got client.CreateAgentRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/agents" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(protocol.Agent{
			ID: "ag-test", Name: got.Name, OwnerName: "alice", Type: got.Type,
			Visibility: got.Visibility, Conn: got.Conn, Policy: got.Policy,
		})
	}))
	defer srv.Close()

	a := &app{hubURL: srv.URL, token: "test"}
	cmd := a.registerCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{
		"worker", "--type", "codex", "--workdir", "/workspace/project-b",
		"--config", "workdir=/workspace/ignored",
		"--runner-dir", filepath.Join(t.TempDir(), "runner"),
	})
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got.Conn.Native["workdir"] != "/workspace/project-b" {
		t.Fatalf("workdir = %#v", got.Conn.Native["workdir"])
	}
}
