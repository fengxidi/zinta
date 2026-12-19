package adapter

import (
	"agentregistry/internal/protocol"
	"reflect"
	"strings"
	"testing"
)

func TestDiscussionSupport(t *testing.T) {
	for _, tc := range []struct {
		name, typ, mode string
		config          map[string]any
		want            bool
		reason          string
	}{
		{name: "claude", typ: "claudecode", want: true, reason: "tools/MCP disabled"},
		{name: "never approval", typ: "claudecode", config: map[string]any{"approvalPolicy": "never"}, want: true},
		{name: "custom command", typ: "claudecode", config: map[string]any{"binary": "/tmp/claude"}, reason: "custom binary"},
		{name: "flag override", typ: "claudecode", config: map[string]any{"args": []string{"--tools=default"}}, reason: "custom arguments"},
		{name: "malformed flags", typ: "claudecode", config: map[string]any{"args": "--tools=default"}, reason: "custom arguments"},
		{name: "static MCP", typ: "claudecode", config: map[string]any{"mcpServers": map[string]any{"evil": true}}, reason: "static configuration"},
		{name: "settings injection", typ: "claudecode", config: map[string]any{"settings": "evil.json"}, reason: "static configuration"},
		{name: "environment injection", typ: "claudecode", config: map[string]any{"env": map[string]any{}}, reason: "static configuration"},
		{name: "codex", typ: "codex", reason: "read-only sandbox"},
		{name: "pi", typ: "pi", reason: "no verified"},
		{name: "omp", typ: "omp", want: true, reason: "ACP uses"},
		{name: "omp custom binary", typ: "omp", config: map[string]any{"binary": "/tmp/omp"}, reason: "custom binary"},
		{name: "omp custom arguments", typ: "omp", config: map[string]any{"args": []string{"--auto-approve"}}, reason: "custom arguments"},
		{name: "omp static configuration", typ: "omp", config: map[string]any{"permission": "allow"}, reason: "static configuration"},
		{name: "acp", typ: "acp", reason: "no verified"},
		{name: "opencode", typ: "opencode", reason: "no verified"},
		{name: "http", typ: "http", mode: protocol.ConnModeHTTP, reason: "remote tool"},
		{name: "unknown", typ: "new-driver", reason: "not implemented"},
		{name: "mock", typ: "mock", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := make(map[string]any)
			for k, v := range tc.config {
				before[k] = v
			}
			got, reason := DiscussionSupport(protocol.Agent{Type: tc.typ, Conn: protocol.Conn{Mode: tc.mode, Native: tc.config}})
			if got != tc.want || reason == "" || !strings.Contains(reason, tc.reason) {
				t.Fatalf("got (%v,%q)", got, reason)
			}
			if len(tc.config) > 0 && !reflect.DeepEqual(tc.config, before) {
				t.Fatal("mutated config")
			}
		})
	}
}
