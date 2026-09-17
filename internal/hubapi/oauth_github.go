package hubapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"agentregistry/internal/auth"
	"agentregistry/internal/protocol"
)

// GitHubOAuth configures the optional GitHub login (design: github-auth-design.md).
// When ClientID is empty the feature stays off and its endpoints are not mounted.
type GitHubOAuth struct {
	ClientID     string
	ClientSecret string
	// WebBase / APIBase are overridable for tests (defaults: github.com / api.github.com).
	WebBase string
	APIBase string
}

const (
	oauthStateTTL = 10 * time.Minute
	loginCodeTTL  = 60 * time.Second
	maxOAuthState = 5000
)

var ghClient = &http.Client{Timeout: 15 * time.Second}

// githubAuth holds the process-local state of the OAuth dance (single-instance
// hub, same constraint as the WS tables; design §12.2).
type githubAuth struct {
	cfg GitHubOAuth

	mu     sync.Mutex
	states map[string]time.Time    // state -> expiry (one-shot)
	codes  map[string]pendingLogin // one-shot login code -> pending user
}

type pendingLogin struct {
	userID  string
	expires time.Time
}

func newGitHubAuth(cfg GitHubOAuth) *githubAuth {
	if cfg.WebBase == "" {
		cfg.WebBase = "https://github.com"
	}
	if cfg.APIBase == "" {
		cfg.APIBase = "https://api.github.com"
	}
	return &githubAuth{
		cfg:    cfg,
		states: map[string]time.Time{},
		codes:  map[string]pendingLogin{},
	}
}

// ---- handlers ----

// handleGitHubLogin implements GET /api/v1/auth/github/login.
func (s *Server) handleGitHubLogin(w http.ResponseWriter, r *http.Request) {
	state := randomHex(16)
	g := s.github
	g.mu.Lock()
	if len(g.states) > maxOAuthState {
		g.gcLocked()
	}
	g.states[state] = time.Now().Add(oauthStateTTL)
	g.mu.Unlock()

	q := url.Values{}
	q.Set("client_id", g.cfg.ClientID)
	q.Set("redirect_uri", externalBaseURL(r)+"/api/v1/auth/github/callback")
	q.Set("scope", "read:user")
	q.Set("state", state)
	http.Redirect(w, r, g.cfg.WebBase+"/login/oauth/authorize?"+q.Encode(), http.StatusFound)
}

// handleGitHubCallback implements GET /api/v1/auth/github/callback. Every
// failure redirects back to the login page with a short error code.
func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	g := s.github
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		redirectLoginError(w, r, "bad_request")
		return
	}

	// ① One-shot state check (CSRF/replay protection).
	g.mu.Lock()
	exp, ok := g.states[state]
	delete(g.states, state)
	g.mu.Unlock()
	if !ok || time.Now().After(exp) {
		redirectLoginError(w, r, "invalid_state")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	// ② Exchange code for a GitHub access token.
	redirectURI := externalBaseURL(r) + "/api/v1/auth/github/callback"
	ghToken, err := g.exchangeCode(ctx, code, redirectURI)
	if err != nil {
		s.log.Warn("hubapi: github token exchange failed", "err", err)
		redirectLoginError(w, r, "exchange_failed")
		return
	}

	// ③ Fetch the GitHub user profile.
	gh, err := g.fetchUser(ctx, ghToken)
	if err != nil {
		s.log.Warn("hubapi: github user fetch failed", "err", err)
		redirectLoginError(w, r, "user_fetch_failed")
		return
	}

	// ④ Map to a local account.
	user, err := s.upsertGitHubUser(r.Context(), gh)
	if err != nil {
		if errors.Is(err, protocol.ErrConflict) {
			s.log.Warn("hubapi: github login name conflict", "login", gh.Login)
			redirectLoginError(w, r, "name_conflict")
			return
		}
		s.log.Error("hubapi: github user upsert failed", "err", err)
		redirectLoginError(w, r, "internal")
		return
	}
	_ = s.st.AppendAudit(r.Context(), protocol.AuditEntry{
		At: protocol.Now(), UserID: user.ID, Action: protocol.AuditOAuthLogin,
		Target: user.ID, IP: clientIP(r),
		Meta: map[string]any{"login": gh.Login, "githubId": gh.ID},
	})

	// ⑤ Mint a one-shot login code for the frontend exchange.
	loginCode := randomHex(24)
	g.mu.Lock()
	if len(g.codes) > maxOAuthState {
		g.gcLocked()
	}
	g.codes[loginCode] = pendingLogin{userID: user.ID, expires: time.Now().Add(loginCodeTTL)}
	g.mu.Unlock()

	http.Redirect(w, r, "/ui/#/oauth?code="+loginCode, http.StatusFound)
}

