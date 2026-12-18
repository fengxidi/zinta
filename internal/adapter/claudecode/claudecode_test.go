package claudecode

import (
	"encoding/json"
	"strings"
	"testing"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

// TestParseLine covers the stream-json shapes observed from the real CLI
// (design §6.4): assistant text/tool_use blocks, result frames and the
// frames that must be ignored.
func TestParseLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		line  string
		kinds []protocol.EventKind
		check func(t *testing.T, evs []protocol.Event)
	}{
		{
			name:  "assistant text",
			line:  `{"type":"assistant","session_id":"s1","message":{"role":"assistant","content":[{"type":"text","text":"Hello there"}]}}`,
			kinds: []protocol.EventKind{protocol.EventText},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "Hello there" || evs[0].SessionID != "s1" {
					t.Fatalf("text event = %+v", evs[0])
				}
			},
		},
		{
			name:  "assistant tool use",
			line:  `{"type":"assistant","session_id":"s1","message":{"content":[{"type":"tool_use","id":"tu_1","name":"Bash"}]}}`,
			kinds: []protocol.EventKind{protocol.EventToolCall},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].ToolName != "Bash" {
					t.Fatalf("toolName = %q", evs[0].ToolName)
				}
				if evs[0].ToolCallID != "tu_1" || evs[0].ToolStatus != "running" || evs[0].SessionID != "s1" {
					t.Fatalf("tool call = %+v", evs[0])
				}
			},
		},
		{
			name:  "mixed text and tool_use in one frame",
			line:  `{"type":"assistant","message":{"content":[{"type":"text","text":"let me check"},{"type":"tool_use","name":"Read"}]}}`,
			kinds: []protocol.EventKind{protocol.EventText, protocol.EventToolCall},
		},
		{
			name:  "success result carries session id",
			line:  `{"type":"result","subtype":"success","is_error":false,"result":"full answer","session_id":"b90b-uuid"}`,
			kinds: []protocol.EventKind{protocol.EventResult},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "full answer" || evs[0].SessionID != "b90b-uuid" {
					t.Fatalf("result = %+v", evs[0])
				}
			},
		},
		{
			name:  "error result",
			line:  `{"type":"result","subtype":"error_max_turns","is_error":true,"result":"max turns reached","session_id":"s1"}`,
			kinds: []protocol.EventKind{protocol.EventError},
		},
		{
			name:  "system frame ignored",
			line:  `{"type":"system","subtype":"init","session_id":"s1"}`,
			kinds: nil,
		},
		{
			name:  "user tool result frame",
			line:  `{"type":"user","session_id":"s1","message":{"content":[{"type":"tool_result","tool_use_id":"tu_1","content":[{"type":"text","text":"command output"}],"is_error":false}]}}`,
			kinds: []protocol.EventKind{protocol.EventToolResult},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].ToolCallID != "tu_1" || evs[0].Text != "command output" || evs[0].ToolStatus != "completed" || evs[0].SessionID != "s1" {
					t.Fatalf("tool result = %+v", evs[0])
				}
			},
		},
		{
			name:  "thinking block",
			line:  `{"type":"assistant","session_id":"s1","message":{"content":[{"type":"thinking","thinking":"inspect first"}]}}`,
			kinds: []protocol.EventKind{protocol.EventThinking},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "inspect first" || evs[0].SessionID != "s1" {
					t.Fatalf("thinking = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "garbage ignored",
			line:  `not json at all`,
			kinds: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			evs := parseLine([]byte(tc.line))
			if len(evs) != len(tc.kinds) {
				t.Fatalf("got %d events, want %d: %+v", len(evs), len(tc.kinds), evs)
			}
			for i, kind := range tc.kinds {
				if evs[i].Type != kind {
					t.Fatalf("event %d type = %s, want %s", i, evs[i].Type, kind)
				}
			}
			if tc.check != nil {
				tc.check(t, evs)
			}
		})
	}
}

// TestValidateRejectsShellMeta guards the §9.1 injection rules.
func TestValidateRejectsShellMeta(t *testing.T) {
	t.Parallel()
	d := &driver{}
	if err := d.Validate(mapConfig(map[string]any{"binary": "claude; rm -rf /"})); err == nil {
		t.Fatal("expected shell metacharacters to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"binary": "claude", "args": []any{"a", "b"}})); err != nil {
		t.Fatalf("plain args rejected: %v", err)
	}
	if err := d.Validate(mapConfig(map[string]any{"args": make([]any, 33)})); err == nil {
		t.Fatal("expected >32 args to be rejected")
	}
}

func TestMCPConfigUsesTokenEnv(t *testing.T) {
	t.Parallel()
	token := "very-secret-user-token"
	args := claudeMCPArgs(adapter.ChatRequest{MCP: &protocol.MCPBinding{
		URL: "https://hub.example/mcp", Token: token, AgentID: "ag-self",
	}})
	if len(args) != 1 || !strings.HasPrefix(args[0], "--mcp-config=") {
		t.Fatalf("args = %v", args)
	}
	if !strings.Contains(args[0], "https://hub.example/mcp") || !strings.Contains(args[0], "AGENT_REGISTRY_MCP_TOKEN") {
		t.Fatalf("mcp config = %s", args[0])
	}
	if strings.Contains(args[0], token) {
		t.Fatalf("plaintext token leaked into argv: %s", args[0])
	}
	var cfg struct {
		MCPServers map[string]struct {
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(args[0], "--mcp-config=")), &cfg); err != nil {
		t.Fatal(err)
	}
	if got := cfg.MCPServers["agent-registry"].Headers[protocol.MCPAgentIDHeader]; got != "ag-self" {
		t.Fatalf("self agent header = %q", got)
	}
}

func mapConfig(raw map[string]any) adapter.Config {
	return adapter.Config{Raw: raw}
}
