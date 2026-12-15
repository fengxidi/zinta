package hubapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agentregistry/internal/auth"
	"agentregistry/internal/protocol"
)

// OAuth 2.1 authorization-code + PKCE for MCP clients (design §8.2).
//
// The hub doubles as the authorization server for its own /mcp endpoint, the
// way the T3 reference implementation does it: a client discovers the
// metadata, registers dynamically, sends the user through /oauth/authorize
// (consent page or a pre-authenticated request), exchanges the code at
// /oauth/token and then presents the access token as a plain Bearer on /mcp.
// Static API keys keep working unchanged.

const oauthMaxRedirectURIs = 10

// issuer returns the public base URL used in discovery documents. Behind a
// TLS-terminating proxy the forwarded scheme decides.
func (s *Server) issuer(r *http.Request) string {
	if s.externalURL != "" {
		return strings.TrimSuffix(s.externalURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p == "https" || p == "http" {
		scheme = p
	}
	return scheme + "://" + r.Host
}

// handleOAuthMetadata implements RFC 8414 authorization-server metadata.
func (s *Server) handleOAuthMetadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.issuer(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                issuer + "/oauth/authorize",
		"token_endpoint":                        issuer + "/oauth/token",
		"registration_endpoint":                 issuer + "/oauth/register",
		"revocation_endpoint":                   issuer + "/oauth/revoke",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{protocol.OAuthGrantType},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      protocol.MCPToolScopes(),
		"service_documentation":                 issuer + "/docs/usage.md",
	})
}

// handleOAuthResourceMetadata implements RFC 9728 protected-resource
// metadata so MCP clients can find the authorization server from a bare 401.
func (s *Server) handleOAuthResourceMetadata(w http.ResponseWriter, r *http.Request) {
	issuer := s.issuer(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 issuer + "/mcp",
		"authorization_servers":    []string{issuer},
		"scopes_supported":         protocol.MCPToolScopes(),
		"bearer_methods_supported": []string{"header"},
		"resource_documentation":   issuer + "/docs/usage.md",
	})
}

type oauthRegisterRequest struct {
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

type oauthRegisterResponse struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	Scope                   string   `json:"scope"`
}

// handleOAuthRegister implements RFC 7591 dynamic client registration for
// public clients (no secret; PKCE is mandatory).
func (s *Server) handleOAuthRegister(w http.ResponseWriter, r *http.Request) {
	var req oauthRegisterRequest
	if err := readJSON(w, r, &req); err != nil {
		s.writeErr(w, r, err)
		return
	}
	name := strings.TrimSpace(req.ClientName)
	if name == "" {
		name = "mcp-client"
	}
	if len(name) > 200 {
		s.writeErr(w, r, fmt.Errorf("%w: client_name exceeds 200 characters", protocol.ErrBadRequest))
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > oauthMaxRedirectURIs {
		s.writeErr(w, r, fmt.Errorf("%w: redirect_uris must hold 1..%d entries", protocol.ErrBadRequest, oauthMaxRedirectURIs))
		return
	}
	for _, raw := range req.RedirectURIs {
		if err := validateRedirectURI(raw); err != nil {
			s.writeErr(w, r, fmt.Errorf("%w: redirect_uri %q: %v", protocol.ErrBadRequest, raw, err))
			return
		}
	}
	client := protocol.OAuthClient{
		ID:           protocol.NewID("mcpc"),
		Name:         name,
		RedirectURIs: req.RedirectURIs,
		CreatedAt:    protocol.Now(),
	}
	if err := s.st.CreateOAuthClient(r.Context(), client); err != nil {
		s.writeErr(w, r, err)
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), Action: "oauth_client_registered", Target: client.ID,
		IP: clientIP(r), Meta: map[string]any{"name": name, "redirectUris": len(req.RedirectURIs)},
	})
	writeJSON(w, http.StatusCreated, oauthRegisterResponse{
		ClientID:                client.ID,
		ClientName:              name,
		RedirectURIs:            req.RedirectURIs,
		TokenEndpointAuthMethod: "none",
		GrantTypes:              []string{protocol.OAuthGrantType},
		ResponseTypes:           []string{"code"},
		Scope:                   protocol.FormatOAuthScopes(protocol.MCPToolScopes()),
	})
}

