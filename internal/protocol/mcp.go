package protocol

// MCPAgentIDHeader identifies the Agent currently executing a turn to the
// registry MCP server. It is set by adapters on their request-scoped MCP
// connection so list_agents/get_agent can tell the Agent which entry is
// itself. It carries no authority: visibility and tool access still come from
// the Authorization token.
const MCPAgentIDHeader = "X-Agent-Registry-Agent-ID"

// MCPBinding is the per-turn Agent Registry MCP connection handed from the
// authenticated Hub request to the runner. Token is kept in memory only and
// is never persisted as part of the agent record.
type MCPBinding struct {
	URL     string
	Token   string
	AgentID string // executing agent for this turn; used for self-identification
}
