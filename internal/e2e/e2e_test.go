// Package e2e exercises the whole system in-process: a real hub (memstore),
// a real runner driving the mock adapter, the REST client and an MCP client
// (design §11). No MySQL and no external processes are required.
package e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agentregistry/internal/auth"
	"agentregistry/internal/chatrunner"
	"agentregistry/internal/client"
	"agentregistry/internal/hubapi"
	"agentregistry/internal/hubmcp"
	"agentregistry/internal/hubui"
	"agentregistry/internal/hubws"
	"agentregistry/internal/protocol"
	"agentregistry/internal/runner"
	"agentregistry/internal/store"

	_ "agentregistry/internal/adapter/acp"
	_ "agentregistry/internal/adapter/http"
	_ "agentregistry/internal/adapter/mock"
)

const (
	adminToken = "adm-e2e"
	waitBudget = 15 * time.Second
)

// harness wires a hub + optional runner for one test.
type harness struct {
	t         *testing.T
	store     *store.MemStore
	srv       *httptest.Server
	user      protocol.User
	userToken string
	runnerKey string
	client    *client.Client
	ctx       context.Context
}

func newHarness(t *testing.T) *harness {
	return newHarnessGH(t, nil)
}

// newHarnessGH builds a harness with optional GitHub OAuth configuration
// (nil keeps GitHub login disabled).
func newHarnessGH(t *testing.T, gh *hubapi.GitHubOAuth) *harness {
	return newHarnessAuth(t, gh, nil)
}

// newHarnessOIDC builds a harness with an OIDC provider configured.
func newHarnessOIDC(t *testing.T, oidc *hubapi.OIDCOAuth) *harness {
	return newHarnessAuth(t, nil, oidc)
}

// newHarnessAuth builds a harness with optional external login providers
// (both nil keeps GitHub/OIDC login disabled).
func newHarnessAuth(t *testing.T, gh *hubapi.GitHubOAuth, oidc *hubapi.OIDCOAuth) *harness {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := store.NewMem()
	ctx := context.Background()

	h := &harness{t: t, store: st, ctx: ctx}
	h.user, h.userToken = h.seedKey("alice", protocol.ScopeUser)
	_, h.runnerKey = h.seedKeyOnUser(h.user, protocol.ScopeRunner)

	hub := hubws.New(st, log, 8)
	chatr := chatrunner.New(st, hub, log)
	mcpServer := hubmcp.New(st, chatr, log, nil)
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpServer }, nil)
	api := hubapi.New(st, hub, chatr, hubapi.Options{
		AdminToken:  adminToken,
		Logger:      log,
		MCPHandler:  mcpHandler,
		UIHandler:   hubui.Handler(),
		GitHubOAuth: gh,
		OIDCOAuth:   oidc,
	})
	h.srv = httptest.NewServer(api.Handler())
	t.Cleanup(h.srv.Close)
	h.client = client.New(h.srv.URL, h.userToken)
	return h
}

func (h *harness) seedKey(name, scope string) (protocol.User, string) {
	u := protocol.User{ID: protocol.NewID("u"), Name: name, CreatedAt: protocol.Now()}
	if err := h.store.CreateUser(h.ctx, u); err != nil {
		h.t.Fatal(err)
	}
	return h.seedKeyOnUser(u, scope)
}

func (h *harness) seedKeyOnUser(u protocol.User, scope string) (protocol.User, string) {
	plain, hash := auth.NewToken()
	key := protocol.APIKey{
		ID: protocol.NewID("k"), UserID: u.ID, Name: "e2e", TokenHash: hash,
		Scope: scope, CreatedAt: protocol.Now(),
	}
	if err := h.store.CreateAPIKey(h.ctx, key); err != nil {
		h.t.Fatal(err)
	}
	return u, plain
}

