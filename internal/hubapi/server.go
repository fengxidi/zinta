package hubapi

import (
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"agentregistry/internal/chatrunner"
	"agentregistry/internal/hubws"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// Server is the hub's HTTP surface: REST, the runner channel, MCP and admin
// endpoints (design §7, §8).
type Server struct {
	st   store.Store
	hub  *hubws.Hub
	chat *chatrunner.Service
	mcp  http.Handler
	ui   http.Handler
	log  *slog.Logger

	github *githubAuth // nil = GitHub login disabled

	adminToken       string
	maxAgentsPerUser int
	debug            bool

	limiter   *RateLimiter
	startedAt time.Time

	// Runtime counters (design §15.2).
	turnsTotal  atomic.Int64
	turnsFailed atomic.Int64
	turnsActive atomic.Int64
}

// Options configures a Server.
type Options struct {
	AdminToken       string
	MaxAgentsPerUser int
	RateLimitPerMin  int
	// RateLimiter lets the caller share one limiter with e.g. the MCP layer.
	// When nil a fresh limiter is created from RateLimitPerMin.
	RateLimiter *RateLimiter
	Debug       bool
	Logger      *slog.Logger
	MCPHandler  http.Handler
	// UIHandler serves the embedded management console under /ui/ (optional).
	UIHandler http.Handler
	// GitHubOAuth enables GitHub login when ClientID is set (optional).
	GitHubOAuth *GitHubOAuth
}

// New builds the hub API server.
func New(st store.Store, hub *hubws.Hub, chat *chatrunner.Service, opts Options) *Server {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	if opts.MaxAgentsPerUser <= 0 {
		opts.MaxAgentsPerUser = 50
	}
	rateLimiter := opts.RateLimiter
	if rateLimiter == nil {
		rateLimiter = NewRateLimiter(opts.RateLimitPerMin)
	}
	s := &Server{
		st:               st,
		hub:              hub,
		chat:             chat,
		mcp:              opts.MCPHandler,
		ui:               opts.UIHandler,
		log:              log,
		adminToken:       opts.AdminToken,
		maxAgentsPerUser: opts.MaxAgentsPerUser,
		debug:            opts.Debug,
		limiter:          rateLimiter,
		startedAt:        protocol.Now(),
	}
	if opts.GitHubOAuth != nil && opts.GitHubOAuth.ClientID != "" {
		s.github = newGitHubAuth(*opts.GitHubOAuth)
	}
	return s
}

// Handler returns the root HTTP handler with all routes mounted.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Liveness (unauthenticated, minimal; design §15.2).
	mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Agents.
	mux.Handle("POST /api/v1/agents", s.authUser(s.handleCreateAgent))
	mux.Handle("GET /api/v1/agents", s.authUser(s.handleListAgents))
	mux.Handle("GET /api/v1/agents/{id}", s.authUser(s.handleGetAgent))
	mux.Handle("PATCH /api/v1/agents/{id}", s.authUser(s.handlePatchAgent))
	mux.Handle("DELETE /api/v1/agents/{id}", s.authUser(s.handleDeleteAgent))
	mux.Handle("POST /api/v1/agents/{id}/check", s.authUser(s.handleCheckAgent))
	mux.Handle("POST /api/v1/agents/{id}/messages", s.authUser(s.handleAgentMessages))

	// Sessions.
	mux.Handle("POST /api/v1/sessions", s.authUser(s.handleCreateSession))
	mux.Handle("GET /api/v1/sessions", s.authUser(s.handleListSessions))
	mux.Handle("GET /api/v1/sessions/{id}", s.authUser(s.handleGetSession))
	mux.Handle("DELETE /api/v1/sessions/{id}", s.authUser(s.handleCloseSession))
	mux.Handle("POST /api/v1/sessions/{id}/messages", s.authUser(s.handleSessionMessages))

	// API keys (self-service).
	mux.Handle("POST /api/v1/api-keys", s.authUser(s.handleCreateKey))
	mux.Handle("GET /api/v1/api-keys", s.authUser(s.handleListKeys))
	mux.Handle("DELETE /api/v1/api-keys/{id}", s.authUser(s.handleDeleteKey))

	// Runner channel (runner-scoped key).
	mux.Handle("GET /api/v1/runner/agents", s.authRunner(http.HandlerFunc(s.handleRunnerAgents)))
	mux.Handle("GET /ws/runner", s.authRunner(s.hub))

	// MCP (user key; design §8).
	if s.mcp != nil {
		mux.Handle("/mcp", s.authUser(func(w http.ResponseWriter, r *http.Request) {
			s.mcp.ServeHTTP(w, r)
		}))
	}

	// Management console (embedded static assets; no auth: pages carry no data).
	if s.ui != nil {
		mux.Handle("/ui/", s.ui)
	}

	// GitHub login (mounted only when configured; unmounted => 404).
	if s.github != nil {
		mux.HandleFunc("GET /api/v1/auth/github/login", s.handleGitHubLogin)
		mux.HandleFunc("GET /api/v1/auth/github/callback", s.handleGitHubCallback)
		mux.HandleFunc("POST /api/v1/auth/exchange", s.handleGitHubExchange)
	}

	// Admin (admin token).
	mux.Handle("POST /api/v1/admin/users", s.authAdmin(s.handleAdminCreateUser))
	mux.Handle("POST /api/v1/admin/runner-keys", s.authAdmin(s.handleAdminCreateRunnerKey))
	mux.Handle("GET /api/v1/admin/runners", s.authAdmin(s.handleAdminRunners))
	mux.Handle("GET /api/v1/admin/metrics", s.authAdmin(s.handleAdminMetrics))
	mux.Handle("GET /api/v1/admin/audit", s.authAdmin(s.handleAdminAudit))

	return s.chain(mux)
}

// HealthResponse is the /healthz payload.
type HealthResponse struct {
	OK      bool   `json:"ok"`
	Version string `json:"version,omitempty"`
	Uptime  string `json:"uptime,omitempty"`
	Agents  int64  `json:"agentsOnline,omitempty"`
	Turns   int64  `json:"turnsTotal,omitempty"`
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	resp := HealthResponse{OK: true}
	if s.debug && r.URL.Query().Get("verbose") == "1" {
		resp.Version = protocol.Version
		resp.Uptime = time.Since(s.startedAt).Round(time.Second).String()
		resp.Agents = s.countOnlineAgents(r)
		resp.Turns = s.turnsTotal.Load()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) countOnlineAgents(r *http.Request) int64 {
	page, err := s.st.ListAgents(r.Context(), store.AgentFilter{
		ViewerID: "", Status: protocol.StatusOnline, Limit: store.MaxLimit,
	})
	if err != nil {
		return 0
	}
	return int64(len(page.Items))
}
