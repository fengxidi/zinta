package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

type driver struct {
	mu      sync.Mutex
	session *appServerSession
}

// Close stops the warm app-server owned by this driver.
func (d *driver) Close() error {
	d.mu.Lock()
	s := d.session
	d.session = nil
	if s != nil && s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	d.mu.Unlock()
	if s != nil {
		s.close()
	}
	return nil
}

func (d *driver) clearIdleTimerLocked(s *appServerSession) {
	if s != nil && s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

func (d *driver) armIdleClose(s *appServerSession) {
	d.mu.Lock()
	if d.session != s {
		d.mu.Unlock()
		return
	}
	d.clearIdleTimerLocked(s)
	var timer *time.Timer
	timer = time.AfterFunc(appServerIdleTimeout, func() {
		d.mu.Lock()
		if d.session != s || s.idleTimer != timer {
			d.mu.Unlock()
			return
		}
		d.session = nil
		s.idleTimer = nil
		d.mu.Unlock()
		s.close()
	})
	s.idleTimer = timer
	d.mu.Unlock()
}

const appServerIdleTimeout = 5 * time.Minute

type appServerSession struct {
	cmd        *exec.Cmd
	client     *appServerClient
	stderr     *tailBuffer
	procCancel context.CancelFunc
	nativeID   string
	signature  string
	idleTimer  *time.Timer // guarded by driver.mu
	closeOnce  sync.Once
}

func (s *appServerSession) alive() bool {
	if s == nil || s.client == nil {
		return false
	}
	select {
	case <-s.client.done:
		return false
	default:
		return true
	}
}

func (s *appServerSession) matches(nativeID, signature string) bool {
	return s != nil && s.alive() && s.nativeID == nativeID && s.signature == signature
}

func (s *appServerSession) close() {
	s.closeOnce.Do(func() {
		s.client.close()
		s.procCancel()
		if s.cmd.Process != nil {
			_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		}
		// Let the stdout reader observe EOF before Wait closes the pipe.
		select {
		case <-s.client.done:
		case <-time.After(2 * time.Second):
		}
		_ = s.cmd.Wait()
	})
}

func appServerMCPKey(binding *protocol.MCPBinding) string {
	if binding == nil || binding.URL == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(binding.URL + "\x00" + binding.Token + "\x00" + binding.AgentID))
	return hex.EncodeToString(sum[:])
}

func appServerSessionSignature(cfg adapter.Config, req adapter.ChatRequest) string {
	raw, _ := json.Marshal(struct {
		Binary   string   `json:"binary"`
		Workdir  string   `json:"workdir"`
		Model    string   `json:"model"`
		Thinking string   `json:"thinking,omitempty"`
		Policy   string   `json:"policy"`
		Args     []string `json:"args"`
		MCP      string   `json:"mcp,omitempty"`
	}{
		Binary:   cfg.String("binary", "codex"),
		Workdir:  cfg.String("workdir", ""),
		Model:    cfg.String("model", ""),
		Thinking: cfg.String("thinking", ""),
		Policy:   cfg.String("approvalPolicy", "ask"),
		Args:     cfg.StringSlice("args"),
		MCP:      appServerMCPKey(req.MCP),
	})
	return string(raw)
}

