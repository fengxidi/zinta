package adapter

import (
	"fmt"
	"sort"

	"agentregistry/internal/protocol"
)

// DiscussionSupport is the static eligibility check shared by the API,
// coordinator, Hub and Runner. Runtime prerequisites are checked on the host
// before starting a supported CLI. It never alters the agent configuration.
func DiscussionSupport(agent protocol.Agent) (bool, string) {
	if agent.Conn.Mode == protocol.ConnModeHTTP {
		return false, "http-direct: remote tool execution cannot be disabled reliably"
	}
	switch agent.Type {
	case "mock":
		return true, "mock: built-in text echo; no tools or MCP execution"
	case "claudecode":
		// An allowlist deliberately rejects future configuration extensions until
		// their effect on the safety boundary has been reviewed.
		keys := make([]string, 0, len(agent.Conn.Native))
		for key := range agent.Conn.Native {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value := agent.Conn.Native[key]
			switch key {
			case "binary":
				if value != "claude" && value != "" {
					return false, "claudecode: custom binary cannot guarantee discussion safety"
				}
			case "args":
				switch args := value.(type) {
				case []string:
					if len(args) == 0 {
						continue
					}
				case []any:
					if len(args) == 0 {
						continue
					}
				}
				return false, "claudecode: custom arguments can override tools, MCP or settings isolation"
			case "model", "thinking", "workdir", "timeout", "approvalPolicy":
				if _, ok := value.(string); !ok {
					return false, "claudecode: invalid " + key + " configuration"
				}
			default:
				return false, "claudecode: unverified static configuration: " + key
			}
		}
		return true, "claudecode: tools/MCP disabled in bare mode; requires CLI >= 2.1.92 and API/provider credentials"
	case "codex":
		return false, "codex: no verified task-scoped all-tools and static MCP disable mode; read-only sandbox and approvals are insufficient"
	case "pi":
		return false, "pi: no verified startup isolation; no-tools/no-extensions still resolve configured packages before filtering extensions"
	case "omp":
		// OMP's ACP path accepts MCP servers only from the client and its
		// --no-tools contract explicitly skips extensions, MCP, LSP, custom
		// tools and memory. The remaining static keys are the verified subset.
		keys := make([]string, 0, len(agent.Conn.Native))
		for key := range agent.Conn.Native {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value := agent.Conn.Native[key]
			switch key {
			case "binary":
				if value != "omp" && value != "" {
					return false, "omp: custom binary cannot guarantee discussion safety"
				}
			case "args":
				switch args := value.(type) {
				case []string:
					if len(args) == 0 {
						continue
					}
				case []any:
					if len(args) == 0 {
						continue
					}
				}
				return false, "omp: custom arguments can override tools or discovery isolation"
			case "model", "provider", "thinking", "workdir", "timeout", "approvalPolicy":
				if _, ok := value.(string); !ok {
					return false, "omp: invalid " + key + " configuration"
				}
			default:
				return false, "omp: unverified static configuration: " + key
			}
		}
		return true, "omp: ACP uses --no-tools/--tools=, no extensions/skills/rules/context/LSP and no client MCP; verified with OMP >= 19.6.1"
	case "acp", "opencode", "http":
		return false, agent.Type + ": no verified task-scoped tools and static MCP disable mode"
	default:
		return false, fmt.Sprintf("%s: discussion safety is not implemented", agent.Type)
	}
}

// ValidateDiscussion protects direct adapter callers as well as Runner dispatch.
func ValidateDiscussion(agentType string, cfg Config) error {
	ok, reason := DiscussionSupport(protocol.Agent{Type: agentType, Conn: protocol.Conn{Native: cfg.Raw}})
	if !ok {
		return fmt.Errorf("%w: %s", protocol.ErrAdapter, reason)
	}
	return nil
}
