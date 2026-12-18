// Package acp drives any agent that speaks the Agent Client Protocol (ACP):
// JSON-RPC 2.0 messages, one per line, over the agent's stdin/stdout
// (design §6.7).
//
// ACP is the protocol editors such as Zed use to talk to coding agents, so a
// single adapter makes every ACP-compatible agent (gemini --experimental-acp,
// `opencode acp`, claude-code-acp, ...) registrable without a bespoke driver.
package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

// acpProtocolVersion is the ACP revision this client announces.
const acpProtocolVersion = 1

func init() {
	adapter.Register("acp", func(cfg adapter.Config) (adapter.Driver, error) {
		return &driver{}, nil
	})
}

type driver struct{}

// NewDriver exposes the ACP driver to wrappers such as the OpenCode adapter,
// which uses `opencode acp` for interactive permission prompts.
func NewDriver() adapter.Driver { return &driver{} }

func (d *driver) Name() string { return "acp" }

func (d *driver) Capabilities() adapter.Capabilities {
	return adapter.Capabilities{Streaming: true, Sessions: true}
}

func (d *driver) Validate(cfg adapter.Config) error {
	bin := strings.TrimSpace(cfg.String("binary", ""))
	if bin == "" {
		return errors.New("acp: binary is required, e.g. binary=opencode args=[acp]")
	}
	if strings.ContainsAny(bin, ";|&$`\n") {
		return errors.New("acp: binary must not contain shell metacharacters")
	}
	args := cfg.StringSlice("args")
	if len(args) > 32 {
		return errors.New("acp: at most 32 extra args")
	}
	for _, a := range args {
		if strings.ContainsAny(a, ";|&$`\n") {
			return fmt.Errorf("acp: arg %q contains shell metacharacters", a)
		}
	}
	if raw, ok := cfg.Raw["args"].([]any); ok {
		for _, item := range raw {
			if _, ok := item.(string); !ok {
				return errors.New("acp: args must be strings")
			}
		}
	}
	switch cfg.String("permission", "allow") {
	case "allow", "deny":
	default:
		return errors.New(`acp: permission must be "allow" or "deny"`)
	}
	if policy := cfg.String("approvalPolicy", ""); policy != "" {
		switch policy {
		case "ask", "never":
		default:
			return errors.New(`acp: approvalPolicy must be "ask" or "never" (ACP has no native AI reviewer)`)
		}
	}
	return nil
}

func (d *driver) Detect(ctx context.Context, cfg adapter.Config) (adapter.DetectInfo, error) {
	bin := strings.TrimSpace(cfg.String("binary", ""))
	if bin == "" {
		return adapter.DetectInfo{}, errors.New("acp: binary is required")
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("acp: %s not found on PATH", bin)
	}
	if _, err := adapter.Workdir("acp", cfg.String("workdir", "")); err != nil {
		return adapter.DetectInfo{}, err
	}
	return adapter.DetectInfo{Detail: "ACP agent at " + path}, nil
}

func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	bin := strings.TrimSpace(cfg.String("binary", ""))
	if bin == "" {
		return nil, errors.New("acp: binary is required")
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("acp: %s not found on PATH", bin)
	}
	workdir, err := adapter.Workdir("acp", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, path, cfg.StringSlice("args")...)
	cmd.Dir = workdir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Kill the whole process group so child tools die too.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("acp: stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("acp: stdout: %w", err)
	}
	stderr := &tailBuffer{max: 4000}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("acp: start: %w", err)
	}

	conn := newConn(ctx, stdin, stdout, cfg.String("permission", "allow"), cfg.String("approvalPolicy", ""), req.Approve)

	return func(yield func(adapter.Event) bool) {
		defer func() {
			conn.close()
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			_ = cmd.Wait()
		}()

		cwd := workdir
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		sessionID, err := conn.handshake(ctx, cwd, req.NativeSessionID, acpMCPServers(req.MCP))
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			yield(adapter.Event{Type: protocol.EventError, Text: "acp: " + withStderr(err, stderr)})
			return
		}
		conn.streamPrompt(ctx, sessionID, req.Prompt, stderr, yield)
	}, nil
}

// ---------------------------------------------------------------------------
// JSON-RPC over stdio

type wireMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *wireError      `json:"error,omitempty"`
}

