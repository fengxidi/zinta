// Package runner is the agent-host side of the reverse channel (design §4):
// it dials the hub over one outbound WebSocket, claims the owner's agents,
// executes turns with local adapters and streams events back. It also serves
// a local unix socket for the CLI (design §7.3).
package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"agentregistry/internal/adapter"
	"agentregistry/internal/client"
	"agentregistry/internal/protocol"
)

// Config describes one runner process.
type Config struct {
	HubURL      string // http(s)://host:port of the hub
	Key         string // runner-scoped API key
	Name        string // display name (default: hostname)
	StateDir    string // default ~/.agent-runner
	SockPath    string // default <StateDir>/control.sock
	ClaimFilter string // optional regex over agent names
	Logger      *slog.Logger
}

// Runner executes turns for the owner's agents.
type Runner struct {
	cfg      Config
	log      *slog.Logger
	runnerID string
	hostname string
	filter   *regexp.Regexp
	api      *client.Client

	mu        sync.Mutex
	local     map[string]localAgent // agent name -> type + native config
	conn      *wsConn               // nil while disconnected
	gates     map[string]*agentGate // one execution slot per agent
	cancels   map[string]context.CancelFunc
	approvals map[string]chan protocol.ApprovalDecision
	// approvalRules remembers "allow for this session" choices at the Runner
	// boundary, including for adapters whose native protocol only offers
	// allow-once.
	approvalRules map[string]map[string]time.Time

	driverMu sync.Mutex
	drivers  map[string]cachedDriver
}

type cachedDriver struct {
	typeName  string
	signature string
	driver    adapter.Driver
}

type localAgent struct {
	Type   string         `json:"type"`
	Native map[string]any `json:"native"`
}

// errReplaced aborts the run loop when another runner took over (design §7.2.3-4).
var errReplaced = errors.New("replaced by another runner")

// New prepares a runner, loading or minting the persistent runner id.
func New(cfg Config) (*Runner, error) {
	if cfg.HubURL == "" {
		return nil, errors.New("runner: hub URL is required")
	}
	if cfg.Key == "" {
		return nil, errors.New("runner: runner key is required")
	}
	if cfg.StateDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("runner: home dir: %w", err)
		}
		cfg.StateDir = filepath.Join(home, ".agent-runner")
	}
	if cfg.SockPath == "" {
		cfg.SockPath = filepath.Join(cfg.StateDir, "control.sock")
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	hostname, _ := os.Hostname()
	if cfg.Name == "" {
		cfg.Name = hostname
	}
	var filter *regexp.Regexp
	if cfg.ClaimFilter != "" {
		re, err := regexp.Compile(cfg.ClaimFilter)
		if err != nil {
			return nil, fmt.Errorf("runner: invalid claim filter: %w", err)
		}
		filter = re
	}
	r := &Runner{
		cfg:           cfg,
		log:           log,
		hostname:      hostname,
		filter:        filter,
		api:           client.New(cfg.HubURL, cfg.Key),
		local:         map[string]localAgent{},
		gates:         map[string]*agentGate{},
		cancels:       map[string]context.CancelFunc{},
		approvals:     map[string]chan protocol.ApprovalDecision{},
		approvalRules: map[string]map[string]time.Time{},
		drivers:       map[string]cachedDriver{},
	}
	if err := r.loadState(); err != nil {
		return nil, err
	}
	return r, nil
}

// stateFile is the small persistent state of a runner.
type stateFile struct {
	ID string `json:"id"`
}

func (r *Runner) loadState() error {
	id, err := GetRunnerID(r.cfg.StateDir)
	if err != nil {
		return err
	}
	r.runnerID = id
	return nil
}

// GetRunnerID reads or mints a persistent runner id in stateDir.
// It can be called before the runner starts (e.g. from register) to
// obtain the same id the runner will use. Safe for concurrent file access.
func GetRunnerID(stateDir string) (string, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", fmt.Errorf("runner: state dir: %w", err)
	}
	path := filepath.Join(stateDir, "runner.json")
	raw, err := os.ReadFile(path)
	if err == nil {
		var st stateFile
		if json.Unmarshal(raw, &st) == nil && st.ID != "" {
			return st.ID, nil
		}
	}
	id := protocol.NewID("rn")
	raw, _ = json.Marshal(stateFile{ID: id})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return "", fmt.Errorf("runner: persist state: %w", err)
	}
	return id, nil
}