func startAppServerSession(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest, signature string) (*appServerSession, error) {
	bin := cfg.String("binary", "codex")
	workdir, err := adapter.Workdir("codex", cfg.String("workdir", ""))
	if err != nil {
		return nil, err
	}
	if workdir == "" {
		workdir, _ = os.Getwd()
	}

	args := append(codexMCPArgs(req), "app-server", "--stdio")
	args = append(args, cfg.StringSlice("args")...)
	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, bin, args...)
	if req.MCP != nil && req.MCP.Token != "" {
		cmd.Env = adapter.EnvWithValue(os.Environ(), adapter.MCPTokenEnv, req.MCP.Token)
	}
	cmd.Dir = workdir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second

	stdin, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return nil, fmt.Errorf("stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		procCancel()
		return nil, fmt.Errorf("stdout: %w", err)
	}
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		procCancel()
		return nil, fmt.Errorf("start: %w", err)
	}

	client := newAppServerClient(procCtx, stdin, stdout, req.Approve, cfg.String("approvalPolicy", "ask"))
	client.startReader()
	session := &appServerSession{
		cmd: cmd, client: client, stderr: stderr,
		procCancel: procCancel, signature: signature,
	}
	if _, err := client.call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name": "agent-registry", "title": "Agent Registry Desktop", "version": protocol.Version,
		},
		"capabilities": nil,
	}); err != nil {
		session.close()
		return nil, fmt.Errorf("initialize: %s", withAppServerStderr(err, stderr))
	}
	if err := client.notify("initialized", nil); err != nil {
		session.close()
		return nil, fmt.Errorf("initialized: %w", err)
	}

	approvalPolicy, reviewer, sandbox := appServerPolicy(cfg.String("approvalPolicy", "ask"))
	threadParams := map[string]any{
		"cwd":               workdir,
		"approvalPolicy":    approvalPolicy,
		"approvalsReviewer": reviewer,
		"sandbox":           sandbox,
	}
	if model := cfg.String("model", ""); model != "" {
		threadParams["model"] = model
	}
	var threadID string
	if req.NativeSessionID != "" {
		resume := cloneMap(threadParams)
		resume["threadId"] = req.NativeSessionID
		if raw, err := client.call(ctx, "thread/resume", resume); err == nil {
			threadID = appServerThreadID(raw)
		}
	}
	if threadID == "" {
		raw, err := client.call(ctx, "thread/start", threadParams)
		if err != nil {
			session.close()
			return nil, fmt.Errorf("thread/start: %s", withAppServerStderr(err, stderr))
		}
		threadID = appServerThreadID(raw)
		if threadID == "" {
			session.close()
			return nil, errors.New("thread/start returned no thread id")
		}
	}
	client.setThreadID(threadID)
	session.nativeID = threadID
	return session, nil
}

func (d *driver) dropSession(s *appServerSession) {
	d.mu.Lock()
	if d.session == s {
		d.session = nil
	}
	d.clearIdleTimerLocked(s)
	d.mu.Unlock()
	s.close()
}

// appServerStream implements interactive turn execution through Codex's
// bidirectional app-server protocol. A warm process is reused for consecutive
// turns of the same native session; any mismatch or dead process is replaced.
func (d *driver) appServerStream(ctx context.Context, cfg adapter.Config, req adapter.ChatRequest) (iter.Seq[adapter.Event], error) {
	signature := appServerSessionSignature(cfg, req)
	d.mu.Lock()
	if d.session != nil {
		d.clearIdleTimerLocked(d.session)
	}
	if d.session != nil && !d.session.matches(req.NativeSessionID, signature) {
		old := d.session
		d.session = nil
		d.mu.Unlock()
		old.close()
		d.mu.Lock()
	}
	s := d.session
	d.mu.Unlock()

	return func(yield func(adapter.Event) bool) {
		if s == nil {
			var err error
			s, err = startAppServerSession(ctx, cfg, req, signature)
			if err != nil {
				if ctx.Err() == nil {
					yield(adapter.Event{Type: protocol.EventError, Text: "codex app-server: " + err.Error()})
				}
				return
			}
			d.mu.Lock()
			d.session = s
			d.mu.Unlock()
		} else {
			s.client.setApprovalCallback(req.Approve)
		}
		s.client.beginTurn(ctx)

		input := []any{map[string]any{
			"type": "text", "text": req.Prompt, "text_elements": []any{},
		}}
		for _, attachment := range req.Attachments {
			if attachment.Kind == "image" && strings.TrimSpace(attachment.Path) != "" {
				input = append(input, map[string]any{"type": "localImage", "path": attachment.Path})
			}
		}
		turnParams := map[string]any{
			"threadId": s.nativeID,
			"input":    input,
		}
		if effort := cfg.String("thinking", ""); effort != "" {
			turnParams["effort"] = effort
		}
		raw, err := s.client.call(ctx, "turn/start", turnParams)
		if err != nil {
			msg := "codex app-server turn/start: " + withAppServerStderr(err, s.stderr)
			yield(adapter.Event{Type: protocol.EventError, Text: adapter.Truncate(msg, 2000), SessionID: s.nativeID})
			if !s.alive() {
				d.dropSession(s)
			} else {
				d.armIdleClose(s)
			}
			return
		}
		s.client.setTurnID(appServerTurnID(raw))

		for {
			select {
			case ev := <-s.client.events:
				if ev.SessionID == "" {
					ev.SessionID = s.nativeID
				}
				if !yield(ev) {
					d.dropSession(s)
					return
				}
				if ev.Type == protocol.EventResult || ev.Type == protocol.EventError {
					if !s.alive() {
						d.dropSession(s)
					} else {
						d.armIdleClose(s)
					}
					return
				}
			case <-s.client.done:
				for {
					select {
					case ev := <-s.client.events:
						if ev.SessionID == "" {
							ev.SessionID = s.nativeID
						}
						if !yield(ev) {
							d.dropSession(s)
							return
						}
						if ev.Type == protocol.EventResult || ev.Type == protocol.EventError {
							d.dropSession(s)
							return
						}
					default:
						if ctx.Err() != nil {
							d.dropSession(s)
							return
						}
						msg := "codex app-server connection closed"
						if err := s.client.errOrClosed(); err != nil {
							msg += ": " + err.Error()
						} else if tail := s.stderr.String(); tail != "" {
							msg += ": " + tail
						}
						yield(adapter.Event{Type: protocol.EventError, Text: adapter.Truncate(msg, 2000), SessionID: s.nativeID})
						d.dropSession(s)
						return
					}
				}
			case <-ctx.Done():
				d.dropSession(s)
				return
			}
		}
	}, nil
}