// validateRedirectURI accepts https URLs and loopback http URLs (native
// clients), rejecting fragments and relative forms.
func validateRedirectURI(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("not a URL")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("scheme must be https (or http for loopback)")
	}
	if u.Host == "" {
		return fmt.Errorf("missing host")
	}
	if u.Fragment != "" {
		return fmt.Errorf("must not carry a fragment")
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return fmt.Errorf("plain http is only allowed for loopback hosts")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	switch host {
	case "127.0.0.1", "::1", "localhost":
		return true
	}
	return false
}

// authorizeParams is the validated /oauth/authorize input.
type authorizeParams struct {
	client      protocol.OAuthClient
	redirectURI string
	challenge   string
	scope       string
	state       string
}

func (s *Server) parseAuthorize(r *http.Request) (authorizeParams, error) {
	q := r.URL.Query()
	clientID := q.Get("client_id")
	if clientID == "" {
		return authorizeParams{}, fmt.Errorf("%w: client_id is required", protocol.ErrBadRequest)
	}
	client, err := s.st.OAuthClientByID(r.Context(), clientID)
	if err != nil {
		return authorizeParams{}, fmt.Errorf("%w: unknown client_id", protocol.ErrBadRequest)
	}
	redirect := q.Get("redirect_uri")
	if !client.AllowsRedirect(redirect) {
		return authorizeParams{}, fmt.Errorf("%w: redirect_uri is not registered for this client", protocol.ErrBadRequest)
	}
	if rt := q.Get("response_type"); rt != "code" {
		return authorizeParams{}, fmt.Errorf("%w: response_type must be code", protocol.ErrBadRequest)
	}
	if m := q.Get("code_challenge_method"); m != "S256" {
		return authorizeParams{}, fmt.Errorf("%w: code_challenge_method must be S256", protocol.ErrBadRequest)
	}
	challenge := q.Get("code_challenge")
	if len(challenge) < 43 || len(challenge) > 128 {
		return authorizeParams{}, fmt.Errorf("%w: code_challenge must be 43..128 characters", protocol.ErrBadRequest)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(challenge); err != nil || len(raw) != sha256.Size {
		return authorizeParams{}, fmt.Errorf("%w: code_challenge is not a base64url SHA-256 digest", protocol.ErrBadRequest)
	}
	scope, err := protocol.ValidateOAuthScope(q.Get("scope"))
	if err != nil {
		return authorizeParams{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
	}
	return authorizeParams{
		client: client, redirectURI: redirect, challenge: challenge,
		scope: scope, state: q.Get("state"),
	}, nil
}

// handleOAuthAuthorize issues an authorization code. When the request is
// pre-authenticated (Authorization header or ?access_token=, both carrying an
// API key) the redirect happens immediately; otherwise a small consent page
// asks for an API token, because the hub keeps no browser sessions.
func (s *Server) handleOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	p, err := s.parseAuthorize(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	raw := ""
	if h := r.Header.Get("Authorization"); h != "" {
		raw, _ = auth.BearerToken(h)
	} else if t := r.URL.Query().Get("access_token"); t != "" {
		raw = t
	}
	if raw != "" {
		u, err := s.authorizeUser(r, raw)
		if err != nil {
			s.writeErr(w, r, err)
			return
		}
		s.redirectWithCode(w, r, p, u)
		return
	}
	s.writeConsentPage(w, p)
}

// authorizeUser validates an API key presented to the authorize endpoint and
// returns its user. Runner keys and the admin token cannot authorize MCP
// clients: an access token must belong to a real user row, because the MCP
// request later resolves the token owner's visibility and disabled state.
func (s *Server) authorizeUser(r *http.Request, raw string) (protocol.User, error) {
	if !auth.LooksLikeToken(raw) {
		return protocol.User{}, protocol.ErrUnauthorized
	}
	key, err := s.st.APIKeyByHash(r.Context(), auth.Hash(raw))
	if err != nil || key.Scope != protocol.ScopeUser {
		return protocol.User{}, protocol.ErrUnauthorized
	}
	u, err := s.st.UserByID(r.Context(), key.UserID)
	if err != nil || u.IsDisabled {
		return protocol.User{}, protocol.ErrUnauthorized
	}
	return u, nil
}

func (s *Server) redirectWithCode(w http.ResponseWriter, r *http.Request, p authorizeParams, u protocol.User) {
	code, hash, err := newOAuthCode()
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	now := protocol.Now()
	rec := protocol.OAuthCode{
		Hash: hash, ClientID: p.client.ID, UserID: u.ID, Scope: p.scope,
		CodeChallenge: p.challenge, RedirectURI: p.redirectURI,
		CreatedAt: now, ExpiresAt: now.Add(protocol.OAuthCodeTTL),
	}
	if err := s.st.CreateOAuthCode(r.Context(), rec); err != nil {
		s.writeErr(w, r, err)
		return
	}
	target, err := url.Parse(p.redirectURI)
	if err != nil {
		s.writeErr(w, r, protocol.ErrBadRequest)
		return
	}
	q := target.Query()
	q.Set("code", code)
	if p.state != "" {
		q.Set("state", p.state)
	}
	target.RawQuery = q.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target.String(), http.StatusFound)
}

// writeConsentPage renders the minimal approval form. No session cookie
// exists, so the form asks for an API token instead of a password.
func (s *Server) writeConsentPage(w http.ResponseWriter, p authorizeParams) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><meta charset=utf-8><title>Authorize MCP client</title>")
	b.WriteString("<style>body{font:15px/1.5 system-ui,sans-serif;max-width:560px;margin:48px auto;padding:0 20px;color:#1f2328}")
	b.WriteString("label{display:block;margin:16px 0 4px;font-weight:600}input[type=password]{width:100%;padding:8px;box-sizing:border-box}")
	b.WriteString("button{margin-top:20px;padding:9px 18px;font-size:15px;cursor:pointer}code{background:#f6f8fa;padding:1px 5px;border-radius:4px}")
	b.WriteString(".muted{color:#57606a;font-size:13px}</style></head><body>")
	b.WriteString("<h2>Authorize “" + html.EscapeString(p.client.Name) + "”</h2>")
	b.WriteString("<p>This MCP client wants to act on your behalf with GATEWAY scope <code>" + html.EscapeString(p.scope) + "</code>.</p>")
	b.WriteString(`<form method="post" action="/oauth/approve">`)
	for name, value := range map[string]string{
		"client_id": p.client.ID, "redirect_uri": p.redirectURI,
		"code_challenge": p.challenge, "scope": p.scope, "state": p.state,
	} {
		if value == "" {
			continue
		}
		fmt.Fprintf(&b, `<input type="hidden" name="%s" value="%s">`, name, html.EscapeString(value))
	}
	b.WriteString(`<label for="token">API token</label>`)
	b.WriteString(`<input id="token" name="token" type="password" autocomplete="off" required placeholder="agt_…">`)
	b.WriteString(`<p class="muted">Create one with <code>agentctl api-key create</code>. Nothing is stored except the resulting grant.</p>`)
	b.WriteString(`<button type="submit">Authorize</button></form></body></html>`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// handleOAuthApprove handles the consent form post.
func (s *Server) handleOAuthApprove(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		s.writeErr(w, r, fmt.Errorf("%w: invalid form body", protocol.ErrBadRequest))
		return
	}
	// Reuse parseAuthorize by rewriting the query: the form carries the same
	// parameters the browser came with.
	r.URL.RawQuery = url.Values{
		"client_id":             {r.PostForm.Get("client_id")},
		"redirect_uri":          {r.PostForm.Get("redirect_uri")},
		"response_type":         {"code"},
		"code_challenge":        {r.PostForm.Get("code_challenge")},
		"code_challenge_method": {"S256"},
		"scope":                 {r.PostForm.Get("scope")},
		"state":                 {r.PostForm.Get("state")},
	}.Encode()
	p, err := s.parseAuthorize(r)
	if err != nil {
		s.writeErr(w, r, err)
		return
	}
	u, err := s.authorizeUser(r, r.PostForm.Get("token"))
	if err != nil {
		s.auditAuthFail(r, "oauth consent: invalid token")
		s.writeErr(w, r, protocol.ErrUnauthorized)
		return
	}
	s.redirectWithCode(w, r, p, u)
}

type oauthTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
	Scope       string `json:"scope"`
}

