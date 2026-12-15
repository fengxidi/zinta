package e2e

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agentregistry/internal/protocol"
)

// noRedirectClient never follows redirects: the authorization code lives in
// the Location header.
func noRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

// registerOAuthClient dynamically registers a public MCP client.
func (h *harness) registerOAuthClient(t *testing.T, name string, redirects ...string) string {
	t.Helper()
	body := fmt.Sprintf(`{"client_name":%q,"redirect_uris":%q}`, name, redirects)
	res, err := http.Post(h.srv.URL+"/oauth/register", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("register client: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("register client: %d %s", res.StatusCode, raw)
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatalf("decode registration: %v", err)
	}
	return out.ClientID
}

// pkcePair returns a verifier and its S256 challenge.
func pkcePair(t *testing.T) (verifier, challenge string) {
	t.Helper()
	verifier = "e2e-verifier-" + protocol.NewID("v") // 43+ chars? padded below
	for len(verifier) < 43 {
		verifier += "0"
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

// authorizeOAuth runs the browser leg of the flow and returns the code.
func (h *harness) authorizeOAuth(t *testing.T, clientID, redirect, scope, challenge string) string {
	t.Helper()
	q := url.Values{
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {scope},
		"state":                 {"xyz"},
	}
	req, err := http.NewRequest(http.MethodGet, h.srv.URL+"/oauth/authorize?"+q.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+h.userToken)
	res, err := noRedirectClient().Do(req)
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusFound {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("authorize: %d %s", res.StatusCode, raw)
	}
	loc, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatalf("authorize location: %v", err)
	}
	if got := loc.Query().Get("state"); got != "xyz" {
		t.Fatalf("state = %q, want xyz", got)
	}
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatal("authorize did not return a code")
	}
	return code
}

// exchangeOAuthCode trades a code for an access token.
func (h *harness) exchangeOAuthCode(t *testing.T, clientID, redirect, code, verifier string) (string, int) {
	t.Helper()
	form := url.Values{
		"grant_type":    {protocol.OAuthGrantType},
		"code":          {code},
		"client_id":     {clientID},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	}
	res, err := noRedirectClient().PostForm(h.srv.URL+"/oauth/token", form)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		return string(raw), res.StatusCode
	}
	var out struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if out.TokenType != "Bearer" || !strings.HasPrefix(out.AccessToken, protocol.OAuthTokenPrefix) {
		t.Fatalf("unexpected token response: %s", raw)
	}
	return out.AccessToken, res.StatusCode
}

// loginOAuth runs the whole flow and returns an MCP access token.
func (h *harness) loginOAuth(t *testing.T, scope string) string {
	t.Helper()
	redirect := "http://127.0.0.1:8976/callback"
	clientID := h.registerOAuthClient(t, "e2e-mcp", redirect)
	verifier, challenge := pkcePair(t)
	code := h.authorizeOAuth(t, clientID, redirect, scope, challenge)
	token, status := h.exchangeOAuthCode(t, clientID, redirect, code, verifier)
	if status != http.StatusOK {
		t.Fatalf("token exchange: %d %s", status, token)
	}
	return token
}

