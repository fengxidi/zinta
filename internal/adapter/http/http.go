// Package http drives self-hosted HTTP agents (design §6.5), e.g. openclaw,
// through an OpenAI-compatible chat-completions endpoint. Exposed via
// conn.mode=http-direct: the hub calls it directly, no runner involved.
package http

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

func init() {
	adapter.Register("http", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

type driver struct{}

func (d *driver) Name() string { return "http" }

// Sessions stays false: endpoint session support cannot be probed reliably.
func (d *driver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: false}
}

func (d *driver) Validate(cfg adapter.Config) error {
	base := cfg.String("baseUrl", "")
	if base == "" {
		return errors.New("http: baseUrl is required")
	}
	if _, err := url.Parse(base); err != nil {
		return fmt.Errorf("http: invalid baseUrl: %w", err)
	}
	return nil
}

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	base, err := url.Parse(cfg.String("baseUrl", ""))
	if err != nil {
		return adapter.DetectInfo{}, err
	}
	health := base.JoinPath("/health")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, health.String(), nil)
	if err != nil {
		return adapter.DetectInfo{}, err
	}
	applyAuth(req, cfg)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("http: /health unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return adapter.DetectInfo{}, fmt.Errorf("http: /health returned %s", resp.Status)
	}
	return adapter.DetectInfo{Detail: "healthy endpoint at " + base.String()}, nil
}

// chatRequest mirrors the OpenAI chat-completions payload.
type chatRequest struct {
	Model    string        `json:"model,omitempty"`
	Messages []chatMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// sseChunk is the streamed completions delta.
type sseChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if req.Discussion {
		if err := adapter.ValidateDiscussion("http", cfg); err != nil {
			return nil, err
		}
		req.MCP = nil
		req.Approve = nil
	}
	base, err := url.Parse(cfg.String("baseUrl", ""))
	if err != nil {
		return nil, err
	}
	chatPath := cfg.String("chatPath", "/v1/chat/completions")
	endpoint := base.JoinPath(chatPath)

	payload := chatRequest{
		Model:    cfg.String("model", ""),
		Messages: []chatMessage{{Role: "user", Content: req.Prompt}},
		Stream:   true,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	applyAuth(httpReq, cfg)

	return func(yield func(adapter.Event) bool) {
		client := &http.Client{} // no global timeout: streams are long-lived
		resp, err := client.Do(httpReq)
		if err != nil {
			yield(adapter.Event{Type: protocol.EventError, Text: "http: request failed: " + err.Error()})
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			yield(adapter.Event{Type: protocol.EventError,
				Text: fmt.Sprintf("http: endpoint returned %s", resp.Status)})
			return
		}

		const maxStreamBytes = 64 << 20 // 64 MB safety limit
		var full strings.Builder
		sc := bufio.NewScanner(io.LimitReader(resp.Body, maxStreamBytes))
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				break
			}
			var chunk sseChunk
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				continue
			}
			if chunk.Error != nil && chunk.Error.Message != "" {
				yield(adapter.Event{Type: protocol.EventError, Text: chunk.Error.Message})
				return
			}
			for _, choice := range chunk.Choices {
				if choice.Delta.Content == "" {
					continue
				}
				full.WriteString(choice.Delta.Content)
				if !yield(adapter.Event{Type: protocol.EventText, Text: choice.Delta.Content}) {
					return
				}
			}
		}
		if err := sc.Err(); err != nil {
			if ctx.Err() != nil {
				return
			}
			yield(adapter.Event{Type: protocol.EventError, Text: "http: stream read: " + err.Error()})
			return
		}
		yield(adapter.Event{Type: protocol.EventResult, Text: full.String()})
	}, nil
}

func applyAuth(req *http.Request, cfg adapter.Config) {
	if key := cfg.String("apiKey", ""); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
}
