// Package hubws implements the hub side of the runner channel: one outbound
// WebSocket per runner carrying every turn (design §7.2).
package hubws

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"zinta/internal/auth"
	"zinta/internal/protocol"
	"zinta/internal/store"

	"github.com/gorilla/websocket"
)

const (
	// readTimeout bounds silence between frames; runners heartbeat every 30s
	// so two missed pings trip this (design §7.2.2).
	readTimeout = 60 * time.Second
	// writeTimeout caps one frame write; slow consumers get disconnected.
	writeTimeout = 10 * time.Second
	// maxFrameSize covers inline prompts and large event text.
	maxFrameSize = 4 << 20
	// defaultQueueSize is the per-agent execute queue depth.
	defaultQueueSize = 8
	// eventBuffer is the per-turn upstream buffer (design §7.2.2).
	eventBuffer = 256
	// checkTimeout bounds a live health probe round-trip.
	checkTimeout = 5 * time.Second
)

// Hub owns all runner connections.
type Hub struct {
	st        store.Store
	log       *slog.Logger
	queueSize int
	upgrader  websocket.Upgrader

	mu        sync.Mutex
	conns     map[string]*conn               // runnerID -> live conn
	agentConn map[string]*conn               // agentID  -> conn serving it
	waiters   map[string]*waiter             // requestID -> turn stream
	checks    map[string]chan protocol.Frame // requestID -> check probe
	sem       map[string]chan struct{}       // agentID -> execute queue
	metrics   map[string]*RunnerMetrics      // runnerID -> runtime metrics
}

// New builds a Hub.
func New(st store.Store, log *slog.Logger, queueSize int) *Hub {
	if log == nil {
		log = slog.Default()
	}
	if queueSize <= 0 {
		queueSize = defaultQueueSize
	}
	return &Hub{
		st:        st,
		log:       log,
		queueSize: queueSize,
		upgrader:  websocket.Upgrader{HandshakeTimeout: 10 * time.Second},
		conns:     map[string]*conn{},
		agentConn: map[string]*conn{},
		waiters:   map[string]*waiter{},
		checks:    map[string]chan protocol.Frame{},
		sem:       map[string]chan struct{}{},
		metrics:   map[string]*RunnerMetrics{},
	}
}

// Start launches the periodic reconciliation goroutine that detects agents
// marked "online" in the database but no longer connected to this hub.
// The goroutine stops when ctx is cancelled.
func (h *Hub) Start(ctx context.Context) {
	go h.reconcileLoop(ctx)
}

func (h *Hub) reconcileLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.reconcileAgentStatus(ctx)
		}
	}
}

func (h *Hub) reconcileAgentStatus(ctx context.Context) {
	// Get all agent IDs that the DB thinks are online.
	dbOnline, err := h.st.ListOnlineAgentIDs(ctx)
	if err != nil {
		h.log.Warn("hubws: reconcile: list online agents failed", "err", err)
		return
	}
	if len(dbOnline) == 0 {
		return
	}

	// Snapshot the in-memory connected agent IDs.
	h.mu.Lock()
	connected := make(map[string]bool, len(h.agentConn))
	for aid := range h.agentConn {
		connected[aid] = true
	}
	h.mu.Unlock()

	// Mark any DB-online agent that has no live connection as offline.
	now := protocol.Now()
	for _, aid := range dbOnline {
		if connected[aid] {
			continue
		}
		if err := h.st.UpdateAgentStatus(ctx, aid, protocol.StatusOffline, "", now); err != nil {
			h.log.Warn("hubws: reconcile: mark offline failed", "agent", aid, "err", err)
		} else {
			h.log.Info("hubws: reconcile: marked stale agent offline", "agent", aid)
		}
	}
}

// RunnerMetrics is the per-connection runtime view (design §7.2.4).
type RunnerMetrics struct {
	RunnerID      string    `json:"runnerId"`
	Hostname      string    `json:"hostname"`
	UserID        string    `json:"userId"`
	ConnectedAt   time.Time `json:"connectedAt"`
	LastMessageAt time.Time `json:"lastMessageAt"`
	TurnsExecuted int64     `json:"turnsExecuted"`
	TurnsFailed   int64     `json:"turnsFailed"`
	EventsRelayed int64     `json:"eventsRelayed"`
	BytesUp       int64     `json:"bytesUp"`
	BytesDown     int64     `json:"bytesDown"`
	Reconnects    int64     `json:"reconnects"`
	ClaimedAgents []string  `json:"claimedAgents"`
}

