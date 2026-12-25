package protocol

import (
	"fmt"
	"time"
)

// User is a registry account.
type User struct {
	ID         string `gorm:"primaryKey;size:32" json:"id"`
	Name       string `gorm:"uniqueIndex:uk_users_name;size:64;not null" json:"name"`
	IsAdmin    bool   `gorm:"default:false;not null" json:"isAdmin"`
	IsDisabled bool   `gorm:"default:false;not null" json:"isDisabled,omitempty"`
	// Explicit column names: GORM's default naming splits these into
	// git_hub_id / o_id_c_issuer, which would not match the schema or the
	// generated queries (design §3.6).
	GitHubID    int64     `gorm:"column:github_id;uniqueIndex:uk_users_github;default:0" json:"githubId,omitempty"`
	GitHubLogin string    `gorm:"column:github_login;size:64" json:"githubLogin,omitempty"`
	OIDCIssuer  string    `gorm:"column:oidc_issuer;size:256" json:"oidcIssuer,omitempty"`
	OIDCSubject string    `gorm:"column:oidc_subject;size:256" json:"oidcSubject,omitempty"`
	CreatedAt   time.Time `gorm:"not null" json:"createdAt"`
}

func (User) TableName() string { return "users" }

// APIKey is a bearer credential. TokenHash never leaves the store.
type APIKey struct {
	ID        string `gorm:"primaryKey;size:32" json:"id"`
	UserID    string `gorm:"size:32;not null;index:idx_keys_user" json:"userId"`
	Name      string `gorm:"size:64;not null" json:"name"`
	TokenHash string `gorm:"uniqueIndex;size:64;not null" json:"-"`
	Scope     string `gorm:"size:16;not null;default:'user'" json:"scope"`
	// Scopes narrows what the key may do over MCP; empty means full access
	// (legacy keys and keys minted before scoping existed).
	Scopes     []string   `gorm:"serializer:json;type:json" json:"scopes,omitempty"`
	CreatedAt  time.Time  `gorm:"not null" json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

func (APIKey) TableName() string { return "api_keys" }

// Allows reports whether the key grants the MCP tool scope. A user key with
// no explicit scopes is the legacy full-access key; runner keys never grant
// MCP tool scopes (design §8.1).
func (k APIKey) Allows(scope string) bool {
	if k.Scope != ScopeUser && k.Scope != ScopeMCP {
		return false
	}
	if len(k.Scopes) == 0 {
		return true
	}
	for _, s := range k.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// Conn describes how the registry reaches the agent (design §3.1).
type Conn struct {
	Mode          string         `json:"mode"`
	Native        map[string]any `json:"native,omitempty"`
	Endpoint      string         `json:"endpoint,omitempty"`
	RunnerBinding string         `json:"runnerBinding,omitempty"`
}

// LastCheck is the most recent health-check outcome.
type LastCheck struct {
	At     time.Time `json:"at"`
	OK     bool      `json:"ok"`
	Detail string    `json:"detail,omitempty"`
}

// AgentPolicy is the owner-side execution guard of an agent. The hub enforces
// it independently of adapter config (T3 "runtime limits" want).
type AgentPolicy struct {
	// MaxTurnsPerSession stops a session after this many turns (0 = unlimited).
	MaxTurnsPerSession int `json:"maxTurnsPerSession,omitempty"`
	// MaxDurationSeconds caps one turn's wall clock (0 = agent timeout only).
	MaxDurationSeconds int `json:"maxDurationSeconds,omitempty"`
}

// IsZero reports whether no limit is configured.
func (p AgentPolicy) IsZero() bool {
	return p.MaxTurnsPerSession == 0 && p.MaxDurationSeconds == 0
}

// Validate checks the policy bounds.
func (p AgentPolicy) Validate() error {
	if p.MaxTurnsPerSession < 0 || p.MaxTurnsPerSession > 100000 {
		return fmt.Errorf("policy.maxTurnsPerSession must be within [0,100000]")
	}
	if p.MaxDurationSeconds < 0 || p.MaxDurationSeconds > 86400 {
		return fmt.Errorf("policy.maxDurationSeconds must be within [0,86400]")
	}
	return nil
}

// Agent is a registration record.
type Agent struct {
	ID          string      `gorm:"primaryKey;size:32" json:"id"`
	Name        string      `gorm:"size:64;not null;uniqueIndex:uk_agents_owner_name" json:"name"`
	OwnerID     string      `gorm:"size:32;not null;uniqueIndex:uk_agents_owner_name" json:"ownerId"`
	OwnerName   string      `gorm:"-" json:"owner,omitempty"` // display helper, filled by the hub
	Type        string      `gorm:"size:32;not null" json:"type"`
	Description string      `gorm:"size:512;not null;default:''" json:"description"`
	Visibility  string      `gorm:"size:16;not null;default:'private';index:idx_agents_list" json:"visibility"`
	Conn        Conn        `gorm:"serializer:json" json:"conn"`
	Policy      AgentPolicy `gorm:"serializer:json" json:"policy"`
	// share_token is nullable on purpose: empty must be NULL, because a
	// unique index allows only one "" (legacy rows already hold one) and the
	// column would otherwise conflict on every agent created without a link.
	ShareToken string     `gorm:"uniqueIndex:idx_agents_share_token;size:48;default:null" json:"shareToken,omitempty"`
	Status     string     `gorm:"size:16;not null;default:'offline';index:idx_agents_list" json:"status"`
	RunnerID   string     `gorm:"size:32" json:"runnerId,omitempty"`
	LastCheck  *LastCheck `gorm:"serializer:json" json:"lastCheck,omitempty"`
	CreatedAt  time.Time  `gorm:"not null" json:"createdAt"`
	UpdatedAt  time.Time  `gorm:"not null" json:"updatedAt"`
}

func (Agent) TableName() string { return "agents" }

// FQName renders "owner/name", the user-facing reference of an agent.
func (a Agent) FQName() string { return a.OwnerName + "/" + a.Name }

// Sanitized returns a copy safe for non-owner viewers: the host-native
// connection config is stripped (design §3.1).
func (a Agent) Sanitized() Agent {
	a.Conn.Native = nil
	if a.Conn.Mode == ConnModeWS {
		a.Conn.Endpoint = ""
	}
	a.RunnerID = ""
	a.ShareToken = "" // non-owner must not see invite tokens
	return a
}

// Session is a multi-turn conversation with one agent.
type Session struct {
	ID              string `gorm:"primaryKey;size:32" json:"id"`
	AgentID         string `gorm:"size:32;not null;index:idx_sessions_list" json:"agentId"`
	UserID          string `gorm:"size:32;not null;index:idx_sessions_list" json:"userId"`
	NativeSessionID string `gorm:"size:191;not null;default:''" json:"nativeSessionId,omitempty"`
	NativeHistory   bool   `gorm:"not null;default:false" json:"nativeHistory,omitempty"`
	Status          string `gorm:"size:16;not null;default:'active'" json:"status"`
	Title           string `gorm:"size:256;not null;default:''" json:"title"`
	Turns           int    `gorm:"not null;default:0" json:"turns"`
	// ShareToken is an optional expiring read-only transcript link. Nullable:
	// "" must never be inserted into the unique index (same trap as agents).
	ShareToken     string     `gorm:"uniqueIndex:idx_sessions_share_token;size:48;default:null" json:"shareToken,omitempty"`
	ShareExpiresAt *time.Time `json:"shareExpiresAt,omitempty"`
	CreatedAt      time.Time  `gorm:"not null" json:"createdAt"`
	UpdatedAt      time.Time  `gorm:"not null" json:"updatedAt"`
}

func (Session) TableName() string { return "sessions" }

// Turn is one "prompt -> full answer" execution unit.
type Turn struct {
	ID           string `gorm:"primaryKey;size:32" json:"id"`
	SessionID    string `gorm:"size:32;not null;index:idx_turns_session" json:"sessionId"`
	Seq          int    `gorm:"not null" json:"seq"`
	PromptDigest string `gorm:"size:512;not null" json:"promptDigest"`
	// Prompt stores the complete prompt actually executed so conversation
	// history can be replayed without truncation. PromptDigest stays for list
	// previews, share links and backward compatibility with older rows.
	Prompt      string     `gorm:"type:mediumtext" json:"prompt,omitempty"`
	Status      string     `gorm:"size:16;not null" json:"status"`
	Error       string     `gorm:"size:1024" json:"error,omitempty"`
	EventsCount int        `gorm:"not null;default:0" json:"eventsCount"`
	TextLen     int        `gorm:"not null;default:0" json:"textLen"`
	CreatedAt   time.Time  `gorm:"not null" json:"createdAt"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
}

