// Package store persists the registry: users, API keys, agents, sessions,
// turns and the audit log (design §3). The interface has two implementations:
// mysql.go (production) and memstore.go (tests, e2e, in-process hub).
package store

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"zinta/internal/protocol"
)

// Store is the single persistence contract of the hub.
type Store interface {
	// Users
	CreateUser(ctx context.Context, u protocol.User) error
	UserByName(ctx context.Context, name string) (protocol.User, error)
	UserByID(ctx context.Context, id string) (protocol.User, error)
	// UsersByIDs returns multiple users in one query (missing IDs are omitted).
	UsersByIDs(ctx context.Context, ids []string) (map[string]protocol.User, error)
	// UserByGitHubID finds an OAuth-linked account (design: github-auth-design.md).
	UserByGitHubID(ctx context.Context, githubID int64) (protocol.User, error)
	// UserByOIDC finds an OIDC-linked account (design: oidc-auth-design.md).
	UserByOIDC(ctx context.Context, issuer, subject string) (protocol.User, error)
	// ListUsers returns all accounts, newest first (admin view).
	ListUsers(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.User], error)
	// SetUserDisabled toggles login eligibility (design: user-sharing-design.md §2.2).
	SetUserDisabled(ctx context.Context, id string, disabled bool) error
	DeleteUser(ctx context.Context, id string) error
	CountAPIKeysByUser(ctx context.Context, userID string) (int, error)

	// API keys
	CreateAPIKey(ctx context.Context, k protocol.APIKey) error
	APIKeyByHash(ctx context.Context, tokenHash string) (protocol.APIKey, error)
	DeleteAPIKey(ctx context.Context, id, userID string) error
	ListAPIKeys(ctx context.Context, userID string) ([]protocol.APIKey, error)
	TouchAPIKey(ctx context.Context, id string, at time.Time) error
	// ListAllAPIKeys is the admin credential overview: metadata only, with the
	// owning user name attached (design: user-sharing-design.md §2.4).
	// A non-empty userID filters by owner.
	ListAllAPIKeys(ctx context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.AdminKeyView], error)
	// DeleteAnyAPIKey revokes a key regardless of owner (admin only).
	DeleteAnyAPIKey(ctx context.Context, id string) error

	// Agents
	CreateAgent(ctx context.Context, a protocol.Agent) error
	AgentByID(ctx context.Context, id string) (protocol.Agent, error)
	AgentByName(ctx context.Context, ownerID, name string) (protocol.Agent, error)
	ListAgents(ctx context.Context, f AgentFilter) (protocol.Page[protocol.Agent], error)
	ListOwnAgents(ctx context.Context, ownerID string) ([]protocol.Agent, error)
	CountAgentsByOwner(ctx context.Context, ownerID string) (int, error)
	// CountAgentsByStatus returns the number of agents with a given status.
	CountAgentsByStatus(ctx context.Context, status string) (int, error)
	// BatchCountAgentsByOwner returns agent counts for multiple owners at once.
	BatchCountAgentsByOwner(ctx context.Context, ownerIDs []string) (map[string]int, error)
	// BatchCountAPIKeysByUser returns API key counts for multiple users at once.
	BatchCountAPIKeysByUser(ctx context.Context, userIDs []string) (map[string]int, error)
	UpdateAgent(ctx context.Context, a protocol.Agent) error
	UpdateAgentStatus(ctx context.Context, id, status, runnerID string, at time.Time) error
	// ResetAllOnlineAgents sets all online agents to offline. Called on hub
	// startup to clear stale statuses from a previous crash.
	ResetAllOnlineAgents(ctx context.Context) error
	// ListOnlineAgentIDs returns the IDs of all agents currently marked online.
	ListOnlineAgentIDs(ctx context.Context) ([]string, error)
	DeleteAgent(ctx context.Context, id string) error

	// Agent shares (design: user-sharing-design.md §3)
	AddAgentShare(ctx context.Context, agentID, userID string, at time.Time) error
	RemoveAgentShare(ctx context.Context, agentID, userID string) error
	ListAgentShares(ctx context.Context, agentID string) ([]protocol.AgentShare, error)
	IsAgentSharedWith(ctx context.Context, agentID, userID string) (bool, error)
	AgentByShareToken(ctx context.Context, token string) (protocol.Agent, error)

	// Sessions
	CreateSession(ctx context.Context, s protocol.Session) error
	SessionByID(ctx context.Context, id string) (protocol.Session, error)
	ListSessions(ctx context.Context, userID, agentID string, limit int, cursor string) (protocol.Page[protocol.Session], error)
	CountActiveSessionsByAgent(ctx context.Context, agentID string) (int, error)
	CloseSession(ctx context.Context, id string) error
	// DeleteSession removes a session together with its turns and persisted
	// turn events. Closing pauses a session; deletion is destructive and is
	// deliberately a separate operation (design §7.1.6).
	DeleteSession(ctx context.Context, id string) error
	// SetSessionShare sets (or clears, with an empty token) the expiring
	// read-only transcript link of a session (design §7.1.7).
	SetSessionShare(ctx context.Context, sessionID, token string, expires *time.Time) error
	// SessionByShareToken resolves a share link; an expired link yields
	// protocol.ErrGone so callers cannot distinguish it from a valid one.
	SessionByShareToken(ctx context.Context, token string) (protocol.Session, error)
	// RecordTurnDone bumps turns, stores the adapter-reported native session
	// id (when non-empty) and refreshes updated_at after a finished turn.
	RecordTurnDone(ctx context.Context, sessionID, nativeSessionID string, at time.Time) error

	// Turns
	CreateTurn(ctx context.Context, t protocol.Turn) error
	TurnByID(ctx context.Context, id string) (protocol.Turn, error)
	// ListTurns returns a session's turns newest-first. Cursor pagination uses
	// the same opaque (created_at, id) scheme as ListSessions.
	ListTurns(ctx context.Context, sessionID string, limit int, cursor string) (protocol.Page[protocol.Turn], error)
	MaxTurnSeq(ctx context.Context, sessionID string) (int, error)
	MarkTurnStarted(ctx context.Context, id string, at time.Time) error
	FinishTurn(ctx context.Context, id, status, errMsg string, events, textLen int, at time.Time) error
	// FinishTurnAndSession settles a turn and its session rollup in one
	// transaction. Successful turns advance the session turn counter; any
	// terminal outcome persists a newly discovered native session id so a
	// failed or canceled turn can still be continued.
	FinishTurnAndSession(ctx context.Context, turnID, sessionID, status, errMsg string, events, textLen int, at time.Time, nativeSessionID string) error

	// Turn events (durable replay, design §7.1.4)
	AppendTurnEvent(ctx context.Context, ev protocol.TurnEvent) error
	ListTurnEvents(ctx context.Context, turnID string, afterSeq, limit int) ([]protocol.TurnEvent, error)

	// FailInterruptedTurns settles turns left queued/streaming by a previous
	// process as failed. Called once on hub startup (design §7.1.5).
	FailInterruptedTurns(ctx context.Context, at time.Time) (int, error)

	// Idempotency (design §7.1.6)
	IdempotencyByKey(ctx context.Context, userID, agentID, keyHash string) (protocol.IdempotencyRecord, error)
	// CreateTurnIdempotent inserts the turn and its idempotency reservation in
	// one transaction. When the reservation already exists it inserts nothing
	// and returns the stored record with replay=true.
	CreateTurnIdempotent(ctx context.Context, t protocol.Turn, rec protocol.IdempotencyRecord) (protocol.IdempotencyRecord, bool, error)

	// Audit
	AppendAudit(ctx context.Context, e protocol.AuditEntry) error
	ListAudit(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.AuditEntry], error)

	// OAuth 2.1 for MCP clients (design §8.2)
	CreateOAuthClient(ctx context.Context, c protocol.OAuthClient) error
	OAuthClientByID(ctx context.Context, id string) (protocol.OAuthClient, error)
	CreateOAuthCode(ctx context.Context, c protocol.OAuthCode) error
	// ConsumeOAuthCode marks the code used and returns it; codes that are
	// unknown, expired or already used report protocol.ErrNotFound.
	ConsumeOAuthCode(ctx context.Context, hash string, now time.Time) (protocol.OAuthCode, error)
	CreateOAuthToken(ctx context.Context, t protocol.OAuthToken) error
	// OAuthTokenByHash returns the token only while it is active (not expired,
	// not revoked); otherwise protocol.ErrNotFound.
	OAuthTokenByHash(ctx context.Context, hash string, now time.Time) (protocol.OAuthToken, error)
	RevokeOAuthToken(ctx context.Context, hash string, now time.Time) error

	// Group discussion aggregates. Updates use optimistic versions; event appends
	// and active-discussion claims commit atomically with the snapshot.
	CreateGroup(ctx context.Context, g protocol.GroupConversation) error
	GroupByID(ctx context.Context, id string) (protocol.GroupConversation, error)
	ListGroups(ctx context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.GroupConversation], error)
	UpdateGroup(ctx context.Context, g protocol.GroupConversation, expectedVersion int) error
	// DeleteGroup permanently removes a group and its discussions, events and
	// discussion-only child sessions. Active discussions must be stopped first.
	DeleteGroup(ctx context.Context, id string) error
	CreateDiscussion(ctx context.Context, d protocol.Discussion) (protocol.Discussion, bool, error)
	DiscussionByID(ctx context.Context, id string) (protocol.Discussion, error)
	DiscussionByIdempotency(ctx context.Context, ownerID, groupID, key string) (protocol.Discussion, error)
	ListDiscussions(ctx context.Context, groupID string, limit int, cursor string) (protocol.Page[protocol.Discussion], error)
	SaveDiscussion(ctx context.Context, d protocol.Discussion, expectedVersion int, events []protocol.DiscussionEvent) error
	ListDiscussionEvents(ctx context.Context, id string, after, limit int) ([]protocol.DiscussionEvent, error)
	ActiveDiscussions(ctx context.Context) ([]protocol.Discussion, error)
	DiscussionSession(ctx context.Context, sessionID string) (bool, error)

	// Project groups and requirements. The group row owns membership,
	// repositories and environments; each requirement owns its tasks, messages,
	// reviews and deployment records. Active requirements occupy the group's
	// single active slot until accepted or canceled.
	CreateProjectGroup(ctx context.Context, g protocol.ProjectGroup) error
	ProjectGroupByID(ctx context.Context, id string) (protocol.ProjectGroup, error)
	ListProjectGroups(ctx context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.ProjectGroup], error)
	SaveProjectGroup(ctx context.Context, g protocol.ProjectGroup, expectedVersion int) error
	DeleteProjectGroup(ctx context.Context, id string) error
	CreateProjectRequirement(ctx context.Context, r protocol.ProjectRequirement) (protocol.ProjectRequirement, bool, error)
	ProjectRequirementByID(ctx context.Context, id string) (protocol.ProjectRequirement, error)
	ProjectRequirementByIdempotency(ctx context.Context, ownerID, groupID, key string) (protocol.ProjectRequirement, error)
	ListProjectRequirements(ctx context.Context, groupID string, limit int, cursor string) (protocol.Page[protocol.ProjectRequirement], error)
	SaveProjectRequirement(ctx context.Context, r protocol.ProjectRequirement, expectedVersion int) error
	ActiveProjectRequirements(ctx context.Context) ([]protocol.ProjectRequirement, error)
	LinkProjectSession(ctx context.Context, sessionID, requirementID string) error
	ProjectSession(ctx context.Context, sessionID string) (bool, error)

	// Close releases the underlying resources.
	Close() error
}