// ServeHTTP upgrades and serves one runner connection. The authenticated
// runner-scoped user must be present in the request context.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFrom(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ws, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.log.Warn("hubws: upgrade failed", "err", err)
		return
	}
	c := &conn{
		hub:    h,
		ws:     ws,
		user:   u,
		claims: map[string]string{},
		done:   make(chan struct{}),
	}
	c.readLoop(r.Context())
}

// conn is one live runner connection.
type conn struct {
	hub  *Hub
	ws   *websocket.Conn
	user protocol.User

	writeMu sync.Mutex

	mu          sync.Mutex
	runnerID    string
	hostname    string
	claims      map[string]string        // agentID -> agent name
	adapterCaps map[string]protocol.Caps // announced by this connection, not persisted

	done chan struct{} // closed when the read loop exits
}

// send writes one frame with the per-frame write deadline.
func (c *conn) send(f protocol.Frame) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.ws.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	if err := c.ws.WriteMessage(websocket.TextMessage, data); err != nil {
		return err
	}
	c.hub.metric(c, func(m *RunnerMetrics) { m.BytesDown += int64(len(data)) })
	return nil
}

func (c *conn) readLoop(ctx context.Context) {
	defer c.hub.detach(c)
	for {
		if err := c.ws.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
			return
		}
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			if !websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				c.hub.log.Info("hubws: runner disconnected", "runnerId", c.runnerIDOf(), "err", err)
			}
			return
		}
		c.hub.metric(c, func(m *RunnerMetrics) {
			m.LastMessageAt = protocol.Now()
			m.BytesUp += int64(len(data))
		})
		var f protocol.Frame
		if err := json.Unmarshal(data, &f); err != nil {
			c.hub.log.Warn("hubws: malformed frame", "err", err, "runnerId", c.runnerIDOf())
			continue
		}
		c.hub.handle(ctx, c, &f)
	}
}

func (c *conn) runnerIDOf() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.runnerID
}

func (c *conn) claimedAgents() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]string, len(c.claims))
	for id, name := range c.claims {
		out[id] = name
	}
	return out
}

// metric updates the runner metrics entry under the hub lock.
func (h *Hub) metric(c *conn, fn func(m *RunnerMetrics)) {
	id := c.runnerIDOf()
	if id == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.metrics[id]; m != nil {
		fn(m)
	}
}

// handle dispatches one inbound frame.
func (h *Hub) handle(ctx context.Context, c *conn, f *protocol.Frame) {
	switch f.Type {
	case protocol.FrameHello:
		h.handleHello(ctx, c, f)
	case protocol.FrameHeartbeat:
		now := protocol.Now()
		_ = c.send(protocol.Frame{Type: protocol.FrameHeartbeat, ServerNow: &now})
	case protocol.FrameEvent:
		h.routeEvent(c, f)
	case protocol.FrameEnd:
		h.routeEnd(c, f)
	case protocol.FrameCheckResult:
		h.routeCheckResult(f)
	default:
		h.log.Warn("hubws: unexpected frame", "type", f.Type)
	}
}

