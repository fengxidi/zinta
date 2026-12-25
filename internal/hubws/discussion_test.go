package hubws

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"zinta/internal/protocol"
)

// Wire round trips matter: old hello frames decode missing capabilities as
// false, and a new execute must carry discussion while omitting all MCP data.
func TestDiscussionWireCapabilityGate(t *testing.T) {
	for _, tc := range []struct {
		name, hello string
		want        bool
	}{
		{"old runner", `{"adapters":[{"name":"claudecode","caps":{"streaming":true,"sessions":true}}]}`, false},
		{"wrong adapter", `{"adapters":[{"name":"codex","caps":{"discussion":true}}]}`, false},
		{"new runner", `{"adapters":[{"name":"claudecode","caps":{"discussion":true}}]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hello protocol.Frame
			if err := json.Unmarshal([]byte(tc.hello), &hello); err != nil {
				t.Fatal(err)
			}
			h := New(nil, nil, 1)
			c := &conn{hub: h, runnerID: "runner", adapterCaps: map[string]protocol.Caps{}}
			for _, info := range hello.Adapters {
				c.adapterCaps[info.Name] = info.Caps
			}
			ag := protocol.Agent{ID: "agent", Name: "claude", Type: "claudecode"}
			h.agentConn[ag.ID] = c
			// No socket on negative paths: an accidental send would panic the test.
			var peer *websocket.Conn
			if tc.want {
				accepted := make(chan *websocket.Conn, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
					if err != nil {
						return
					}
					accepted <- ws
				}))
				defer server.Close()
				var err error
				peer, _, err = websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
				if err != nil {
					t.Fatal(err)
				}
				defer peer.Close()
				c.ws = <-accepted
				defer c.ws.Close()
			}
			binding := &protocol.MCPBinding{URL: "http://forbidden", Token: "secret", AgentID: "other"}
			stream, err := h.Execute(context.Background(), ag, "session", "text", "native", time.Second, binding, true)
			if !tc.want {
				if !errors.Is(err, protocol.ErrAdapter) || !strings.Contains(err.Error(), "advertise") {
					t.Fatalf("err=%v", err)
				}
				if len(h.waiters) != 0 || len(h.sem) != 0 {
					t.Fatal("rejected execution consumed queue slot")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_ = peer.SetReadDeadline(time.Now().Add(time.Second))
			var f protocol.Frame
			if err := peer.ReadJSON(&f); err != nil {
				t.Fatal(err)
			}
			if !f.Discussion || f.Type != protocol.FrameExecute || f.Prompt != "text" || f.MCPURL != "" || f.MCPToken != "" || f.MCPAgentID != "" {
				t.Fatalf("unsafe execute: %+v", f)
			}
			if binding.Token != "secret" {
				t.Fatal("mutated binding")
			}
			h.routeEnd(c, &protocol.Frame{RequestID: f.RequestID, Kind: protocol.EndKindTurn})
			if got := stream.Wait(); got.Kind != protocol.EndKindTurn {
				t.Fatal(got)
			}
		})
	}
}

func TestDiscussionFrameJSONDefault(t *testing.T) {
	var old protocol.Frame
	if err := json.Unmarshal([]byte(`{"type":"execute","prompt":"private"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Discussion {
		t.Fatal("legacy private frame enabled discussion")
	}
	bytes, err := json.Marshal(protocol.Frame{Type: protocol.FrameExecute, Discussion: true})
	if err != nil {
		t.Fatal(err)
	}
	var got protocol.Frame
	if err := json.Unmarshal(bytes, &got); err != nil || !got.Discussion {
		t.Fatalf("lost flag: %s (%v)", bytes, err)
	}
}

func TestExecuteOptionsCarryWorkdir(t *testing.T) {
	h := New(nil, nil, 1)
	c := &conn{hub: h, runnerID: "runner", adapterCaps: map[string]protocol.Caps{"mock": {Streaming: true}}}
	ag := protocol.Agent{ID: "agent", Name: "mock", Type: "mock"}
	h.agentConn[ag.ID] = c
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err == nil {
			accepted <- ws
		}
	}))
	defer server.Close()
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	c.ws = <-accepted
	defer c.ws.Close()
	stream, err := h.ExecuteWithOptions(context.Background(), ag, "session", "prompt", "", time.Second, nil, ExecuteOptions{Workdir: "/work/task", WorktreeRepoURL: "https://git.example/repo.git", WorktreeRepoPath: "/repos/repo", WorktreeBranch: "project/req/T1", CollectArtifacts: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	var f protocol.Frame
	if err := peer.ReadJSON(&f); err != nil {
		t.Fatal(err)
	}
	if f.Workdir != "/work/task" || f.WorktreeRepoURL != "https://git.example/repo.git" || f.WorktreeRepoPath != "/repos/repo" || f.WorktreeBranch != "project/req/T1" || !f.CollectArtifacts {
		t.Fatalf("workdir frame=%+v", f)
	}
	h.routeEnd(c, &protocol.Frame{RequestID: f.RequestID, Kind: protocol.EndKindTurn, Artifacts: []string{"a.txt", "nested/b.csv"}})
	got := stream.Wait()
	if got.Kind != protocol.EndKindTurn || len(got.Artifacts) != 2 || got.Artifacts[0] != "a.txt" {
		t.Fatalf("end=%+v", got)
	}
}

func TestHubSupportsDiscussionReportsRunnerCapability(t *testing.T) {
	agent := protocol.Agent{ID: "a", Name: "claude", Type: "claudecode"}
	h := New(nil, nil, 1)
	if ok, reason := h.SupportsDiscussion(agent); ok || !strings.Contains(reason, "no runner") {
		t.Fatalf("missing connection: %v %q", ok, reason)
	}
	h.agentConn[agent.ID] = &conn{adapterCaps: map[string]protocol.Caps{"claudecode": {}}}
	if ok, reason := h.SupportsDiscussion(agent); ok || !strings.Contains(reason, "upgrade runner") {
		t.Fatalf("old runner: %v %q", ok, reason)
	}
	h.agentConn[agent.ID].adapterCaps["claudecode"] = protocol.Caps{Discussion: true}
	if ok, reason := h.SupportsDiscussion(agent); !ok || reason != "" {
		t.Fatalf("new runner: %v %q", ok, reason)
	}
}
