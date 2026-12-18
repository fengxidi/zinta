// Package adapter is the stable extension point of the system (design §6):
// one Driver per agent type, registered from init() like database/sql.
// It is imported by the runner process, and by the hub only for http-direct
// agents (design §6.5).
package adapter

import (
	"context"
	"iter"
	"time"

	"agentregistry/internal/protocol"
)

// Event and Capabilities are shared with the wire protocol so adapters and
// the hub/runner channel speak the exact same shapes (design §6.1).
type (
	Event        = protocol.Event
	Approval     = protocol.Approval
	Capabilities = protocol.Caps
)

// Config is an opaque, driver-interpreted registration payload.
type Config struct {
	Raw map[string]any
}

// String returns the string value of key, or def when missing.
func (c Config) String(key, def string) string {
	if v, ok := c.Raw[key].(string); ok && v != "" {
		return v
	}
	return def
}

// StringSlice returns a []string value of key, or nil when missing.
func (c Config) StringSlice(key string) []string {
	v, ok := c.Raw[key].([]any)
	if !ok {
		if ss, ok := c.Raw[key].([]string); ok {
			return ss
		}
		return nil
	}
	out := make([]string, 0, len(v))
	for _, item := range v {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Duration returns a duration value of key (accepts Go duration strings like
// "10m"), or def when missing or unparsable.
func (c Config) Duration(key string, def time.Duration) time.Duration {
	s, ok := c.Raw[key].(string)
	if !ok || s == "" {
		return def
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

// Int returns an int value of key, or def when missing.
func (c Config) Int(key string, def int) int {
	switch v := c.Raw[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return def
	}
}

// DetectInfo reports host-side availability of the agent runtime.
type DetectInfo struct {
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// ChatRequest is one turn handed to a driver.
type ChatRequest struct {
	Prompt          string
	NativeSessionID string // empty = new session; else continue
	// MCP is a request-scoped Agent Registry MCP connection. It is additional
	// to any MCP servers configured by the user and is never persisted in the
	// agent record.
	MCP *protocol.MCPBinding
	// Approve blocks until a human (or the configured approval policy) has
	// decided an agent permission request. Adapters that support native
	// interactive approval call it before performing the privileged action.
	Approve func(context.Context, protocol.Approval) (protocol.ApprovalDecision, error)
}

// Closer is optionally implemented by drivers that keep long-lived child
// processes or other session resources. Runner closes cached drivers when an
// agent is removed, changed, or the runner exits.
type Closer interface {
	Close() error
}

// Driver is one agent type implementation. See design §6.1 for contracts:
// Validate is static (called on registration), Detect touches the host
// (<= ~5s), and ChatStream's sequence always ends with exactly one result
// or error event.
type Driver interface {
	// Name identifies the agent type, e.g. "claudecode".
	Name() string
	// Detect reports whether the agent can run on this host, e.g. its binary
	// is on PATH. It must return within ~5s.
	Detect(ctx context.Context, cfg Config) (DetectInfo, error)
	// Validate checks cfg statically; it is called on registration.
	Validate(cfg Config) error
	// ChatStream starts a turn. The returned sequence yields events in order
	// and always ends with exactly one Result or Error event. Cancelling ctx
	// must terminate the underlying work promptly; the iterator stops
	// yielding then.
	ChatStream(ctx context.Context, cfg Config, req ChatRequest) (iter.Seq[Event], error)
	// Capabilities declares what the agent supports; see design §6.3.
	Capabilities() Capabilities
}