func (h *Hub) handleHello(ctx context.Context, c *conn, f *protocol.Frame) {
	if f.ProtocolVersion != protocol.ProtocolVersion {
		h.log.Warn("hubws: protocol mismatch", "runner", f.RunnerID, "got", f.ProtocolVersion)
		_ = c.send(protocol.Frame{Type: protocol.FrameEnd, Kind: protocol.EndKindError,
			Message: fmt.Sprintf("protocol version %d unsupported; please upgrade zinta (hub speaks %d)",
				f.ProtocolVersion, protocol.ProtocolVersion)})
		c.close()
		return
	}
	if f.RunnerID == "" {
		_ = c.send(protocol.Frame{Type: protocol.FrameEnd, Kind: protocol.EndKindError, Message: "hello without runnerId"})
		c.close()
		return
	}

	c.mu.Lock()
	c.runnerID = f.RunnerID
	c.hostname = f.Hostname
	c.adapterCaps = make(map[string]protocol.Caps, len(f.Adapters))
	for _, info := range f.Adapters {
		c.adapterCaps[info.Name] = info.Caps
	}
	c.mu.Unlock()

	h.mu.Lock()
	// A reconnect of the same runnerId replaces the zombie connection.
	if old := h.conns[f.RunnerID]; old != nil && old != c {
		h.mu.Unlock()
		h.log.Info("hubws: runner reconnected, replacing old connection", "runnerId", f.RunnerID)
		old.close()
		h.mu.Lock()
		if m := h.metrics[f.RunnerID]; m != nil {
			m.Reconnects++
		}
	}
	h.conns[f.RunnerID] = c
	if h.metrics[f.RunnerID] == nil {
		h.metrics[f.RunnerID] = &RunnerMetrics{
			RunnerID:    f.RunnerID,
			Hostname:    f.Hostname,
			UserID:      c.user.ID,
			ConnectedAt: protocol.Now(),
		}
	}
	h.mu.Unlock()

	assigned, failed := h.claim(ctx, c, f.Claims)
	h.mu.Lock()
	if m := h.metrics[f.RunnerID]; m != nil {
		m.ClaimedAgents = claimedNames(assigned)
	}
	h.mu.Unlock()

	h.log.Info("hubws: runner online",
		"runnerId", f.RunnerID, "hostname", f.Hostname,
		"assigned", len(assigned), "failed", len(failed))
	caps := protocol.DefaultHubCapabilities()
	_ = c.send(protocol.Frame{
		Type:            protocol.FrameWelcome,
		ProtocolVersion: protocol.ProtocolVersion,
		ServerVersion:   protocol.Version,
		Caps:            &caps,
		Assigned:        assigned,
		FailedClaims:    failed,
	})
}

func claimedNames(as []protocol.AssignedAgent) []string {
	out := make([]string, 0, len(as))
	for _, a := range as {
		out = append(out, a.AgentName)
	}
	return out
}

// claim binds the requested agents to this connection; conflicting agents on
// another runner replace that runner entirely (design §7.2.3-4).
func (h *Hub) claim(ctx context.Context, c *conn, claims []protocol.Claim) ([]protocol.AssignedAgent, []protocol.FailedClaim) {
	var assigned []protocol.AssignedAgent
	var failed []protocol.FailedClaim

	// Collect replacements first so we never evict a runner in the middle of
	// binding its other agents.
	replaced := map[*conn]bool{}

	for _, cl := range claims {
		ag, err := h.st.AgentByName(ctx, c.user.ID, cl.AgentName)
		if err != nil {
			failed = append(failed, protocol.FailedClaim{AgentName: cl.AgentName, Reason: "not found"})
			continue
		}
		if ag.Conn.Mode != protocol.ConnModeWS {
			failed = append(failed, protocol.FailedClaim{AgentName: cl.AgentName, Reason: "not a ws-connector agent"})
			continue
		}
		if ag.Status == protocol.StatusDisabled {
			failed = append(failed, protocol.FailedClaim{AgentName: cl.AgentName, Reason: "disabled"})
			continue
		}
		if ag.Type != cl.Type {
			failed = append(failed, protocol.FailedClaim{AgentName: cl.AgentName,
				Reason: fmt.Sprintf("type mismatch: record=%s claim=%s", ag.Type, cl.Type)})
			continue
		}
		// Runner binding: if the agent is bound to a specific runner,
		// only that runner may claim it.
		if ag.Conn.RunnerBinding != "" && ag.Conn.RunnerBinding != c.runnerIDOf() {
			failed = append(failed, protocol.FailedClaim{AgentName: cl.AgentName,
				Reason: fmt.Sprintf("bound to runner %s", ag.Conn.RunnerBinding)})
			continue
		}

		h.mu.Lock()
		if old := h.agentConn[ag.ID]; old != nil && old != c {
			replaced[old] = true
			delete(h.agentConn, ag.ID)
		}
		h.agentConn[ag.ID] = c
		h.mu.Unlock()

		c.mu.Lock()
		c.claims[ag.ID] = ag.Name
		c.mu.Unlock()

		if err := h.st.UpdateAgentStatus(ctx, ag.ID, protocol.StatusOnline, c.runnerIDOf(), protocol.Now()); err != nil {
			h.log.Warn("hubws: mark online failed", "agent", ag.Name, "err", err)
		}
		assigned = append(assigned, protocol.AssignedAgent{AgentName: ag.Name, AgentID: ag.ID, Type: ag.Type})
	}

	for old := range replaced {
		h.log.Info("hubws: runner replaced by a newer connection",
			"oldRunner", old.runnerIDOf(), "newRunner", c.runnerIDOf())
		_ = old.send(protocol.Frame{Type: protocol.FrameReplaced})
		old.close()
	}
	return assigned, failed
}