func appServerPolicy(policy string) (approvalPolicy, reviewer, sandbox string) {
	switch policy {
	case "never":
		return "never", "user", "danger-full-access"
	case "ai":
		return "on-request", "auto_review", "workspace-write"
	default:
		return "on-request", "user", "workspace-write"
	}
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	return out
}

func appServerThreadID(raw json.RawMessage) string {
	var out struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.Thread.ID
}

func appServerTurnID(raw json.RawMessage) string {
	var out struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.Turn.ID
}

type appServerClient struct {
	ctx    context.Context // process lifetime
	in     io.WriteCloser
	out    *bufio.Reader
	policy string

	approveMu sync.RWMutex
	approve   func(context.Context, adapter.Approval) (protocol.ApprovalDecision, error)

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan appServerMessage

	events chan adapter.Event
	done   chan struct{}

	errMu   sync.Mutex
	readErr error

	stateMu     sync.RWMutex
	threadID    string
	turnID      string
	turnCtx     context.Context
	sawDelta    bool
	sawThinking bool
	closeOnce   sync.Once
}

type appServerMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *appServerError `json:"error,omitempty"`
}

type appServerError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func newAppServerClient(ctx context.Context, in io.WriteCloser, out io.Reader, approve func(context.Context, adapter.Approval) (protocol.ApprovalDecision, error), policy string) *appServerClient {
	return &appServerClient{
		ctx:     ctx,
		in:      in,
		out:     bufio.NewReaderSize(out, 256<<10),
		approve: approve,
		policy:  policy,
		turnCtx: ctx,
		pending: map[string]chan appServerMessage{},
		events:  make(chan adapter.Event, 128),
		done:    make(chan struct{}),
	}
}

func (c *appServerClient) setApprovalCallback(approve func(context.Context, adapter.Approval) (protocol.ApprovalDecision, error)) {
	c.approveMu.Lock()
	c.approve = approve
	c.approveMu.Unlock()
}

func (c *appServerClient) approvalCallback() func(context.Context, adapter.Approval) (protocol.ApprovalDecision, error) {
	c.approveMu.RLock()
	defer c.approveMu.RUnlock()
	return c.approve
}

func (c *appServerClient) beginTurn(ctx context.Context) {
	c.stateMu.Lock()
	c.turnID = ""
	c.turnCtx = ctx
	c.sawDelta = false
	c.sawThinking = false
	c.stateMu.Unlock()
}

func (c *appServerClient) currentTurnContext() context.Context {
	c.stateMu.RLock()
	ctx := c.turnCtx
	c.stateMu.RUnlock()
	if ctx == nil {
		return c.ctx
	}
	return ctx
}

func (c *appServerClient) noteDelta() {
	c.stateMu.Lock()
	c.sawDelta = true
	c.stateMu.Unlock()
}

func (c *appServerClient) noteThinking() {
	c.stateMu.Lock()
	c.sawThinking = true
	c.stateMu.Unlock()
}

func (c *appServerClient) sawDeltaValue() bool {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.sawDelta
}

func (c *appServerClient) sawThinkingValue() bool {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.sawThinking
}

