package hubapi

import (
	"bufio"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"agentregistry/internal/auth"
	"agentregistry/internal/protocol"
)

// chain wraps h with every global middleware (design §9.2, §15.1).
func (s *Server) chain(h http.Handler) http.Handler {
	return s.logRequests(s.recoverPanic(securityHeaders(h)))
}

// securityHeaders injects hardening headers on every response (design §9.2).
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-XSS-Protection", "0")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// recoverPanic turns a panic into a 500 without killing the hub.
func (s *Server) recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("hubapi: panic", slog.Any("panic", rec), slog.String("path", r.URL.Path))
				writeJSON(w, http.StatusInternalServerError, protocol.ErrorResp{Error: protocol.Error{
					Code: protocol.CodeInternal, Message: "internal error",
				}})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// statusWriter captures the response status for logging.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack forwards to the inner writer so the WebSocket upgrade can take over
// the connection.
func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hubapi: underlying writer does not support hijacking")
	}
	return h.Hijack()
}

// logRequests emits one structured line per request at debug level.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(sw, r)
		s.log.Debug("http",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", sw.status),
			slog.Duration("took", time.Since(start)),
		)
	})
}

// authenticate resolves the bearer token to a user and the presented key.
// isAdmin reports the admin token; the key is zero for it.
func (s *Server) authenticate(r *http.Request) (protocol.User, protocol.APIKey, bool, error) {
	header := r.Header.Get("Authorization")
	raw, ok := auth.BearerToken(header)
	if !ok {
		return protocol.User{}, protocol.APIKey{}, false, protocol.ErrUnauthorized
	}
	if s.adminToken != "" && subtle.ConstantTimeCompare([]byte(raw), []byte(s.adminToken)) == 1 {
		return protocol.User{ID: "u-admin", Name: "admin", IsAdmin: true}, protocol.APIKey{}, true, nil
	}
	if strings.HasPrefix(raw, protocol.OAuthTokenPrefix) {
		// OAuth access token minted by /oauth/token for an MCP client: it
		// maps onto the same scope model as an API key (design §8.2).
		tok, err := s.st.OAuthTokenByHash(r.Context(), auth.Hash(raw), protocol.Now())
		if err != nil {
			return protocol.User{}, protocol.APIKey{}, false, protocol.ErrUnauthorized
		}
		u, err := s.st.UserByID(r.Context(), tok.UserID)
		if err != nil || u.IsDisabled {
			return protocol.User{}, protocol.APIKey{}, false, protocol.ErrUnauthorized
		}
		key := protocol.APIKey{
			ID: tok.Hash, UserID: u.ID, Name: "oauth:" + tok.ClientID,
			Scope: protocol.ScopeMCP, Scopes: protocol.OAuthScopes(tok.Scope),
			CreatedAt: tok.CreatedAt,
		}
		return u, key, false, nil
	}
	if !auth.LooksLikeToken(raw) {
		return protocol.User{}, protocol.APIKey{}, false, protocol.ErrUnauthorized
	}
	key, err := s.st.APIKeyByHash(r.Context(), auth.Hash(raw))
	if err != nil {
		return protocol.User{}, protocol.APIKey{}, false, protocol.ErrUnauthorized
	}
	u, err := s.st.UserByID(r.Context(), key.UserID)
	if err != nil {
		return protocol.User{}, protocol.APIKey{}, false, protocol.ErrUnauthorized
	}
	if u.IsDisabled {
		// Disabled accounts fail authentication immediately (design: user-sharing-design.md §2.2).
		s.auditAuthFail(r, "account disabled")
		return protocol.User{}, protocol.APIKey{}, false, protocol.ErrUnauthorized
	}
	// last_used_at is best-effort and deliberately not on the hot path.
	if err := s.st.TouchAPIKey(r.Context(), key.ID, protocol.Now()); err != nil {
		s.log.Warn("touch api key failed", slog.String("keyId", key.ID), slog.String("err", err.Error()))
	}
	return u, key, false, nil
}

