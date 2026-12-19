// Package mock is the built-in reference driver (design §6.8): it echoes the
// prompt in delayed chunks and invents native session ids. It powers the e2e
// suite, the out-of-the-box demo and serves as the template for new adapters.
package mock

import (
	"context"
	"fmt"
	"iter"
	"strings"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func init() {
	adapter.Register("mock", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

type driver struct{}

func (d *driver) Name() string { return "mock" }

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	return adapter.DetectInfo{Version: "mock-1.0", Detail: "built-in echo driver"}, nil
}

func (d *driver) Validate(cfg adapter.Config) error { return nil }

func (d *driver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true, Discussion: true}
}

// ChatStream echoes the prompt back in chunks separated by a small delay
// (configurable via cfg.delayMs), then terminates with a result event that
// carries a native session id.
func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if req.Discussion {
		if err := adapter.ValidateDiscussion("mock", cfg); err != nil {
			return nil, err
		}
		req.MCP = nil
		req.Approve = nil
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, fmt.Errorf("%w: empty prompt", protocol.ErrBadRequest)
	}
	delay := time.Duration(cfg.Int("delayMs", 15)) * time.Millisecond
	reply := "echo: " + req.Prompt
	if req.NativeSessionID != "" {
		reply = fmt.Sprintf("echo(resumed %s): %s", req.NativeSessionID, req.Prompt)
	}
	sessionID := req.NativeSessionID
	if sessionID == "" {
		sessionID = protocol.NewID("mocksess")
	}

	return func(yield func(adapter.Event) bool) {
		for _, chunk := range chunks(reply, 24) {
			if ctx.Err() != nil {
				return
			}
			if delay > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
			}
			if !yield(adapter.Event{Type: protocol.EventText, Text: chunk}) {
				return
			}
		}
		yield(adapter.Event{Type: protocol.EventResult, Text: reply, SessionID: sessionID})
	}, nil
}

// chunks splits s into pieces of at most n runes, preserving rune boundaries.
func chunks(s string, n int) []string {
	runes := []rune(s)
	var out []string
	for len(runes) > 0 {
		k := n
		if k > len(runes) {
			k = len(runes)
		}
		out = append(out, string(runes[:k]))
		runes = runes[k:]
	}
	return out
}
