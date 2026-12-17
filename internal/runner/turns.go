package runner

import (
	"context"
	"fmt"

	"agentregistry/internal/adapter"
	"agentregistry/internal/protocol"
)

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
	cfg := adapter.Config{Raw: la.Native}
	drv, err := adapter.Open(la.Type, cfg)
	if err != nil {
		endError(err.Error())
		return
	}
	seq, err := drv.ChatStream(ctx, cfg, adapter.ChatRequest{
		Prompt: f.Prompt, NativeSessionID: f.NativeSessionID,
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
	_ = c.send(protocol.Frame{Type: protocol.FrameEnd, RequestID: f.RequestID, Kind: protocol.EndKindTurn})
}