// handleGitHubExchange implements POST /api/v1/auth/exchange: trade the
// one-shot code (from the callback redirect) for a regular API token.
func (s *Server) handleGitHubExchange(w http.ResponseWriter, r *http.Request) {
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
	g := s.github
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
		Name:      "github-login",
		TokenHash: hash,
		Scope:     protocol.ScopeUser,
		CreatedAt: protocol.Now(),
	}
	if err := s.st.CreateAPIKey(r.Context(), key); err != nil {
		s.writeErr(w, r, err)
		return
	}
	_ = s.st.AppendAudit(r.Context(), protocol.AuditEntry{
		At: protocol.Now(), UserID: user.ID, Action: protocol.AuditKeyCreated, Target: key.ID,
		IP: clientIP(r), Meta: map[string]any{"name": key.Name, "via": "github"},
	})
	writeJSON(w, http.StatusOK, map[string]any{"token": plain, "user": user})
}

// ---- GitHub API client ----

// ghUser is the subset of GET /user we consume.
type ghUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name"`
}

func (g *githubAuth) exchangeCode(ctx context.Context, code, redirectURI string) (string, error) {
	form := url.Values{}
	form.Set("client_id", g.cfg.ClientID)
	form.Set("client_secret", g.cfg.ClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		g.cfg.WebBase+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := ghClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github token endpoint returned %s", resp.Status)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("github did not return a token (error=%q)", out.Error)
	}
	return out.AccessToken, nil
}

func (g *githubAuth) fetchUser(ctx context.Context, token string) (ghUser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.cfg.APIBase+"/user", nil)
	if err != nil {
		return ghUser{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := ghClient.Do(req)
	if err != nil {
		return ghUser{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ghUser{}, fmt.Errorf("github /user returned %s", resp.Status)
	}
	var u ghUser
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&u); err != nil {
		return ghUser{}, err
	}
	if u.ID == 0 || u.Login == "" {
		return ghUser{}, errors.New("github /user returned an empty profile")
	}
	return u, nil
}

// ---- user mapping ----

// upsertGitHubUser maps a GitHub identity to a local account (design §4.3):
// lookup by github_id first, else create with the lowercased login as name;
// a name occupied by a different identity is refused to prevent impersonation.
func (s *Server) upsertGitHubUser(ctx context.Context, gh ghUser) (protocol.User, error) {
	if u, err := s.st.UserByGitHubID(ctx, gh.ID); err == nil {
		return u, nil
	}
	name := strings.ToLower(gh.Login)
	if existing, err := s.st.UserByName(ctx, name); err == nil {
		if existing.GitHubID != gh.ID {
			return protocol.User{}, fmt.Errorf("%w: user name %q taken", protocol.ErrConflict, name)
		}
		return existing, nil
	}
	u := protocol.User{
		ID:          protocol.NewID("u"),
		Name:        name,
		GitHubID:    gh.ID,
		GitHubLogin: gh.Login,
		CreatedAt:   protocol.Now(),
	}
	if err := s.st.CreateUser(ctx, u); err != nil {
		// Lost a race with a concurrent login: re-read once.
		if existing, e2 := s.st.UserByName(ctx, name); e2 == nil && existing.GitHubID == gh.ID {
			return existing, nil
		}
		return protocol.User{}, err
	}
	return u, nil
}

// ---- helpers ----

// externalBaseURL reconstructs the hub's public URL from the request,
// honouring the reverse proxy's X-Forwarded-Proto.
func externalBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	return scheme + "://" + r.Host
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("hubapi: crypto/rand: %v", err))
	}
	return hex.EncodeToString(b)
}

func redirectLoginError(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/ui/#/login?error="+url.QueryEscape(code), http.StatusFound)
}

// gcLocked drops expired entries; caller must hold g.mu.
func (g *githubAuth) gcLocked() {
	now := time.Now()
	for k, exp := range g.states {
		if now.After(exp) {
			delete(g.states, k)
		}
	}
	for k, p := range g.codes {
		if now.After(p.expires) {
			delete(g.codes, k)
		}
	}
}
