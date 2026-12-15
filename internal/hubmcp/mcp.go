// Package hubmcp exposes the registry as an MCP server (design §8): generic
// tools (list_agents, get_agent, chat) reachable over Streamable HTTP with
// the same Bearer auth as REST. API keys with MCP tool scopes only get the
// tools their scopes name (§8.1).
package hubmcp

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agentregistry/internal/auth"
	"agentregistry/internal/chatrunner"
	"agentregistry/internal/protocol"
	"agentregistry/internal/store"
)

// New builds the MCP server with its tools registered. allowTurn enforces the
// shared per-user rate limit for chat turns (may be nil).
func New(st store.Store, chat *chatrunner.Service, log *slog.Logger, allowTurn func(userID string) bool) *mcp.Server {
	if log == nil {
		log = slog.Default()
	}
	h := &handlers{st: st, chat: chat, log: log, allowTurn: allowTurn}
	s := mcp.NewServer(&mcp.Implementation{Name: "agent-registry", Version: protocol.Version}, nil)
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_agents",
		Description: "List agents registered in the registry center that are visible to the caller. Requires the " + protocol.ScopeMCPRead + " scope.",
		Annotations: ro,
	}, h.listAgents)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_agent",
		Description: "Read one agent's public metadata (type, status, visibility, description, last health check). Requires the " + protocol.ScopeMCPRead + " scope.",
		Annotations: ro,
	}, h.getAgent)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "chat",
		Description: "Send one message to a registered agent and wait for its full reply. Pass the sessionId returned by a previous call to continue the conversation. Requires the " + protocol.ScopeMCPChat + " scope.",
	}, h.chatTool)
	return s
}

// requireRead gates the read-only tools (design §8.1).
func requireRead(ctx context.Context) error {
	if a, ok := auth.MCPAccessFrom(ctx); ok && !a.Read {
		return fmt.Errorf("permission denied: this API key is scoped and lacks %s", protocol.ScopeMCPRead)
	}
	return nil
}

// requireChat gates chat: read-only keys may only list and inspect agents.
func requireChat(ctx context.Context) error {
	if a, ok := auth.MCPAccessFrom(ctx); ok && !a.Chat {
		return fmt.Errorf("permission denied: this API key is read-only (needs %s)", protocol.ScopeMCPChat)
	}
	return nil
}

type handlers struct {
	st        store.Store
	chat      *chatrunner.Service
	log       *slog.Logger
	allowTurn func(userID string) bool
}

// ---- list_agents ----

type listAgentsIn struct {
	Owner string `json:"owner,omitempty" jsonschema:"optional: filter by owner name"`
	Type  string `json:"type,omitempty" jsonschema:"optional: filter by agent type, e.g. claudecode"`
}