// startRunner launches an in-process runner for the seeded user.
func (h *harness) startRunner(ctx context.Context) {
	dir := h.t.TempDir()
	r, err := runner.New(runner.Config{
		HubURL:   h.srv.URL,
		Key:      h.runnerKey,
		StateDir: dir,
		SockPath: filepath.Join(dir, "control.sock"),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	go r.Run(ctx)
}

func (h *harness) registerMock(name string) protocol.Agent {
	h.t.Helper()
	ag, err := h.client.CreateAgent(h.ctx, client.CreateAgentRequest{
		Name:       name,
		Type:       "mock",
		Visibility: protocol.VisibilityPublic,
		Conn: protocol.Conn{
			Mode:   protocol.ConnModeWS,
			Native: map[string]any{"delayMs": 1},
		},
	})
	if err != nil {
		h.t.Fatalf("create agent: %v", err)
	}
	return ag
}

func (h *harness) waitAgentStatus(id, status string) {
	h.t.Helper()
	deadline := time.Now().Add(waitBudget)
	for time.Now().Before(deadline) {
		ag, err := h.client.GetAgent(h.ctx, id)
		if err == nil && ag.Status == status {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatalf("timeout waiting for agent %s to become %s", id, status)
}

func collectText(ctx context.Context, c *client.Client, agentID, prompt string) (protocol.EndFrame, string) {
	var sb strings.Builder
	end, err := c.StreamAgentMessage(ctx, agentID, prompt, "", func(ev protocol.Event) error {
		if ev.Type == protocol.EventText {
			sb.WriteString(ev.Text)
		}
		return nil
	}, nil)
	if err != nil {
		return protocol.EndFrame{}, "ERR: " + err.Error()
	}
	return end, sb.String()
}

// TestFullLifecycle covers registration -> online -> ask -> session resume ->
// sessions list -> disconnect -> reconnect -> unregister cascade.
func TestFullLifecycle(t *testing.T) {
	h := newHarness(t)

	ag := h.registerMock("bot")
	if ag.Status != protocol.StatusOffline {
		t.Fatalf("fresh agent status = %s, want offline", ag.Status)
	}

	runnerCtx, cancelRunner := context.WithCancel(context.Background())
	defer cancelRunner()
	h.startRunner(runnerCtx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	// Single turn.
	end, text := collectText(h.ctx, h.client, ag.ID, "hello")
	if end.Status != protocol.EndDone {
		t.Fatalf("turn status = %s (%s)", end.Status, end.Error)
	}
	if !strings.Contains(text, "echo: hello") {
		t.Fatalf("reply = %q, want echo", text)
	}
	if end.SessionID == "" {
		t.Fatal("end frame missing sessionId")
	}

	// Continue on the same session: the mock echoes the resumed native id.
	end2, err := h.client.StreamSessionMessage(h.ctx, end.SessionID, "again", func(ev protocol.Event) error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if end2.Status != protocol.EndDone || end2.SessionID != end.SessionID {
		t.Fatalf("resume end frame = %+v", end2)
	}
	sess, err := h.client.GetSession(h.ctx, end.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Turns != 2 {
		t.Fatalf("session turns = %d, want 2", sess.Turns)
	}
	if !strings.Contains(sess.NativeSessionID, "mocksess") {
		t.Fatalf("native session id not backfilled: %q", sess.NativeSessionID)
	}

	// Session list shows it.
	page, err := h.client.ListSessions(h.ctx, ag.ID, 10, "")
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("session list: %d items, err %v", len(page.Items), err)
	}

	// Disconnect: the agent must flip offline.
	cancelRunner()
	h.waitAgentStatus(ag.ID, protocol.StatusOffline)

	// Reconnect with the same runner id restores the claim.
	runnerCtx2, cancelRunner2 := context.WithCancel(context.Background())
	defer cancelRunner2()
	h.startRunner(runnerCtx2)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	// Unregister with active sessions needs force.
	if err := h.client.DeleteAgent(h.ctx, ag.ID, false); err == nil {
		t.Fatal("delete without force should conflict")
	} else if !client.IsCode(err, protocol.CodeConflict) {
		t.Fatalf("delete without force: %v", err)
	}
	if err := h.client.DeleteAgent(h.ctx, ag.ID, true); err != nil {
		t.Fatalf("forced delete: %v", err)
	}
	if _, err := h.client.GetAgent(h.ctx, ag.ID); err == nil {
		t.Fatal("agent still visible after delete")
	}
	// Sessions were cascaded away.
	if _, err := h.client.GetSession(h.ctx, end.SessionID); err == nil {
		t.Fatal("session survived cascade delete")
	}
}

// TestOfflineAgentRejected ensures turns fail fast with agent_offline.
func TestOfflineAgentRejected(t *testing.T) {
	h := newHarness(t)
	ag := h.registerMock("idle")
	_, err := h.client.StreamAgentMessage(h.ctx, ag.ID, "hi", "", nil, nil)
	if err == nil || !client.IsCode(err, protocol.CodeAgentOffline) {
		t.Fatalf("want agent_offline, got %v", err)
	}
}

// TestMCPTools drives the registry through a real MCP client.
func TestMCPTools(t *testing.T) {
	h := newHarness(t)

	ag := h.registerMock("mcp-bot")
	runnerCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.startRunner(runnerCtx)
	h.waitAgentStatus(ag.ID, protocol.StatusOnline)

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil)
	hc := &http.Client{Transport: &authTransport{base: http.DefaultTransport, token: h.userToken}}
	session, err := mcpClient.Connect(h.ctx, &mcp.StreamableClientTransport{Endpoint: h.srv.URL + "/mcp", HTTPClient: hc}, nil)
	if err != nil {
		t.Fatalf("mcp connect: %v", err)
	}
	defer session.Close()

	// list_agents
	res, err := session.CallTool(h.ctx, &mcp.CallToolParams{Name: "list_agents", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("list_agents: %v", err)
	}
	listText := toolText(res)
	if !strings.Contains(listText, "alice/mcp-bot") {
		t.Fatalf("list_agents output missing agent: %s", listText)
	}

	// chat
	res, err = session.CallTool(h.ctx, &mcp.CallToolParams{
		Name: "chat", Arguments: map[string]any{"agent": "alice/mcp-bot", "prompt": "hello mcp"},
	})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	chatText := toolText(res)
	if !strings.Contains(chatText, "echo: hello mcp") {
		t.Fatalf("chat output: %s", chatText)
	}

	// The reply carries a sessionId for continuation (design §8).
	var out struct {
		Result    string `json:"result"`
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal([]byte(chatText), &out); err == nil && out.SessionID != "" {
		res, err = session.CallTool(h.ctx, &mcp.CallToolParams{
			Name: "chat",
			Arguments: map[string]any{
				"agent": "alice/mcp-bot", "prompt": "second", "sessionId": out.SessionID,
			},
		})
		if err != nil {
			t.Fatalf("chat resume: %v", err)
		}
		if !strings.Contains(toolText(res), "resumed") {
			t.Fatalf("chat resume output: %s", toolText(res))
		}
	} else {
		t.Fatalf("chat output not parseable: %s", chatText)
	}
}

// TestHTTPDirectAgent runs a hub-executed http-direct agent against a mock
// OpenAI-compatible SSE endpoint (design §6.5, M3 acceptance).
func TestHTTPDirectAgent(t *testing.T) {
	h := newHarness(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi \"}}]}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"there\"}}]}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	ag, err := h.client.CreateAgent(h.ctx, client.CreateAgentRequest{
		Name:       "remote",
		Type:       "http",
		Visibility: protocol.VisibilityPublic,
		Conn: protocol.Conn{
			Mode:     protocol.ConnModeHTTP,
			Endpoint: upstream.URL,
			Native:   map[string]any{"model": "test-model"},
		},
	})
	if err != nil {
		t.Fatalf("register http-direct agent: %v", err)
	}

	end, text := collectText(h.ctx, h.client, ag.ID, "ping")
	if end.Status != protocol.EndDone {
		t.Fatalf("turn status = %s (%s)", end.Status, end.Error)
	}
	if text != "hi there" {
		t.Fatalf("reply = %q, want %q", text, "hi there")
	}

	// Live check goes through Detect (/health).
	check, err := h.client.CheckAgent(h.ctx, ag.ID)
	if err != nil || !check.OK {
		t.Fatalf("check: %+v, %v", check, err)
	}
}

// TestUIServed verifies the embedded management console is served under /ui.
func TestUIServed(t *testing.T) {
	h := newHarness(t)

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noRedirect.Get(h.srv.URL + "/ui")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMovedPermanently && res.StatusCode != http.StatusFound && res.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("/ui status = %d, want redirect", res.StatusCode)
	}
	if loc := res.Header.Get("Location"); loc != "/ui/" {
		t.Fatalf("/ui redirects to %q, want /ui/", loc)
	}

	res2, err := http.Get(h.srv.URL + "/ui/")
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("/ui/ status = %d", res2.StatusCode)
	}
	if ct := res2.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("/ui/ content-type = %q", ct)
	}
	body, _ := io.ReadAll(io.LimitReader(res2.Body, 1<<20))
	if !strings.Contains(string(body), "Agent Registry") {
		t.Fatal("/ui/ does not look like the console HTML")
	}
	// The console itself carries no data; APIs stay authenticated.
	res3, err := http.Get(h.srv.URL + "/api/v1/agents")
	if err != nil {
		t.Fatal(err)
	}
	res3.Body.Close()
	if res3.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/v1/agents = %d, want 401", res3.StatusCode)
	}
}

// authTransport attaches the bearer token to every MCP request.
type authTransport struct {
	base    http.RoundTripper
	token   string
	agentID string
}

func (a *authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.Header.Set("Authorization", "Bearer "+a.token)
	if a.agentID != "" {
		r2.Header.Set(protocol.MCPAgentIDHeader, a.agentID)
	}
	return a.base.RoundTrip(r2)
}

func toolText(res *mcp.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

// ---- GitHub OAuth (design: github-auth-design.md) ----

func newNoRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// mockGitHub simulates the two GitHub endpoints used by the OAuth flow.
func mockGitHub(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("client_id") != "test-client" || r.Form.Get("client_secret") != "test-secret" || r.Form.Get("code") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"bad_credentials"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"gho_mock_token"}`)
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gho_mock_token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":4242,"login":"OctoCat","name":"Octo Cat"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func githubOAuthFor(ghSrv *httptest.Server) *hubapi.GitHubOAuth {
	return &hubapi.GitHubOAuth{
		ClientID:     "test-client",
		ClientSecret: "test-secret",
		WebBase:      ghSrv.URL,
		APIBase:      ghSrv.URL,
	}
}

// githubLoginOnce drives login → callback → exchange and returns the token.
func githubLoginOnce(t *testing.T, h *harness) (string, map[string]any) {
	t.Helper()
	nr := newNoRedirectClient()

	res, err := nr.Get(h.srv.URL + "/api/v1/auth/github/login")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("login status = %d, want 302", res.StatusCode)
	}
	authorize, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if authorize.Query().Get("client_id") != "test-client" {
		t.Fatalf("authorize URL missing client_id: %s", authorize)
	}
	state := authorize.Query().Get("state")
	if state == "" {
		t.Fatal("authorize URL missing state")
	}

	res, err = nr.Get(h.srv.URL + "/api/v1/auth/github/callback?code=mock-code&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	loc := res.Header.Get("Location")
	if res.StatusCode != http.StatusFound || !strings.HasPrefix(loc, "/ui/#/oauth?code=") {
		t.Fatalf("callback location = %q (status %d)", loc, res.StatusCode)
	}
	loginCode := strings.TrimPrefix(loc, "/ui/#/oauth?code=")

	body, _ := json.Marshal(map[string]string{"code": loginCode})
	res2, err := http.Post(h.srv.URL+"/api/v1/auth/exchange", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("exchange status = %d, want 200", res2.StatusCode)
	}
	var out struct {
		Token string         `json:"token"`
		User  map[string]any `json:"user"`
	}
	if err := json.NewDecoder(res2.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Token == "" {
		t.Fatal("exchange returned an empty token")
	}
	return out.Token, out.User
}

// TestGitHubLogin covers the full mocked-OAuth flow, account reuse, the
// working exchanged credential, and the one-shot guarantees of state/code.
func TestGitHubLogin(t *testing.T) {
	// Unconfigured hub: the endpoints must not exist.
	hOff := newHarness(t)
	res, err := http.Get(hOff.srv.URL + "/api/v1/auth/github/login")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("unconfigured login endpoint = %d, want 404", res.StatusCode)
	}

	ghSrv := mockGitHub(t)
	h := newHarnessGH(t, githubOAuthFor(ghSrv))

	// Full flow twice: the account is mapped by github_id and reused.
	token1, user1 := githubLoginOnce(t, h)
	_, user2 := githubLoginOnce(t, h)
	if user1["id"] != user2["id"] {
		t.Fatalf("second login created a new user: %v vs %v", user1["id"], user2["id"])
	}
	if user1["name"] != "octocat" {
		t.Fatalf("user name = %v, want lowercased login", user1["name"])
	}
	if user1["githubLogin"] != "OctoCat" {
		t.Fatalf("githubLogin = %v", user1["githubLogin"])
	}

	// The exchanged token is a working API credential.
	c1 := client.New(h.srv.URL, token1)
	if _, err := c1.ListAgents(h.ctx, client.AgentQuery{Limit: 1}); err != nil {
		t.Fatalf("exchanged token rejected: %v", err)
	}

	// One-shot state and one-shot login code.
	nr := newNoRedirectClient()
	res, err = nr.Get(h.srv.URL + "/api/v1/auth/github/login")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	authorize, _ := url.Parse(res.Header.Get("Location"))
	state := authorize.Query().Get("state")

	cb := func() *http.Response {
		r, err := nr.Get(h.srv.URL + "/api/v1/auth/github/callback?code=mock&state=" + url.QueryEscape(state))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r
	}
	first := cb()
	loc := first.Header.Get("Location")
	if !strings.HasPrefix(loc, "/ui/#/oauth?code=") {
		t.Fatalf("first callback location = %q", loc)
	}
	replay := cb()
	if again := replay.Header.Get("Location"); !strings.Contains(again, "error=invalid_state") {
		t.Fatalf("state replay location = %q, want invalid_state", again)
	}

	loginCode := strings.TrimPrefix(loc, "/ui/#/oauth?code=")
	exchange := func() int {
		body, _ := json.Marshal(map[string]string{"code": loginCode})
		r2, err := http.Post(h.srv.URL+"/api/v1/auth/exchange", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer r2.Body.Close()
		return r2.StatusCode
	}
	if code := exchange(); code != http.StatusOK {
		t.Fatalf("first exchange = %d, want 200", code)
	}
	if code := exchange(); code != http.StatusUnauthorized {
		t.Fatalf("replayed exchange = %d, want 401", code)
	}
}

// TestGitHubNameConflict refuses to register a GitHub user whose login is
// already taken by a different (token-created) account.
func TestGitHubNameConflict(t *testing.T) {
	ghSrv := mockGitHub(t)
	h := newHarnessGH(t, githubOAuthFor(ghSrv))
	h.seedKey("octocat", protocol.ScopeUser) // occupy the name

	nr := newNoRedirectClient()
	res, err := nr.Get(h.srv.URL + "/api/v1/auth/github/login")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	authorize, _ := url.Parse(res.Header.Get("Location"))
	state := authorize.Query().Get("state")

	res, err = nr.Get(h.srv.URL + "/api/v1/auth/github/callback?code=mock&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "error=name_conflict") {
		t.Fatalf("conflict callback location = %q", loc)
	}
}

// ---- OIDC (design: oidc-auth-design.md) ----

// oidcFixture mocks an OIDC provider (discovery + token endpoint) with
// controllable id_token claims for the validation-branch tests.
type oidcFixture struct {
	srv *httptest.Server

	mu               sync.Mutex
	nonce            string // nonce observed in the last authorize redirect
	nonceOverride    string
	issuerOverride   string
	audienceOverride string
	expireIn         time.Duration
	sub              string
	username         string
	name             string
}

func newOIDCFixture(t *testing.T) *oidcFixture {
	t.Helper()
	f := &oidcFixture{sub: "sub-1001", username: "OidcAlice", name: "Alice SSO"}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q}`,
			f.srv.URL, f.srv.URL+"/auth", f.srv.URL+"/token")
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") == "" ||
			r.Form.Get("code_verifier") == "" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"at","token_type":"Bearer","id_token":%q}`, f.makeIDToken())
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *oidcFixture) setNonce(n string) {
	f.mu.Lock()
	f.nonce = n
	f.mu.Unlock()
}

// makeIDToken builds a dummy-signed JWT carrying the (overridable) claims.
func (f *oidcFixture) makeIDToken() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	iss := f.srv.URL
	if f.issuerOverride != "" {
		iss = f.issuerOverride
	}
	aud := "test-oidc-client"
	if f.audienceOverride != "" {
		aud = f.audienceOverride
	}
	nonce := f.nonce
	if f.nonceOverride != "" {
		nonce = f.nonceOverride
	}
	exp := time.Now().Add(5 * time.Minute)
	if f.expireIn != 0 {
		exp = time.Now().Add(f.expireIn)
	}
	claims := map[string]any{
		"iss": iss, "sub": f.sub, "aud": aud, "exp": exp.Unix(), "nonce": nonce,
		"preferred_username": f.username, "name": f.name,
		"email": f.username + "@corp.example",
	}
	payload, _ := json.Marshal(claims)
	return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

func oidcOAuthFor(f *oidcFixture, name string) *hubapi.OIDCOAuth {
	return &hubapi.OIDCOAuth{
		Issuer:       f.srv.URL,
		ClientID:     "test-oidc-client",
		ClientSecret: "test-oidc-secret",
		DisplayName:  name,
	}
}

// oidcLoginOnce drives login → callback and returns the callback location.
func oidcLoginOnce(t *testing.T, h *harness, f *oidcFixture) string {
	t.Helper()
	nr := newNoRedirectClient()

	res, err := nr.Get(h.srv.URL + "/api/v1/auth/oidc/login")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("oidc login status = %d, want 302", res.StatusCode)
	}
	authorize, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := authorize.Query()
	if q.Get("client_id") != "test-oidc-client" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
		t.Fatalf("authorize URL missing OIDC params: %s", authorize)
	}
	f.setNonce(q.Get("nonce"))
	state := q.Get("state")

	res, err = nr.Get(h.srv.URL + "/api/v1/auth/oidc/callback?code=mock-code&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}

// exchangeOAuthLoginCode trades the one-shot code from a callback redirect.
func exchangeOAuthLoginCode(t *testing.T, h *harness, callbackLocation string) (string, map[string]any) {
	t.Helper()
	if !strings.HasPrefix(callbackLocation, "/ui/#/oauth?code=") {
		t.Fatalf("callback location = %q", callbackLocation)
	}
	loginCode := strings.TrimPrefix(callbackLocation, "/ui/#/oauth?code=")
	body, _ := json.Marshal(map[string]string{"code": loginCode})
	res, err := http.Post(h.srv.URL+"/api/v1/auth/exchange", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("exchange status = %d", res.StatusCode)
	}
	var out struct {
		Token string         `json:"token"`
		User  map[string]any `json:"user"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out.Token, out.User
}