// RunnerID returns the persistent instance id.
func (r *Runner) RunnerID() string { return r.runnerID }

// Run serves the control socket and maintains the hub connection until ctx
// is cancelled or the runner is replaced.
func (r *Runner) Run(ctx context.Context) error {
	defer r.closeAllDrivers()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	go r.serveControl(ctx)

	backoff := time.Second
	for {
		err := r.connectAndServe(ctx)
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, errReplaced):
			return fmt.Errorf("runner: %w; another instance now serves this host's agents — check for a second agentctl runner", err)
		}
		if err != nil {
			r.log.Warn("runner: disconnected, reconnecting", "err", err, "backoff", backoff)
		}
		jitter := time.Duration(rand.Int63n(int64(backoff) / 5))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff + jitter):
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

// wsConn serializes writes to one WebSocket.
type wsConn struct {
	mu sync.Mutex
	ws *websocket.Conn
}

func (c *wsConn) send(f protocol.Frame) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	return c.ws.WriteMessage(websocket.TextMessage, data)
}

// refreshClaims fetches the owner's ws-connector agents and rebuilds the
// local execution table (design §7.3).
func (r *Runner) refreshClaims(ctx context.Context) error {
	agents, err := r.api.RunnerAgents(ctx)
	if err != nil {
		return err
	}
	local := map[string]localAgent{}
	for _, ag := range agents {
		if ag.Conn.Mode != protocol.ConnModeWS || ag.Status == protocol.StatusDisabled {
			continue
		}
		if r.filter != nil && !r.filter.MatchString(ag.Name) {
			continue
		}
		local[ag.Name] = localAgent{Type: ag.Type, Native: ag.Conn.Native}
	}
	r.mu.Lock()
	r.local = local
	r.mu.Unlock()
	r.closeStaleDrivers(local)
	return nil
}

func localAgentSignature(la localAgent) string {
	raw, _ := json.Marshal(struct {
		Type   string         `json:"type"`
		Native map[string]any `json:"native"`
	}{Type: la.Type, Native: la.Native})
	return string(raw)
}

// driverFor returns the cached driver for one agent. The Runner serializes
// turns per agent, so a driver can safely keep one warm provider process
// without changing the Hub/Runner wire contract.
func (r *Runner) driverFor(agentName string, la localAgent) (adapter.Driver, error) {
	signature := localAgentSignature(la)
	r.driverMu.Lock()
	cached, ok := r.drivers[agentName]
	if ok && cached.typeName == la.Type && cached.signature == signature {
		r.driverMu.Unlock()
		return cached.driver, nil
	}
	drv, err := adapter.Open(la.Type, adapter.Config{Raw: la.Native})
	if err != nil {
		r.driverMu.Unlock()
		return nil, err
	}
	var old adapter.Driver
	if ok {
		old = cached.driver
	}
	r.drivers[agentName] = cachedDriver{typeName: la.Type, signature: signature, driver: drv}
	r.driverMu.Unlock()
	closeAdapterDriver(old)
	return drv, nil
}

func (r *Runner) closeStaleDrivers(local map[string]localAgent) {
	r.driverMu.Lock()
	var closing []adapter.Driver
	for name, cached := range r.drivers {
		_, ok := local[name]
		if ok {
			// A changed configuration is replaced by driverFor on the next
			// turn, after any current turn has released the agent gate.
			continue
		}
		r.mu.Lock()
		gate := r.gates[name]
		active := gate != nil && gate.refs > 0
		r.mu.Unlock()
		if active {
			continue
		}
		closing = append(closing, cached.driver)
		delete(r.drivers, name)
	}
	r.driverMu.Unlock()
	for _, drv := range closing {
		closeAdapterDriver(drv)
	}
}

func (r *Runner) closeAllDrivers() {
	r.driverMu.Lock()
	closing := make([]adapter.Driver, 0, len(r.drivers))
	for name, cached := range r.drivers {
		closing = append(closing, cached.driver)
		delete(r.drivers, name)
	}
	r.driverMu.Unlock()
	for _, drv := range closing {
		closeAdapterDriver(drv)
	}
}

