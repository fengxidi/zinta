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
	"agentregistry/internal/adapter/nativehistory"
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

// Models performs the ACP initialize/session-new handshake and returns the
// runtime's advertised model config options. It is used only by the explicit
// model discovery action, not by health checks.
func (d *driver) Models(ctx context.Context, cfg adapter.Config) ([]adapter.ModelOption, error) {
	if err := d.Validate(cfg); err != nil {
		return nil, err
	}
	bin := strings.TrimSpace(cfg.String("binary", ""))
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("acp: %s not found on PATH", bin)
	}
	workdir, err := adapter.Workdir("acp", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cctx, path, cfg.StringSlice("args")...)
	cmd.Dir = workdir
	if env := cfg.StringMap("env"); len(env) > 0 {
		cmd.Env = os.Environ()
		for key, value := range env {
			cmd.Env = adapter.EnvWithValue(cmd.Env, key, value)
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
	}()

	conn := newConn(cctx, stdin, stdout, cfg.String("permission", "allow"), cfg.String("approvalPolicy", ""), nil, false)
	defer conn.close()
	conn.discard.Store(true)
	if _, err := conn.call(cctx, "initialize", acpInitializeParams(false)); err != nil {
		return nil, fmt.Errorf("acp: initialize: %s", withStderr(err, stderr))
	}
	cwd := workdir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	res, err := conn.call(cctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	if err != nil {
		return nil, fmt.Errorf("acp: session/new: %s", withStderr(err, stderr))
	}
	var init sessionInitResult
	if err := json.Unmarshal(res, &init); err != nil {
		return nil, fmt.Errorf("acp: decode session/new: %w", err)
	}
	for _, option := range init.ConfigOptions {
		if option.ID != "model" && option.Category != "model" {
			continue
		}
		models := make([]adapter.ModelOption, 0, len(option.Options))
		for _, item := range option.Options {
			value := strings.TrimSpace(item.Value)
			if value == "" {
				continue
			}
			provider, _, _ := strings.Cut(value, "/")
			label := strings.TrimSpace(item.Name)
			if label == "" {
				label = value
			}
			models = append(models, adapter.ModelOption{Value: value, Label: label, Provider: provider})
		}
		return models, nil
	}
	return []adapter.ModelOption{}, nil
}

// Sessions lists the native conversations exposed by ACP's optional
// session/list extension, scoped to the configured working directory.
func (d *driver) Sessions(ctx context.Context, cfg adapter.Config) ([]adapter.SessionInfo, error) {
	if err := d.Validate(cfg); err != nil {
		return nil, err
	}
	bin := strings.TrimSpace(cfg.String("binary", ""))
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("acp: %s not found on PATH", bin)
	}
	workdir, err := adapter.Workdir("acp", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, cfg.StringSlice("args")...)
	cmd.Dir = workdir
	if env := cfg.StringMap("env"); len(env) > 0 {
		cmd.Env = os.Environ()
		for key, value := range env {
			cmd.Env = adapter.EnvWithValue(cmd.Env, key, value)
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
	}()
	conn := newConn(cctx, stdin, stdout, "deny", "ask", nil, false)
	defer conn.close()
	conn.discard.Store(true)
	if _, err := conn.call(cctx, "initialize", acpInitializeParams(false)); err != nil {
		return nil, fmt.Errorf("acp: initialize: %s", withStderr(err, stderr))
	}
	cwd := workdir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	raw, err := conn.call(cctx, "session/list", map[string]any{"cwd": cwd})
	if err != nil {
		return nil, fmt.Errorf("acp: session/list: %s", withStderr(err, stderr))
	}
	var result struct {
		Sessions []struct {
			SessionID string `json:"sessionId"`
			Title     string `json:"title"`
			Cwd       string `json:"cwd"`
			UpdatedAt string `json:"updatedAt"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("acp: session/list result: %w", err)
	}
	out := make([]adapter.SessionInfo, 0, len(result.Sessions))
	for _, item := range result.Sessions {
		if item.SessionID == "" {
			continue
		}
		updated, _ := time.Parse(time.RFC3339Nano, item.UpdatedAt)
		out = append(out, adapter.SessionInfo{ID: item.SessionID, Title: item.Title, Cwd: item.Cwd, UpdatedAt: updated})
	}
	return out, nil
}

// SessionHistory asks the runtime to replay one native conversation using
// ACP's session/load extension and returns its update frames as protocol
// events. The caller groups chunks by MessageID.
func (d *driver) SessionHistory(ctx context.Context, cfg adapter.Config, sessionID string) ([]protocol.Event, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("acp: session id is required")
	}
	if err := d.Validate(cfg); err != nil {
		return nil, err
	}
	bin := strings.TrimSpace(cfg.String("binary", ""))
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("acp: %s not found on PATH", bin)
	}
	workdir, err := adapter.Workdir("acp", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, cfg.StringSlice("args")...)
	cmd.Dir = workdir
	if env := cfg.StringMap("env"); len(env) > 0 {
		cmd.Env = os.Environ()
		for key, value := range env {
			cmd.Env = adapter.EnvWithValue(cmd.Env, key, value)
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
	}()
	conn := newConn(cctx, stdin, stdout, "deny", "ask", nil, false)
	defer conn.close()
	conn.discard.Store(true)
	if _, err := conn.call(cctx, "initialize", acpInitializeParams(false)); err != nil {
		return nil, fmt.Errorf("acp: initialize: %s", withStderr(err, stderr))
	}
	conn.discard.Store(false)
	cwd := workdir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	// A long conversation can replay thousands of chunks. Drain the event
	// channel concurrently so the JSON-RPC read loop cannot block on its
	// bounded buffer before session/load returns.
	historyDone := make(chan struct{})
	historyCh := make(chan []protocol.Event, 1)
	go func() {
		out := make([]protocol.Event, 0, 128)
		for {
			select {
			case ev := <-conn.events:
				out = append(out, ev)
			case <-historyDone:
				for {
					select {
					case ev := <-conn.events:
						out = append(out, ev)
					default:
						historyCh <- out
						return
					}
				}
			}
		}
	}()
	_, loadErr := conn.call(cctx, "session/load", map[string]any{
		"sessionId": sessionID, "cwd": cwd, "mcpServers": []any{},
	})
	close(historyDone)
	out := <-historyCh
	if loadErr != nil {
		return nil, fmt.Errorf("acp: session/load: %s", withStderr(loadErr, stderr))
	}
	for i := range out {
		if out[i].SessionID == "" {
			out[i].SessionID = sessionID
		}
	}
	return out, nil
}

func (d *driver) ChatStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	if req.Discussion {
		if err := adapter.ValidateDiscussion("acp", cfg); err != nil {
			return nil, err
		}
		req.MCP = nil
		req.Approve = nil
	}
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
	if env := cfg.StringMap("env"); len(env) > 0 {
		cmd.Env = os.Environ()
		for key, value := range env {
			cmd.Env = adapter.EnvWithValue(cmd.Env, key, value)
		}
	}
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

	elicitation, _ := cfg.Raw["elicitation"].(bool)
	conn := newConn(ctx, stdin, stdout, cfg.String("permission", "allow"), cfg.String("approvalPolicy", ""), req.Approve, elicitation)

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
		sessionID, err := conn.handshake(
			ctx,
			cwd,
			req.NativeSessionID,
			acpMCPServers(req.MCP),
			cfg.String("model", ""),
			cfg.String("thinking", ""),
		)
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

type configOptionValue struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

type configOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Category     string              `json:"category"`
	Type         string              `json:"type"`
	CurrentValue string              `json:"currentValue"`
	Options      []configOptionValue `json:"options"`
}

type sessionInitResult struct {
	SessionID     string         `json:"sessionId"`
	ConfigOptions []configOption `json:"configOptions"`
}

type conn struct {
	ctx context.Context

	in  *bufio.Reader
	out io.WriteCloser
	wmu sync.Mutex

	nextID  atomic.Int64
	discard atomic.Bool
	mu      sync.Mutex
	pending map[int64]chan wireMessage

	events chan adapter.Event
	done   chan struct{}

	closeOnce sync.Once
	errMu     sync.Mutex
	readErr   error

	permission  string
	policy      string
	approve     func(context.Context, adapter.Approval) (protocol.ApprovalDecision, error)
	elicitation bool
}

func newConn(ctx context.Context, out io.WriteCloser, in io.Reader, permission, policy string, approve func(context.Context, adapter.Approval) (protocol.ApprovalDecision, error), elicitation bool) *conn {
	c := &conn{
		ctx:         ctx,
		in:          bufio.NewReaderSize(in, 64<<10),
		out:         out,
		pending:     make(map[int64]chan wireMessage),
		events:      make(chan adapter.Event, 256),
		done:        make(chan struct{}),
		permission:  permission,
		policy:      policy,
		approve:     approve,
		elicitation: elicitation,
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
	case "elicitation/create":
		// OMP (and a few other ACP agents) use form elicitation for tool
		// approval. Route approval-shaped forms through the same human
		// decision path as session/request_permission.
		go c.respondElicitation(m)
	default:
		// We advertise no fs/terminal capabilities, so anything else is a
		// protocol extension we do not implement; answer politely.
		c.reply(m.ID, nil, &wireError{Code: -32601, Message: "method not supported by agent-registry: " + m.Method})
	}
}

func (c *conn) respondElicitation(m wireMessage) {
	var p struct {
		SessionID       string `json:"sessionId"`
		Message         string `json:"message"`
		RequestedSchema struct {
			Properties map[string]struct {
				Enum  []string `json:"enum"`
				OneOf []struct {
					Const string `json:"const"`
					Title string `json:"title"`
				} `json:"oneOf"`
			} `json:"properties"`
		} `json:"requestedSchema"`
	}
	_ = json.Unmarshal(m.Params, &p)
	choices := make([]string, 0)
	for _, property := range p.RequestedSchema.Properties {
		for _, item := range property.OneOf {
			if item.Const != "" {
				choices = append(choices, item.Const)
			} else if item.Title != "" {
				choices = append(choices, item.Title)
			}
		}
		if len(choices) == 0 {
			choices = append(choices, property.Enum...)
		}
		if len(choices) > 0 {
			break
		}
	}
	if !isApprovalChoices(choices) {
		c.reply(m.ID, map[string]any{"action": "cancel"}, nil)
		return
	}

	options := make([]protocol.ApprovalOption, 0, len(choices))
	for _, label := range choices {
		options = append(options, protocol.ApprovalOption{ID: label, Label: label, Kind: approvalOptionKind(label)})
	}
	decision := c.autoPermissionDecision()
	if decision == "" {
		title := strings.TrimSpace(strings.Split(p.Message, "\n")[0])
		if title == "" {
			title = "Agent 请求修改文件"
		}
		approval := protocol.Approval{
			ID:       protocol.NewID("ap"),
			Kind:     "tool",
			Title:    title,
			ToolName: toolNameFromApprovalPrompt(p.Message),
			Reason:   p.Message,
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
	if decision == protocol.ApprovalCancel {
		c.reply(m.ID, map[string]any{"action": "cancel"}, nil)
		return
	}
	choice := chooseElicitationChoice(choices, decision)
	if choice == "" {
		c.reply(m.ID, map[string]any{"action": "decline"}, nil)
		return
	}
	c.reply(m.ID, map[string]any{"action": "accept", "content": map[string]any{"value": choice}}, nil)
}

func isApprovalChoices(choices []string) bool {
	for _, choice := range choices {
		lower := strings.ToLower(choice)
		if strings.Contains(lower, "approve") || strings.Contains(lower, "allow") || strings.Contains(lower, "deny") || strings.Contains(lower, "reject") || strings.Contains(choice, "允许") || strings.Contains(choice, "拒绝") {
			return true
		}
	}
	return false
}

func approvalOptionKind(label string) string {
	lower := strings.ToLower(label)
	switch {
	case strings.Contains(lower, "deny") || strings.Contains(lower, "reject") || strings.Contains(label, "拒绝"):
		return "reject_once"
	case strings.Contains(lower, "session") || strings.Contains(lower, "always") || strings.Contains(label, "始终"):
		return "allow_always"
	default:
		return "allow_once"
	}
}

func toolNameFromApprovalPrompt(prompt string) string {
	lower := strings.ToLower(prompt)
	for _, name := range []string{"edit", "write", "bash", "read", "search", "apply_patch"} {
		if strings.Contains(lower, name) {
			return name
		}
	}
	return ""
}

func chooseElicitationChoice(choices []string, decision protocol.ApprovalDecision) string {
	find := func(require, exclude []string) string {
		for _, choice := range choices {
			lower := strings.ToLower(choice)
			ok := true
			for _, word := range require {
				if !strings.Contains(lower, word) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			for _, word := range exclude {
				if strings.Contains(lower, word) {
					ok = false
					break
				}
			}
			if ok {
				return choice
			}
		}
		return ""
	}
	switch decision {
	case protocol.ApprovalAcceptForSession:
		if choice := find([]string{"session"}, nil); choice != "" {
			return choice
		}
		if choice := find([]string{"always"}, nil); choice != "" {
			return choice
		}
		return chooseElicitationChoice(choices, protocol.ApprovalAccept)
	case protocol.ApprovalAccept:
		if choice := find([]string{"once"}, nil); choice != "" {
			return choice
		}
		if choice := find([]string{"approve"}, []string{"session", "always"}); choice != "" {
			return choice
		}
		if choice := find([]string{"allow"}, []string{"session", "always"}); choice != "" {
			return choice
		}
		return find(nil, []string{"deny", "reject", "session", "always"})
	default:
		if choice := find([]string{"deny"}, nil); choice != "" {
			return choice
		}
		if choice := find([]string{"reject"}, nil); choice != "" {
			return choice
		}
		return find([]string{"拒绝"}, nil)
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
			if normalizedPermissionToken(opt.Kind) == prefix || normalizedPermissionToken(opt.OptionID) == prefix {
				return opt.OptionID
			}
		}
	}
	for _, opt := range options {
		kind := normalizedPermissionToken(opt.Kind)
		id := normalizedPermissionToken(opt.OptionID)
		name := strings.ToLower(opt.Name)
		if strings.HasPrefix(kind, want) || strings.HasPrefix(id, want) || strings.Contains(name, want) {
			return opt.OptionID
		}
	}
	return ""
}

func normalizedPermissionToken(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "-", "_")
	value = strings.ReplaceAll(value, " ", "_")
	return value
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
			MessageID     string          `json:"messageId"`
		} `json:"update"`
	}
	if err := json.Unmarshal(m.Params, &p); err != nil {
		return
	}
	switch p.Update.SessionUpdate {
	case "user_message_chunk":
		if text := acpContentText(p.Update.Content); text != "" {
			c.push(adapter.Event{Type: protocol.EventUserMessage, Text: text, MessageID: p.Update.MessageID})
		}
	case "agent_message_chunk":
		if text := acpContentText(p.Update.Content); text != "" {
			c.push(adapter.Event{Type: protocol.EventText, Text: text, MessageID: p.Update.MessageID})
		}
	case "agent_thought_chunk":
		if text := acpContentText(p.Update.Content); text != "" {
			c.push(adapter.Event{Type: protocol.EventThinking, Text: text, MessageID: p.Update.MessageID})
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
				MessageID:  p.Update.MessageID,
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
		text := acpContentText(output)
		if text == "" {
			text = adapter.JSONText(output)
		}
		c.push(adapter.Event{
			Type:       protocol.EventToolResult,
			ToolCallID: p.Update.ToolCallID,
			ToolName:   adapter.Truncate(name, 200),
			Text:       adapter.Truncate(text, adapter.MaxToolOutputBytes),
			ToolStatus: acpToolStatus(p.Update.Status),
			MessageID:  p.Update.MessageID,
		})
	}
}

func acpContentText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	if text := nativehistory.MarkdownFromContent(value); text != "" {
		return text
	}
	return ""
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
	// Session initialization/loading can replay historical update frames.
	// They are not part of the next prompt and must not leak into its result.
	if c.discard.Load() {
		return
	}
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

func (c *conn) handshake(ctx context.Context, cwd, nativeSessionID string, mcpServers []any, requestedModel, requestedThinking string) (string, error) {
	// ACP agents may replay conversation history while session/load is in
	// flight. Drop all notifications until handshake completes so those old
	// messages are not emitted as events of the new Turn.
	c.discard.Store(true)
	defer c.discard.Store(false)

	_, err := c.call(ctx, "initialize", acpInitializeParams(c.elicitation))
	if err != nil {
		return "", err
	}
	if nativeSessionID != "" {
		// loadSession is optional; fall back to a fresh session when the
		// agent cannot resume (the hub then records the new id).
		if res, err := c.call(ctx, "session/load", map[string]any{
			"sessionId":  nativeSessionID,
			"cwd":        cwd,
			"mcpServers": mcpServers,
		}); err == nil {
			var loaded sessionInitResult
			_ = json.Unmarshal(res, &loaded)
			if err := c.selectModel(ctx, nativeSessionID, requestedModel, loaded.ConfigOptions); err != nil {
				return "", err
			}
			if err := c.selectThinking(ctx, nativeSessionID, requestedThinking, loaded.ConfigOptions); err != nil {
				return "", err
			}
			return nativeSessionID, nil
		}
	}
	res, err := c.call(ctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": mcpServers})
	if err != nil {
		return "", err
	}
	var out sessionInitResult
	if err := json.Unmarshal(res, &out); err != nil {
		return "", fmt.Errorf("session/new: %w", err)
	}
	if out.SessionID == "" {
		return "", errors.New("session/new returned an empty sessionId")
	}
	if err := c.selectModel(ctx, out.SessionID, requestedModel, out.ConfigOptions); err != nil {
		return "", err
	}
	if err := c.selectThinking(ctx, out.SessionID, requestedThinking, out.ConfigOptions); err != nil {
		return "", err
	}
	return out.SessionID, nil
}

func acpInitializeParams(elicitation bool) map[string]any {
	params := map[string]any{
		"protocolVersion": acpProtocolVersion,
		"clientCapabilities": map[string]any{
			"fs":       map[string]any{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		},
		"clientInfo": map[string]any{"name": "agent-registry", "version": protocol.Version},
	}
	if elicitation {
		// OMP uses form elicitation for non-bash tool approvals. Approval-shaped
		// forms are mapped back to the same human dialog.
		params["clientCapabilities"].(map[string]any)["elicitation"] = map[string]any{"form": map[string]any{}}
	}
	return params
}

func (c *conn) selectModel(ctx context.Context, sessionID, requested string, options []configOption) error {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return nil
	}
	var model *configOption
	for i := range options {
		if options[i].ID == "model" || options[i].Category == "model" {
			model = &options[i]
			break
		}
	}
	// Some ACP agents configure their model through CLI flags instead of an ACP
	// session config option. Preserve that existing behavior.
	if model == nil {
		return nil
	}
	value, ok := resolveConfigOptionValue(requested, *model)
	if !ok {
		available := make([]string, 0, len(model.Options))
		for _, option := range model.Options {
			available = append(available, option.Value)
		}
		return fmt.Errorf("acp: model %q is not available (available: %s)", requested, strings.Join(available, ", "))
	}
	if value == model.CurrentValue {
		return nil
	}
	if _, err := c.call(ctx, "session/set_config_option", map[string]any{
		"sessionId": sessionID,
		"configId":  model.ID,
		"value":     value,
	}); err != nil {
		return fmt.Errorf("acp: select model %q: %w", value, err)
	}
	return nil
}

func (c *conn) selectThinking(ctx context.Context, sessionID, requested string, options []configOption) error {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return nil
	}
	var thinking *configOption
	for i := range options {
		if options[i].ID == "effort" || options[i].ID == "reasoning_effort" || options[i].Category == "thought_level" {
			thinking = &options[i]
			break
		}
	}
	if thinking == nil {
		return nil
	}
	value, ok := resolveConfigOptionValue(requested, *thinking)
	if !ok {
		available := make([]string, 0, len(thinking.Options))
		for _, option := range thinking.Options {
			available = append(available, option.Value)
		}
		return fmt.Errorf("acp: thinking %q is not available (available: %s)", requested, strings.Join(available, ", "))
	}
	if value == thinking.CurrentValue {
		return nil
	}
	if _, err := c.call(ctx, "session/set_config_option", map[string]any{
		"sessionId": sessionID,
		"configId":  thinking.ID,
		"value":     value,
	}); err != nil {
		return fmt.Errorf("acp: select thinking %q: %w", value, err)
	}
	return nil
}

func resolveConfigOptionValue(requested string, option configOption) (string, bool) {
	for _, item := range option.Options {
		if item.Value == requested {
			return item.Value, true
		}
	}
	if strings.Contains(requested, "/") {
		return "", false
	}
	matches := make([]string, 0, 1)
	for _, item := range option.Options {
		if _, model, ok := strings.Cut(item.Value, "/"); ok && model == requested {
			matches = append(matches, item.Value)
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	if len(matches) > 1 {
		currentProvider, _, _ := strings.Cut(option.CurrentValue, "/")
		for _, match := range matches {
			if provider, _, _ := strings.Cut(match, "/"); provider == currentProvider {
				return match, true
			}
		}
	}
	return "", false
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