// handleOAuthToken exchanges an authorization code (PKCE) for an access token.
func (s *Server) handleOAuthToken(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	form := map[string]string{}
	if ct := r.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/json") {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeOAuthError(w, "invalid_request", "invalid JSON body")
			return
		}
		form = body
	} else {
		if err := r.ParseForm(); err != nil {
			writeOAuthError(w, "invalid_request", "invalid form body")
			return
		}
		for k := range r.PostForm {
			form[k] = r.PostForm.Get(k)
		}
	}
	if form["grant_type"] != protocol.OAuthGrantType {
		writeOAuthError(w, "unsupported_grant_type", "only authorization_code is supported")
		return
	}
	code, clientID, redirect := form["code"], form["client_id"], form["redirect_uri"]
	verifier := form["code_verifier"]
	if code == "" || clientID == "" || redirect == "" || verifier == "" {
		writeOAuthError(w, "invalid_request", "code, client_id, redirect_uri and code_verifier are required")
		return
	}
	if len(verifier) < 43 || len(verifier) > 128 {
		writeOAuthError(w, "invalid_request", "code_verifier must be 43..128 characters")
		return
	}
	rec, err := s.st.ConsumeOAuthCode(r.Context(), auth.Hash(code), protocol.Now())
	if err != nil {
		writeOAuthError(w, "invalid_grant", "authorization code is unknown, expired or already used")
		return
	}
	if rec.ClientID != clientID || rec.RedirectURI != redirect {
		writeOAuthError(w, "invalid_grant", "client_id or redirect_uri does not match the code")
		return
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(challenge), []byte(rec.CodeChallenge)) != 1 {
		writeOAuthError(w, "invalid_grant", "code_verifier does not match code_challenge")
		return
	}
	plain, hash, err := newOAuthToken()
	if err != nil {
		writeOAuthError(w, "server_error", "could not mint a token")
		return
	}
	now := protocol.Now()
	tok := protocol.OAuthToken{
		Hash: hash, ClientID: rec.ClientID, UserID: rec.UserID, Scope: rec.Scope,
		CreatedAt: now, ExpiresAt: now.Add(protocol.OAuthTokenTTL),
	}
	if err := s.st.CreateOAuthToken(r.Context(), tok); err != nil {
		writeOAuthError(w, "server_error", "could not persist the token")
		return
	}
	s.audit(protocol.AuditEntry{
		At: protocol.Now(), UserID: rec.UserID, Action: "oauth_token_issued",
		Target: rec.ClientID, IP: clientIP(r), Meta: map[string]any{"scope": rec.Scope},
	})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, oauthTokenResponse{
		AccessToken: plain, TokenType: "Bearer",
		ExpiresIn: int64(protocol.OAuthTokenTTL / time.Second), Scope: rec.Scope,
	})
}

