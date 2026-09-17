// Package e2e exercises the whole system in-process: a real hub (memstore),
// a real runner driving the mock adapter, the REST client and an MCP client
// (design §11). No MySQL and no external processes are required.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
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
	})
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
	end2, err := h.client.StreamSessionMessage(h.ctx, end.SessionID, "again", func(ev protocol.Event) error { return nil })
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
	_, err := h.client.StreamAgentMessage(h.ctx, ag.ID, "hi", "", nil)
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
	base  http.RoundTripper
	token string
}

func (a *authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.Header.Set("Authorization", "Bearer "+a.token)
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