type wireError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type conn struct {
	ctx context.Context

	in  *bufio.Reader
	out io.WriteCloser
	wmu sync.Mutex

	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[int64]chan wireMessage

	events chan adapter.Event
	done   chan struct{}

	closeOnce sync.Once
	errMu     sync.Mutex
	readErr   error

	permission string
	policy     string
	approve    func(context.Context, adapter.Approval) (protocol.ApprovalDecision, error)
}

func newConn(ctx context.Context, out io.WriteCloser, in io.Reader, permission, policy string, approve func(context.Context, adapter.Approval) (protocol.ApprovalDecision, error)) *conn {
	c := &conn{
		ctx:        ctx,
		in:         bufio.NewReaderSize(in, 64<<10),
		out:        out,
		pending:    make(map[int64]chan wireMessage),
		events:     make(chan adapter.Event, 256),
		done:       make(chan struct{}),
		permission: permission,
		policy:     policy,
		approve:    approve,
	}
	go c.readLoop()
	return c
}

func (c *conn) close() {
	c.closeOnce.Do(func() {
		_ = c.out.Close()
	})
}

func (c *conn) setErr(err error) {
	c.errMu.Lock()
	if c.readErr == nil {
		c.readErr = err
	}
	c.errMu.Unlock()
}

func (c *conn) err() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.readErr
}

func (c *conn) readLoop() {
	defer close(c.done)
	dec := json.NewDecoder(c.in)
	for {
		var m wireMessage
		if err := dec.Decode(&m); err != nil {
			if !errors.Is(err, io.EOF) {
				c.setErr(err)
			}
			return
		}
		c.dispatch(m)
	}
}

func (c *conn) dispatch(m wireMessage) {
	if m.Method != "" {
		if len(m.ID) > 0 && string(m.ID) != "null" {
			c.handleRequest(m)
			return
		}
		c.handleNotification(m)
		return
	}
	var id int64
	if err := json.Unmarshal(m.ID, &id); err != nil {
		return
	}
	c.mu.Lock()
	ch := c.pending[id]
	c.mu.Unlock()
	if ch != nil {
		select {
		case ch <- m:
		default:
		}
	}
}

func (c *conn) handleRequest(m wireMessage) {
	switch m.Method {
	case "session/request_permission":
		// Do not block the JSON-RPC read loop while the user is deciding: the
		// agent may still emit updates or the turn may be cancelled.
		go c.respondPermission(m)
	default:
		// We advertise no fs/terminal capabilities, so anything else is a
		// protocol extension we do not implement; answer politely.
		c.reply(m.ID, nil, &wireError{Code: -32601, Message: "method not supported by agent-registry: " + m.Method})
	}
}

func (c *conn) respondPermission(m wireMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ToolCallID string         `json:"toolCallId"`
			Title      string         `json:"title"`
			Kind       string         `json:"kind"`
			RawInput   map[string]any `json:"rawInput"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
			Name     string `json:"name"`
		} `json:"options"`
	}
	_ = json.Unmarshal(m.Params, &p)

	options := make([]protocol.ApprovalOption, 0, len(p.Options))
	for _, opt := range p.Options {
		options = append(options, protocol.ApprovalOption{
			ID: opt.OptionID, Label: opt.Name, Kind: opt.Kind,
		})
	}

	decision := c.autoPermissionDecision()
	if decision == "" {
		cmd := ""
		if raw, ok := p.ToolCall.RawInput["command"]; ok {
			if encoded, err := json.Marshal(raw); err == nil {
				cmd = adapter.JSONText(encoded)
			}
		}
		approval := protocol.Approval{
			ID:       protocol.NewID("ap"),
			Kind:     approvalKind(p.ToolCall.Kind),
			Title:    p.ToolCall.Title,
			Command:  cmd,
			ToolName: p.ToolCall.Title,
			Reason:   "ACP agent requested permission for a tool call",
			Options:  options,
		}
		if c.approve == nil {
			decision = protocol.ApprovalDecline
		} else if got, err := c.approve(c.ctx, approval); err != nil {
			decision = protocol.ApprovalCancel
		} else {
			decision = got
		}
	}

	result := map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	if decision != protocol.ApprovalCancel {
		want := "allow"
		if decision == protocol.ApprovalDecline {
			want = "reject"
		}
		if optionID := choosePermOption(p.Options, want, decision == protocol.ApprovalAcceptForSession); optionID != "" {
			result = map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": optionID}}
		}
	}
	c.reply(m.ID, result, nil)
}

// autoPermissionDecision returns a non-empty decision for policy-driven
// approval. "ask" deliberately returns empty so the request can be routed to
// the hub; "never" auto-allows. ACP has no standardized AI reviewer, so the
// unsupported "ai" policy is rejected by Validate.
func (c *conn) autoPermissionDecision() protocol.ApprovalDecision {
	policy := c.policy
	if policy == "" {
		if c.permission == "deny" {
			return protocol.ApprovalDecline
		}
		return protocol.ApprovalAccept
	}
	switch policy {
	case "never":
		return protocol.ApprovalAccept
	default: // ask
		return ""
	}
}

func approvalKind(acpKind string) string {
	switch {
	case strings.Contains(acpKind, "edit"):
		return "file_change"
	case strings.Contains(acpKind, "execute"), strings.Contains(acpKind, "command"):
		return "command"
	case strings.Contains(acpKind, "tool"):
		return "tool"
	default:
		if acpKind == "" {
			return "permission"
		}
		return "tool"
	}
}

func choosePermOption(options []struct {
	OptionID string `json:"optionId"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
}, want string, session bool) string {
	wanted := []string{want + "_once", want + "_always"}
	if session {
		wanted = []string{want + "_always", want + "_once"}
	}
	for _, prefix := range wanted {
		for _, opt := range options {
			if opt.Kind == prefix {
				return opt.OptionID
			}
		}
	}
	for _, opt := range options {
		if strings.HasPrefix(opt.Kind, want) {
			return opt.OptionID
		}
	}
	return ""
}

