package hubapi

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"zinta/internal/chatrunner"
	"zinta/internal/discussion"
	"zinta/internal/hubws"
	"zinta/internal/project"
	"zinta/internal/protocol"
	"zinta/internal/store"
)

// Server is the hub's HTTP surface: REST, the runner channel, MCP and admin
// endpoints (design §7, §8).
type Server struct {
	discussions          *discussion.Service
	projects             *project.Service
	projectMonitorCancel context.CancelFunc
	st                   store.Store
	hub                  *hubws.Hub
	chat                 *chatrunner.Service
	mcp                  http.Handler
	ui                   http.Handler
	log                  *slog.Logger

	oauth *oauthHub // nil = no external login providers enabled

	adminToken       string
	maxAgentsPerUser int
	externalURL      string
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
	// ExternalURL is the hub's trusted public URL (e.g. https://hub.corp.example).
	// When set, it overrides Host-header-based URL derivation to prevent
	// Host-header injection in OAuth callbacks.
	ExternalURL   string
	WorkspaceRoot string
	Debug         bool
	Logger        *slog.Logger
	MCPHandler    http.Handler
	// UIHandler serves the embedded management console under /ui/ (optional).
	UIHandler      http.Handler
	ProjectService *project.Service
	// GitHubOAuth enables GitHub login when ClientID is set (optional).
	GitHubOAuth *GitHubOAuth
	// OIDCOAuth enables generic OIDC login (Keycloak et al.) when set (optional).
	OIDCOAuth *OIDCOAuth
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
		externalURL:      strings.TrimSuffix(opts.ExternalURL, "/"),
		debug:            opts.Debug,
		limiter:          rateLimiter,
		startedAt:        protocol.Now(),
	}
	if opts.GitHubOAuth != nil && opts.GitHubOAuth.ClientID != "" {
		s.oauth = newOAuthHub()
		s.oauth.providers["github"] = newGitHubProvider(*opts.GitHubOAuth)
	}
	if opts.OIDCOAuth != nil && opts.OIDCOAuth.Issuer != "" && opts.OIDCOAuth.ClientID != "" {
		if s.oauth == nil {
			s.oauth = newOAuthHub()
		}
		s.oauth.providers["oidc"] = newOIDCProvider(*opts.OIDCOAuth)
		s.oauth.oidcName = opts.OIDCOAuth.DisplayName
		if s.oauth.oidcName == "" {
			s.oauth.oidcName = "SSO"
		}
	}
	s.discussions = discussion.New(st, chat, discussion.Options{ValidateAgent: s.validateDiscussionAgent, AllowTurn: s.limiter.Allow, Logger: log})
	workspaceRoot := opts.WorkspaceRoot
	if strings.TrimSpace(workspaceRoot) == "" {
		workspaceRoot = filepath.Join(os.TempDir(), "zinta-projects")
	}
	if opts.ProjectService != nil {
		s.projects = opts.ProjectService
	} else {
		s.projects = project.New(st, chat, project.Options{
			Git: project.NewCommandGit(workspaceRoot), Deploy: &project.WebhookDeploy{}, Logger: log,
			ValidateAgent: func(ctx context.Context, userID, agentID string, allowTools bool) error {
				return s.validateDiscussionAgent(ctx, userID, protocol.Agent{ID: agentID}, allowTools)
			},
			AllowTurn: s.limiter.Allow,
		})
	}
	monitorCtx, monitorCancel := context.WithCancel(context.Background())
	s.projectMonitorCancel = monitorCancel
	go s.projects.RunMonitor(monitorCtx, time.Minute)
	return s
}

