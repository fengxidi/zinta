package hubmcp

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agentregistry/internal/auth"
	"agentregistry/internal/chatrunner"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

const (
	maxPromptBytes     = 1 << 20
	maxIdempotencyKey  = 128
	maxResultBytes     = 64 << 10
	defaultEventsLimit = 100
	maxEventsLimit     = 500
)

func (h *handlers) registerTurnTools(s *mcp.Server) {
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "start_chat",
		Description: "Delegate work to a registered agent without waiting for its reply. Returns turnId and sessionId immediately. Poll get_turn for completion, read progress with get_turn_events, or stop work with cancel_turn. Pass sessionId to continue a discussion after the previous turn finishes. Use a stable idempotencyKey when retrying a submission. Requires mcp:chat.",
	}, h.startChat)
	mcp.AddTool(s, &mcp.Tool{
		Name: "get_turn", Annotations: ro,
		Description: "Read your own turn's status and terminal result without waiting. queued/streaming means poll again later; done/error/canceled/timeout is terminal. Results are capped at 64 KiB; resultTruncated means use get_turn_events for the full output. Requires mcp:chat.",
	}, h.getTurn)
	mcp.AddTool(s, &mcp.Tool{
		Name: "get_turn_events", Annotations: ro,
		Description: "Read a snapshot of your own turn's persisted progress and output. Pass nextAfter as after to read subsequent events. hasMore indicates another currently available page; poll again while status is queued/streaming even when hasMore is false. Requires mcp:chat.",
	}, h.getTurnEvents)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "cancel_turn",
		Description: "Request cancellation of your own running or queued turn. Returns canceling; use get_turn to observe its terminal status. Completed turns cannot be canceled. Requires mcp:chat.",
	}, h.cancelTurn)
}

type startChatOut struct {
	TurnID    string `json:"turnId"`
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	Replayed  bool   `json:"replayed"`
}

// start is shared by synchronous and asynchronous conversations so both
// entry points enforce the same input, visibility, policy and rate limits.
func (h *handlers) start(ctx context.Context, in chatIn, tool string) (*chatrunner.Stream, bool, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, false, fmt.Errorf("unauthenticated")
	}
	if err := requireChat(ctx); err != nil {
		return nil, false, err
	}
	switch {
	case strings.TrimSpace(in.Prompt) == "":
		return nil, false, fmt.Errorf("prompt is required")
	case len(in.Prompt) > maxPromptBytes:
		return nil, false, fmt.Errorf("prompt exceeds 1 MB")
	case !utf8.ValidString(in.Prompt):
		return nil, false, fmt.Errorf("prompt is not valid UTF-8")
	case strings.ContainsRune(in.Prompt, 0):
		return nil, false, fmt.Errorf("prompt contains NUL bytes")
	}
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if len(in.IdempotencyKey) > maxIdempotencyKey {
		return nil, false, fmt.Errorf("idempotencyKey exceeds 128 bytes")
	}
	agent, err := h.visibleAgent(ctx, u, in.Agent)
	if err != nil {
		return nil, false, err
	}
	if agent.Status == protocol.StatusDisabled {
		return nil, false, fmt.Errorf("%w: agent is disabled", protocol.ErrOffline)
	}
	if h.allowTurn != nil && !h.allowTurn(u.ID) {
		return nil, false, fmt.Errorf("rate limit exceeded: too many turns, retry in a moment")
	}
	mcp, found := auth.MCPBindingFrom(ctx)
	var binding *protocol.MCPBinding
	if found && mcp.URL != "" {
		binding = &mcp
	}
	stream, replayed, err := h.chat.Start(ctx, chatrunner.Request{
		User: u, Agent: agent, Prompt: in.Prompt, SessionID: in.SessionID,
		IdempotencyKey: in.IdempotencyKey, MCP: binding,
	})
	if err != nil {
		return nil, false, err
	}
	h.auditTool(ctx, u.ID, agent.ID, tool, stream.TurnID)
	return stream, replayed, nil
}