// routeEvent delivers one streaming event to its turn waiter.
func (h *Hub) routeEvent(c *conn, f *protocol.Frame) {
	h.mu.Lock()
	w := h.waiters[f.RequestID]
	if w != nil {
		if m := h.metrics[c.runnerIDOf()]; m != nil {
			m.EventsRelayed++
		}
	}
	h.mu.Unlock()
	if w == nil || f.Event == nil {
		return
	}
	w.deliver(*f.Event)
}

// routeEnd terminates the turn waiter.
func (h *Hub) routeEnd(c *conn, f *protocol.Frame) {
	h.mu.Lock()
	w := h.waiters[f.RequestID]
	delete(h.waiters, f.RequestID)
	if m := h.metrics[c.runnerIDOf()]; m != nil {
		if f.Kind == protocol.EndKindError {
			m.TurnsFailed++
		} else {
			m.TurnsExecuted++
		}
	}
	h.mu.Unlock()
	if w == nil {
		return
	}
	h.finishWaiter(w, endInfo{kind: f.Kind, message: f.Message, artifacts: append([]string(nil), f.Artifacts...)})
}

func (h *Hub) routeCheckResult(f *protocol.Frame) {
	h.mu.Lock()
	ch := h.checks[f.RequestID]
	delete(h.checks, f.RequestID)
	h.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- *f:
	default:
	}
}

// detach cleans up after a read loop exit.
func (h *Hub) detach(c *conn) {
	c.close() // idempotent
	id := c.runnerIDOf()

	h.mu.Lock()
	if id != "" && h.conns[id] == c {
		delete(h.conns, id)
	}
	var orphanedAgents []string
	for aid, cc := range h.agentConn {
		if cc == c {
			delete(h.agentConn, aid)
			orphanedAgents = append(orphanedAgents, aid)
		}
	}
	// Clean up per-agent semaphores for agents no longer served by any runner.
	for _, aid := range orphanedAgents {
		if h.agentConn[aid] == nil {
			delete(h.sem, aid)
		}
	}
	var dropWaiters []*waiter
	for reqID, w := range h.waiters {
		if id != "" && w.runnerID == id {
			delete(h.waiters, reqID)
			dropWaiters = append(dropWaiters, w)
		}
	}
	h.mu.Unlock()

	for _, w := range dropWaiters {
		h.finishWaiter(w, endInfo{kind: protocol.EndKindError, message: "runner disconnected"})
	}

	// Mark all agents offline that were served by this runner.
	st := h.st
	now := protocol.Now()
	claimed := c.claimedAgents()
	for agentID, name := range claimed {
		go func(agentID, name string) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := st.UpdateAgentStatus(ctx, agentID, protocol.StatusOffline, "", now); err != nil {
				h.log.Warn("hubws: mark offline failed", "agent", name, "err", err)
			}
		}(agentID, name)
	}
	if id != "" {
		h.log.Info("hubws: runner offline", "runnerId", id, "agents", len(claimed))
	}
}

// close shuts the connection down; safe to call multiple times.
func (c *conn) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return
	default:
	}
	close(c.done)
	_ = c.ws.Close()
}