func (Turn) TableName() string { return "turns" }

// TurnEvent is one persisted streaming event of a turn. Events are written
// before they are mirrored to the caller, so a turn can be replayed or
// resumed from any seq even if the client disconnected or the hub restarted
// (durable turns, design §7.1.4).
type TurnEvent struct {
	TurnID     string    `gorm:"primaryKey;size:32" json:"turnId"`
	Seq        int       `gorm:"primaryKey" json:"seq"`
	Type       string    `gorm:"size:32;not null" json:"type"`
	Text       string    `gorm:"type:mediumtext;not null" json:"text"`
	ToolName   string    `gorm:"size:128" json:"toolName,omitempty"`
	ToolCallID string    `gorm:"size:191" json:"toolCallId,omitempty"`
	ToolStatus string    `gorm:"size:16" json:"toolStatus,omitempty"`
	SessionID  string    `gorm:"size:191" json:"sessionId,omitempty"`
	Approval   *Approval `gorm:"serializer:json;type:mediumtext" json:"approval,omitempty"`
	CreatedAt  time.Time `gorm:"not null" json:"createdAt"`
}

func (TurnEvent) TableName() string { return "turn_events" }

// Event converts a persisted row back to the wire type.
func (e TurnEvent) Event() Event {
	return Event{
		Type:       EventKind(e.Type),
		Text:       e.Text,
		ToolName:   e.ToolName,
		ToolCallID: e.ToolCallID,
		ToolStatus: e.ToolStatus,
		SessionID:  e.SessionID,
		Approval:   e.Approval,
		Seq:        e.Seq,
		TurnID:     e.TurnID,
		At:         e.CreatedAt,
	}
}

