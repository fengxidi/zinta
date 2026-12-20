package codex

import (
	"reflect"
	"testing"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func TestParseSessionID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "thread started",
			line: `{"type":"thread.started","thread_id":"0199a213-81c0-7800-8aa1-bbab2a035a53"}`,
			want: "0199a213-81c0-7800-8aa1-bbab2a035a53",
		},
		{name: "other event", line: `{"type":"turn.started"}`, want: ""},
		{name: "garbage input", line: `not json`, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := parseSessionID(tc.line); got != tc.want {
				t.Fatalf("session id = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseModelsCatalog(t *testing.T) {
	t.Parallel()
	got, err := parseModelsCatalog([]byte(`{"models":[{"slug":"deepseek-v4.1-flash","display_name":"DeepSeek V4.1 Flash"},{"slug":"deepseek-v4.1-flash","display_name":"duplicate"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Value != "deepseek-v4.1-flash" || got[0].Label != "DeepSeek V4.1 Flash" {
		t.Fatalf("models = %+v", got)
	}
}

func TestParseLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		line  string
		kinds []protocol.EventKind
		check func(t *testing.T, evs []protocol.Event)
	}{
		{
			name:  "agent message",
			line:  `{"type":"item.completed","item":{"id":"item_3","type":"agent_message","text":"Repo contains docs and examples."}}`,
			kinds: []protocol.EventKind{protocol.EventText},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "Repo contains docs and examples." {
					t.Fatalf("text = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "command execution",
			line:  `{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"bash -lc ls","status":"in_progress"}}`,
			kinds: []protocol.EventKind{protocol.EventToolCall},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].ToolName != "bash -lc ls" {
					t.Fatalf("tool name = %q", evs[0].ToolName)
				}
			},
		},
		{
			name:  "MCP tool call",
			line:  `{"type":"item.started","item":{"id":"item_2","type":"mcp_tool_call","server":"registry","tool":"chat"}}`,
			kinds: []protocol.EventKind{protocol.EventToolCall},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].ToolName != "registry/chat" {
					t.Fatalf("tool name = %q", evs[0].ToolName)
				}
			},
		},
		{
			name:  "web search",
			line:  `{"type":"item.started","item":{"id":"item_4","type":"web_search","query":"Codex CLI"}}`,
			kinds: []protocol.EventKind{protocol.EventToolCall},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].ToolName != "web_search" {
					t.Fatalf("tool name = %q", evs[0].ToolName)
				}
			},
		},
		{
			name:  "turn failed",
			line:  `{"type":"turn.failed","error":{"message":"rate limit exceeded"}}`,
			kinds: []protocol.EventKind{protocol.EventError},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "rate limit exceeded" {
					t.Fatalf("error text = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "top-level error",
			line:  `{"type":"error","message":"authentication failed"}`,
			kinds: []protocol.EventKind{protocol.EventError},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "authentication failed" {
					t.Fatalf("error text = %q", evs[0].Text)
				}
			},
		},
		{
			name:  "error fallback",
			line:  `{"type":"turn.failed","error":{}}`,
			kinds: []protocol.EventKind{protocol.EventError},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "codex reported an error" {
					t.Fatalf("error text = %q", evs[0].Text)
				}
			},
		},
		{name: "turn completed ignored", line: `{"type":"turn.completed","usage":{"input_tokens":10}}`, kinds: nil},
		{
			name:  "reasoning event",
			line:  `{"type":"item.completed","item":{"type":"reasoning","text":"thinking"}}`,
			kinds: []protocol.EventKind{protocol.EventThinking},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "thinking" {
					t.Fatalf("thinking = %q", evs[0].Text)
				}
			},
		},
		{name: "empty agent message ignored", line: `{"type":"item.completed","item":{"type":"agent_message","text":""}}`, kinds: nil},
		{
			name:  "completed command result",
			line:  `{"type":"item.completed","item":{"id":"item_5","type":"command_execution","command":"ls","aggregated_output":"a\nb","exit_code":2,"status":"failed"}}`,
			kinds: []protocol.EventKind{protocol.EventToolResult},
			check: func(t *testing.T, evs []protocol.Event) {
				ev := evs[0]
				if ev.ToolCallID != "item_5" || ev.ToolStatus != "failed" || ev.Text != "a\nb\n\n[exit code: 2]" {
					t.Fatalf("tool result = %+v", ev)
				}
			},
		},
		{
			name:  "completed image result",
			line:  `{"type":"item.completed","item":{"id":"item_image","type":"mcp_tool_call","contentItems":[{"type":"input_image","image_url":"data:image/png;base64,AAAA"}]}}`,
			kinds: []protocol.EventKind{protocol.EventToolResult},
			check: func(t *testing.T, evs []protocol.Event) {
				if evs[0].Text != "![image](<data:image/png;base64,AAAA>)" {
					t.Fatalf("image result = %q", evs[0].Text)
				}
			},
		},
		{name: "garbage input", line: `not json at all`, kinds: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			evs := parseLine(tc.line)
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

func TestValidate(t *testing.T) {
	t.Parallel()
	d := &driver{}
	if err := d.Validate(mapConfig(map[string]any{"binary": "codex; rm -rf /"})); err == nil {
		t.Fatal("expected shell metacharacters to be rejected")
	}
	if err := d.Validate(mapConfig(map[string]any{"binary": "codex", "args": []any{"a", "b"}})); err != nil {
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
}

func TestBuildArgs(t *testing.T) {
	t.Parallel()
	d := &driver{}
	cfg := mapConfig(map[string]any{
		"model": "gpt-5.4",
		"args":  []any{"--skip-git-repo-check"},
	})
	tests := []struct {
		name string
		req  adapter.ChatRequest
		want []string
	}{
		{
			name: "new session",
			req:  adapter.ChatRequest{Prompt: "hello"},
			want: []string{"exec", "--json", "--model", "gpt-5.4", "--skip-git-repo-check", "-"},
		},
		{
			name: "resume session",
			req:  adapter.ChatRequest{Prompt: "continue", NativeSessionID: "0199a213-81c0"},
			want: []string{"exec", "resume", "--json", "--model", "gpt-5.4", "--skip-git-repo-check", "0199a213-81c0", "-"},
		},
		{
			name: "with image attachment",
			req: adapter.ChatRequest{
				Prompt:      "look",
				Attachments: []protocol.Attachment{{Name: "shot.png", Path: "/tmp/shot.png", Kind: "image"}},
			},
			want: []string{"exec", "--json", "--model", "gpt-5.4", "--skip-git-repo-check", "--image", "/tmp/shot.png", "-"},
		},
		{
			name: "with registry MCP",
			req: adapter.ChatRequest{
				Prompt: "find an agent",
				MCP:    &protocol.MCPBinding{URL: "http://127.0.0.1:7788/mcp", Token: "secret-token", AgentID: "ag-self"},
			},
			want: []string{
				"-c", `mcp_servers.agent-registry.url="http://127.0.0.1:7788/mcp"`,
				"-c", `mcp_servers.agent-registry.bearer_token_env_var="AGENT_REGISTRY_MCP_TOKEN"`,
				"-c", `mcp_servers.agent-registry.http_headers={"X-Agent-Registry-Agent-ID"="ag-self"}`,
				"exec", "--json", "--model", "gpt-5.4", "--skip-git-repo-check", "-",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := d.buildArgs(cfg, tc.req); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("args = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildArgsWithThinking(t *testing.T) {
	t.Parallel()
	cfg := mapConfig(map[string]any{
		"model":    "gpt-5.4",
		"thinking": "high",
	})
	got := (&driver{}).buildArgs(cfg, adapter.ChatRequest{Prompt: "hello"})
	want := []string{"-c", `model_reasoning_effort="high"`, "exec", "--json", "--model", "gpt-5.4", "-"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %v, want %v", got, want)
	}
}

func mapConfig(raw map[string]any) adapter.Config {
	return adapter.Config{Raw: raw}
}
