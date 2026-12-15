package e2e

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agentregistry/internal/protocol"
)

// connectMCP wires an MCP client with an explicit bearer token.
func (h *harness) connectMCP(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil)
	hc := &http.Client{Transport: &authTransport{base: http.DefaultTransport, token: token}}
	session, err := c.Connect(h.ctx, &mcp.StreamableClientTransport{Endpoint: h.srv.URL + "/mcp", HTTPClient: hc}, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// toolError runs a tool and returns its error text, failing when it succeeds.
func toolError(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if res.IsError {
		return toolText(res)
	}
	t.Fatalf("%s unexpectedly succeeded: %s", name, toolText(res))
	return ""
}

// TestMCPToolScopes: a key minted with MCP tool scopes only gets those tools;
// read-only keys can list and inspect agents but never start turns (design
// §8.1).
func TestMCPToolScopes(t *testing.T) {
	h := newHarness(t)
	ag := h.registerMock("scoped")
	runnerCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.startRunner(runnerCtx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	readKey, err := h.client.CreateKey(h.ctx, "read-only", protocol.ScopeMCPRead)
	if err != nil {
		t.Fatalf("create read key: %v", err)
	}
	if len(readKey.Key.Scopes) != 1 || readKey.Key.Scopes[0] != protocol.ScopeMCPRead {
		t.Fatalf("created key scopes = %v", readKey.Key.Scopes)
	}
	read := h.connectMCP(t, readKey.Token)

	res, err := read.CallTool(h.ctx, &mcp.CallToolParams{Name: "list_agents", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("read-only list_agents: err=%v result=%s", err, toolText(res))
	}
	if !strings.Contains(toolText(res), "alice/scoped") {
		t.Fatalf("list_agents output = %s", toolText(res))
	}
	res, err = read.CallTool(h.ctx, &mcp.CallToolParams{
		Name: "get_agent", Arguments: map[string]any{"agent": "alice/scoped"},
	})
	if err != nil || res.IsError {
		t.Fatalf("read-only get_agent: err=%v result=%s", err, toolText(res))
	}
	if !strings.Contains(toolText(res), `"visibility":"public"`) {
		t.Fatalf("get_agent output = %s", toolText(res))
	}
	if msg := toolError(t, read, "chat", map[string]any{"agent": "alice/scoped", "prompt": "hi"}); !strings.Contains(msg, "read-only") {
		t.Fatalf("read-only chat error = %q, want permission denied", msg)
	}

	chatKey, err := h.client.CreateKey(h.ctx, "chat-only", protocol.ScopeMCPChat)
	if err != nil {
		t.Fatalf("create chat key: %v", err)
	}
	chat := h.connectMCP(t, chatKey.Token)
	if msg := toolError(t, chat, "list_agents", map[string]any{}); !strings.Contains(msg, protocol.ScopeMCPRead) {
		t.Fatalf("chat-only list error = %q, want missing read scope", msg)
	}
	res, err = chat.CallTool(h.ctx, &mcp.CallToolParams{
		Name: "chat", Arguments: map[string]any{"agent": "alice/scoped", "prompt": "hi scoped"},
	})
	if err != nil || res.IsError {
		t.Fatalf("chat-only chat: err=%v result=%s", err, toolText(res))
	}
	if !strings.Contains(toolText(res), "echo: hi scoped") {
		t.Fatalf("chat output = %s", toolText(res))
	}

	// The legacy unscoped key keeps full access.
	full, err := h.client.CreateKey(h.ctx, "full")
	if err != nil {
		t.Fatalf("create full key: %v", err)
	}
	fullSession := h.connectMCP(t, full.Token)
	res, err = fullSession.CallTool(h.ctx, &mcp.CallToolParams{Name: "list_agents", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("full list: err=%v result=%s", err, toolText(res))
	}
}
