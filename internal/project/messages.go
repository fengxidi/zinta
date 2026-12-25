package project

import (
	"encoding/json"
	"fmt"
	"strings"

	"zinta/internal/protocol"
)

func (s *Service) appendMessage(r *protocol.ProjectRequirement, fromRole, fromAgentID, toRole, toAgentID, taskID, content string) {
	content = strings.TrimSpace(content)
	if content == "" {
		return
	}
	r.Messages = append(r.Messages, protocol.ProjectMessage{
		ID: protocol.NewID("pm"), FromRole: fromRole, FromAgentID: fromAgentID,
		ToRole: toRole, ToAgentID: toAgentID, TaskID: taskID,
		Content: truncateUTF8(content, 16<<10), CreatedAt: s.now(),
	})
}

func hasUndeliveredFor(r *protocol.ProjectRequirement, agentID, role string) bool {
	for i := range r.Messages {
		msg := &r.Messages[i]
		if msg.DeliveredAt != nil || msg.FromRole != protocol.ProjectRoleUser {
			continue
		}
		if msg.ToAgentID == agentID || (msg.ToAgentID == "" && msg.ToRole == role) {
			return true
		}
	}
	return false
}

func (s *Service) takeInbox(r *protocol.ProjectRequirement, agentID, role string) string {
	var lines []string
	now := s.now()
	start := len(r.Messages) - 16
	if start < 0 {
		start = 0
	}
	for i := start; i < len(r.Messages); i++ {
		msg := &r.Messages[i]
		if msg.DeliveredAt != nil {
			continue
		}
		if msg.ToAgentID != agentID && !(msg.ToAgentID == "" && msg.ToRole == role) {
			continue
		}
		from := msg.FromRole
		if msg.FromAgentID != "" {
			from += ":" + msg.FromAgentID
		}
		lines = append(lines, fmt.Sprintf("- %s: %s", from, truncateRunes(msg.Content, 1200)))
		ts := now
		msg.DeliveredAt = &ts
	}
	return strings.Join(lines, "\n")
}

func messageBlockPrompt() string {
	return `如需要向其他开发 Agent 发送消息，可在回复末尾附加：
` + "```project-messages\n" + `[{"toAgentId":"目标AgentID","content":"消息内容"}]` + "\n```" + `
只能向本项目组内的开发 Agent 或负责人发送消息；不要发送凭据、私密路径或无关项目资料。`
}

func extractProjectMessages(text string) ([]protocol.ProjectMessage, error) {
	const fence = "```project-messages"
	start := strings.Index(text, fence)
	if start < 0 {
		return nil, nil
	}
	rest := text[start+len(fence):]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[nl+1:]
	}
	end := strings.Index(rest, "```")
	if end < 0 {
		return nil, fmt.Errorf("project-messages 块未闭合")
	}
	raw := strings.TrimSpace(rest[:end])
	var wire []struct {
		ToAgentID string `json:"toAgentId"`
		ToRole    string `json:"toRole"`
		Content   string `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return nil, fmt.Errorf("解析 project-messages: %w", err)
	}
	out := make([]protocol.ProjectMessage, 0, len(wire))
	for _, item := range wire {
		item.ToAgentID = strings.TrimSpace(item.ToAgentID)
		item.ToRole = strings.TrimSpace(item.ToRole)
		item.Content = strings.TrimSpace(item.Content)
		if item.Content == "" || (item.ToAgentID == "" && item.ToRole == "") {
			continue
		}
		if item.ToRole == "" && item.ToAgentID != "" {
			item.ToRole = protocol.ProjectRoleDeveloper
		}
		out = append(out, protocol.ProjectMessage{ToAgentID: item.ToAgentID, ToRole: item.ToRole, Content: item.Content})
	}
	return out, nil
}

func (s *Service) appendDeveloperMessages(r *protocol.ProjectRequirement, g protocol.ProjectGroup, senderID, taskID, text string) {
	items, err := extractProjectMessages(text)
	if err != nil {
		s.appendMessage(r, protocol.ProjectRoleSystem, "", protocol.ProjectRoleLeader, "", taskID, err.Error())
		return
	}
	members := map[string]protocol.ProjectMember{}
	for _, m := range g.Members {
		members[m.AgentID] = m
	}
	for _, item := range items {
		toRole := item.ToRole
		if item.ToAgentID != "" {
			member, ok := members[item.ToAgentID]
			if !ok || member.AgentID == senderID {
				continue
			}
			toRole = member.Role
		}
		if toRole != protocol.ProjectRoleDeveloper && toRole != protocol.ProjectRoleLeader {
			continue
		}
		r.Messages = append(r.Messages, protocol.ProjectMessage{
			ID: protocol.NewID("pm"), FromRole: protocol.ProjectRoleDeveloper, FromAgentID: senderID,
			ToRole: toRole, ToAgentID: item.ToAgentID, TaskID: taskID, Content: truncateUTF8(item.Content, 8<<10), CreatedAt: s.now(),
		})
	}
}
