package runner

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zinta/internal/adapter"
	"zinta/internal/artifacts"
	"zinta/internal/protocol"
)

func nativeForTurn(la localAgent, workdir string) map[string]any {
	native := maps.Clone(la.Native)
	if workdir == "" {
		return native
	}
	if native == nil {
		native = map[string]any{}
	}
	native["workdir"] = workdir
	return native
}

// agentGate serializes invocations of one agent without blocking other
// agents on the same Runner. refs includes both active and queued turns.
type agentGate struct {
	slot chan struct{}
	refs int // guarded by Runner.mu
}

// startTurn registers cancellation before returning to the WebSocket read
// loop. An immediately following cancel frame can therefore never be lost
// while the execution goroutine is waiting to be scheduled or to get a slot.
func (r *Runner) startTurn(ctx context.Context, c *wsConn, f protocol.Frame) {
	var cancel context.CancelFunc
	if f.DeadlineAt != nil {
		ctx, cancel = context.WithDeadline(ctx, *f.DeadlineAt)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	r.mu.Lock()
	r.cancels[f.RequestID] = cancel
	gate := r.gates[f.AgentName]
	if gate == nil {
		gate = &agentGate{slot: make(chan struct{}, 1)}
		r.gates[f.AgentName] = gate
	}
	gate.refs++
	r.mu.Unlock()

	go func() {
		defer cancel()
		defer func() {
			r.mu.Lock()
			delete(r.cancels, f.RequestID)
			gate.refs--
			if gate.refs == 0 {
				delete(r.gates, f.AgentName)
			}
			r.mu.Unlock()
		}()
		r.execTurn(ctx, c, f, gate)
	}()
}

func (r *Runner) cancelTurn(reqID string) {
	r.mu.Lock()
	cancel := r.cancels[reqID]
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// decideApproval delivers an approval decision from the hub to the blocked
// adapter callback. Late or duplicate decisions are harmless.
func (r *Runner) decideApproval(f protocol.Frame) {
	r.mu.Lock()
	ch := r.approvals[f.ApprovalID]
	if ch != nil {
		delete(r.approvals, f.ApprovalID)
	}
	r.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- f.ApprovalDecision:
	default:
	}
}

func mcpBinding(f protocol.Frame) *protocol.MCPBinding {
	if f.Discussion || f.MCPURL == "" {
		return nil
	}
	return &protocol.MCPBinding{URL: f.MCPURL, Token: f.MCPToken, AgentID: f.MCPAgentID}
}

// requestApproval emits a durable approval_request event, blocks the adapter
// until a decision arrives, then emits approval_resolved. Cancelling the turn
// or losing the runner connection wakes the wait immediately.
func (r *Runner) requestApproval(ctx context.Context, c *wsConn, reqID, sessionKey string, approval protocol.Approval) (protocol.ApprovalDecision, error) {
	if sessionKey != "" && r.approvalAllowed(sessionKey, approval) {
		return protocol.ApprovalAccept, nil
	}
	if approval.ID == "" {
		approval.ID = protocol.NewID("ap")
	}
	ch := make(chan protocol.ApprovalDecision, 1)
	r.mu.Lock()
	for r.approvals[approval.ID] != nil {
		approval.ID = protocol.NewID("ap")
	}
	r.approvals[approval.ID] = ch
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		if r.approvals[approval.ID] == ch {
			delete(r.approvals, approval.ID)
		}
		r.mu.Unlock()
	}()

	request := approval
	request.Decision = ""
	request.Scope = ""
	if err := c.send(protocol.Frame{Type: protocol.FrameEvent, RequestID: reqID, Event: &protocol.Event{
		Type: protocol.EventApprovalRequest, Approval: &request,
	}}); err != nil {
		return protocol.ApprovalCancel, err
	}

	var decision protocol.ApprovalDecision
	select {
	case decision = <-ch:
	case <-ctx.Done():
		return protocol.ApprovalCancel, ctx.Err()
	}
	if decision == protocol.ApprovalAcceptForSession && sessionKey != "" {
		r.rememberSessionApproval(sessionKey, approval)
	}
	resolved := request
	resolved.Decision = decision
	if decision == protocol.ApprovalAcceptForSession {
		resolved.Scope = "session"
	} else if decision == protocol.ApprovalAccept {
		resolved.Scope = "once"
	}
	_ = c.send(protocol.Frame{Type: protocol.FrameEvent, RequestID: reqID, Event: &protocol.Event{
		Type: protocol.EventApprovalResolved, Approval: &resolved,
	}})
	return decision, nil
}