func (h *handlers) startChat(ctx context.Context, _ *mcp.CallToolRequest, in chatIn) (*mcp.CallToolResult, startChatOut, error) {
	stream, replayed, err := h.start(ctx, in, "start_chat")
	if err != nil {
		return nil, startChatOut{}, err
	}
	out := startChatOut{TurnID: stream.TurnID, SessionID: stream.SessionID, Status: protocol.TurnQueued, Replayed: replayed}
	// Submission already succeeded. A failed status lookup must not hide the
	// identifiers the caller needs to reconnect to the submitted work.
	if turn, err := h.st.TurnByID(ctx, stream.TurnID); err == nil {
		out.Status = turn.Status
	}
	return nil, out, nil
}

type turnIn struct {
	TurnID string `json:"turnId" jsonschema:"required: turnId returned by chat or start_chat"`
}

type turnOut struct {
	TurnID          string `json:"turnId"`
	SessionID       string `json:"sessionId"`
	Status          string `json:"status"`
	Result          string `json:"result,omitempty"`
	ResultTruncated bool   `json:"resultTruncated,omitempty"`
	Error           string `json:"error,omitempty"`
}

// ownTurn intentionally requires conversation access, not registry-read
// access. A public agent does not make its callers' transcripts public.
func (h *handlers) ownTurn(ctx context.Context, id string) (protocol.Turn, protocol.Session, error) {
	if err := requireChat(ctx); err != nil {
		return protocol.Turn{}, protocol.Session{}, err
	}
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return protocol.Turn{}, protocol.Session{}, fmt.Errorf("unauthenticated")
	}
	if strings.TrimSpace(id) == "" {
		return protocol.Turn{}, protocol.Session{}, fmt.Errorf("turnId is required")
	}
	turn, err := h.st.TurnByID(ctx, id)
	if err != nil {
		return protocol.Turn{}, protocol.Session{}, err
	}
	session, err := h.st.SessionByID(ctx, turn.SessionID)
	if err != nil {
		return protocol.Turn{}, protocol.Session{}, err
	}
	if session.UserID != u.ID {
		return protocol.Turn{}, protocol.Session{}, protocol.ErrNotFound
	}
	return turn, session, nil
}

func (h *handlers) getTurn(ctx context.Context, _ *mcp.CallToolRequest, in turnIn) (*mcp.CallToolResult, turnOut, error) {
	turn, session, err := h.ownTurn(ctx, in.TurnID)
	if err != nil {
		return nil, turnOut{}, err
	}
	out := turnOut{TurnID: turn.ID, SessionID: turn.SessionID, Status: turn.Status, Error: turn.Error}
	switch turn.Status {
	case protocol.TurnDone, protocol.TurnError, protocol.TurnCanceled, protocol.TurnTimeout:
		out.Result, out.ResultTruncated, err = h.turnResult(ctx, turn.ID)
		if err != nil {
			return nil, turnOut{}, err
		}
	}
	h.auditTool(ctx, session.UserID, session.AgentID, "get_turn", turn.ID)
	return nil, out, nil
}

type eventsIn struct {
	TurnID string `json:"turnId" jsonschema:"required: turnId returned by chat or start_chat"`
	After  int    `json:"after,omitempty" jsonschema:"optional: return events after this sequence (default 0)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"optional: page size from 1 to 500 (default 100)"`
}

type eventsOut struct {
	TurnID    string           `json:"turnId"`
	SessionID string           `json:"sessionId"`
	Status    string           `json:"status"`
	Events    []protocol.Event `json:"events"`
	NextAfter int              `json:"nextAfter"`
	HasMore   bool             `json:"hasMore"`
}