// TestOAuthMCPFlow: discovery → registration → PKCE authorize → token →
// MCP tools, plus replay and verifier failures (design §8.2).
func TestOAuthMCPFlow(t *testing.T) {
	h := newHarness(t)
	ag := h.registerMock("oauth")

	// Discovery metadata must point at the hub itself.
	res, err := http.Get(h.srv.URL + "/.well-known/oauth-authorization-server")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("metadata: %d", res.StatusCode)
	}
	for _, want := range []string{`"issuer":"` + h.srv.URL + `"`, `"token_endpoint":"` + h.srv.URL + `/oauth/token"`, `"mcp:read"`, `"S256"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("metadata missing %s: %s", want, raw)
		}
	}
	res, err = http.Get(h.srv.URL + "/.well-known/oauth-protected-resource")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(raw), `"resource":"`+h.srv.URL+`/mcp"`) {
		t.Fatalf("protected-resource metadata: %s", raw)
	}

	// A bare /mcp call advertises the metadata URL.
	res, err = http.Get(h.srv.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /mcp = %d, want 401", res.StatusCode)
	}
	if got := res.Header.Get("WWW-Authenticate"); !strings.Contains(got, "/.well-known/oauth-protected-resource") {
		t.Fatalf("WWW-Authenticate = %q", got)
	}

	// Without a token the authorize endpoint renders the consent page.
	_, browserChallenge := pkcePair(t)
	q := url.Values{
		"client_id":      {h.registerOAuthClient(t, "browser", "http://127.0.0.1:8976/cb")},
		"redirect_uri":   {"http://127.0.0.1:8976/cb"},
		"response_type":  {"code"},
		"code_challenge": {browserChallenge}, "code_challenge_method": {"S256"},
	}
	res, err = http.Get(h.srv.URL + "/oauth/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(raw), "Authorize") {
		t.Fatalf("consent page: %d %s", res.StatusCode, raw)
	}

	// The consent form posts the token and yields a code.
	form := url.Values{
		"token":          {h.userToken},
		"client_id":      {q.Get("client_id")},
		"redirect_uri":   {q.Get("redirect_uri")},
		"code_challenge": {browserChallenge},
		"scope":          {"mcp:chat"},
		"state":          {"consent-state"},
	}
	res, err = noRedirectClient().PostForm(h.srv.URL+"/oauth/approve", form)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("consent approval = %d, want 302", res.StatusCode)
	}
	loc, err := url.Parse(res.Header.Get("Location"))
	if err != nil || loc.Query().Get("code") == "" || loc.Query().Get("state") != "consent-state" {
		t.Fatalf("consent redirect: %v %v", loc, err)
	}

	// Full flow: a scoped token reaches the MCP tools.
	token := h.loginOAuth(t, "mcp:read")
	session := h.connectMCP(t, token)
	list, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	if !contains(names, "list_agents") || !contains(names, "get_agent") {
		t.Fatalf("tools = %v", names)
	}
	getRes, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "get_agent", Arguments: map[string]any{"agent": ag.FQName()},
	})
	if err != nil {
		t.Fatalf("get_agent: %v", err)
	}
	resText := toolText(getRes)
	if !strings.Contains(resText, "oauth") {
		t.Fatalf("get_agent result = %s", resText)
	}

	// Read-only tokens cannot start turns.
	if got := toolError(t, session, "chat", map[string]any{"agent": ag.FQName(), "prompt": "hi"}); !strings.Contains(got, "permission denied") {
		t.Fatalf("read-only chat error = %q", got)
	}

	// OAuth tokens never authenticate the REST API.
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/api/v1/agents", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("REST with oauth token = %d, want 403", res.StatusCode)
	}

	// The admin token is not an identity OAuth tokens can be anchored to.
	_, adminChallenge := pkcePair(t)
	q2 := url.Values{
		"client_id":    {h.registerOAuthClient(t, "admin-attempt", "http://127.0.0.1:8976/cb")},
		"redirect_uri": {"http://127.0.0.1:8976/cb"}, "response_type": {"code"},
		"code_challenge": {adminChallenge}, "code_challenge_method": {"S256"},
		"scope": {"mcp:read"},
	}
	req, _ = http.NewRequest(http.MethodGet, h.srv.URL+"/oauth/authorize?"+q2.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	res, err = noRedirectClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("admin-token authorize = %d, want 401", res.StatusCode)
	}

	// A code is single-use and the verifier must match.
	redirect := "http://127.0.0.1:8976/callback"
	clientID := h.registerOAuthClient(t, "replay", redirect)
	verifier, challenge := pkcePair(t)
	code := h.authorizeOAuth(t, clientID, redirect, "mcp:read", challenge)
	body, status := h.exchangeOAuthCode(t, clientID, redirect, code, "a-different-verifier-that-is-long-enough-000")
	if status != http.StatusBadRequest || !strings.Contains(body, "invalid_grant") {
		t.Fatalf("wrong verifier = %d %s", status, body)
	}
	code = h.authorizeOAuth(t, clientID, redirect, "mcp:read", challenge)
	if _, status := h.exchangeOAuthCode(t, clientID, redirect, code, verifier); status != http.StatusOK {
		t.Fatalf("first exchange failed: %d", status)
	}
	if body, status := h.exchangeOAuthCode(t, clientID, redirect, code, verifier); status != http.StatusBadRequest || !strings.Contains(body, "invalid_grant") {
		t.Fatalf("code replay = %d %s", status, body)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