// authUser guards user-facing REST endpoints.
func (s *Server) authUser(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, key, isAdmin, err := s.authenticate(r)
		if err != nil {
			s.auditAuthFail(r, "invalid token")
			s.writeErr(w, r, protocol.ErrUnauthorized)
			return
		}
		// OAuth access tokens authenticate /mcp only; they never widen into
		// the REST API (design §8.2).
		if key.Scope == protocol.ScopeMCP && !strings.HasPrefix(r.URL.Path, "/mcp") {
			s.writeErr(w, r, protocol.ErrForbidden)
			return
		}
		if key.Scope != protocol.ScopeUser && key.Scope != protocol.ScopeMCP && !isAdmin {
			s.writeErr(w, r, protocol.ErrForbidden)
			return
		}
		ctx := auth.WithUser(r.Context(), u)
		// The admin token and legacy full-access keys may use every MCP tool;
		// scoped keys only the tools their scopes name (design §8.1).
		switch {
		case isAdmin:
			ctx = auth.WithMCPAccess(ctx, auth.MCPAccess{Read: true, Chat: true})
		case key.Scope == protocol.ScopeUser || key.Scope == protocol.ScopeMCP:
			ctx = auth.WithMCPAccess(ctx, auth.MCPAccess{
				Read: key.Allows(protocol.ScopeMCPRead),
				Chat: key.Allows(protocol.ScopeMCPChat),
			})
		}
		if token, ok := auth.BearerToken(r.Header.Get("Authorization")); ok {
			ctx = auth.WithMCPBinding(ctx, protocol.MCPBinding{
				URL:     strings.TrimRight(s.externalBaseURL(r), "/") + "/mcp",
				Token:   token,
				AgentID: strings.TrimSpace(r.Header.Get(protocol.MCPAgentIDHeader)),
			})
		}
		next(w, r.WithContext(ctx))
	})
}

// authRunner guards the runner channel endpoints.
func (s *Server) authRunner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, key, isAdmin, err := s.authenticate(r)
		if err != nil {
			s.auditAuthFail(r, "invalid runner token")
			s.writeErr(w, r, protocol.ErrUnauthorized)
			return
		}
		if key.Scope != protocol.ScopeRunner && !isAdmin {
			s.writeErr(w, r, protocol.ErrForbidden)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), u)))
	})
}

// authAdmin guards admin endpoints (admin token only).
func (s *Server) authAdmin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, isAdmin, err := s.authenticate(r)
		if err != nil || !isAdmin {
			s.auditAuthFail(r, "admin token required")
			s.writeErr(w, r, protocol.ErrForbidden)
			return
		}
		next(w, r)
	})
}

func (s *Server) auditAuthFail(r *http.Request, reason string) {
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), Action: protocol.AuditAuthFail, Target: r.URL.Path,
		IP: clientIP(r), Meta: map[string]any{"reason": reason},
	})
}

// clientIP extracts the peer address; proxy headers are a P1 concern (design §17.1).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---- rate limiting (design §17) ----

// RateLimiter is a lazy-refill token bucket keyed by user id. It limiter
// guards turn starts, not read APIs.
type RateLimiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	buckets map[string]*bucket
	trimmed time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter builds a per-user turn limiter (perMin <= 0 falls back to 60).
func NewRateLimiter(perMin int) *RateLimiter {
	if perMin <= 0 {
		perMin = 60
	}
	return &RateLimiter{
		rate:    float64(perMin) / 60.0,
		burst:   10,
		buckets: map[string]*bucket{},
	}
}

// Allow consumes one token for key, refilling lazily.
func (l *RateLimiter) Allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	// Bound memory: drop stale buckets when the map grows too large.
	if len(l.buckets) > 10000 && now.Sub(l.trimmed) > time.Minute {
		l.buckets = map[string]*bucket{}
		l.trimmed = now
	}
	b := l.buckets[key]
	if b == nil {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// rateLimitTurn rejects the request when the user's turn budget is spent.
// Returns true when the request must be rejected.
func (s *Server) rateLimitTurn(w http.ResponseWriter, r *http.Request, userID string) bool {
	if s.limiter != nil && !s.limiter.Allow(userID) {
		s.writeErr(w, r, protocol.ErrRateLimited)
		return true
	}
	return false
}