func (c *appServerClient) startReader() {
	go func() {
		defer close(c.done)
		dec := json.NewDecoder(c.out)
		for {
			var m appServerMessage
			if err := dec.Decode(&m); err != nil {
				if !errors.Is(err, io.EOF) {
					c.setReadErr(err)
				}
				return
			}
			if m.Method != "" {
				if len(m.ID) > 0 && string(m.ID) != "null" {
					go c.handleServerRequest(m)
				} else {
					c.handleNotification(m)
				}
				continue
			}
			key := string(m.ID)
			c.pendingMu.Lock()
			ch := c.pending[key]
			delete(c.pending, key)
			c.pendingMu.Unlock()
			if ch != nil {
				select {
				case ch <- m:
				default:
				}
			}
		}
	}()
}

func (c *appServerClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	key := strconv.FormatInt(id, 10)
	ch := make(chan appServerMessage, 1)
	c.pendingMu.Lock()
	c.pending[key] = ch
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, key)
		c.pendingMu.Unlock()
	}()
	if err := c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		if err := c.errOrClosed(); err != nil {
			return nil, err
		}
		return nil, errors.New("app-server connection closed")
	}
}

func (c *appServerClient) notify(method string, params any) error {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	return c.write(msg)
}

func (c *appServerClient) reply(id json.RawMessage, result any) {
	_ = c.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (c *appServerClient) replyError(id json.RawMessage, message string) {
	_ = c.write(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": message}})
}

func (c *appServerClient) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.in.Write(append(data, '\n'))
	return err
}

func (c *appServerClient) close() {
	c.closeOnce.Do(func() {
		_ = c.in.Close()
	})
}

func (c *appServerClient) closeInput() { _ = c.in.Close() }

func (c *appServerClient) setThreadID(id string) {
	c.stateMu.Lock()
	c.threadID = id
	c.stateMu.Unlock()
}

func (c *appServerClient) setTurnID(id string) {
	c.stateMu.Lock()
	c.turnID = id
	c.stateMu.Unlock()
}

func (c *appServerClient) ids() (string, string) {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.threadID, c.turnID
}

func (c *appServerClient) emit(ev adapter.Event) {
	if ev.SessionID == "" {
		if threadID, _ := c.ids(); threadID != "" {
			ev.SessionID = threadID
		}
	}
	select {
	case c.events <- ev:
	case <-c.done:
	}
}

func (c *appServerClient) emitError(text string) {
	c.emit(adapter.Event{Type: protocol.EventError, Text: adapter.Truncate(text, 2000)})
}

func (c *appServerClient) setReadErr(err error) {
	c.errMu.Lock()
	if c.readErr == nil {
		c.readErr = err
	}
	c.errMu.Unlock()
}

func (c *appServerClient) errOrClosed() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.readErr
}

