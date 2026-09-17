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

	"agentregistry/internal/protocol"
)

// Store is the single persistence contract of the hub.
type Store interface {
	// Users
	CreateUser(ctx context.Context, u protocol.User) error
	UserByName(ctx context.Context, name string) (protocol.User, error)
	UserByID(ctx context.Context, id string) (protocol.User, error)
	// UserByGitHubID finds an OAuth-linked account (design: github-auth-design.md).
	UserByGitHubID(ctx context.Context, githubID int64) (protocol.User, error)

	// API keys
	CreateAPIKey(ctx context.Context, k protocol.APIKey) error
	APIKeyByHash(ctx context.Context, tokenHash string) (protocol.APIKey, error)
	DeleteAPIKey(ctx context.Context, id, userID string) error
	ListAPIKeys(ctx context.Context, userID string) ([]protocol.APIKey, error)
	TouchAPIKey(ctx context.Context, id string, at time.Time) error

	// Agents
	CreateAgent(ctx context.Context, a protocol.Agent) error
	AgentByID(ctx context.Context, id string) (protocol.Agent, error)
	AgentByName(ctx context.Context, ownerID, name string) (protocol.Agent, error)
	ListAgents(ctx context.Context, f AgentFilter) (protocol.Page[protocol.Agent], error)
	ListOwnAgents(ctx context.Context, ownerID string) ([]protocol.Agent, error)
	CountAgentsByOwner(ctx context.Context, ownerID string) (int, error)
	UpdateAgent(ctx context.Context, a protocol.Agent) error
	UpdateAgentStatus(ctx context.Context, id, status, runnerID string, at time.Time) error
	DeleteAgent(ctx context.Context, id string) error

	// Sessions
	CreateSession(ctx context.Context, s protocol.Session) error
	SessionByID(ctx context.Context, id string) (protocol.Session, error)
	ListSessions(ctx context.Context, userID, agentID string, limit int, cursor string) (protocol.Page[protocol.Session], error)
	CountActiveSessionsByAgent(ctx context.Context, agentID string) (int, error)
	CloseSession(ctx context.Context, id string) error
	// RecordTurnDone bumps turns, stores the adapter-reported native session
	// id (when non-empty) and refreshes updated_at after a finished turn.
	RecordTurnDone(ctx context.Context, sessionID, nativeSessionID string, at time.Time) error

	// Turns
	CreateTurn(ctx context.Context, t protocol.Turn) error
	MarkTurnStarted(ctx context.Context, id string, at time.Time) error
	FinishTurn(ctx context.Context, id, status, errMsg string, events, textLen int, at time.Time) error

	// Audit
	AppendAudit(ctx context.Context, e protocol.AuditEntry) error
	ListAudit(ctx context.Context, limit int, cursor string) (protocol.Page[protocol.AuditEntry], error)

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