// NewTurnEvent converts a wire event into its durable row.
func NewTurnEvent(turnID string, ev Event, at time.Time) TurnEvent {
	createdAt := at
	if !ev.At.IsZero() {
		createdAt = ev.At
	}
	return TurnEvent{
		TurnID:     turnID,
		Seq:        ev.Seq,
		Type:       string(ev.Type),
		Text:       ev.Text,
		ToolName:   ev.ToolName,
		ToolCallID: ev.ToolCallID,
		ToolStatus: ev.ToolStatus,
		SessionID:  ev.SessionID,
		Approval:   ev.Approval,
		CreatedAt:  createdAt,
	}
}

// IdempotencyRecord reserves one Idempotency-Key header for a caller/agent
// pair, so a retried message replays the original turn instead of starting a
// second one (design §7.1.6). KeyHash is the primary address; Key itself is
// kept for debugging only.
type IdempotencyRecord struct {
	UserID      string    `gorm:"primaryKey;size:32" json:"userId"`
	AgentID     string    `gorm:"primaryKey;size:32" json:"agentId"`
	KeyHash     string    `gorm:"primaryKey;size:64" json:"keyHash"`
	Key         string    `gorm:"size:128" json:"key,omitempty"`
	TurnID      string    `gorm:"size:32;not null" json:"turnId"`
	SessionID   string    `gorm:"size:32;not null" json:"sessionId"`
	RequestHash string    `gorm:"size:64;not null" json:"requestHash"`
	CreatedAt   time.Time `gorm:"not null" json:"createdAt"`
}

func (IdempotencyRecord) TableName() string { return "idempotency_keys" }

// AuditEntry is one append-only audit record (design §15.3).
type AuditEntry struct {
	ID     int64          `gorm:"primaryKey;autoIncrement" json:"id"`
	At     time.Time      `gorm:"not null" json:"at"`
	UserID string         `gorm:"size:32" json:"userId,omitempty"`
	Action string         `gorm:"size:32;not null" json:"action"`
	Target string         `gorm:"size:64" json:"target,omitempty"`
	IP     string         `gorm:"size:64" json:"ip,omitempty"`
	Meta   map[string]any `gorm:"serializer:json" json:"meta,omitempty"`
}

