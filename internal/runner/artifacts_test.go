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
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"zinta/internal/adapter"
	"zinta/internal/protocol"
)

type artifactTestDriver struct{}

func (d *artifactTestDriver) Name() string                  { return "artifact-test" }
func (d *artifactTestDriver) Validate(adapter.Config) error { return nil }
func (d *artifactTestDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{}, nil
}
func (d *artifactTestDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true}
}
func (d *artifactTestDriver) ChatStream(_ context.Context, cfg adapter.Config, _ adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	root := cfg.String("workdir", "")
	return func(yield func(adapter.Event) bool) {
		if err := os.WriteFile(filepath.Join(root, "report.xlsx"), []byte("xlsx"), 0o600); err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: err.Error()})
			return
		}
		yield(adapter.Event{Type: protocol.EventResult, Text: "done"})
	}, nil
}

func TestRunnerCollectsTaskArtifacts(t *testing.T) {
	typeName := protocol.NewID("artifact-test")
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return &artifactTestDriver{}, nil })
	agent := protocol.Agent{Name: "worker", Type: typeName, Conn: protocol.Conn{Mode: protocol.ConnModeWS}}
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

	outputDir := filepath.Join(t.TempDir(), "outputs", "req", "T1")
	if err := ws.WriteJSON(protocol.Frame{
		Type: protocol.FrameExecute, RequestID: "rq-artifacts", AgentName: agent.Name,
		Prompt: "produce report", Workdir: outputDir, CollectArtifacts: true,
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		_ = ws.SetReadDeadline(deadline)
		var f protocol.Frame
		if err := ws.ReadJSON(&f); err != nil {
			t.Fatalf("read end: %v", err)
		}
		if f.Type != protocol.FrameEnd {
			continue
		}
		if f.Kind != protocol.EndKindTurn || len(f.Artifacts) != 1 || f.Artifacts[0] != "report.xlsx" {
			t.Fatalf("end=%+v", f)
		}
		break
	}
	if _, err := os.Stat(filepath.Join(outputDir, "report.xlsx")); err != nil {
		t.Fatalf("output file missing: %v", err)
	}
}
