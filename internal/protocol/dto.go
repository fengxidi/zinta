package protocol

import "time"

// User is a registry account.
type User struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	IsAdmin     bool      `json:"isAdmin"`
	IsDisabled  bool      `json:"isDisabled,omitempty"` // disabled accounts cannot authenticate
	GitHubID    int64     `json:"githubId,omitempty"`   // 0 = not linked to GitHub
	GitHubLogin string    `json:"githubLogin,omitempty"`
	OIDCIssuer  string    `json:"oidcIssuer,omitempty"`
	OIDCSubject string    `json:"oidcSubject,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

// APIKey is a bearer credential. TokenHash never leaves the store.
type APIKey struct {
	ID         string     `json:"id"`
	UserID     string     `json:"userId"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	Scope      string     `json:"scope"` // user | runner
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// Conn describes how the registry reaches the agent (design §3.1).
type Conn struct {
	Mode          string         `json:"mode"`                    // ws-connector | http-direct
	Native        map[string]any `json:"native,omitempty"`        // host-native config; owner-only
	Endpoint      string         `json:"endpoint,omitempty"`      // required for http-direct
	RunnerBinding string         `json:"runnerBinding,omitempty"` // bound runner-id; empty = any runner
}

// LastCheck is the most recent health-check outcome.
type LastCheck struct {
	At     time.Time `json:"at"`
	OK     bool      `json:"ok"`
	Detail string    `json:"detail,omitempty"`
}

// Agent is a registration record.
type Agent struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"` // unique per owner
	OwnerID     string     `json:"ownerId"`
	OwnerName   string     `json:"owner,omitempty"` // display helper, filled by the hub
	Type        string     `json:"type"`
	Description string     `json:"description"`
	Visibility  string     `json:"visibility"` // private | public
	Conn        Conn       `json:"conn"`
	ShareToken  string     `json:"shareToken,omitempty"`
	Status      string     `json:"status"` // online | offline | disabled
	RunnerID    string     `json:"runnerId,omitempty"`
	LastCheck   *LastCheck `json:"lastCheck,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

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
	return a
}

// Session is a multi-turn conversation with one agent.
type Session struct {
	ID              string    `json:"id"`
	AgentID         string    `json:"agentId"`
	UserID          string    `json:"userId"`
	NativeSessionID string    `json:"nativeSessionId,omitempty"` // adapter-reported id
	Status          string    `json:"status"`                    // active | closed
	Title           string    `json:"title"`
	Turns           int       `json:"turns"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// Turn is one "prompt -> full answer" execution unit.
type Turn struct {
	ID           string     `json:"id"`
	SessionID    string     `json:"sessionId"`
	Seq          int        `json:"seq"`
	PromptDigest string     `json:"promptDigest"` // first 512 bytes of the prompt
	Status       string     `json:"status"`       // queued | streaming | done | error | canceled
	Error        string     `json:"error,omitempty"`
	EventsCount  int        `json:"eventsCount"`
	TextLen      int        `json:"textLen"`
	CreatedAt    time.Time  `json:"createdAt"`
	StartedAt    *time.Time `json:"startedAt,omitempty"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
}

// AuditEntry is one append-only audit record (design §15.3).
type AuditEntry struct {
	ID     int64          `json:"id"`
	At     time.Time      `json:"at"`
	UserID string         `json:"userId,omitempty"`
	Action string         `json:"action"`
	Target string         `json:"target,omitempty"`
	IP     string         `json:"ip,omitempty"`
	Meta   map[string]any `json:"meta,omitempty"`
}

// Audit action names.
const (
	AuditRegister     = "register"
	AuditUnregister   = "unregister"
	AuditChat         = "chat"
	AuditMCPToolCall  = "mcp_tool_call"
	AuditTurnError    = "turn_error"
	AuditAuthFail     = "auth_fail"
	AuditKeyCreated   = "key_created"
	AuditKeyDeleted   = "key_deleted"
	AuditOAuthLogin   = "oauth_login"
	AuditShareAdded   = "share_added"
	AuditShareRemoved = "share_removed"
	AuditUserDisabled = "user_disabled"
	AuditUserDeleted  = "user_deleted"
)

// AgentShare grants one user access to a private agent
// (design: user-sharing-design.md).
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