// TestOIDCLogin covers the full mock-OIDC flow, account reuse, and the
// working exchanged credential.
func TestOIDCLogin(t *testing.T) {
	// Unconfigured hub: the endpoints must not exist.
	hOff := newHarness(t)
	res, err := http.Get(hOff.srv.URL + "/api/v1/auth/oidc/login")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("unconfigured oidc endpoint = %d, want 404", res.StatusCode)
	}

	f := newOIDCFixture(t)
	h := newHarnessOIDC(t, oidcOAuthFor(f, "Keycloak"))

	token1, user1 := exchangeOAuthLoginCode(t, h, oidcLoginOnce(t, h, f))
	_, user2 := exchangeOAuthLoginCode(t, h, oidcLoginOnce(t, h, f))
	if user1["id"] != user2["id"] {
		t.Fatalf("second login created a new user: %v vs %v", user1["id"], user2["id"])
	}
	if user1["name"] != "oidcalice" {
		t.Fatalf("user name = %v, want lowercased preferred_username", user1["name"])
	}
	if user1["oidcSubject"] != "sub-1001" {
		t.Fatalf("oidcSubject = %v", user1["oidcSubject"])
	}

	c1 := client.New(h.srv.URL, token1)
	if _, err := c1.ListAgents(h.ctx, client.AgentQuery{Limit: 1}); err != nil {
		t.Fatalf("exchanged token rejected: %v", err)
	}
}

