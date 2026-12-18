package e2e

import (
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agentregistry/internal/adapter"
	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// The test adapter replaces an external model process, leaving MCP, Hub,
// WebSocket routing, scheduling and turn persistence real.
type collaborationDriver struct {
	stream func(context.Context, adapter.ChatRequest) iter.Seq[adapter.Event]
}

func (d *collaborationDriver) Name() string                  { return "collaboration-test" }
func (d *collaborationDriver) Validate(adapter.Config) error { return nil }
func (d *collaborationDriver) Detect(context.Context, adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{Version: "test"}, nil
}
func (d *collaborationDriver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true}
}
func (d *collaborationDriver) ChatStream(ctx context.Context, _ adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	return d.stream(ctx, req), nil
}

func (h *harness) registerCollaborationAgent(name string, d *collaborationDriver) protocol.Agent {
	h.t.Helper()
	typeName := protocol.NewID("test")
	adapter.Register(typeName, func(adapter.Config) (adapter.Driver, error) { return d, nil })
	ag, err := h.client.CreateAgent(h.ctx, client.CreateAgentRequest{
		Name: name, Type: typeName, Visibility: protocol.VisibilityPublic,
		Conn: protocol.Conn{Mode: protocol.ConnModeWS},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return ag
}

// A Runner-wide lock deadlocks this real MCP call: the coordinator keeps
// its execution slot while the worker needs a different slot on that Runner.
func TestRunnerNestedMCPChat(t *testing.T) {
	h := newHarness(t)
	worker := h.registerMock("worker")
	coordinator := h.registerCollaborationAgent("coordinator", &collaborationDriver{
		stream: func(ctx context.Context, req adapter.ChatRequest) iter.Seq[adapter.Event] {
			return func(yield func(adapter.Event) bool) {
				if req.MCP == nil || req.MCP.URL == "" || req.MCP.Token == "" || req.MCP.AgentID == "" {
					yield(adapter.Event{Type: protocol.EventError, Text: "runner did not inject registry MCP binding"})
					return
				}
				ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				c := mcp.NewClient(&mcp.Implementation{Name: "coordinator", Version: "test"}, nil)
				hc := &http.Client{Transport: &authTransport{base: http.DefaultTransport, token: req.MCP.Token, agentID: req.MCP.AgentID}}
				session, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: req.MCP.URL, HTTPClient: hc}, nil)
				if err != nil {
					yield(adapter.Event{Type: protocol.EventError, Text: err.Error()})
					return
				}
				defer session.Close()
				listed, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_agents", Arguments: map[string]any{}})
				if err != nil {
					yield(adapter.Event{Type: protocol.EventError, Text: "list_agents: " + err.Error()})
					return
				}
				if listed.IsError {
					yield(adapter.Event{Type: protocol.EventError, Text: "list_agents: " + toolText(listed)})
					return
				}
				var listOut struct {
					SelfAgentID string `json:"selfAgentId"`
					Agents      []struct {
						ID   string `json:"id"`
						Self bool   `json:"self"`
					} `json:"agents"`
				}
				if err := json.Unmarshal([]byte(toolText(listed)), &listOut); err != nil {
					yield(adapter.Event{Type: protocol.EventError, Text: err.Error()})
					return
				}
				selfMarked := false
				for _, ag := range listOut.Agents {
					if ag.ID == req.MCP.AgentID && ag.Self {
						selfMarked = true
					}
				}
				if listOut.SelfAgentID != req.MCP.AgentID || !selfMarked {
					yield(adapter.Event{Type: protocol.EventError, Text: "list_agents did not identify the executing agent"})
					return
				}
				selfRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_agent", Arguments: map[string]any{"agent": req.MCP.AgentID}})
				if err != nil {
					yield(adapter.Event{Type: protocol.EventError, Text: "get_agent self: " + err.Error()})
					return
				}
				var selfOut struct {
					ID   string `json:"id"`
					Self bool   `json:"self"`
				}
				if selfRes.IsError || json.Unmarshal([]byte(toolText(selfRes)), &selfOut) != nil || selfOut.ID != req.MCP.AgentID || !selfOut.Self {
					yield(adapter.Event{Type: protocol.EventError, Text: "get_agent did not identify the executing agent"})
					return
				}
				res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "chat", Arguments: map[string]any{"agent": worker.ID, "prompt": req.Prompt}})
				if err != nil {
					yield(adapter.Event{Type: protocol.EventError, Text: "nested call: " + err.Error()})
					return
				}
				if res.IsError {
					yield(adapter.Event{Type: protocol.EventError, Text: toolText(res)})
					return
				}
				var out mcpTurn
				if err := json.Unmarshal([]byte(toolText(res)), &out); err != nil {
					yield(adapter.Event{Type: protocol.EventError, Text: err.Error()})
					return
				}
				yield(adapter.Event{Type: protocol.EventResult, Text: "reviewed: " + out.Result})
			}
		},
	})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	h.startRunner(ctx)
	h.waitAgentStatus(coordinator.ID, protocol.StatusOnline)
	h.waitAgentStatus(worker.ID, protocol.StatusOnline)
	session := h.connectMCP(t, h.userToken)
	out := callMCP[mcpTurn](t, session, "chat", map[string]any{"agent": coordinator.ID, "prompt": "discuss the design"})
	if out.Status != "done" || out.Result != "reviewed: echo: discuss the design" {
		t.Fatalf("nested collaboration failed: %+v", out)
	}
}

