// Package client is the Go REST/NDJSON client shared by the CLI and tests.
package client

import (
	"bufio"
	"bytes"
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

	"agentregistry/internal/protocol"
)

// APIError is a decoded {"error":{code,message}} response.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// IsCode reports whether the error carries the given wire code.
func IsCode(err error, code string) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code == code
	}
	return false
}

// Client talks to one hub.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New builds a client for baseURL (e.g. https://hub:7788).
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Health probes the unauthenticated liveness endpoint.
func (c *Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hub health check failed: %s", resp.Status)
	}
	return nil
}

// Verify checks that the token authenticates (a cheap authenticated call).
func (c *Client) Verify(ctx context.Context) error {
	_, err := c.ListAgents(ctx, AgentQuery{Limit: 1})
	return err
}

// ---- plumbing ----

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return decodeError(resp)
	}
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func decodeError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var payload protocol.ErrorResp
	if err := json.Unmarshal(raw, &payload); err == nil && payload.Error.Code != "" {
		return &APIError{Status: resp.StatusCode, Code: payload.Error.Code, Message: payload.Error.Message}
	}
	msg := strings.TrimSpace(string(raw))
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &APIError{Status: resp.StatusCode, Code: "http_" + strings.ToLower(http.StatusText(resp.StatusCode)), Message: msg}
}

// ---- agents ----

// CreateAgentRequest is the registration payload (design §7.1.2).
type CreateAgentRequest struct {
	Name        string               `json:"name"`
	Type        string               `json:"type"`
	Description string               `json:"description,omitempty"`
	Visibility  string               `json:"visibility,omitempty"`
	Conn        protocol.Conn        `json:"conn"`
	Policy      protocol.AgentPolicy `json:"policy"`
}

// AgentQuery filters ListAgents.
type AgentQuery struct {
	Owner  string
	Type   string
	Status string
	Limit  int
	Cursor string
}

func (c *Client) CreateAgent(ctx context.Context, req CreateAgentRequest) (protocol.Agent, error) {
	var out protocol.Agent
	err := c.do(ctx, http.MethodPost, "/api/v1/agents", req, &out)
	return out, err
}

func (c *Client) ListAgents(ctx context.Context, q AgentQuery) (protocol.Page[protocol.Agent], error) {
	v := url.Values{}
	if q.Owner != "" {
		v.Set("owner", q.Owner)
	}
	if q.Type != "" {
		v.Set("type", q.Type)
	}
	if q.Status != "" {
		v.Set("status", q.Status)
	}
	if q.Limit > 0 {
		v.Set("limit", fmt.Sprint(q.Limit))
	}
	if q.Cursor != "" {
		v.Set("cursor", q.Cursor)
	}
	path := "/api/v1/agents"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var out protocol.Page[protocol.Agent]
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

func (c *Client) GetAgent(ctx context.Context, id string) (protocol.Agent, error) {
	var out protocol.Agent
	err := c.do(ctx, http.MethodGet, "/api/v1/agents/"+url.PathEscape(id), nil, &out)
	return out, err
}

// PatchAgent updates description/visibility/connection config.
func (c *Client) PatchAgent(ctx context.Context, id string, patch map[string]any) (protocol.Agent, error) {
	var out protocol.Agent
	err := c.do(ctx, http.MethodPatch, "/api/v1/agents/"+url.PathEscape(id), patch, &out)
	return out, err
}

func (c *Client) DeleteAgent(ctx context.Context, id string, force bool) error {
	path := "/api/v1/agents/" + url.PathEscape(id)
	if force {
		path += "?force=1"
	}
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) CheckAgent(ctx context.Context, id string) (protocol.LastCheck, error) {
	var out protocol.LastCheck
	err := c.do(ctx, http.MethodPost, "/api/v1/agents/"+url.PathEscape(id)+"/check", map[string]any{}, &out)
	return out, err
}

// ---- chat streams ----

// StreamMeta identifies the turn and session a streaming response is attached
// to. It is filled from the response headers as soon as the hub accepts the
// call, so it is available even if the first event never arrives.
type idempotencyKeyCtxKey struct{}

// WithIdempotencyKey makes the next message requests on ctx carry the given
// Idempotency-Key header: a retried call replays the turn the first call
// started instead of charging/starting a second one (design §7.1.6).
func WithIdempotencyKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, idempotencyKeyCtxKey{}, key)
}

// StreamMeta is filled from the response headers of a message request.
type StreamMeta struct {
	TurnID    string
	SessionID string
	// Replayed is true when the hub answered a retried request from its
	// idempotency record instead of starting a new turn (design §7.1.6).
	Replayed bool
}

// StreamHandler receives every event of a turn in order.
type StreamHandler func(ev protocol.Event) error