// TestOIDCClaimValidation covers the id_token validation branches.
func TestOIDCClaimValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*oidcFixture)
	}{
		{"issuer mismatch", func(f *oidcFixture) { f.issuerOverride = "https://evil.example" }},
		{"audience mismatch", func(f *oidcFixture) { f.audienceOverride = "other-client" }},
		{"nonce mismatch", func(f *oidcFixture) { f.nonceOverride = "wrong-nonce" }},
		{"expired", func(f *oidcFixture) { f.expireIn = -time.Hour }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newOIDCFixture(t)
			tc.mutate(f)
			h := newHarnessOIDC(t, oidcOAuthFor(f, ""))
			loc := oidcLoginOnce(t, h, f)
			if !strings.Contains(loc, "error=id_token_invalid") {
				t.Fatalf("callback location = %q, want id_token_invalid", loc)
			}
		})
	}
}

// TestOIDCNameConflict refuses a login whose name is already taken.
func TestOIDCNameConflict(t *testing.T) {
	f := newOIDCFixture(t)
	f.username = "octocat" // collide case-insensitively with an existing account
	h := newHarnessOIDC(t, oidcOAuthFor(f, ""))
	h.seedKey("octocat", protocol.ScopeUser)

	loc := oidcLoginOnce(t, h, f)
	if !strings.Contains(loc, "error=name_conflict") {
		t.Fatalf("callback location = %q, want name_conflict", loc)
	}
}