// Catches loss of same-agent serialization and cancellation being registered
// only after a queued invocation has acquired its execution slot.
func TestRunnerSerializesAgentAndCancelsQueuedWork(t *testing.T) {
	h := newHarness(t)
	started := make(chan string, 8)
	release := make(chan struct{})
	ag := h.registerCollaborationAgent("gated", &collaborationDriver{
		stream: func(ctx context.Context, req adapter.ChatRequest) iter.Seq[adapter.Event] {
			started <- req.Prompt
			return func(yield func(adapter.Event) bool) {
				if req.Prompt == "first" {
					select {
					case <-release:
					case <-ctx.Done():
						return
					}
				}
				yield(adapter.Event{Type: protocol.EventResult, Text: "finished: " + req.Prompt})
			}
		},
	})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	h.startRunner(ctx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)
	session := h.connectMCP(t, h.userToken)
	first := callMCP[mcpTurn](t, session, "start_chat", map[string]any{"agent": ag.ID, "prompt": "first"})
	select {
	case got := <-started:
		if got != "first" {
			t.Fatalf("unexpected invocation %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first invocation did not start")
	}
	queued := callMCP[mcpTurn](t, session, "start_chat", map[string]any{"agent": ag.ID, "prompt": "canceled-before-start"})
	select {
	case got := <-started:
		t.Fatalf("same-agent invocation started concurrently: %s", got)
	case <-time.After(100 * time.Millisecond):
	}
	callMCP[mcpTurn](t, session, "cancel_turn", map[string]any{"turnId": queued.TurnID})
	before := time.Now()
	waitMCPTurn(t, session, queued.TurnID, "canceled")
	if time.Since(before) > 3*time.Second {
		t.Fatal("queued cancellation waited for the Hub's forced-cancel timeout")
	}
	close(release)
	waitMCPTurn(t, session, first.TurnID, "done")
	last := callMCP[mcpTurn](t, session, "start_chat", map[string]any{"agent": ag.ID, "prompt": "last"})
	waitMCPTurn(t, session, last.TurnID, "done")
	select {
	case got := <-started:
		if got != "last" {
			t.Fatalf("canceled queued work reached its adapter: %s", got)
		}
	default:
		t.Fatal("final invocation never reached its adapter")
	}
	select {
	case got := <-started:
		t.Fatalf("unexpected extra invocation: %s", got)
	default:
	}
}
