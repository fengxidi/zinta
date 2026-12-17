// Package protocol holds the cross-process wire types of agent-registry:
// DTOs, chat events, WS frames between hub and runner, and error codes.
// It must stay dependency-free so every other package can import it.
package protocol

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"
)

// Version is the agentctl binary version, reported by `agentctl version`
// and by GET /healthz. Release builds override it via
// -ldflags "-X agentregistry/internal/protocol.Version=v1.2.3".
var Version = "0.1.0-dev"

// ProtocolVersion is the hub<->runner WS protocol version (hello/welcome).
// The hub rejects runners with a different version (design §16.2).
const ProtocolVersion = 1

// TokenPrefix marks API keys in logs and configs.
const TokenPrefix = "agt_"

// Agent visibility values.
const (
	VisibilityPrivate = "private"
	VisibilityPublic  = "public"
)

// Connection modes.
const (
	ConnModeWS   = "ws-connector" // executed by a runner over the reverse WS channel
	ConnModeHTTP = "http-direct"  // hub calls the agent's HTTP endpoint directly
)

// Agent status values.
const (
	StatusOnline   = "online"
	StatusOffline  = "offline"
	StatusDisabled = "disabled"
)

// Credential scopes.
const (
	ScopeUser   = "user"
	ScopeRunner = "runner"
	// ScopeMCP marks an OAuth access token: it authenticates /mcp only and
	// never the REST API (design §8.2).
	ScopeMCP = "mcp"
)

// MCP tool scopes. A user key without scopes keeps full access; a key with
// scopes may only call the MCP tools those scopes name (design §8.1).
const (
	ScopeMCPRead = "mcp:read" // list_agents, get_agent
	ScopeMCPChat = "mcp:chat" // chat, start_chat, get_turn, get_turn_events, cancel_turn
)

// MCPToolScopes lists every assignable MCP tool scope.
func MCPToolScopes() []string { return []string{ScopeMCPRead, ScopeMCPChat} }

// ValidMCPToolScope reports whether s names an MCP tool scope.
func ValidMCPToolScope(s string) bool {
	return s == ScopeMCPRead || s == ScopeMCPChat
}

// Session status values.
const (
	SessionActive = "active"
	SessionClosed = "closed"
)

// Turn status values.
const (
	TurnQueued    = "queued"
	TurnStreaming = "streaming"
	TurnDone      = "done"
	TurnError     = "error"
	TurnCanceled  = "canceled"
	TurnTimeout   = "timeout"
)

// End-frame status values (design §7.1.3).
const (
	EndDone     = "done"
	EndError    = "error"
	EndCanceled = "canceled"
	EndTimeout  = "timeout"
)

// Now returns the current time truncated to milliseconds in UTC. The whole
// codebase timestamps with this helper so MySQL DATETIME(3) round-trips are
// lossless.
func Now() time.Time {
	return time.Now().UTC().Truncate(time.Millisecond)
}

// NewID returns a random identifier such as "ag-k3f9d2x1ab7c".
// The prefix names the entity kind (u, k, ag, cs, tn, rn, ...).
// The random suffix is a fixed-length 12-character base64url string.
func NewID(prefix string) string {
	var b [9]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand never fails on supported platforms; crashing loudly
		// beats emitting guessable IDs.
		panic(fmt.Sprintf("protocol: crypto/rand: %v", err))
	}
	return prefix + "-" + base64.RawURLEncoding.EncodeToString(b[:])
}