func (c *conn) handleNotification(m wireMessage) {
	if m.Method != "session/update" {
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			SessionUpdate string          `json:"sessionUpdate"`
			Content       json.RawMessage `json:"content"`
			RawInput      json.RawMessage `json:"rawInput"`
			RawOutput     json.RawMessage `json:"rawOutput"`
			Title         string          `json:"title"`
			Kind          string          `json:"kind"`
			ToolCallID    string          `json:"toolCallId"`
			Status        string          `json:"status"`
		} `json:"update"`
	}
	if err := json.Unmarshal(m.Params, &p); err != nil {
		return
	}
	switch p.Update.SessionUpdate {
	case "agent_message_chunk":
		if text := adapter.JSONText(p.Update.Content); text != "" {
			c.push(adapter.Event{Type: protocol.EventText, Text: text})
		}
	case "agent_thought_chunk":
		if text := adapter.JSONText(p.Update.Content); text != "" {
			c.push(adapter.Event{Type: protocol.EventThinking, Text: text})
		}
	case "tool_call":
		name := p.Update.Title
		if name == "" {
			name = p.Update.Kind
		}
		if name != "" {
			c.push(adapter.Event{
				Type:       protocol.EventToolCall,
				ToolCallID: p.Update.ToolCallID,
				ToolName:   adapter.Truncate(name, 200),
				Text:       adapter.Truncate(adapter.JSONText(p.Update.RawInput), adapter.MaxToolInputBytes),
				ToolStatus: acpToolStatus(p.Update.Status),
			})
		}
	case "tool_call_update":
		output := p.Update.RawOutput
		if len(output) == 0 || string(output) == "null" {
			output = p.Update.Content
		}
		name := p.Update.Title
		if name == "" {
			name = p.Update.Kind
		}
		c.push(adapter.Event{
			Type:       protocol.EventToolResult,
			ToolCallID: p.Update.ToolCallID,
			ToolName:   adapter.Truncate(name, 200),
			Text:       adapter.Truncate(adapter.JSONText(output), adapter.MaxToolOutputBytes),
			ToolStatus: acpToolStatus(p.Update.Status),
		})
	}
}

func acpToolStatus(status string) string {
	switch strings.ToLower(status) {
	case "completed", "complete", "success", "succeeded":
		return "completed"
	case "failed", "error", "declined", "cancelled", "canceled":
		return "failed"
	default:
		return "running"
	}
}

func (c *conn) push(ev adapter.Event) {
	select {
	case c.events <- ev:
	case <-c.done:
	}
}

func (c *conn) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.out.Write(append(b, '\n'))
	return err
}

func (c *conn) reply(id json.RawMessage, result any, rerr *wireError) {
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if rerr != nil {
		msg["error"] = rerr
	} else {
		msg["result"] = result
	}
	_ = c.write(msg)
}

