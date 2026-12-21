package adapter_test

import (
	"errors"
	"testing"

	"zinta/internal/adapter"
	_ "zinta/internal/adapter/acp"
	_ "zinta/internal/adapter/codex"
	_ "zinta/internal/adapter/http"
	_ "zinta/internal/adapter/opencode"
	_ "zinta/internal/adapter/pi"
	"zinta/internal/protocol"
)

func TestUnsupportedDiscussionDriversFailBeforeIO(t *testing.T) {
	for _, name := range []string{"acp", "codex", "http", "opencode", "pi"} {
		t.Run(name, func(t *testing.T) {
			cfg := adapter.Config{Raw: map[string]any{"binary": "/must/not/run", "endpoint": "http://must-not-connect.invalid", "approvalPolicy": "never"}}
			drv, err := adapter.Open(name, cfg)
			if err != nil {
				t.Fatal(err)
			}
			seq, err := drv.ChatStream(t.Context(), cfg, adapter.ChatRequest{Discussion: true, Prompt: "discuss", MCP: &protocol.MCPBinding{URL: "http://must-not-connect.invalid"}})
			if !errors.Is(err, protocol.ErrAdapter) || seq != nil {
				t.Fatalf("unsupported driver escaped safety guard: seq nil=%v err=%v", seq == nil, err)
			}
			if drv.Capabilities().Discussion {
				t.Fatal("unsupported driver advertised safety")
			}
		})
	}
}