func (AuditEntry) TableName() string { return "audit_log" }

// Audit action names.
const (
	AuditRegister       = "register"
	AuditUnregister     = "unregister"
	AuditChat           = "chat"
	AuditMCPToolCall    = "mcp_tool_call"
	AuditTurnError      = "turn_error"
	AuditSessionDeleted = "session_deleted"
	AuditGroupDeleted   = "group_deleted"
	AuditAuthFail       = "auth_fail"
	AuditKeyCreated     = "key_created"
	AuditKeyDeleted     = "key_deleted"
	AuditOAuthLogin     = "oauth_login"
	AuditShareAdded     = "share_added"
	AuditShareRemoved   = "share_removed"
	AuditUserDisabled   = "user_disabled"
	AuditUserDeleted    = "user_deleted"
)

// AgentShareRecord is the DB row for agent_shares (join table).
type AgentShareRecord struct {
	AgentID   string    `gorm:"primaryKey;size:32" json:"agentId"`
	UserID    string    `gorm:"primaryKey;size:32" json:"userId"`
	CreatedAt time.Time `gorm:"not null" json:"createdAt"`
}

func (AgentShareRecord) TableName() string { return "agent_shares" }

// AgentShare is the API-facing view (with user name resolved).
type AgentShare struct {
	UserID    string    `json:"userId"`
	UserName  string    `json:"userName"`
	CreatedAt time.Time `json:"createdAt"`
}

// AdminUserView is one row of the admin user list.
type AdminUserView struct {
	User       User `json:"user"`
	AgentCount int  `json:"agentCount"`
	KeyCount   int  `json:"keyCount"`
}

// AdminKeyView is one row of the admin credential list. It carries metadata
// only — the token hash never leaves the store and the plaintext is shown
// exactly once at creation (design: user-sharing-design.md §2.4).
type AdminKeyView struct {
	Key      APIKey `json:"key"`
	UserName string `json:"userName"`
}

// Page is the list envelope for paginated endpoints (design §7.1.1).
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

// RunnerClaims is the runner-key view of own agents (design §7.3).
type RunnerClaims struct {
	Agents []Agent `json:"agents"`
}

// HubCapabilities enumerates the optional hub features a client or runner may
// rely on, so integrations negotiate instead of matching versions exactly
// (design §7.1.8). A false field means "do not use this feature".
type HubCapabilities struct {
	GroupDiscussions bool `json:"groupDiscussions"` // durable server-coordinated group conversations
	ProjectGroups    bool `json:"projectGroups"`    // persistent project-group orchestration
	TurnEvents       bool `json:"turnEvents"`       // durable turns: replay/attach/cancel
	Idempotency      bool `json:"idempotency"`      // Idempotency-Key on message endpoints
	Cancellation     bool `json:"cancellation"`     // POST /turns/{id}/cancel
	SessionShare     bool `json:"sessionShare"`     // read-only transcript links
	AgentPolicy      bool `json:"agentPolicy"`      // hub-enforced execution budgets
	Approvals        bool `json:"approvals"`        // interactive tool approval request/decision relay
	OAuth            bool `json:"oauth"`            // external login providers mounted
}

// DefaultHubCapabilities is what this binary implements; OAuth is filled in
// at runtime from the configured providers.
func DefaultHubCapabilities() HubCapabilities {
	return HubCapabilities{
		GroupDiscussions: true,
		ProjectGroups:    true,
		TurnEvents:       true,
		Idempotency:      true,
		Cancellation:     true,
		SessionShare:     true,
		AgentPolicy:      true,
		Approvals:        true,
	}
}

// HubInfo is the unauthenticated GET /api/v1/meta payload: enough for a CLI,
// console or MCP consumer to decide which endpoints it may call.
type HubInfo struct {
	Version         string          `json:"version"`
	ProtocolVersion int             `json:"protocolVersion"`
	Capabilities    HubCapabilities `json:"capabilities"`
}