// AgentFilter selects agents for ListAgents. Visibility rule (§7.1): a viewer
// sees public agents plus their own.
type AgentFilter struct {
	ViewerID string
	OwnerID  string // optional: restrict to one owner
	Type     string
	Status   string
	Limit    int
	Cursor   string
}

// MaxLimit is the page size ceiling for list endpoints (§7.1.1).
const MaxLimit = 200

// MaxTurnEventsLimit bounds one turn-event replay page. Turn event replay is
// intentionally larger than ordinary list pages so a normal turn loads in one
// request instead of hundreds of 200-row pages.
const MaxTurnEventsLimit = 20000

// DefaultLimit is used when a caller passes no limit.
const DefaultLimit = 50

// ClampLimit normalizes a requested page size.
func ClampLimit(n int) int {
	if n <= 0 {
		return DefaultLimit
	}
	if n > MaxLimit {
		return MaxLimit
	}
	return n
}

// cursorKey is the (created_at, id) pair encoded into opaque cursors.
type cursorKey struct {
	At time.Time
	ID string
}

func encodeCursor(k cursorKey) string {
	raw := fmt.Sprintf("%d|%s", k.At.UnixMilli(), k.ID)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(s string) (cursorKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursorKey{}, fmt.Errorf("invalid cursor")
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return cursorKey{}, fmt.Errorf("invalid cursor")
	}
	var ms int64
	if _, err := fmt.Sscanf(parts[0], "%d", &ms); err != nil {
		return cursorKey{}, fmt.Errorf("invalid cursor")
	}
	return cursorKey{At: time.UnixMilli(ms).UTC(), ID: parts[1]}, nil
}

// after reports whether item (at,id) sorts strictly after the cursor in
// descending (created_at, id) order, i.e. it belongs on the next page.
func after(at time.Time, id string, c cursorKey) bool {
	if at.Before(c.At) {
		return true
	}
	if at.Equal(c.At) {
		return id < c.ID
	}
	return false
}
