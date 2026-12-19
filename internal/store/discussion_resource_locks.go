package store

import (
	"fmt"
	"sort"

	"agentregistry/internal/protocol"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func sortedResourceIDs(ids map[string]struct{}) []string {
	out := make([]string, 0, len(ids))
	for id := range ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
func groupResources(g protocol.GroupConversation) protocol.Discussion {
	return protocol.Discussion{OwnerUserID: g.OwnerUserID, Members: g.Members, ModeratorAgentID: g.ModeratorAgentID}
}
func discussionAgentIDs(d protocol.Discussion) (map[string]struct{}, error) {
	ids := map[string]struct{}{}
	for _, m := range d.Members {
		if m.AgentID == "" {
			return nil, wrapNotFound("member agent")
		}
		ids[m.AgentID] = struct{}{}
	}
	if d.ModeratorAgentID != "" {
		ids[d.ModeratorAgentID] = struct{}{}
	}
	for _, e := range d.Executions {
		if e.AgentID == "" {
			return nil, wrapNotFound("execution agent")
		}
		ids[e.AgentID] = struct{}{}
	}
	return ids, nil
}

// All reference writers acquire owner, sorted Agents, sorted Sessions, then
// aggregate rows. Deletions acquire the same resource locks before checking
// references. Reads after a wait must be locking/current reads on MySQL RR.
func lockDiscussionOwner(tx *gorm.DB, id string) error {
	var row protocol.User
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&row, "id = ?", id).Error; err != nil {
		if isNotFound(err) {
			return wrapNotFound(fmt.Sprintf("user %q", id))
		}
		return err
	}
	return nil
}
func lockDiscussionAgent(tx *gorm.DB, id string) error {
	var row protocol.Agent
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&row, "id = ?", id).Error; err != nil {
		if isNotFound(err) {
			return wrapNotFound(fmt.Sprintf("agent %q", id))
		}
		return err
	}
	return nil
}
func lockDiscussionSession(tx *gorm.DB, id string) (protocol.Session, error) {
	var row protocol.Session
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "agent_id").First(&row, "id = ?", id).Error
	if isNotFound(err) {
		err = wrapNotFound(fmt.Sprintf("session %q", id))
	}
	return row, err
}
func lockDiscussionResources(tx *gorm.DB, d protocol.Discussion) error {
	agents, err := discussionAgentIDs(d)
	if err != nil {
		return err
	}
	// Discover the Sessions' owning Agents before acquiring locks, then validate
	// those identities again under lock. Session ownership is otherwise immutable.
	sessions := sortedResourceIDs(discussionSessionIDs(d))
	observed := map[string]string{}
	for _, id := range sessions {
		var row protocol.Session
		if err := tx.Select("id", "agent_id").First(&row, "id = ?", id).Error; err != nil {
			if isNotFound(err) {
				return wrapNotFound(fmt.Sprintf("session %q", id))
			}
			return err
		}
		if row.AgentID == "" {
			return wrapNotFound("session agent")
		}
		agents[row.AgentID] = struct{}{}
		observed[id] = row.AgentID
	}
	for _, id := range sortedResourceIDs(agents) {
		if err := lockDiscussionAgent(tx, id); err != nil {
			return err
		}
	}
	for _, id := range sessions {
		row, err := lockDiscussionSession(tx, id)
		if err != nil {
			return err
		}
		if row.AgentID != observed[id] {
			return discussionConflict("session ownership changed")
		}
	}
	return nil
}
func (m *MemStore) validateDiscussionResourcesLocked(d protocol.Discussion) error {
	if _, ok := m.users[d.OwnerUserID]; !ok {
		return wrapNotFound(fmt.Sprintf("user %q", d.OwnerUserID))
	}
	agents, err := discussionAgentIDs(d)
	if err != nil {
		return err
	}
	for id := range discussionSessionIDs(d) {
		s, ok := m.sessions[id]
		if !ok {
			return wrapNotFound(fmt.Sprintf("session %q", id))
		}
		agents[s.AgentID] = struct{}{}
	}
	for _, id := range sortedResourceIDs(agents) {
		if _, ok := m.agents[id]; !ok {
			return wrapNotFound(fmt.Sprintf("agent %q", id))
		}
	}
	return nil
}

func discussionSessionCurrentDB(tx *gorm.DB, id string) (bool, error) {
	var rows []discussionSessionReference
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("session_id = ?", id).Limit(1).Find(&rows).Error
	return len(rows) > 0, err
}

func lockAgentSessions(tx *gorm.DB, id string) error {
	var ids []string
	if err := tx.Model(&protocol.Session{}).Where("agent_id = ?", id).Order("id").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, sessionID := range ids {
		if _, err := lockDiscussionSession(tx, sessionID); err != nil {
			return err
		}
	}
	return nil
}
func lockUserDiscussionResources(tx *gorm.DB, id string) error {
	if err := lockDiscussionOwner(tx, id); err != nil {
		return err
	}
	var agents []string
	if err := tx.Model(&protocol.Agent{}).Where("owner_id = ?", id).Order("id").Pluck("id", &agents).Error; err != nil {
		return err
	}
	for _, agentID := range agents {
		if err := lockDiscussionAgent(tx, agentID); err != nil {
			return err
		}
	}
	var sessions []string
	if err := tx.Model(&protocol.Session{}).Where("user_id = ? OR agent_id IN ?", id, agents).Order("id").Pluck("id", &sessions).Error; err != nil {
		return err
	}
	for _, sessionID := range sessions {
		if _, err := lockDiscussionSession(tx, sessionID); err != nil {
			return err
		}
	}
	return nil
}
