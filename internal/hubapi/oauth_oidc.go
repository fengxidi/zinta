package hubapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// OIDCOAuth configures generic OIDC login (Keycloak et al.),
// see design: oidc-auth-design.md. Enabled when Issuer and ClientID are set.
type OIDCOAuth struct {
	Issuer       string // e.g. https://sso.corp.pony.ai/realms/pony
	ClientID     string
	ClientSecret string
	DisplayName  string // login button label, default "SSO"
}

// oidcDiscoveryTTL bounds how long the discovery document is cached.
const oidcDiscoveryTTL = time.Hour

// oidcEndpoints is the subset of the discovery document we consume.
type oidcEndpoints struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
}

// oidcProvider implements oauthProvider for any standard OIDC provider
// (authorization code flow + PKCE + nonce; claims come from the id_token).
type oidcProvider struct {
	cfg OIDCOAuth

	mu        sync.Mutex
	endpoints *oidcEndpoints
	fetchedAt time.Time
}

func newOIDCProvider(cfg OIDCOAuth) *oidcProvider {
	cfg.Issuer = strings.TrimSuffix(cfg.Issuer, "/")
	return &oidcProvider{cfg: cfg}
}

func (p *oidcProvider) Name() string { return "oidc" }

// discover lazily loads and caches the discovery document; failures are not
// cached so a temporarily unreachable Keycloak recovers on the next attempt.
func (p *oidcProvider) discover(ctx context.Context) (*oidcEndpoints, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.endpoints != nil && time.Since(p.fetchedAt) < oidcDiscoveryTTL {
		return p.endpoints, nil
	}
	docURL := p.cfg.Issuer + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, docURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oidc: discovery: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc: discovery returned %s", resp.Status)
	}
	var eps oidcEndpoints
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&eps); err != nil {
		return nil, fmt.Errorf("oidc: discovery decode: %w", err)
	}
	if eps.AuthorizationEndpoint == "" || eps.TokenEndpoint == "" {
		return nil, errors.New("oidc: discovery document is missing endpoints")
	}
	if eps.Issuer == "" {
		eps.Issuer = p.cfg.Issuer
	}
	p.endpoints = &eps
	p.fetchedAt = time.Now()
	return p.endpoints, nil
}

// AuthorizeURL builds the authorization redirect (scope openid profile email,
// PKCE S256, nonce).
func (p *oidcProvider) AuthorizeURL(ctx context.Context, state, nonce, codeChallenge, redirectURI string) (string, error) {
	eps, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", "openid profile email")
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	return eps.AuthorizationEndpoint + "?" + q.Encode(), nil
}

// FetchIdentity exchanges the code at the token endpoint (with the PKCE
// verifier and client secret) and validates the returned id_token claims.
func (p *oidcProvider) FetchIdentity(ctx context.Context, code, codeVerifier, nonce, redirectURI string) (oauthIdentity, error) {
	eps, err := p.discover(ctx)
	if err != nil {
		return oauthIdentity{}, err
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", p.cfg.ClientID)
	form.Set("client_secret", p.cfg.ClientSecret)
	form.Set("code_verifier", codeVerifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, eps.TokenEndpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return oauthIdentity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return oauthIdentity{}, fmt.Errorf("oidc: token endpoint: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oauthIdentity{}, fmt.Errorf("oidc: token endpoint returned %s", resp.Status)
	}
	var tok struct {
		IDToken          string `json:"id_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil {
		return oauthIdentity{}, fmt.Errorf("oidc: token decode: %w", err)
	}
	if tok.IDToken == "" {
		return oauthIdentity{}, fmt.Errorf("oidc: no id_token in token response (error=%q %q)",
			tok.Error, tok.ErrorDescription)
	}
	claims, err := p.validateIDToken(tok.IDToken, eps.Issuer, nonce)
	if err != nil {
		return oauthIdentity{}, err
	}
	login := claims.PreferredUsername
	if login == "" {
		if at := strings.IndexByte(claims.Email, '@'); at > 0 {
			login = claims.Email[:at]
		}
	}
	if login == "" {
		login = claims.Subject
	}
	return oauthIdentity{
		Issuer:  eps.Issuer,
		Subject: claims.Subject,
		Login:   login,
		Display: claims.Name,
	}, nil
}

// idTokenClaims is the subset of standard claims we consume.
type idTokenClaims struct {
	Issuer            string          `json:"iss"`
	Subject           string          `json:"sub"`
	Audience          json.RawMessage `json:"aud"`
	Expiry            int64           `json:"exp"`
	Nonce             string          `json:"nonce"`
	PreferredUsername string          `json:"preferred_username"`
	Email             string          `json:"email"`
	Name              string          `json:"name"`
}

func (c *idTokenClaims) audienceContains(clientID string) bool {
	var single string
	if json.Unmarshal(c.Audience, &single) == nil {
		return single == clientID
	}
	var many []string
	if json.Unmarshal(c.Audience, &many) == nil {
		for _, a := range many {
			if a == clientID {
				return true
			}
		}
	}
	return false
}

// validateIDToken decodes the JWT payload and enforces iss / aud / exp /
// nonce. Signature verification is intentionally skipped: the id_token is
// received directly from the token endpoint over TLS, which OIDC Core
// §3.1.3.7 allows as a substitute for signature validation (decision D1,
// design: oidc-auth-design.md).
func (p *oidcProvider) validateIDToken(raw, expectedIssuer, nonce string) (*idTokenClaims, error) {
	claims, err := parseJWTClaims(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errIDTokenInvalid, err)
	}
	if claims.Issuer != expectedIssuer {
		return nil, fmt.Errorf("%w: issuer mismatch", errIDTokenInvalid)
	}
	if !claims.audienceContains(p.cfg.ClientID) {
		return nil, fmt.Errorf("%w: audience does not include client_id", errIDTokenInvalid)
	}
	if claims.Expiry < time.Now().Add(-30*time.Second).Unix() {
		return nil, fmt.Errorf("%w: token expired", errIDTokenInvalid)
	}
	if claims.Nonce != nonce {
		return nil, fmt.Errorf("%w: nonce mismatch", errIDTokenInvalid)
	}
	if claims.Subject == "" {
		return nil, fmt.Errorf("%w: missing sub claim", errIDTokenInvalid)
	}
	return claims, nil
}

// parseJWTClaims decodes the header and payload of a JWT. The header's alg
// claim is checked to reject "none" and symmetric "HS*" algorithms which
// could be used for confusion attacks; full signature verification remains
// the responsibility of the TLS-protected token endpoint (see validateIDToken).
func parseJWTClaims(raw string) (*idTokenClaims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, errors.New("not a JWT")
	}
	// Check the algorithm header to prevent alg=none and HS* attacks.
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("bad JWT header: %w", err)
	}
	var header struct {
		Alg string `json:"alg"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, fmt.Errorf("bad JWT header: %w", err)
	}
	if header.Alg == "none" || strings.HasPrefix(header.Alg, "HS") {
		return nil, fmt.Errorf("unsupported JWT algorithm: %s", header.Alg)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		payload, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, fmt.Errorf("bad JWT payload: %w", err)
		}
	}
	var claims idTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("bad JWT claims: %w", err)
	}
	return &claims, nil
}
