package hubapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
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

var oauthHTTPClient = &http.Client{Timeout: 15 * time.Second}

// githubProvider implements oauthProvider for github.com.
type githubProvider struct {
	cfg GitHubOAuth
}

func newGitHubProvider(cfg GitHubOAuth) *githubProvider {
	if cfg.WebBase == "" {
		cfg.WebBase = "https://github.com"
	}
	if cfg.APIBase == "" {
		cfg.APIBase = "https://api.github.com"
	}
	return &githubProvider{cfg: cfg}
}

func (p *githubProvider) Name() string { return "github" }

// AuthorizeURL builds the github.com authorize redirect; GitHub's OAuth needs
// neither nonce nor PKCE for this confidential server-side flow.
func (p *githubProvider) AuthorizeURL(_ context.Context, state, _, _, redirectURI string) (string, error) {
	q := url.Values{}
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", "read:user")
	q.Set("state", state)
	return p.cfg.WebBase + "/login/oauth/authorize?" + q.Encode(), nil
}

// FetchIdentity exchanges the code for a token and loads the profile.
func (p *githubProvider) FetchIdentity(ctx context.Context, code, _, _, redirectURI string) (oauthIdentity, error) {
	token, err := p.exchangeCode(ctx, code, redirectURI)
	if err != nil {
		return oauthIdentity{}, err
	}
	gh, err := p.fetchUser(ctx, token)
	if err != nil {
		return oauthIdentity{}, err
	}
	return oauthIdentity{
		Subject: strconv.FormatInt(gh.ID, 10),
		Login:   gh.Login,
		Display: gh.Name,
	}, nil
}

// ghUser is the subset of GET /user we consume.
type ghUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Name  string `json:"name"`
}

func (p *githubProvider) exchangeCode(ctx context.Context, code, redirectURI string) (string, error) {
	form := url.Values{}
	form.Set("client_id", p.cfg.ClientID)
	form.Set("client_secret", p.cfg.ClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		p.cfg.WebBase+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTPClient.Do(req)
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

func (p *githubProvider) fetchUser(ctx context.Context, token string) (ghUser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.cfg.APIBase+"/user", nil)
	if err != nil {
		return ghUser{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := oauthHTTPClient.Do(req)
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