func closeAdapterDriver(drv adapter.Driver) {
	if drv == nil {
		return
	}
	if closer, ok := drv.(adapter.Closer); ok {
		_ = closer.Close()
	}
}

// claimsForHello renders the current local table as hello claims.
func (r *Runner) claimsForHello() []protocol.Claim {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]protocol.Claim, 0, len(r.local))
	for name, la := range r.local {
		out = append(out, protocol.Claim{AgentName: name, Type: la.Type})
	}
	return out
}

// localAdapters lists the drivers this binary knows about.
func (r *Runner) localAdapters() []protocol.AdapterInfo {
	var out []protocol.AdapterInfo
	for _, name := range adapter.Names() {
		drv, err := adapter.Open(name, adapter.Config{})
		if err != nil {
			continue
		}
		out = append(out, protocol.AdapterInfo{Name: name, Version: protocol.Version, Caps: drv.Capabilities()})
	}
	return out
}

// connectAndServe runs one connection lifetime.
func (r *Runner) connectAndServe(ctx context.Context) error {
	// Work belongs to this connection. A reconnect must not leave old
	// executions or queued invocations running behind the new connection.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := r.refreshClaims(ctx); err != nil {
		return fmt.Errorf("fetch claims: %w", err)
	}

	wsURL, err := toWSURL(r.cfg.HubURL)
	if err != nil {
		return err
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+r.cfg.Key)
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	ws, _, err := dialer.DialContext(ctx, wsURL+"/ws/runner", header)
	if err != nil {
		return fmt.Errorf("dial %s: %w", wsURL, err)
	}
	c := &wsConn{ws: ws}
	r.mu.Lock()
	r.conn = c
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		if r.conn == c {
			r.conn = nil
		}
		r.mu.Unlock()
		ws.Close()
	}()
	// Unblock the read loop when the process context is cancelled.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			ws.Close()
		case <-done:
			return
		}
	}()

	if err := c.send(protocol.Frame{
		Type:            protocol.FrameHello,
		ProtocolVersion: protocol.ProtocolVersion,
		RunnerID:        r.runnerID,
		Hostname:        r.cfg.Name,
		Adapters:        r.localAdapters(),
		Claims:          r.claimsForHello(),
	}); err != nil {
		return fmt.Errorf("send hello: %w", err)
	}
	r.log.Info("runner: connected", "hub", r.cfg.HubURL, "runnerId", r.runnerID, "agents", len(r.claimsForHello()))

	// Heartbeats keep the hub's read deadline satisfied (design §7.2).
	hbCtx, stopHB := context.WithCancel(ctx)
	defer stopHB()
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				if err := c.send(protocol.Frame{Type: protocol.FrameHeartbeat}); err != nil {
					return
				}
			}
		}
	}()

	for {
		ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		_, data, err := ws.ReadMessage()
		if err != nil {
			return err
		}
		var f protocol.Frame
		if err := json.Unmarshal(data, &f); err != nil {
			continue
		}
		switch f.Type {
		case protocol.FrameWelcome:
			for _, fc := range f.FailedClaims {
				r.log.Warn("runner: claim rejected", "agent", fc.AgentName, "reason", fc.Reason)
			}
			if f.ProtocolVersion > protocol.ProtocolVersion {
				r.log.Warn("runner: hub speaks a newer protocol; upgrade the runner",
					"hubProtocol", f.ProtocolVersion, "runnerProtocol", protocol.ProtocolVersion)
			}
			r.log.Info("runner: online",
				"assigned", len(f.Assigned), "failed", len(f.FailedClaims),
				"hubVersion", f.ServerVersion)
		case protocol.FrameExecute:
			r.startTurn(ctx, c, f)
		case protocol.FrameCancel:
			r.cancelTurn(f.RequestID)
		case protocol.FrameApprovalDecision:
			r.decideApproval(f)
		case protocol.FrameCheck:
			go r.handleCheck(ctx, c, f)
		case protocol.FrameReplaced:
			return errReplaced
		case protocol.FrameEnd: // protocol-level fatal, e.g. version mismatch
			return fmt.Errorf("hub rejected runner: %s", f.Message)
		}
	}
}