// Handler returns the root HTTP handler with all routes mounted.
// handleMeta serves the unauthenticated capability document (design §7.1.8).
func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	caps := protocol.DefaultHubCapabilities()
	caps.OAuth = s.oauth != nil
	writeJSON(w, http.StatusOK, protocol.HubInfo{
		Version:         protocol.Version,
		ProtocolVersion: protocol.ProtocolVersion,
		Capabilities:    caps,
	})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Liveness (unauthenticated, minimal; design §15.2).
	mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Capability document: lets CLI/console/MCP clients negotiate features
	// instead of assuming a version (design §7.1.8).
	mux.HandleFunc("GET /api/v1/meta", s.handleMeta)

	// Agents.
	mux.Handle("POST /api/v1/agents", s.authUser(s.handleCreateAgent))
	mux.Handle("GET /api/v1/agents", s.authUser(s.handleListAgents))
	mux.Handle("GET /api/v1/agents/{id}", s.authUser(s.handleGetAgent))
	mux.Handle("PATCH /api/v1/agents/{id}", s.authUser(s.handlePatchAgent))
	mux.Handle("DELETE /api/v1/agents/{id}", s.authUser(s.handleDeleteAgent))
	mux.Handle("POST /api/v1/agents/{id}/check", s.authUser(s.handleCheckAgent))
	mux.Handle("POST /api/v1/agents/{id}/messages", s.authUser(s.handleAgentMessages))
	mux.Handle("GET /api/v1/agents/{id}/shares", s.authUser(s.handleListShares))
	mux.Handle("PUT /api/v1/agents/{id}/shares/{username}", s.authUser(s.handleAddShare))
	mux.Handle("DELETE /api/v1/agents/{id}/shares/{username}", s.authUser(s.handleRemoveShare))
	mux.Handle("PUT /api/v1/agents/{id}/share-link", s.authUser(s.handleGenerateShareLink))
	mux.Handle("DELETE /api/v1/agents/{id}/share-link", s.authUser(s.handleDeleteShareLink))
	mux.Handle("POST /api/v1/shares/{token}/accept", s.authUser(s.handleAcceptShare))

	// Private group conversations and durable discussion execution.
	mux.Handle("GET /api/v1/groups/capabilities", s.authUser(s.handleGroupCapabilities))
	mux.Handle("POST /api/v1/groups", s.authUser(s.handleCreateGroup))
	mux.Handle("GET /api/v1/groups", s.authUser(s.handleListGroups))
	mux.Handle("GET /api/v1/groups/{id}", s.authUser(s.handleGetGroup))
	mux.Handle("PATCH /api/v1/groups/{id}", s.authUser(s.handlePatchGroup))
	mux.Handle("DELETE /api/v1/groups/{id}", s.authUser(s.handleDeleteGroup))
	mux.Handle("POST /api/v1/groups/{id}/archive", s.authUser(s.handleArchiveGroup))
	mux.Handle("POST /api/v1/groups/{id}/discussions", s.authUser(s.handleStartDiscussion))
	mux.Handle("GET /api/v1/groups/{id}/discussions", s.authUser(s.handleListDiscussions))
	mux.Handle("GET /api/v1/discussions/{id}", s.authUser(s.handleGetDiscussion))
	mux.Handle("GET /api/v1/discussions/{id}/events", s.authUser(s.handleDiscussionEvents))
	mux.Handle("POST /api/v1/discussions/{id}/cancel", s.authUser(s.handleCancelDiscussion))
	mux.Handle("POST /api/v1/discussions/{id}/resume", s.authUser(s.handleResumeDiscussion))
	mux.Handle("POST /api/v1/discussions/{id}/executions/{executionId}/retry", s.authUser(s.handleRetryDiscussion))

	// Project groups and requirements.
	mux.Handle("POST /api/v1/project-groups", s.authUser(s.handleCreateProjectGroup))
	mux.Handle("GET /api/v1/project-groups", s.authUser(s.handleListProjectGroups))
	mux.Handle("GET /api/v1/project-groups/{id}", s.authUser(s.handleGetProjectGroup))
	mux.Handle("PATCH /api/v1/project-groups/{id}", s.authUser(s.handlePatchProjectGroup))
	mux.Handle("POST /api/v1/project-groups/{id}/archive", s.authUser(s.handleArchiveProjectGroup))
	mux.Handle("DELETE /api/v1/project-groups/{id}", s.authUser(s.handleDeleteProjectGroup))
	mux.Handle("GET /api/v1/project-groups/{id}/requirements", s.authUser(s.handleListProjectRequirements))
	mux.Handle("POST /api/v1/project-groups/{id}/requirements", s.authUser(s.handleStartProjectRequirement))
	mux.Handle("GET /api/v1/project-requirements/{id}", s.authUser(s.handleGetProjectRequirement))
	mux.Handle("POST /api/v1/project-requirements/{id}/messages", s.authUser(s.handleProjectRequirementMessage))
	mux.Handle("POST /api/v1/project-requirements/{id}/confirm-spec", s.authUser(s.handleConfirmProjectSpec))
	mux.Handle("POST /api/v1/project-requirements/{id}/confirm-solution", s.authUser(s.handleConfirmProjectSolution))
	mux.Handle("PUT /api/v1/project-requirements/{id}/plan", s.authUser(s.handleUpdateProjectPlan))
	mux.Handle("POST /api/v1/project-requirements/{id}/confirm-plan", s.authUser(s.handleConfirmProjectPlan))
	mux.Handle("POST /api/v1/project-requirements/{id}/plan/retry", s.authUser(s.handleRetryProjectPlan))
	mux.Handle("POST /api/v1/project-requirements/{id}/disagreement", s.authUser(s.handleProjectDisagreement))
	mux.Handle("POST /api/v1/project-requirements/{id}/verify", s.authUser(s.handleVerifyProjectRequirement))
	mux.Handle("POST /api/v1/project-requirements/{id}/cancel", s.authUser(s.handleCancelProjectRequirement))
	mux.Handle("POST /api/v1/project-requirements/{id}/tasks/{taskId}/cancel", s.authUser(s.handleCancelProjectTask))
	mux.Handle("POST /api/v1/project-requirements/{id}/tasks/{taskId}/cancel-attempt", s.authUser(s.handleCancelProjectAttempt))
	mux.Handle("POST /api/v1/project-requirements/{id}/tasks/{taskId}/retry", s.authUser(s.handleRetryProjectTask))
	mux.Handle("POST /api/v1/project-requirements/{id}/conflict-fixer", s.authUser(s.handleAssignProjectConflictFixer))

	// Sessions.
	mux.Handle("POST /api/v1/sessions", s.authUser(s.handleCreateSession))
	mux.Handle("GET /api/v1/sessions", s.authUser(s.handleListSessions))
	mux.Handle("GET /api/v1/sessions/{id}", s.authUser(s.handleGetSession))
	mux.Handle("POST /api/v1/sessions/{id}/close", s.authUser(s.handleCloseSession))
	mux.Handle("DELETE /api/v1/sessions/{id}", s.authUser(s.handleDeleteSession))
	mux.Handle("POST /api/v1/sessions/{id}/messages", s.authUser(s.handleSessionMessages))
	mux.Handle("PUT /api/v1/sessions/{id}/share", s.authUser(s.handleSessionShare))
	mux.Handle("DELETE /api/v1/sessions/{id}/share", s.authUser(s.handleSessionUnshare))
	mux.Handle("GET /api/v1/sessions/{id}/turns", s.authUser(s.handleSessionTurns))

	// Durable turns: replay, attach and cancel (design §7.1.4, §7.1.5).
	mux.Handle("GET /api/v1/turns/{id}", s.authUser(s.handleGetTurn))

	// Public read-only transcript links (no bearer token; the token in the
	// path is the credential).
	mux.HandleFunc("GET /api/v1/shared/sessions/{token}", s.handleSharedSession)
	mux.HandleFunc("GET /api/v1/shared/sessions/{token}/turns/{id}/events", s.handleSharedSessionTurnEvents)
	mux.Handle("GET /api/v1/turns/{id}/events", s.authUser(s.handleTurnEvents))
	mux.Handle("POST /api/v1/turns/{id}/cancel", s.authUser(s.handleCancelTurn))
	mux.Handle("POST /api/v1/turns/{id}/approvals/{approvalId}", s.authUser(s.handleDecideApproval))

	// API keys (self-service).
	mux.Handle("POST /api/v1/api-keys", s.authUser(s.handleCreateKey))
	mux.Handle("GET /api/v1/api-keys", s.authUser(s.handleListKeys))
	mux.Handle("DELETE /api/v1/api-keys/{id}", s.authUser(s.handleDeleteKey))

	// Runner channel (runner-scoped key).
	mux.Handle("GET /api/v1/runner/agents", s.authRunner(http.HandlerFunc(s.handleRunnerAgents)))
	mux.Handle("GET /ws/runner", s.authRunner(s.hub))

	// MCP (user key or OAuth access token; design §8, §8.2).
	if s.mcp != nil {
		mcpAuth := s.authUser(func(w http.ResponseWriter, r *http.Request) {
			s.mcp.ServeHTTP(w, r)
		})
		// A 401 advertises protected-resource metadata so MCP clients can
		// discover /oauth/* without prior configuration (RFC 9728).
		mux.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sw := &mcpChallengeWriter{ResponseWriter: w, issuer: s.issuer(r)}
			mcpAuth.ServeHTTP(sw, r)
		}))
	}

	// OAuth 2.1 authorization server for MCP clients (design §8.2).
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleOAuthMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleOAuthResourceMetadata)
	mux.HandleFunc("POST /oauth/register", s.handleOAuthRegister)
	mux.HandleFunc("GET /oauth/authorize", s.handleOAuthAuthorize)
	mux.HandleFunc("POST /oauth/approve", s.handleOAuthApprove)
	mux.HandleFunc("POST /oauth/token", s.handleOAuthToken)
	mux.HandleFunc("POST /oauth/revoke", s.handleOAuthRevoke)

	// Management console (embedded static assets; no auth: pages carry no data).
	if s.ui != nil {
		mux.Handle("/ui/", s.ui)
	}

	// External login (OAuth/OIDC): each provider's endpoints are mounted only
	// when configured (unmounted => 404); /providers is always available.
	mux.HandleFunc("GET /api/v1/auth/providers", s.handleAuthProviders)
	mux.Handle("GET /api/v1/auth/me", s.authUser(s.handleMe))
	if s.oauth != nil {
		if p, ok := s.oauth.providers["github"]; ok {
			mux.HandleFunc("GET /api/v1/auth/github/login", s.handleOAuthLogin(p))
			mux.HandleFunc("GET /api/v1/auth/github/callback", s.handleOAuthCallback(p))
		}
		if p, ok := s.oauth.providers["oidc"]; ok {
			mux.HandleFunc("GET /api/v1/auth/oidc/login", s.handleOAuthLogin(p))
			mux.HandleFunc("GET /api/v1/auth/oidc/callback", s.handleOAuthCallback(p))
		}
		mux.HandleFunc("POST /api/v1/auth/exchange", s.handleExchange)
	}

	// Admin (admin token).
	mux.Handle("POST /api/v1/admin/users", s.authAdmin(s.handleAdminCreateUser))
	mux.Handle("GET /api/v1/admin/users", s.authAdmin(s.handleAdminListUsers))
	mux.Handle("PATCH /api/v1/admin/users/{id}", s.authAdmin(s.handleAdminUpdateUser))
	mux.Handle("DELETE /api/v1/admin/users/{id}", s.authAdmin(s.handleAdminDeleteUser))
	mux.Handle("POST /api/v1/admin/runner-keys", s.authAdmin(s.handleAdminCreateRunnerKey))
	mux.Handle("GET /api/v1/admin/api-keys", s.authAdmin(s.handleAdminListKeys))
	mux.Handle("DELETE /api/v1/admin/api-keys/{id}", s.authAdmin(s.handleAdminDeleteKey))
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
	n, err := s.st.CountAgentsByStatus(r.Context(), protocol.StatusOnline)
	if err != nil {
		return 0
	}
	return int64(n)
}

// audit writes an audit entry, logging failures at error level.
func (s *Server) audit(e protocol.AuditEntry) {
	if err := s.st.AppendAudit(context.Background(), e); err != nil {
		s.log.Error("audit log write failed",
			slog.String("action", e.Action),
			slog.String("target", e.Target),
			slog.String("err", err.Error()))
	}
}