func (c *conn) begin(method string, params any) (int64, chan wireMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan wireMessage, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.forget(id)
		return 0, nil, err
	}
	return id, ch, nil
}

func (c *conn) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *conn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id, ch, err := c.begin(method, params)
	if err != nil {
		return nil, err
	}
	defer c.forget(id)
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		if err := c.err(); err != nil {
			return nil, err
		}
		return nil, errors.New("connection closed")
	}
}

func acpMCPServers(binding *protocol.MCPBinding) []any {
	if binding == nil || binding.URL == "" {
		return []any{}
	}
	server := map[string]any{
		"type": "http",
		"name": adapter.MCPRegistryServerName,
		"url":  binding.URL,
	}
	headers := []any{}
	if binding.Token != "" {
		headers = append(headers, map[string]any{"name": "Authorization", "value": "Bearer " + binding.Token})
	}
	if binding.AgentID != "" {
		headers = append(headers, map[string]any{"name": protocol.MCPAgentIDHeader, "value": binding.AgentID})
	}
	if len(headers) > 0 {
		server["headers"] = headers
	}
	return []any{server}
}

func (c *conn) handshake(ctx context.Context, cwd, nativeSessionID string, mcpServers []any) (string, error) {
	_, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": acpProtocolVersion,
		"clientCapabilities": map[string]any{
			"fs":       map[string]any{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		},
		"clientInfo": map[string]any{"name": "agent-registry", "version": protocol.Version},
	})
	if err != nil {
		return "", err
	}
	if nativeSessionID != "" {
		// loadSession is optional; fall back to a fresh session when the
		// agent cannot resume (the hub then records the new id).
		if _, err := c.call(ctx, "session/load", map[string]any{
			"sessionId":  nativeSessionID,
			"cwd":        cwd,
			"mcpServers": mcpServers,
		}); err == nil {
			return nativeSessionID, nil
		}
	}
	res, err := c.call(ctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": mcpServers})
	if err != nil {
		return "", err
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return "", fmt.Errorf("session/new: %w", err)
	}
	if out.SessionID == "" {
		return "", errors.New("session/new returned an empty sessionId")
	}
	return out.SessionID, nil
}

func (c *conn) streamPrompt(ctx context.Context, sessionID, prompt string, stderr *tailBuffer, yield func(adapter.Event) bool) {
	emit := func(ev adapter.Event) bool {
		if ev.SessionID == "" {
			ev.SessionID = sessionID
		}
		return yield(ev)
	}
	id, ch, err := c.begin("session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []any{map[string]any{"type": "text", "text": prompt}},
	})
	if err != nil {
		emit(adapter.Event{Type: protocol.EventError, Text: "acp: " + err.Error()})
		return
	}
	defer c.forget(id)

	var full strings.Builder
	drain := func() bool {
		for {
			select {
			case ev := <-c.events:
				if ev.Type == protocol.EventText {
					full.WriteString(ev.Text)
				}
				if !emit(ev) {
					return false
				}
			default:
				return true
			}
		}
	}

	for {
		select {
		case ev := <-c.events:
			if ev.Type == protocol.EventText {
				full.WriteString(ev.Text)
			}
			if !emit(ev) {
				return
			}
		case m := <-ch:
			if m.Error != nil {
				emit(adapter.Event{Type: protocol.EventError, Text: "acp: session/prompt: " + m.Error.Message})
				return
			}
			if !drain() {
				return
			}
			emit(adapter.Event{Type: protocol.EventResult, Text: full.String()})
			return
		case <-ctx.Done():
			// Cooperative cancel, then the deferred kill tears the process
			// down if the agent ignores it.
			_ = c.write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/cancel",
				"params":  map[string]any{"sessionId": sessionID},
			})
			return
		case <-c.done:
			if err := c.err(); err != nil && ctx.Err() == nil {
				emit(adapter.Event{Type: protocol.EventError, Text: "acp: " + withStderr(err, stderr)})
			}
			return
		}
	}
}

// tailBuffer keeps the last max bytes of a process's stderr.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = b.buf[len(b.buf)-b.max:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.buf))
}

func withStderr(err error, stderr *tailBuffer) string {
	msg := err.Error()
	if tail := stderr.String(); tail != "" {
		msg += ": " + tail
	}
	return adapter.Truncate(msg, 2000)
}