// handleCheck answers a live health probe with a local Detect.
func (r *Runner) handleCheck(ctx context.Context, c *wsConn, f protocol.Frame) {
	ok := false
	detail := ""
	r.mu.Lock()
	la, claimed := r.local[f.AgentName]
	r.mu.Unlock()
	if !claimed {
		detail = "not claimed"
	} else if drv, err := adapter.Open(la.Type, adapter.Config{Raw: la.Native}); err != nil {
		detail = err.Error()
	} else if info, err := drv.Detect(ctx, adapter.Config{Raw: la.Native}); err != nil {
		detail = err.Error()
	} else {
		ok = true
		detail = info.Detail
		if detail == "" {
			detail = "ok"
		}
	}
	_ = c.send(protocol.Frame{Type: protocol.FrameCheckResult, RequestID: f.RequestID,
		AgentName: f.AgentName, OK: &ok, Detail: detail})
}

// toWSURL converts the hub HTTP URL into a WS endpoint.
func toWSURL(hub string) (string, error) {
	u, err := url.Parse(hub)
	if err != nil {
		return "", fmt.Errorf("runner: invalid hub URL: %w", err)
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	case "wss", "ws":
	default:
		return "", fmt.Errorf("runner: unsupported hub scheme %q", u.Scheme)
	}
	return u.String(), nil
}

// ---- local control channel (design §7.3) ----

type controlRequest struct {
	Op        string         `json:"op"`
	Type      string         `json:"type,omitempty"`
	Config    map[string]any `json:"config,omitempty"`
	SessionID string         `json:"sessionId,omitempty"`
}

type controlResponse struct {
	OK       bool                  `json:"ok"`
	Error    string                `json:"error,omitempty"`
	Detect   *adapter.DetectInfo   `json:"detect,omitempty"`
	Models   []adapter.ModelOption `json:"models,omitempty"`
	Sessions []adapter.SessionInfo `json:"sessions,omitempty"`
	History  []protocol.Event      `json:"history,omitempty"`
	Status   *controlStatus        `json:"status,omitempty"`
}

type controlStatus struct {
	RunnerID  string   `json:"runnerId"`
	Hub       string   `json:"hub"`
	Connected bool     `json:"connected"`
	Claims    []string `json:"claims"`
}

// serveControl listens on the local unix socket for CLI requests.
func (r *Runner) serveControl(ctx context.Context) {
	_ = os.Remove(r.cfg.SockPath) // stale socket from a crashed run
	ln, err := net.Listen("unix", r.cfg.SockPath)
	if err != nil {
		r.log.Warn("runner: control socket unavailable", "path", r.cfg.SockPath, "err", err)
		return
	}
	_ = os.Chmod(r.cfg.SockPath, 0o600)
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	r.log.Info("runner: control socket listening", "path", r.cfg.SockPath)
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go r.handleControlConn(ctx, conn)
	}
}

func (r *Runner) handleControlConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	enc := json.NewEncoder(conn)
	for sc.Scan() {
		var req controlRequest
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			_ = enc.Encode(controlResponse{OK: false, Error: "invalid request"})
			continue
		}
		_ = enc.Encode(r.handleControl(ctx, req))
	}
}