func (c *appServerClient) handleNotification(m appServerMessage) {
	threadID, _ := c.ids()
	switch m.Method {
	case "item/agentMessage/delta":
		var p struct {
			Delta string `json:"delta"`
		}
		if json.Unmarshal(m.Params, &p) == nil && p.Delta != "" {
			c.noteDelta()
			c.emit(adapter.Event{Type: protocol.EventText, Text: p.Delta})
		}
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		var p struct {
			Delta string `json:"delta"`
		}
		if json.Unmarshal(m.Params, &p) == nil && p.Delta != "" {
			c.noteThinking()
			c.emit(adapter.Event{Type: protocol.EventThinking, Text: p.Delta})
		}
	case "item/started", "item/completed":
		var p struct {
			Item codexItem `json:"item"`
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		// app-server performs item lifecycle notifications through these
		// methods; emit tool calls once and let the UI fold them.
		if p.Item.Type == "agentMessage" {
			if m.Method == "item/completed" && p.Item.Text != "" && !c.sawDeltaValue() {
				// Deltas normally carry the text. Keeping the final item as a
				// fallback avoids losing the answer when no deltas were sent.
				c.emit(adapter.Event{Type: protocol.EventText, Text: p.Item.Text})
			}
			return
		}
		if p.Item.Type == "reasoning" {
			if m.Method == "item/completed" && !c.sawThinkingValue() {
				text := strings.Join(p.Item.Summary, "\n")
				if text == "" {
					text = codexContentText(p.Item.Content)
				}
				if text == "" {
					text = p.Item.Text
				}
				if text != "" {
					c.emit(adapter.Event{Type: protocol.EventThinking, Text: text})
				}
			}
			return
		}
		if m.Method == "item/started" {
			if name := appServerToolName(p.Item); name != "" {
				c.emit(adapter.Event{
					Type:       protocol.EventToolCall,
					ToolCallID: p.Item.ID,
					ToolName:   adapter.Truncate(name, 200),
					Text:       codexToolInput(p.Item),
					ToolStatus: "running",
				})
			}
		} else if name := appServerToolName(p.Item); name != "" {
			c.emit(adapter.Event{
				Type:       protocol.EventToolResult,
				ToolCallID: p.Item.ID,
				ToolName:   adapter.Truncate(name, 200),
				Text:       codexToolOutput(p.Item),
				ToolStatus: codexToolStatus(p.Item.Status),
			})
		}
	case "turn/completed":
		var p struct {
			ThreadID string `json:"threadId"`
			Turn     struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if p.ThreadID != "" {
			threadID = p.ThreadID
			c.setThreadID(p.ThreadID)
		}
		if p.Turn.Status == "completed" {
			c.emit(adapter.Event{Type: protocol.EventResult, SessionID: threadID})
			return
		}
		msg := "codex turn " + p.Turn.Status
		if p.Turn.Error != nil && p.Turn.Error.Message != "" {
			msg = p.Turn.Error.Message
		}
		c.emit(adapter.Event{Type: protocol.EventError, Text: adapter.Truncate(msg, 2000), SessionID: threadID})
	case "error":
		var p struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			WillRetry bool `json:"willRetry"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if p.Error.Message != "" && !p.WillRetry {
			c.emitError(p.Error.Message)
		}
	}
}

func (c *appServerClient) handleServerRequest(m appServerMessage) {
	var (
		approval     protocol.Approval
		kind         string
		allowSession = true
	)
	switch m.Method {
	case "item/commandExecution/requestApproval":
		var p struct {
			Kind               string            `json:"kind"`
			Reason             string            `json:"reason"`
			Command            string            `json:"command"`
			Cwd                string            `json:"cwd"`
			AvailableDecisions []json.RawMessage `json:"availableDecisions"`
		}
		_ = json.Unmarshal(m.Params, &p)
		allowSession = rawDecisionAllowed(p.AvailableDecisions, "acceptForSession")
		title := "Codex 请求执行命令"
		if p.Kind == "writeStdin" {
			title = "Codex 请求向终端写入输入"
		}
		approval = protocol.Approval{
			ID: protocol.NewID("ap"), Kind: "command", Title: title,
			Command: p.Command, Cwd: p.Cwd, Reason: p.Reason,
			ToolName: "codex.commandExecution",
		}
		kind = "command"
	case "item/fileChange/requestApproval":
		var p struct {
			Reason    string `json:"reason"`
			GrantRoot string `json:"grantRoot"`
		}
		_ = json.Unmarshal(m.Params, &p)
		reason := p.Reason
		if reason == "" && p.GrantRoot != "" {
			reason = "请求写入目录 " + p.GrantRoot
		}
		approval = protocol.Approval{
			ID: protocol.NewID("ap"), Kind: "file_change", Title: "Codex 请求修改文件",
			Cwd: p.GrantRoot, Reason: reason, ToolName: "codex.fileChange",
		}
		kind = "file"
	case "item/permissions/requestApproval":
		var p struct {
			Cwd         string          `json:"cwd"`
			Reason      string          `json:"reason"`
			Permissions json.RawMessage `json:"permissions"`
		}
		_ = json.Unmarshal(m.Params, &p)
		approval = protocol.Approval{
			ID: protocol.NewID("ap"), Kind: "permission", Title: "Codex 请求额外权限",
			Cwd: p.Cwd, Reason: p.Reason, ToolName: "codex.permissions",
		}
		kind = "permissions"
	case "execCommandApproval":
		var p struct {
			Command []string `json:"command"`
			Cwd     string   `json:"cwd"`
			Reason  string   `json:"reason"`
		}
		_ = json.Unmarshal(m.Params, &p)
		approval = protocol.Approval{
			ID: protocol.NewID("ap"), Kind: "command", Title: "Codex 请求执行命令",
			Command: strings.Join(p.Command, " "), Cwd: p.Cwd, Reason: p.Reason,
			ToolName: "codex.execCommand",
		}
		kind = "command"
	case "applyPatchApproval":
		var p struct {
			Reason    string `json:"reason"`
			GrantRoot string `json:"grantRoot"`
		}
		_ = json.Unmarshal(m.Params, &p)
		approval = protocol.Approval{
			ID: protocol.NewID("ap"), Kind: "file_change", Title: "Codex 请求修改文件",
			Cwd: p.GrantRoot, Reason: p.Reason, ToolName: "codex.applyPatch",
		}
		kind = "file"
	default:
		c.replyError(m.ID, "request not supported by agent-registry: "+m.Method)
		return
	}
	approval.Options = []protocol.ApprovalOption{
		{ID: "accept", Label: "允许一次", Kind: "allow_once"},
	}
	if allowSession {
		approval.Options = append(approval.Options, protocol.ApprovalOption{
			ID: "acceptForSession", Label: "本会话允许", Kind: "allow_always",
		})
	}
	approval.Options = append(approval.Options, protocol.ApprovalOption{
		ID: "decline", Label: "拒绝", Kind: "reject_once",
	})

	decision := c.decision(approval)
	if kind == "permissions" {
		c.replyPermissions(m, approval, decision)
		return
	}
	if m.Method == "execCommandApproval" || m.Method == "applyPatchApproval" {
		c.reply(m.ID, map[string]any{"decision": legacyReviewDecision(decision)})
		return
	}
	if decision == protocol.ApprovalAcceptForSession && !allowSession {
		decision = protocol.ApprovalAccept
	}
	c.reply(m.ID, map[string]any{"decision": string(decision)})
}

func rawDecisionAllowed(available []json.RawMessage, want string) bool {
	if len(available) == 0 {
		return true
	}
	for _, raw := range available {
		var s string
		if json.Unmarshal(raw, &s) == nil && s == want {
			return true
		}
	}
	return false
}

func (c *appServerClient) decision(approval protocol.Approval) protocol.ApprovalDecision {
	// The native app-server mode enforces "never" and "auto_review" before it
	// sends a request. If a request still arrives in an automatic mode, do not
	// surface a modal that contradicts the selected startup policy.
	if c.policy == "never" || c.policy == "ai" {
		return protocol.ApprovalAccept
	}
	approve := c.approvalCallback()
	if approve == nil {
		return protocol.ApprovalDecline
	}
	decision, err := approve(c.currentTurnContext(), approval)
	if err != nil {
		return protocol.ApprovalCancel
	}
	return decision
}

func (c *appServerClient) replyPermissions(m appServerMessage, approval protocol.Approval, decision protocol.ApprovalDecision) {
	if decision == protocol.ApprovalCancel {
		c.replyError(m.ID, "permission request canceled")
		return
	}
	var p struct {
		Permissions json.RawMessage `json:"permissions"`
	}
	_ = json.Unmarshal(m.Params, &p)
	scope := "turn"
	if decision == protocol.ApprovalAcceptForSession {
		scope = "session"
	}
	permissions := p.Permissions
	if decision == protocol.ApprovalDecline || len(permissions) == 0 || string(permissions) == "null" {
		permissions = json.RawMessage(`{}`)
	}
	c.reply(m.ID, map[string]any{"permissions": permissions, "scope": scope})
}

func legacyReviewDecision(decision protocol.ApprovalDecision) any {
	switch decision {
	case protocol.ApprovalAccept:
		return "approved"
	case protocol.ApprovalAcceptForSession:
		return "approved_for_session"
	case protocol.ApprovalCancel:
		return "abort"
	default:
		return map[string]any{"denied": map[string]any{"rejection": "denied by user"}}
	}
}

func appServerToolName(item codexItem) string {
	switch item.Type {
	case "commandExecution":
		return "shell"
	case "mcpToolCall":
		if item.Server != "" && item.Tool != "" {
			return item.Server + "/" + item.Tool
		}
		if item.Tool != "" {
			return item.Tool
		}
		return "mcp"
	case "dynamicToolCall":
		if item.Tool != "" {
			return item.Tool
		}
		return "tool"
	case "fileChange":
		return "apply_patch"
	case "webSearch":
		return "web_search"
	default:
		return ""
	}
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max == 0 {
		b.max = 4000
	}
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

func withAppServerStderr(err error, stderr *tailBuffer) string {
	msg := err.Error()
	if tail := stderr.String(); tail != "" {
		msg += ": " + tail
	}
	return msg
}
