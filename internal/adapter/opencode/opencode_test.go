package opencode

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestParseLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		line  string
		kinds []protocol.EventKind
		check func(t *testing.T, evs []protocol.Event)
	}{
		{
			name:  "text event",
			line:  `{"type":"text","timestamp":1767036064268,"sessionID":"ses_abc123","part":{"id":"prt_1","type":"text","text":"Hello world"}}`,
			kinds: []protocol.EventKind{protocol.EventText},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "Hello world" {
					t.Fatalf("text = %q", evs[0].Text)
				}
				if evs[0].SessionID != "ses_abc123" {
					t.Fatalf("sessionId = %q", evs[0].SessionID)
				}
			},
		},
		{
			name:  "tool_use event",
			line:  `{"type":"tool_use","timestamp":1767036061199,"sessionID":"ses_abc123","part":{"id":"prt_2","callID":"r9bQ","tool":"bash","state":{"status":"completed"}}}`,
			kinds: []protocol.EventKind{protocol.EventToolCall},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].ToolName != "bash" {
					t.Fatalf("toolName = %q", evs[0].ToolName)
				}
				if evs[0].ToolCallID != "r9bQ" || evs[0].ToolStatus != "completed" {
					t.Fatalf("tool call = %+v", evs[0])
				}
			},
		},
		{
			name:  "tool_use with input and output",
			line:  `{"type":"tool_use","sessionID":"ses_abc123","part":{"callID":"call-1","tool":"bash","state":{"status":"completed","input":{"command":"ls"},"output":"README.md"}}}`,
			kinds: []protocol.EventKind{protocol.EventToolCall, protocol.EventToolResult},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text == "" || evs[0].ToolCallID != "call-1" {
					t.Fatalf("tool call = %+v", evs[0])
				}
				if evs[1].Text != "README.md" || evs[1].ToolStatus != "completed" {
					t.Fatalf("tool result = %+v", evs[1])
				}
			},
		},
		{
			name:  "reasoning event",
			line:  `{"type":"reasoning","sessionID":"ses_abc123","part":{"type":"reasoning","text":"inspect files"}}`,
			kinds: []protocol.EventKind{protocol.EventThinking},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "inspect files" {
					t.Fatalf("thinking = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "step_finish with reason stop (terminal)",
			line:  `{"type":"step_finish","timestamp":1767036064273,"sessionID":"ses_abc123","part":{"id":"prt_3","type":"step-finish","reason":"stop","cost":0.001}}`,
			kinds: []protocol.EventKind{protocol.EventResult},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].SessionID != "ses_abc123" {
					t.Fatalf("sessionId = %q", evs[0].SessionID)
				}
			},
		},
		{
			name:  "step_finish with reason tool-calls (ignored)",
			line:  `{"type":"step_finish","timestamp":1767036061205,"sessionID":"ses_abc123","part":{"id":"prt_4","type":"step-finish","reason":"tool-calls"}}`,
			kinds: nil,
		},
		{
			name:  "step_start (ignored)",
			line:  `{"type":"step_start","timestamp":1767036059338,"sessionID":"ses_abc123","part":{"id":"prt_5","type":"step-start"}}`,
			kinds: nil,
		},
		{
			name:  "error event with message",
			line:  `{"type":"error","timestamp":1767036065000,"sessionID":"ses_abc123","error":{"name":"APIError","data":{"message":"Rate limit exceeded"}}}`,
			kinds: []protocol.EventKind{protocol.EventError},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "Rate limit exceeded" {
					t.Fatalf("error text = %q", evs[0].Text)
				}
				if evs[0].SessionID != "ses_abc123" {
					t.Fatalf("sessionId = %q", evs[0].SessionID)
				}
			},
		},
		{
			name:  "error event without message falls back to name",
			line:  `{"type":"error","timestamp":1767036065000,"sessionID":"ses_abc123","error":{"name":"UnknownError"}}`,
			kinds: []protocol.EventKind{protocol.EventError},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "UnknownError" {
					t.Fatalf("error text = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "error event completely empty",
			line:  `{"type":"error","timestamp":1767036065000,"sessionID":"ses_abc123"}`,
			kinds: []protocol.EventKind{protocol.EventError},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "opencode reported an error" {
					t.Fatalf("error text = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "tool_use without tool name (ignored)",
			line:  `{"type":"tool_use","timestamp":1767036061199,"sessionID":"ses_abc123","part":{"id":"prt_6","callID":"x"}}`,
			kinds: nil,
		},
		{
			name:  "text event with empty text (ignored)",
			line:  `{"type":"text","timestamp":1767036064268,"sessionID":"ses_abc123","part":{"id":"prt_7","type":"text","text":""}}`,
			kinds: nil,
		},
		{
			name:  "garbage input",
			line:  `not json at all`,
			kinds: nil,
		},
		{
			name:  "unknown type (ignored)",
			line:  `{"type":"something_else","timestamp":0,"sessionID":"ses_x"}`,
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

func TestValidateRejectsShellMeta(t *testing.T) {
	t.Parallel()
	d := &driver{}
	if err := d.Validate(mapConfig(map[string]any{"binary": "opencode; rm -rf /"})); err == nil {
		t.Fatal("expected shell metacharacters to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"binary": "opencode", "args": []any{"a", "b"}})); err != nil {
		t.Fatalf("plain args rejected: %v", err)
	}
	if err := d.Validate(mapConfig(map[string]any{"args": make([]any, 33)})); err == nil {
		t.Fatal("expected >32 args to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"args": []any{"safe", 123}})); err == nil {
		t.Fatal("expected non-string args to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"args": []any{"hello;world"}})); err == nil {
		t.Fatal("expected shell meta in args to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"thinking": "extreme"})); err == nil {
		t.Fatal("expected unsupported thinking level to be rejected")
	}
}

func TestBuildArgsWithThinking(t *testing.T) {
	t.Parallel()
	cfg := mapConfig(map[string]any{"model": "openai/gpt-5", "thinking": "high"})
	got := (&driver{}).buildArgs(cfg, adapter.ChatRequest{Prompt: "hello"}, true)
	want := []string{"run", "--format", "json", "--model", "openai/gpt-5", "--variant", "high", "hello"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
}

func TestParseModelsOutput(t *testing.T) {
	t.Parallel()
	got := parseModelsOutput("openwebui/gemini-4-carbon\nopenwebui/deepseek-v4.1-flash\nopenwebui/gemini-4-carbon\nnot-a-model\n")
	if len(got) != 2 || got[0].Value != "openwebui/gemini-4-carbon" || got[0].Provider != "openwebui" ||
		got[0].Label != "openwebui / gemini-4-carbon" || got[1].Value != "openwebui/deepseek-v4.1-flash" {
		t.Fatalf("models = %+v", got)
	}
}

func TestRegistryMCPConfig(t *testing.T) {
	t.Parallel()
	env := opencodeMCPEnv(&protocol.MCPBinding{URL: "https://hub.example/mcp", Token: "secret", AgentID: "ag-self"})
	var raw string
	for _, entry := range env {
		if strings.HasPrefix(entry, "OPENCODE_CONFIG_CONTENT=") {
			raw = strings.TrimPrefix(entry, "OPENCODE_CONFIG_CONTENT=")
		}
	}
	if raw == "" {
		t.Fatal("OPENCODE_CONFIG_CONTENT was not set")
	}
	var cfg struct {
		MCP map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Enabled bool              `json:"enabled"`
			Headers map[string]string `json:"headers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	server := cfg.MCP["agent-registry"]
	if server.Type != "remote" || server.URL != "https://hub.example/mcp" || !server.Enabled ||
		server.Headers["Authorization"] != "Bearer secret" || server.Headers[protocol.MCPAgentIDHeader] != "ag-self" {
		t.Fatalf("mcp config = %+v", server)
	}
}

func mapConfig(raw map[string]any) adapter.Config {
	return adapter.Config{Raw: raw}
}