func (r *Runner) handleControl(ctx context.Context, req controlRequest) controlResponse {
	switch req.Op {
	case "check":
		drv, err := adapter.Open(req.Type, adapter.Config{Raw: req.Config})
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		if err := drv.Validate(adapter.Config{Raw: req.Config}); err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		info, err := drv.Detect(ctx, adapter.Config{Raw: req.Config})
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		return controlResponse{OK: true, Detect: &info}
	case "reconcile":
		before := len(r.claimsForHello())
		if err := r.refreshClaims(ctx); err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		if after := len(r.claimsForHello()); after != before {
			r.log.Info("runner: claims changed, reconnecting", "before", before, "after", after)
			r.mu.Lock()
			if r.conn != nil {
				_ = r.conn.ws.Close()
			}
			r.mu.Unlock()
		}
		return controlResponse{OK: true}
	case "models":
		cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		drv, err := adapter.Open(req.Type, adapter.Config{Raw: req.Config})
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		if err := drv.Validate(adapter.Config{Raw: req.Config}); err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		discoverer, ok := drv.(adapter.ModelDiscoverer)
		if !ok {
			return controlResponse{OK: true, Models: []adapter.ModelOption{}}
		}
		models, err := discoverer.Models(cctx, adapter.Config{Raw: req.Config})
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		return controlResponse{OK: true, Models: models}
	case "sessions":
		cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		drv, err := adapter.Open(req.Type, adapter.Config{Raw: req.Config})
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		if err := drv.Validate(adapter.Config{Raw: req.Config}); err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		discoverer, ok := drv.(adapter.SessionDiscoverer)
		if !ok {
			return controlResponse{OK: true, Sessions: []adapter.SessionInfo{}}
		}
		sessions, err := discoverer.Sessions(cctx, adapter.Config{Raw: req.Config})
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		if _, deletable := drv.(adapter.SessionDeleter); deletable {
			for i := range sessions {
				sessions[i].Deletable = true
			}
		}
		return controlResponse{OK: true, Sessions: sessions}
	case "history":
		cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		drv, err := adapter.Open(req.Type, adapter.Config{Raw: req.Config})
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		if err := drv.Validate(adapter.Config{Raw: req.Config}); err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		loader, ok := drv.(adapter.SessionHistoryLoader)
		if !ok {
			return controlResponse{OK: true, History: []protocol.Event{}}
		}
		history, err := loader.SessionHistory(cctx, adapter.Config{Raw: req.Config}, req.SessionID)
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		return controlResponse{OK: true, History: history}
	case "delete-session":
		if req.SessionID == "" {
			return controlResponse{OK: false, Error: "sessionId is required"}
		}
		cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		drv, err := adapter.Open(req.Type, adapter.Config{Raw: req.Config})
		if err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		if err := drv.Validate(adapter.Config{Raw: req.Config}); err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		deleter, ok := drv.(adapter.SessionDeleter)
		if !ok {
			return controlResponse{OK: false, Error: req.Type + ": deleting native sessions is not supported"}
		}
		if err := deleter.DeleteSession(cctx, adapter.Config{Raw: req.Config}, req.SessionID); err != nil {
			return controlResponse{OK: false, Error: err.Error()}
		}
		return controlResponse{OK: true}
	case "status":
		r.mu.Lock()
		claims := make([]string, 0, len(r.local))
		for name := range r.local {
			claims = append(claims, name)
		}
		connected := r.conn != nil
		r.mu.Unlock()
		return controlResponse{OK: true, Status: &controlStatus{
			RunnerID: r.runnerID, Hub: r.cfg.HubURL, Connected: connected, Claims: claims,
		}}
	default:
		return controlResponse{OK: false, Error: "unknown op " + req.Op}
	}
}

// ControlCheck performs the registration pre-flight over the local socket.
// Exported for the CLI.
func ControlCheck(ctx context.Context, sockPath, agentType string, cfg map[string]any) (adapter.DetectInfo, error) {
	conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
	if err != nil {
		return adapter.DetectInfo{}, fmt.Errorf("runner not running (control socket %s): %w", sockPath, err)
	}
	defer conn.Close()
	enc := json.NewEncoder(conn)
	if err := enc.Encode(controlRequest{Op: "check", Type: agentType, Config: cfg}); err != nil {
		return adapter.DetectInfo{}, err
	}
	dec := json.NewDecoder(conn)
	var resp controlResponse
	if err := dec.Decode(&resp); err != nil {
		return adapter.DetectInfo{}, err
	}
	if !resp.OK {
		return adapter.DetectInfo{}, errors.New(resp.Error)
	}
	info := adapter.DetectInfo{}
	if resp.Detect != nil {
		info = *resp.Detect
	}
	return info, nil
}

// ControlReconcile asks a running local runner to refresh its claims now.
func ControlReconcile(ctx context.Context, sockPath string) error {
	conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	enc := json.NewEncoder(conn)
	if err := enc.Encode(controlRequest{Op: "reconcile"}); err != nil {
		return err
	}
	dec := json.NewDecoder(conn)
	var resp controlResponse
	if err := dec.Decode(&resp); err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(resp.Error)
	}
	return nil
}
