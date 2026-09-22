package hubapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"agentregistry/internal/auth"
	"agentregistry/internal/protocol"
)

// Generic OAuth/OIDC layer shared by all providers (design documents:
// github-auth-design.md, oidc-auth-design.md). Provider specifics live in
// oauth_github.go and oauth_oidc.go.

const (
	oauthStateTTL = 10 * time.Minute
	loginCodeTTL  = 60 * time.Second
	maxOAuthState = 5000
)

// errIDTokenInvalid marks id_token claim-validation failures (OIDC); it maps
// to the "id_token_invalid" login error, other fetch failures to
// "exchange_failed".
var errIDTokenInvalid = errors.New("id_token invalid")

// oauthIdentity is the provider-agnostic result of one authorization.
type oauthIdentity struct {
	Issuer  string // OIDC issuer; empty for GitHub
	Subject string // provider-side unique id (GitHub numeric id / OIDC sub)
	Login   string // name to derive the local account from
	Display string // human display name
}

// oauthProvider is implemented by each external identity provider.
type oauthProvider interface {
	Name() string
	// AuthorizeURL builds the redirect the browser should follow.
	AuthorizeURL(ctx context.Context, state, nonce, codeChallenge, redirectURI string) (string, error)
	// FetchIdentity trades the authorization code for the user identity.
	FetchIdentity(ctx context.Context, code, codeVerifier, nonce, redirectURI string) (oauthIdentity, error)
}

type pendingState struct {
	expires      time.Time
	nonce        string
	codeVerifier string
}

type pendingLogin struct {
	userID  string
	expires time.Time
}

// oauthHub owns the process-local OAuth state shared by all providers
// (single-instance hub, same constraint as the WS tables).
type oauthHub struct {
	providers map[string]oauthProvider
	oidcName  string // display name of the OIDC button (default "SSO")

	mu     sync.Mutex
	states map[string]pendingState
	codes  map[string]pendingLogin
}

func newOAuthHub() *oauthHub {
	return &oauthHub{
		providers: map[string]oauthProvider{},
		states:    map[string]pendingState{},
		codes:     map[string]pendingLogin{},
	}
}

// ---- handlers ----

// handleOAuthLogin implements GET /api/v1/auth/{provider}/login.
func (s *Server) handleOAuthLogin(prov oauthProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g := s.oauth
		state := randomHex(16)
		nonce := randomHex(16)
		verifier := randomHex(32)

		g.mu.Lock()
		if len(g.states) > maxOAuthState {
			g.gcLocked()
		}
		g.states[state] = pendingState{
			expires:      time.Now().Add(oauthStateTTL),
			nonce:        nonce,
			codeVerifier: verifier,
		}
		g.mu.Unlock()

		u, err := prov.AuthorizeURL(r.Context(), state, nonce, s256Challenge(verifier), s.redirectURI(r, prov.Name()))
		if err != nil {
			s.log.Warn("hubapi: oauth authorize url", "provider", prov.Name(), "err", err)
			redirectLoginError(w, r, "provider_unavailable")
			return
		}
		http.Redirect(w, r, u, http.StatusFound)
	}
}

// handleOAuthCallback implements GET /api/v1/auth/{provider}/callback. Every
// failure redirects back to the login page with a short error code.
func (s *Server) handleOAuthCallback(prov oauthProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g := s.oauth
		code := r.URL.Query().Get("code")
		state := r.URL.Query().Get("state")
		if code == "" || state == "" {
			redirectLoginError(w, r, "bad_request")
			return
		}

		// One-shot state check (CSRF/replay protection).
		g.mu.Lock()
		ps, ok := g.states[state]
		delete(g.states, state)
		g.mu.Unlock()
		if !ok || time.Now().After(ps.expires) {
			redirectLoginError(w, r, "invalid_state")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		ident, err := prov.FetchIdentity(ctx, code, ps.codeVerifier, ps.nonce, s.redirectURI(r, prov.Name()))
		if err != nil {
			errCode := "exchange_failed"
			if errors.Is(err, errIDTokenInvalid) {
				errCode = "id_token_invalid"
			}
			s.log.Warn("hubapi: oauth identity fetch failed",
				"provider", prov.Name(), "err", err)
			redirectLoginError(w, r, errCode)
			return
		}

		user, err := s.upsertOAuthUser(r.Context(), prov.Name(), ident)
		if err != nil {
			if errors.Is(err, protocol.ErrConflict) {
				s.log.Warn("hubapi: oauth login name conflict",
					"provider", prov.Name(), "login", ident.Login)
				redirectLoginError(w, r, "name_conflict")
				return
			}
			s.log.Error("hubapi: oauth user upsert failed", "err", err)
			redirectLoginError(w, r, "internal")
			return
		}
		if user.IsDisabled {
			// Disabled accounts cannot sign in via any provider (design: user-sharing-design.md §2.2).
			redirectLoginError(w, r, "account_disabled")
			return
		}
		s.audit(protocol.AuditEntry{
			At: protocol.Now(), UserID: user.ID, Action: protocol.AuditOAuthLogin,
			Target: user.ID, IP: clientIP(r),
			Meta: map[string]any{"provider": prov.Name(), "login": ident.Login, "subject": ident.Subject},
		})

		// Mint a one-shot login code for the frontend exchange.
		loginCode := randomHex(24)
		g.mu.Lock()
		if len(g.codes) > maxOAuthState {
			g.gcLocked()
		}
		g.codes[loginCode] = pendingLogin{userID: user.ID, expires: time.Now().Add(loginCodeTTL)}
		g.mu.Unlock()

		http.Redirect(w, r, "/ui/#/oauth?code="+loginCode, http.StatusFound)
	}
}