func (h *handlers) getTurnEvents(ctx context.Context, _ *mcp.CallToolRequest, in eventsIn) (*mcp.CallToolResult, eventsOut, error) {
	// Read status BEFORE the events: a terminal snapshot must include the
	// final persisted events, even if the turn finishes during this request.
	turn, session, err := h.ownTurn(ctx, in.TurnID)
	if err != nil {
		return nil, eventsOut{}, err
	}
	if in.After < 0 {
		return nil, eventsOut{}, fmt.Errorf("after must be nonnegative")
	}
	if in.Limit < 0 || in.Limit > maxEventsLimit {
		return nil, eventsOut{}, fmt.Errorf("limit must be between 1 and 500")
	}
	if in.Limit == 0 {
		in.Limit = defaultEventsLimit
	}
	events, err := h.eventPage(ctx, turn.ID, in.After, in.Limit+1)
	if err != nil {
		return nil, eventsOut{}, err
	}
	out := eventsOut{
		TurnID: turn.ID, SessionID: turn.SessionID, Status: turn.Status,
		Events: []protocol.Event{}, NextAfter: in.After, HasMore: len(events) > in.Limit,
	}
	if out.HasMore {
		events = events[:in.Limit]
	}
	for _, ev := range events {
		out.Events = append(out.Events, ev.Event())
		out.NextAfter = ev.Seq
	}
	h.auditTool(ctx, session.UserID, session.AgentID, "get_turn_events", turn.ID)
	return nil, out, nil
}

func (h *handlers) cancelTurn(ctx context.Context, _ *mcp.CallToolRequest, in turnIn) (*mcp.CallToolResult, turnOut, error) {
	turn, session, err := h.ownTurn(ctx, in.TurnID)
	if err != nil {
		return nil, turnOut{}, err
	}
	if err := h.chat.Cancel(ctx, session.UserID, turn.ID); err != nil {
		return nil, turnOut{}, err
	}
	h.auditTool(ctx, session.UserID, session.AgentID, "cancel_turn", turn.ID)
	return nil, turnOut{TurnID: turn.ID, SessionID: turn.SessionID, Status: "canceling"}, nil
}

func (h *handlers) auditTool(ctx context.Context, userID, agentID, tool, turnID string) {
	if err := h.st.AppendAudit(ctx, protocol.AuditEntry{
		At: protocol.Now(), UserID: userID, Action: protocol.AuditMCPToolCall,
		Target: agentID, Meta: map[string]any{"tool": tool, "turnId": turnID},
	}); err != nil {
		h.log.Warn("mcp: audit write failed", "tool", tool, "turn", turnID, "err", err)
	}
}

// boundedText retains a UTF-8 prefix without growing in proportion to an
// agent's output. Full events remain available through get_turn_events.
type boundedText struct {
	text      strings.Builder
	truncated bool
}

func (b *boundedText) append(s string) {
	if b.truncated {
		return
	}
	remaining := maxResultBytes - b.text.Len()
	if len(s) > remaining {
		for remaining > 0 && !utf8.RuneStart(s[remaining]) {
			remaining--
		}
		s = s[:remaining]
		b.truncated = true
	}
	b.text.WriteString(s)
}

func (h *handlers) turnResult(ctx context.Context, id string) (string, bool, error) {
	var result, text boundedText
	for after := 0; ; {
		events, err := h.st.ListTurnEvents(ctx, id, after, store.MaxLimit)
		if err != nil {
			return "", false, err
		}
		for _, ev := range events {
			after = ev.Seq
			switch ev.Type {
			case string(protocol.EventResult):
				result.text.Reset()
				result.truncated = false
				result.append(ev.Text)
			case string(protocol.EventText):
				text.append(ev.Text)
			}
		}
		if len(events) < store.MaxLimit {
			break
		}
	}
	if result.text.Len() > 0 {
		return result.text.String(), result.truncated, nil
	}
	return text.text.String(), text.truncated, nil
}

// The stores cap individual reads at store.MaxLimit. Compose larger MCP
// pages explicitly, including the lookahead event needed for hasMore.
func (h *handlers) eventPage(ctx context.Context, id string, after, limit int) ([]protocol.TurnEvent, error) {
	var out []protocol.TurnEvent
	for len(out) < limit {
		size := min(limit-len(out), store.MaxLimit)
		page, err := h.st.ListTurnEvents(ctx, id, after, size)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < size {
			break
		}
		after = page[len(page)-1].Seq
	}
	return out, nil
}