// TestAuthProviders checks the provider-discovery endpoint used by the UI.
func TestAuthProviders(t *testing.T) {
	get := func(t *testing.T, h *harness) map[string]any {
		t.Helper()
		res, err := http.Get(h.srv.URL + "/api/v1/auth/providers")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("providers status = %d", res.StatusCode)
		}
		var out map[string]any
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if out := get(t, newHarness(t)); len(out) != 0 {
		t.Fatalf("unconfigured providers = %v, want empty", out)
	}

	ghSrv := mockGitHub(t)
	ghOnly := get(t, newHarnessGH(t, githubOAuthFor(ghSrv)))
	if _, ok := ghOnly["github"]; !ok {
		t.Fatalf("github missing: %v", ghOnly)
	}
	if _, ok := ghOnly["oidc"]; ok {
		t.Fatalf("oidc should be absent: %v", ghOnly)
	}

	f := newOIDCFixture(t)
	oidcOnly := get(t, newHarnessOIDC(t, oidcOAuthFor(f, "Keycloak")))
	entry, ok := oidcOnly["oidc"].(map[string]any)
	if !ok || entry["name"] != "Keycloak" {
		t.Fatalf("oidc entry = %v", oidcOnly["oidc"])
	}
	if _, ok := oidcOnly["github"]; ok {
		t.Fatalf("github should be absent: %v", oidcOnly)
	}
}