// handleOAuthRevoke implements RFC 7009 token revocation.
func (s *Server) handleOAuthRevoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, "invalid_request", "invalid form body")
		return
	}
	if token := r.PostForm.Get("token"); token != "" {
		// Revocation of an unknown token is not an error (RFC 7009 §2.2).
		_ = s.st.RevokeOAuthToken(r.Context(), auth.Hash(token), protocol.Now())
	}
	w.WriteHeader(http.StatusOK)
}

func writeOAuthError(w http.ResponseWriter, code, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": description})
}

// newOAuthCode mints an opaque authorization code and its stored hash.
func newOAuthCode() (plain, hash string, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", err
	}
	plain = base64.RawURLEncoding.EncodeToString(b[:])
	return plain, auth.Hash(plain), nil
}

// newOAuthToken mints an MCP access token and its stored hash.
func newOAuthToken() (plain, hash string, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", err
	}
	plain = protocol.OAuthTokenPrefix + base64.RawURLEncoding.EncodeToString(b[:])
	return plain, auth.Hash(plain), nil
}

// mcpChallengeWriter adds the RFC 9728 challenge to 401 responses on /mcp.
type mcpChallengeWriter struct {
	http.ResponseWriter
	issuer string
}

func (w *mcpChallengeWriter) WriteHeader(code int) {
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate",
			`Bearer resource_metadata="`+w.issuer+`/.well-known/oauth-protected-resource"`)
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *mcpChallengeWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