// StreamAgentMessage posts to /agents/{id}/messages and relays the NDJSON
// stream. It returns the terminal end frame.
func (c *Client) StreamAgentMessage(ctx context.Context, agentID, prompt, sessionID string, h StreamHandler, meta *StreamMeta) (protocol.EndFrame, error) {
	body := map[string]any{"prompt": prompt}
	if sessionID != "" {
		body["sessionId"] = sessionID
	}
	return c.streamMessages(ctx, "/api/v1/agents/"+url.PathEscape(agentID)+"/messages", body, h, meta)
}

// StreamSessionMessage continues an existing session.
func (c *Client) StreamSessionMessage(ctx context.Context, sessionID, prompt string, h StreamHandler, meta *StreamMeta) (protocol.EndFrame, error) {
	body := map[string]any{"prompt": prompt}
	return c.streamMessages(ctx, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/messages", body, h, meta)
}

func (c *Client) streamMessages(ctx context.Context, path string, body map[string]any, h StreamHandler, meta *StreamMeta) (protocol.EndFrame, error) {
	buf, err := json.Marshal(body)
	if err != nil {
		return protocol.EndFrame{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(buf))
	if err != nil {
		return protocol.EndFrame{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/x-ndjson")
	if key, _ := ctx.Value(idempotencyKeyCtxKey{}).(string); key != "" {
		req.Header.Set("Idempotency-Key", key)
	}

	// Streaming responses are long-lived: bypass the client-wide timeout.
	httpClient := &http.Client{Transport: c.HTTP.Transport}
	resp, err := httpClient.Do(req)
	if err != nil {
		return protocol.EndFrame{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return protocol.EndFrame{}, decodeError(resp)
	}
	if meta != nil {
		meta.TurnID = resp.Header.Get("X-Turn-Id")
		meta.SessionID = resp.Header.Get("X-Session-Id")
		meta.Replayed = resp.Header.Get("X-Idempotent-Replay") == "true"
	}

	var end protocol.EndFrame
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			continue // tolerate malformed lines; the end frame decides
		}
		if head.Type == "end" {
			if err := json.Unmarshal(line, &end); err != nil {
				return protocol.EndFrame{}, fmt.Errorf("decode end frame: %w", err)
			}
			continue
		}
		if h == nil {
			continue
		}
		var ev protocol.Event
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		if err := h(ev); err != nil {
			return end, err
		}
	}
	if err := scanner.Err(); err != nil {
		return end, err
	}
	if end.Type == "" {
		return end, fmt.Errorf("stream ended without an end frame")
	}
	return end, nil
}

// ---- agent shares (design: user-sharing-design.md) ----

const sharesSuffix = "/shares"

func (c *Client) ListShares(ctx context.Context, agentID string) ([]protocol.AgentShare, error) {
	var out struct {
		Shares []protocol.AgentShare `json:"shares"`
	}
	err := c.do(ctx, http.MethodGet, "/api/v1/agents/"+url.PathEscape(agentID)+sharesSuffix, nil, &out)
	return out.Shares, err
}

// AddShare shares an agent with another user (by name); returns the updated list.
func (c *Client) AddShare(ctx context.Context, agentID, username string) ([]protocol.AgentShare, error) {
	var out struct {
		Shares []protocol.AgentShare `json:"shares"`
	}
	err := c.do(ctx, http.MethodPut,
		"/api/v1/agents/"+url.PathEscape(agentID)+sharesSuffix+"/"+url.PathEscape(username), nil, &out)
	return out.Shares, err
}

// RemoveShare revokes a share; returns the updated list.
func (c *Client) RemoveShare(ctx context.Context, agentID, username string) ([]protocol.AgentShare, error) {
	var out struct {
		Shares []protocol.AgentShare `json:"shares"`
	}
	err := c.do(ctx, http.MethodDelete,
		"/api/v1/agents/"+url.PathEscape(agentID)+sharesSuffix+"/"+url.PathEscape(username), nil, &out)
	return out.Shares, err
}

// ---- sessions ----

func (c *Client) CreateSession(ctx context.Context, agentID string) (protocol.Session, error) {
	var out protocol.Session
	err := c.do(ctx, http.MethodPost, "/api/v1/sessions", map[string]string{"agentId": agentID}, &out)
	return out, err
}

func (c *Client) ListSessions(ctx context.Context, agentID string, limit int, cursor string) (protocol.Page[protocol.Session], error) {
	v := url.Values{}
	if agentID != "" {
		v.Set("agent", agentID)
	}
	if limit > 0 {
		v.Set("limit", fmt.Sprint(limit))
	}
	if cursor != "" {
		v.Set("cursor", cursor)
	}
	path := "/api/v1/sessions"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var out protocol.Page[protocol.Session]
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

func (c *Client) GetSession(ctx context.Context, id string) (protocol.Session, error) {
	var out protocol.Session
	err := c.do(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(id), nil, &out)
	return out, err
}

func (c *Client) CloseSession(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(id)+"/close", nil, nil)
}

// DeleteSession permanently removes a session with its transcript.
func (c *Client) DeleteSession(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/sessions/"+url.PathEscape(id), nil, nil)
}

// SessionShare is the result of creating a read-only transcript link.
type SessionShare struct {
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Path      string     `json:"path"`
}

// ShareSession creates (or replaces) an expiring read-only transcript link
// for a session. ttl <= 0 lets the server pick its default.
func (c *Client) ShareSession(ctx context.Context, sessionID string, ttl time.Duration) (SessionShare, error) {
	body := map[string]any{}
	if ttl > 0 {
		body["ttlSeconds"] = int(ttl.Seconds())
	}
	var out SessionShare
	err := c.do(ctx, http.MethodPut, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/share", body, &out)
	return out, err
}

// UnshareSession revokes a session's transcript link.
func (c *Client) UnshareSession(ctx context.Context, sessionID string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/share", nil, nil)
}

// ---- turns (design §7.1.4) ----

// GetTurn returns one turn record.
func (c *Client) GetTurn(ctx context.Context, turnID string) (protocol.Turn, error) {
	var out protocol.Turn
	err := c.do(ctx, http.MethodGet, "/api/v1/turns/"+url.PathEscape(turnID), nil, &out)
	return out, err
}

// ListSessionTurns lists a session's turns, newest first.
func (c *Client) ListSessionTurns(ctx context.Context, sessionID string, limit int, cursor string) (protocol.Page[protocol.Turn], error) {
	var out protocol.Page[protocol.Turn]
	if limit <= 0 {
		limit = 50
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	err := c.do(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/turns?"+q.Encode(), nil, &out)
	return out, err
}

// CancelTurn asks the hub to stop a running turn.
func (c *Client) CancelTurn(ctx context.Context, turnID string) error {
	return c.do(ctx, http.MethodPost, "/api/v1/turns/"+url.PathEscape(turnID)+"/cancel", nil, nil)
}

// TurnEvents replays a turn's persisted events after seq after. The returned
// end frame is zero while more events remain (the replay was truncated by
// limit); call again with after set to the last seq.
func (c *Client) TurnEvents(ctx context.Context, turnID string, after, limit int) ([]protocol.Event, protocol.EndFrame, error) {
	q := url.Values{}
	if after > 0 {
		q.Set("after", strconv.Itoa(after))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.BaseURL+"/api/v1/turns/"+url.PathEscape(turnID)+"/events?"+q.Encode(), nil)
	if err != nil {
		return nil, protocol.EndFrame{}, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("Accept", "application/x-ndjson")

	httpClient := &http.Client{Transport: c.HTTP.Transport}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, protocol.EndFrame{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, protocol.EndFrame{}, decodeError(resp)
	}

	var (
		events []protocol.Event
		end    protocol.EndFrame
	)
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			continue
		}
		if head.Type == "end" {
			if err := json.Unmarshal(line, &end); err != nil {
				return events, protocol.EndFrame{}, fmt.Errorf("decode end frame: %w", err)
			}
			continue
		}
		var ev protocol.Event
		if err := json.Unmarshal(line, &ev); err != nil {
			continue
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		return events, end, err
	}
	return events, end, nil
}

// ---- api keys ----

// CreatedKey is the one-time token response.
type CreatedKey struct {
	Key   protocol.APIKey `json:"key"`
	Token string          `json:"token"`
}

// CreateKey mints a user key. Optional scopes (protocol.ScopeMCPRead,
// protocol.ScopeMCPChat) narrow its MCP tool access; none keeps full access.
func (c *Client) CreateKey(ctx context.Context, name string, scopes ...string) (CreatedKey, error) {
	body := map[string]any{"name": name}
	if len(scopes) > 0 {
		body["scopes"] = scopes
	}
	var out CreatedKey
	err := c.do(ctx, http.MethodPost, "/api/v1/api-keys", body, &out)
	return out, err
}

func (c *Client) ListKeys(ctx context.Context) ([]protocol.APIKey, error) {
	var out protocol.Page[protocol.APIKey]
	err := c.do(ctx, http.MethodGet, "/api/v1/api-keys", nil, &out)
	return out.Items, err
}

func (c *Client) DeleteKey(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/api-keys/"+url.PathEscape(id), nil, nil)
}

// ---- runner ----

// RunnerAgents lists the runner-key owner's agents with full configs.
func (c *Client) RunnerAgents(ctx context.Context) ([]protocol.Agent, error) {
	var out protocol.RunnerClaims
	err := c.do(ctx, http.MethodGet, "/api/v1/runner/agents", nil, &out)
	return out.Agents, err
}

// ---- admin ----

// AdminUser is the create-user response.
type AdminUser struct {
	User  protocol.User `json:"user"`
	Token string        `json:"token"`
}

func (c *Client) AdminCreateUser(ctx context.Context, name string) (AdminUser, error) {
	var out AdminUser
	err := c.do(ctx, http.MethodPost, "/api/v1/admin/users", map[string]string{"name": name}, &out)
	return out, err
}

func (c *Client) AdminCreateRunnerKey(ctx context.Context, userName string) (CreatedKey, error) {
	var out CreatedKey
	err := c.do(ctx, http.MethodPost, "/api/v1/admin/runner-keys", map[string]string{"user": userName}, &out)
	return out, err
}

// RunnerMetrics mirrors hubws.RunnerMetrics over the wire.
type RunnerMetrics struct {
	RunnerID      string    `json:"runnerId"`
	Hostname      string    `json:"hostname"`
	UserID        string    `json:"userId"`
	ConnectedAt   time.Time `json:"connectedAt"`
	LastMessageAt time.Time `json:"lastMessageAt"`
	TurnsExecuted int64     `json:"turnsExecuted"`
	TurnsFailed   int64     `json:"turnsFailed"`
	EventsRelayed int64     `json:"eventsRelayed"`
	ReclaimedAt   string    `json:"-"`
	ClaimedAgents []string  `json:"claimedAgents"`
}

func (c *Client) AdminRunners(ctx context.Context) ([]RunnerMetrics, error) {
	var out struct {
		Runners []RunnerMetrics `json:"runners"`
	}
	err := c.do(ctx, http.MethodGet, "/api/v1/admin/runners", nil, &out)
	return out.Runners, err
}

// HubMetrics mirrors hubapi.HubMetrics.
type HubMetrics struct {
	UptimeSeconds int64 `json:"uptimeSeconds"`
	RunnersOnline int   `json:"runnersOnline"`
	AgentsOnline  int   `json:"agentsOnline"`
	TurnsTotal    int64 `json:"turnsTotal"`
	TurnsFailed   int64 `json:"turnsFailed"`
	TurnsActive   int64 `json:"turnsActive"`
}

func (c *Client) AdminMetrics(ctx context.Context) (HubMetrics, error) {
	var out HubMetrics
	err := c.do(ctx, http.MethodGet, "/api/v1/admin/metrics", nil, &out)
	return out, err
}

// ---- admin user management ----

// AdminListUsers lists all accounts (admin view).
func (c *Client) AdminListUsers(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.AdminUserView], error) {
	v := url.Values{}
	if limit > 0 {
		v.Set("limit", fmt.Sprint(limit))
	}
	if cursor != "" {
		v.Set("cursor", cursor)
	}
	path := "/api/v1/admin/users"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var out protocol.Page[protocol.AdminUserView]
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

// AdminSetUserDisabled toggles an account's login eligibility.
func (c *Client) AdminSetUserDisabled(ctx context.Context, id string, disabled bool) (protocol.User, error) {
	var out protocol.User
	err := c.do(ctx, http.MethodPatch, "/api/v1/admin/users/"+url.PathEscape(id),
		map[string]bool{"disabled": disabled}, &out)
	return out, err
}

// AdminDeleteUser removes an account; force cascades to its agents/sessions.
func (c *Client) AdminDeleteUser(ctx context.Context, id string, force bool) error {
	path := "/api/v1/admin/users/" + url.PathEscape(id)
	if force {
		path += "?force=1"
	}
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// AdminListKeys lists credential metadata across all users (optionally filtered
// by user name); plaintext tokens are never part of the payload.
func (c *Client) AdminListKeys(ctx context.Context, user string, limit int, cursor string) (protocol.Page[protocol.AdminKeyView], error) {
	v := url.Values{}
	if user != "" {
		v.Set("user", user)
	}
	if limit > 0 {
		v.Set("limit", fmt.Sprint(limit))
	}
	if cursor != "" {
		v.Set("cursor", cursor)
	}
	path := "/api/v1/admin/api-keys"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var out protocol.Page[protocol.AdminKeyView]
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

// AdminDeleteKey revokes a key regardless of owner.
func (c *Client) AdminDeleteKey(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/admin/api-keys/"+url.PathEscape(id), nil, nil)
}

func (c *Client) AdminAudit(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.AuditEntry], error) {
	v := url.Values{}
	if limit > 0 {
		v.Set("limit", fmt.Sprint(limit))
	}
	if cursor != "" {
		v.Set("cursor", cursor)
	}
	path := "/api/v1/admin/audit"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	var out protocol.Page[protocol.AuditEntry]
	err := c.do(ctx, http.MethodGet, path, nil, &out)
	return out, err
}