// handleExchange implements POST /api/v1/auth/exchange: trade the one-shot
// code (from the callback redirect) for a regular API token.
func (s *Server) handleExchange(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	if req.Code == "" {
		s.writeErr(w, r, fmt.Errorf("%w: code is required", protocol.ErrBadRequest))
		return
	}
	g := s.oauth
	g.mu.Lock()
	p, ok := g.codes[req.Code]
	delete(g.codes, req.Code)
	g.mu.Unlock()
	if !ok || time.Now().After(p.expires) {
		s.writeErr(w, r, fmt.Errorf("%w: login code invalid or expired", protocol.ErrUnauthorized))
		return
	}
	user, err := s.st.UserByID(r.Context(), p.userID)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	plain, hash := auth.NewToken()
	key := protocol.APIKey{
		ID:        protocol.NewID("k"),
		UserID:    user.ID,
		Name:      "oauth-login",
		TokenHash: hash,
		Scope:     protocol.ScopeUser,
		CreatedAt: protocol.Now(),
	}
	if err := s.st.CreateAPIKey(r.Context(), key); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: user.ID, Action: protocol.AuditKeyCreated, Target: key.ID,
		IP: clientIP(r), Meta: map[string]any{"name": key.Name, "via": "oauth"},
	})
	writeJSON(w, http.StatusOK, map[string]any{"token": plain, "user": user})
}

// handleAuthProviders implements GET /api/v1/auth/providers: the login page
// probes this once to decide which buttons to render. Always mounted.
func (s *Server) handleAuthProviders(w http.ResponseWriter, r *http.Request) {
	resp := map[string]any{}
	if s.oauth != nil {
		if _, ok := s.oauth.providers["github"]; ok {
			resp["github"] = map[string]any{"enabled": true}
		}
		if _, ok := s.oauth.providers["oidc"]; ok {
			resp["oidc"] = map[string]any{"enabled": true, "name": s.oauth.oidcName}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleMe implements GET /api/v1/auth/me: returns the current user's info.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":   u.ID,
		"name": u.Name,
	})
}

// ---- user mapping ----

// upsertOAuthUser maps an external identity to a local account: lookup by
// provider identity first, else create with the lowercased login as name;
// a name occupied by a different identity is refused to prevent impersonation.
func (s *Server) upsertOAuthUser(ctx context.Context, provider string, id oauthIdentity) (protocol.User, error) {
	if u, ok := s.lookupOAuthUser(ctx, provider, id); ok {
		return u, nil
	}
	name := strings.ToLower(id.Login)
	if _, err := s.st.UserByName(ctx, name); err == nil {
		return protocol.User{}, fmt.Errorf("%w: user name %q taken", protocol.ErrConflict, name)
	}
	u := protocol.User{
		ID:        protocol.NewID("u"),
		Name:      name,
		CreatedAt: protocol.Now(),
	}
	switch provider {
	case "github":
		if gid, err := strconv.ParseInt(id.Subject, 10, 64); err == nil {
			u.GitHubID = gid
		}
		u.GitHubLogin = id.Login
	case "oidc":
		u.OIDCIssuer = id.Issuer
		u.OIDCSubject = id.Subject
	}
	if err := s.st.CreateUser(ctx, u); err != nil {
		// Lost a race with a concurrent login: re-read once.
		if existing, ok := s.lookupOAuthUser(ctx, provider, id); ok {
			return existing, nil
		}
		return protocol.User{}, err
	}
	return u, nil
}

// lookupOAuthUser finds an existing account linked to the given identity.
func (s *Server) lookupOAuthUser(ctx context.Context, provider string, id oauthIdentity) (protocol.User, bool) {
	switch provider {
	case "github":
		if gid, err := strconv.ParseInt(id.Subject, 10, 64); err == nil {
			if u, err := s.st.UserByGitHubID(ctx, gid); err == nil {
				return u, true
			}
		}
	case "oidc":
		if u, err := s.st.UserByOIDC(ctx, id.Issuer, id.Subject); err == nil {
			return u, true
		}
	}
	return protocol.User{}, false
}

// ---- helpers ----

// externalBaseURL returns the hub's public URL. When ExternalURL is configured
// it takes precedence to prevent Host-header injection; otherwise it falls back
// to the request's TLS info and Host.
func (s *Server) externalBaseURL(r *http.Request) string {
	if s.externalURL != "" {
		return s.externalURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	return scheme + "://" + r.Host
}

func (s *Server) redirectURI(r *http.Request, provider string) string {
	return s.externalBaseURL(r) + "/api/v1/auth/" + provider + "/callback"
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("hubapi: crypto/rand: %v", err))
	}
	return hex.EncodeToString(b)
}

// s256Challenge derives the PKCE S256 challenge from a verifier.
func s256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func redirectLoginError(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/ui/#/login?error="+url.QueryEscape(code), http.StatusFound)
}

// gcLocked drops expired entries; caller must hold g.mu.
func (g *oauthHub) gcLocked() {
	now := time.Now()
	for k, ps := range g.states {
		if now.After(ps.expires) {
			delete(g.states, k)
		}
	}
	for k, p := range g.codes {
		if now.After(p.expires) {
			delete(g.codes, k)
		}
	}
}