type agentBrief struct {
	ID          string `json:"id"`
	Name        string `json:"name"` // owner/name
	Type        string `json:"type"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

type listAgentsOut struct {
	Agents    []agentBrief `json:"agents"`
	Truncated bool         `json:"truncated,omitempty"`
}

const listCap = 20 // output size control (design §8)

func (h *handlers) listAgents(ctx context.Context, _ *mcp.CallToolRequest, in listAgentsIn) (*mcp.CallToolResult, listAgentsOut, error) {
	if err := requireRead(ctx); err != nil {
		return nil, listAgentsOut{}, err
	}
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, listAgentsOut{}, fmt.Errorf("unauthenticated")
	}
	f := store.AgentFilter{ViewerID: u.ID, Type: in.Type, Limit: listCap + 1}
	if in.Owner != "" {
		if in.Owner == "me" {
			f.OwnerID = u.ID
		} else {
			ou, err := h.st.UserByName(ctx, in.Owner)
			if err != nil {
				return nil, listAgentsOut{Agents: []agentBrief{}}, nil
			}
			f.OwnerID = ou.ID
		}
	}
	page, err := h.st.ListAgents(ctx, f)
	if err != nil {
		return nil, listAgentsOut{}, err
	}
	out := listAgentsOut{Agents: []agentBrief{}}
	// Batch-resolve owner names to avoid N+1 queries.
	ownerIDs := make([]string, 0, len(page.Items))
	for _, a := range page.Items {
		ownerIDs = append(ownerIDs, a.OwnerID)
	}
	names := map[string]string{}
	if users, err := h.st.UsersByIDs(ctx, ownerIDs); err == nil {
		for id, u := range users {
			names[id] = u.Name
		}
	}
	for _, a := range page.Items {
		name := a.Name
		if ownerName, ok := names[a.OwnerID]; ok {
			name = ownerName + "/" + a.Name
		}
		out.Agents = append(out.Agents, agentBrief{
			ID: a.ID, Name: name, Type: a.Type, Status: a.Status, Description: a.Description,
		})
		if len(out.Agents) == listCap {
			out.Truncated = true
			break
		}
	}
	return nil, out, nil
}

// ---- chat ----

type chatIn struct {
	Agent     string `json:"agent" jsonschema:"required: agent reference as owner/name or agent id"`
	Prompt    string `json:"prompt" jsonschema:"required: the message to send"`
	SessionID string `json:"sessionId,omitempty" jsonschema:"optional: sessionId from a previous chat call, to continue that conversation"`
}

type chatOut struct {
	Result    string `json:"result"`
	SessionID string `json:"sessionId"`
	TurnID    string `json:"turnId"`
	Status    string `json:"status"`
}

func (h *handlers) chatTool(ctx context.Context, _ *mcp.CallToolRequest, in chatIn) (*mcp.CallToolResult, chatOut, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, chatOut{}, fmt.Errorf("unauthenticated")
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, chatOut{}, fmt.Errorf("prompt is required")
	}
	if err := requireChat(ctx); err != nil {
		return nil, chatOut{}, err
	}
	if h.allowTurn != nil && !h.allowTurn(u.ID) {
		return nil, chatOut{}, fmt.Errorf("rate limit exceeded: too many turns, retry in a moment")
	}
	agent, err := h.visibleAgent(ctx, u, in.Agent)
	if err != nil {
		return nil, chatOut{}, err
	}

	stream, _, err := h.chat.Start(ctx, chatrunner.Request{
		User: u, Agent: agent, Prompt: in.Prompt, SessionID: in.SessionID,
	})
	if err != nil {
		return nil, chatOut{}, err
	}

	var resultText, errText string
	var textParts []string
	for after := 0; ; after++ {
		ev, ok, err := stream.Recv(ctx, after)
		if err != nil {
			return nil, chatOut{}, err
		}
		if !ok {
			break
		}
		switch ev.Type {
		case protocol.EventResult:
			resultText = ev.Text
		case protocol.EventText:
			textParts = append(textParts, ev.Text)
		case protocol.EventError:
			errText = ev.Text
		}
	}
	if resultText == "" && len(textParts) > 0 {
		resultText = strings.Join(textParts, "")
	}
	state := stream.Wait()

	_ = h.st.AppendAudit(context.WithoutCancel(ctx), protocol.AuditEntry{
		At: protocol.Now(), UserID: u.ID, Action: protocol.AuditMCPToolCall,
		Target: agent.ID, Meta: map[string]any{"tool": "chat", "turnId": stream.TurnID, "status": state.Status},
	})

	out := chatOut{Result: resultText, SessionID: stream.SessionID, TurnID: stream.TurnID, Status: state.Status}
	switch state.Status {
	case protocol.EndDone:
		if out.Result == "" {
			out.Result = "(empty result)"
		}
		return nil, out, nil
	case protocol.EndCanceled:
		return nil, out, fmt.Errorf("turn canceled")
	case protocol.EndTimeout:
		return nil, out, fmt.Errorf("turn timed out")
	default:
		msg := errText
		if msg == "" {
			msg = state.Error
		}
		if msg == "" {
			msg = "turn failed"
		}
		return nil, out, fmt.Errorf("%s", msg)
	}
}

// ---- get_agent ----

type getAgentIn struct {
	Agent string `json:"agent" jsonschema:"required: agent reference as owner/name or agent id"`
}

type getAgentOut struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"` // owner/name
	Type        string              `json:"type"`
	Status      string              `json:"status"`
	Visibility  string              `json:"visibility"`
	Description string              `json:"description,omitempty"`
	LastCheck   *protocol.LastCheck `json:"lastCheck,omitempty"`
}

func (h *handlers) getAgent(ctx context.Context, _ *mcp.CallToolRequest, in getAgentIn) (*mcp.CallToolResult, getAgentOut, error) {
	if err := requireRead(ctx); err != nil {
		return nil, getAgentOut{}, err
	}
	u, ok := auth.UserFrom(ctx)
	if !ok {
		return nil, getAgentOut{}, fmt.Errorf("unauthenticated")
	}
	agent, err := h.visibleAgent(ctx, u, in.Agent)
	if err != nil {
		return nil, getAgentOut{}, err
	}
	name := agent.Name
	if owner, err := h.st.UserByID(ctx, agent.OwnerID); err == nil {
		name = owner.Name + "/" + agent.Name
	}
	return nil, getAgentOut{
		ID: agent.ID, Name: name, Type: agent.Type, Status: agent.Status,
		Visibility: agent.Visibility, Description: agent.Description,
		LastCheck: agent.LastCheck,
	}, nil
}

// visibleAgent resolves a reference and rejects agents the caller may not
// see: public, own, or explicitly shared (design §8).
func (h *handlers) visibleAgent(ctx context.Context, viewer protocol.User, ref string) (protocol.Agent, error) {
	agent, err := h.resolveAgent(ctx, viewer, ref)
	if err != nil {
		return protocol.Agent{}, err
	}
	if agent.Visibility != protocol.VisibilityPublic && agent.OwnerID != viewer.ID {
		shared, err := h.st.IsAgentSharedWith(ctx, agent.ID, viewer.ID)
		if err != nil || !shared {
			return protocol.Agent{}, fmt.Errorf("agent %q is private", ref)
		}
	}
	return agent, nil
}

// resolveAgent accepts "owner/name" or a bare agent id.
func (h *handlers) resolveAgent(ctx context.Context, viewer protocol.User, ref string) (protocol.Agent, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.Agent{}, fmt.Errorf("agent reference is required")
	}
	if owner, name, ok := strings.Cut(ref, "/"); ok {
		var ownerID string
		if owner == "me" || owner == viewer.Name {
			ownerID = viewer.ID
		} else {
			ou, err := h.st.UserByName(ctx, owner)
			if err != nil {
				return protocol.Agent{}, fmt.Errorf("unknown owner %q", owner)
			}
			ownerID = ou.ID
		}
		return h.st.AgentByName(ctx, ownerID, name)
	}
	return h.st.AgentByID(ctx, ref)
}