// execTurn runs one turn through the local adapter and streams events back.
func (r *Runner) execTurn(ctx context.Context, c *wsConn, f protocol.Frame, gate *agentGate) {
	endError := func(message string) {
		_ = c.send(protocol.Frame{Type: protocol.FrameEnd, RequestID: f.RequestID,
			Kind: protocol.EndKindError, Message: message})
	}
	defer func() {
		if rv := recover(); rv != nil {
			endError(fmt.Sprintf("adapter panic: %v", rv))
		}
	}()

	select {
	case gate.slot <- struct{}{}:
		defer func() { <-gate.slot }()
	case <-ctx.Done():
		endError("turn canceled")
		return
	}
	// Both select branches may be ready. Never invoke an adapter for work
	// already canceled or expired, even if it acquired the slot first.
	if ctx.Err() != nil {
		endError("turn canceled")
		return
	}

	r.mu.Lock()
	la, ok := r.local[f.AgentName]
	r.mu.Unlock()
	if !ok {
		endError("agent is not claimed by this runner")
		return
	}
	if f.CollectArtifacts {
		if strings.TrimSpace(f.Workdir) == "" {
			endError("collect artifacts requires a workdir")
			return
		}
		if err := os.MkdirAll(f.Workdir, 0o700); err != nil {
			endError("prepare task output directory: " + err.Error())
			return
		}
	}
	if err := prepareRunnerWorktree(ctx, f.Workdir, f.WorktreeRepoPath, f.WorktreeRepoURL, f.WorktreeBranch); err != nil {
		endError("prepare worktree: " + err.Error())
		return
	}
	native := nativeForTurn(la, f.Workdir)
	if f.Discussion {
		ag := protocol.Agent{Type: la.Type, Conn: protocol.Conn{Mode: protocol.ConnModeWS, Native: native}}
		if ok, reason := adapter.DiscussionSupport(ag); !ok {
			endError(reason)
			return
		}
	}
	cfg := adapter.Config{Raw: native}
	drv, err := r.driverFor(f.AgentName, la)
	if err != nil {
		endError(err.Error())
		return
	}
	if f.Discussion && !drv.Capabilities().Discussion {
		endError("adapter does not enforce discussion safety")
		return
	}
	seq, err := drv.ChatStream(ctx, cfg, adapter.ChatRequest{
		Discussion: f.Discussion,
		Prompt:     f.Prompt, Attachments: f.Attachments, NativeSessionID: f.NativeSessionID,
		MCP: mcpBinding(f),
		Approve: func(authCtx context.Context, approval protocol.Approval) (protocol.ApprovalDecision, error) {
			if f.Discussion {
				return protocol.ApprovalDecline, nil
			}
			return r.requestApproval(authCtx, c, f.RequestID, approvalSessionKey(f), approval)
		},
	})
	if err != nil {
		endError(err.Error())
		return
	}
	for ev := range seq {
		ev := ev
		if err := c.send(protocol.Frame{Type: protocol.FrameEvent, RequestID: f.RequestID, Event: &ev}); err != nil {
			return // connection gone; Hub will notice
		}
	}
	if ctx.Err() != nil {
		endError("turn canceled")
		return
	}
	var collected []string
	if f.CollectArtifacts {
		collected, err = artifacts.Scan(f.Workdir)
		if err != nil {
			endError("collect deliverables: " + err.Error())
			return
		}
	}
	_ = c.send(protocol.Frame{Type: protocol.FrameEnd, RequestID: f.RequestID, Kind: protocol.EndKindTurn, Artifacts: collected})
}

const sessionApprovalTTL = 30 * time.Minute
const maxSessionApprovalRules = 64

// similarCommandTools are development commands whose executable + subcommand
// form a useful, still-narrow "similar command" rule. Destructive utilities
// are intentionally not included and therefore require an exact command.
var similarCommandTools = map[string]bool{
	"go": true, "git": true, "npm": true, "pnpm": true, "yarn": true, "bun": true,
	"cargo": true, "make": true, "dotnet": true, "mvn": true, "gradle": true,
	"python": true, "python3": true, "node": true, "deno": true,
	"tsc": true, "eslint": true, "prettier": true, "pytest": true,
}

func approvalSessionKey(f protocol.Frame) string {
	if f.SessionID != "" {
		return "session:" + f.SessionID
	}
	if f.NativeSessionID != "" {
		return "native:" + f.AgentName + ":" + f.NativeSessionID
	}
	return ""
}

func normalizeCommand(command string) string {
	return strings.Join(strings.Fields(command), " ")
}

func isEnvAssignment(token string) bool {
	return strings.Contains(token, "=") && !strings.HasPrefix(token, "-")
}

func commandApprovalKey(command string) string {
	normalized := normalizeCommand(command)
	if normalized == "" {
		return ""
	}
	// Compound shell commands and wrappers are kept exact. This prevents a
	// session rule for "go test" from silently approving a later shell script.
	if strings.ContainsAny(normalized, "|&;<>(){}`$\n") {
		return "exact:" + normalized
	}
	fields := strings.Fields(normalized)
	for len(fields) > 0 && isEnvAssignment(fields[0]) {
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return "exact:" + normalized
	}
	exe := filepath.Base(fields[0])
	if !similarCommandTools[exe] {
		return "exact:" + normalized
	}
	subcommand := ""
	for _, token := range fields[1:] {
		if strings.HasPrefix(token, "-") {
			continue
		}
		subcommand = token
		break
	}
	if subcommand == "" {
		return "family:" + exe
	}
	return "family:" + exe + " " + subcommand
}

func approvalRuleKey(approval protocol.Approval) string {
	if approval.Kind != "command" && approval.Command == "" {
		return ""
	}
	return commandApprovalKey(approval.Command)
}

func (r *Runner) approvalAllowed(sessionKey string, approval protocol.Approval) bool {
	key := approvalRuleKey(approval)
	if key == "" {
		return false
	}
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	rules := r.approvalRules[sessionKey]
	if rules == nil {
		return false
	}
	expires, ok := rules[key]
	if !ok {
		return false
	}
	if !expires.After(now) {
		delete(rules, key)
		return false
	}
	rules[key] = now.Add(sessionApprovalTTL)
	return true
}

func (r *Runner) rememberSessionApproval(sessionKey string, approval protocol.Approval) {
	key := approvalRuleKey(approval)
	if key == "" {
		return
	}
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	rules := r.approvalRules[sessionKey]
	if rules == nil {
		rules = map[string]time.Time{}
		r.approvalRules[sessionKey] = rules
	}
	for rule, expires := range rules {
		if !expires.After(now) {
			delete(rules, rule)
		}
	}
	if len(rules) >= maxSessionApprovalRules {
		return
	}
	rules[key] = now.Add(sessionApprovalTTL)
}