// ---- agent sharing (design: user-sharing-design.md) ----

// TestAgentShares covers: private agent invisible until shared; visible and
// session-capable after sharing; revoked share takes effect immediately
// (including mid-session), and only the owner may manage shares.
func TestAgentShares(t *testing.T) {
	h := newHarness(t) // owner: alice
	_, bobToken := h.seedKey("bob", protocol.ScopeUser)
	_, carolToken := h.seedKey("carol", protocol.ScopeUser)
	bob := client.New(h.srv.URL, bobToken)
	carol := client.New(h.srv.URL, carolToken)

	ag, err := h.client.CreateAgent(h.ctx, client.CreateAgentRequest{
		Name: "secret", Type: "mock", Visibility: protocol.VisibilityPrivate,
		Conn: protocol.Conn{Mode: protocol.ConnModeWS, Native: map[string]any{"delayMs": 1}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Before sharing: invisible to bob and carol (single get + list).
	if _, err := bob.GetAgent(h.ctx, ag.ID); err == nil {
		t.Fatal("bob should not see the private agent yet")
	}
	page, err := bob.ListAgents(h.ctx, client.AgentQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range page.Items {
		if a.ID == ag.ID {
			t.Fatal("private agent leaked into bob's list")
		}
	}

	// Only the owner may manage shares.
	if _, err := bob.AddShare(h.ctx, ag.ID, "carol"); !client.IsCode(err, protocol.CodeForbidden) {
		t.Fatalf("bob managing shares should be forbidden, got %v", err)
	}
	// Cannot share with the owner.
	if _, err := h.client.AddShare(h.ctx, ag.ID, "alice"); !client.IsCode(err, protocol.CodeBadRequest) {
		t.Fatalf("share-to-owner should be bad_request, got %v", err)
	}
	// Unknown user → 404.
	if _, err := h.client.AddShare(h.ctx, ag.ID, "nobody"); !client.IsCode(err, protocol.CodeNotFound) {
		t.Fatalf("share-to-unknown should be not_found, got %v", err)
	}

	// Share with bob; idempotent on repeat.
	shares, err := h.client.AddShare(h.ctx, ag.ID, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if len(shares) != 1 || shares[0].UserName != "bob" {
		t.Fatalf("shares = %+v", shares)
	}
	if _, err := h.client.AddShare(h.ctx, ag.ID, "bob"); err != nil {
		t.Fatalf("re-adding share should be idempotent: %v", err)
	}

	// Both the single get and the list now show it to bob only.
	if _, err := bob.GetAgent(h.ctx, ag.ID); err != nil {
		t.Fatalf("bob should see the shared agent: %v", err)
	}
	page, err = bob.ListAgents(h.ctx, client.AgentQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range page.Items {
		if a.ID == ag.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("shared agent missing from bob's list")
	}
	if _, err := carol.GetAgent(h.ctx, ag.ID); err == nil {
		t.Fatal("carol should still not see the agent")
	}

	// Sharing enables session creation (visibility, no runner needed).
	sess, err := bob.CreateSession(h.ctx, ag.ID)
	if err != nil {
		t.Fatalf("shared user cannot create session: %v", err)
	}

	// Revoke the share: immediately invisible, and the open session's next
	// turn is rejected (design §3.4).
	if _, err := h.client.RemoveShare(h.ctx, ag.ID, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.GetAgent(h.ctx, ag.ID); err == nil {
		t.Fatal("bob should lose access right after revocation")
	}
	if _, err := bob.StreamSessionMessage(h.ctx, sess.ID, "still there?", nil, nil); !client.IsCode(err, protocol.CodeForbidden) {
		t.Fatalf("revoked session turn should be forbidden, got %v", err)
	}
	// Removing again → 404 (share no longer exists).
	if _, err := h.client.RemoveShare(h.ctx, ag.ID, "bob"); !client.IsCode(err, protocol.CodeNotFound) {
		t.Fatalf("double-remove should be not_found, got %v", err)
	}
}

// ---- admin user management (design: user-sharing-design.md §2) ----

// TestAdminUserManagement covers listing, disable/enable (immediate token
// revocation) and force-delete with cascade.
func TestAdminUserManagement(t *testing.T) {
	h := newHarness(t)
	admin := client.New(h.srv.URL, adminToken)

	page, err := admin.AdminListUsers(h.ctx, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range page.Items {
		if v.User.Name == "alice" {
			found = true
		}
	}
	if !found {
		t.Fatalf("alice missing from admin user list: %+v", page.Items)
	}

	bobUser, bobToken := h.seedKey("bob", protocol.ScopeUser)
	bob := client.New(h.srv.URL, bobToken)
	ag, err := bob.CreateAgent(h.ctx, client.CreateAgentRequest{
		Name: "bob-agent", Type: "mock", Visibility: protocol.VisibilityPrivate,
		Conn: protocol.Conn{Mode: protocol.ConnModeWS},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Disable: token dies immediately; re-enable restores it.
	u, err := admin.AdminSetUserDisabled(h.ctx, bobUser.ID, true)
	if err != nil || !u.IsDisabled {
		t.Fatalf("disable: %+v, %v", u, err)
	}
	if _, err := bob.ListAgents(h.ctx, client.AgentQuery{Limit: 1}); err == nil {
		t.Fatal("disabled user's token should be rejected")
	}
	if _, err := admin.AdminSetUserDisabled(h.ctx, bobUser.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.ListAgents(h.ctx, client.AgentQuery{Limit: 1}); err != nil {
		t.Fatalf("re-enabled user should work again: %v", err)
	}

	// Delete: refused while the user still owns agents, forced delete cascades.
	if err := admin.AdminDeleteUser(h.ctx, bobUser.ID, false); !client.IsCode(err, protocol.CodeConflict) {
		t.Fatalf("delete-with-agents should conflict, got %v", err)
	}
	if err := admin.AdminDeleteUser(h.ctx, bobUser.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.client.GetAgent(h.ctx, ag.ID); err == nil {
		t.Fatal("cascade delete should have removed bob's agent")
	}
	// alice unaffected.
	if _, err := h.client.ListAgents(h.ctx, client.AgentQuery{Limit: 1}); err != nil {
		t.Fatalf("unrelated account broken by delete: %v", err)
	}
}

// TestAdminKeys covers the admin credential overview: metadata across users,
// user filter, revoke-any, and the structural guarantee that no token material
// ever appears in the payload.
func TestAdminKeys(t *testing.T) {
	h := newHarness(t)
	admin := client.New(h.srv.URL, adminToken)
	_, bobToken := h.seedKey("bob", protocol.ScopeUser)
	bob := client.New(h.srv.URL, bobToken)
	if _, err := bob.CreateKey(h.ctx, "laptop"); err != nil {
		t.Fatal(err)
	}

	// Unfiltered: alice's and bob's keys all present with owner names.
	page, err := admin.AdminListKeys(h.ctx, "", 100, "")
	if err != nil {
		t.Fatal(err)
	}
	owners := map[string]bool{}
	for _, v := range page.Items {
		owners[v.UserName] = true
		if v.Key.TokenHash != "" {
			t.Fatal("token hash leaked into client payload")
		}
	}
	if !owners["alice"] || !owners["bob"] {
		t.Fatalf("expected keys from both users, got owners %v", owners)
	}

	// Filter by user; unknown user → 404.
	filtered, err := admin.AdminListKeys(h.ctx, "bob", 100, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range filtered.Items {
		if v.UserName != "bob" {
			t.Fatalf("filter leaked foreign key: %+v", v)
		}
	}
	if len(filtered.Items) < 2 { // seedKey key + "laptop"
		t.Fatalf("expected at least 2 keys for bob, got %d", len(filtered.Items))
	}
	if _, err := admin.AdminListKeys(h.ctx, "nobody", 10, ""); !client.IsCode(err, protocol.CodeNotFound) {
		t.Fatalf("unknown user filter should 404, got %v", err)
	}

	// Raw-body guarantee: no token plaintext (agt_) or hash field in the JSON.
	req, err := http.NewRequest(http.MethodGet, h.srv.URL+"/api/v1/admin/api-keys?limit=100", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+adminToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("agt_")) || bytes.Contains(body, []byte("tokenHash")) || bytes.Contains(body, []byte("token_hash")) {
		t.Fatalf("credential list leaked token material: %s", body)
	}

	// Admin revoke: bob's "laptop" key disappears from bob's own list too.
	var laptopID string
	for _, v := range filtered.Items {
		if v.Key.Name == "laptop" {
			laptopID = v.Key.ID
		}
	}
	if laptopID == "" {
		t.Fatal("laptop key not found in admin list")
	}
	if err := admin.AdminDeleteKey(h.ctx, laptopID); err != nil {
		t.Fatal(err)
	}
	keys, err := bob.ListKeys(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.ID == laptopID {
			t.Fatal("revoked key still listed for bob")
		}
	}
	// Deleting again → 404; bob cannot use the admin endpoint.
	if err := admin.AdminDeleteKey(h.ctx, laptopID); !client.IsCode(err, protocol.CodeNotFound) {
		t.Fatalf("double delete should 404, got %v", err)
	}
	if _, err := bob.AdminListKeys(h.ctx, "", 10, ""); !client.IsCode(err, protocol.CodeForbidden) {
		t.Fatalf("non-admin should be forbidden, got %v", err)
	}
}

// TestMeta covers the unauthenticated capability document clients use to
// negotiate features (design §7.1.8).
func TestMeta(t *testing.T) {
	h := newHarness(t)
	resp, err := http.Get(h.srv.URL + "/api/v1/meta")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var info protocol.HubInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	if info.Version != protocol.Version {
		t.Fatalf("version = %q, want %q", info.Version, protocol.Version)
	}
	if info.ProtocolVersion != protocol.ProtocolVersion {
		t.Fatalf("protocolVersion = %d", info.ProtocolVersion)
	}
	caps := info.Capabilities
	if !caps.TurnEvents || !caps.Idempotency || !caps.Cancellation || !caps.SessionShare || !caps.AgentPolicy {
		t.Fatalf("capabilities = %+v, want all core features enabled", caps)
	}
	if caps.OAuth {
		t.Fatalf("oauth should be off with no providers configured")
	}
}
