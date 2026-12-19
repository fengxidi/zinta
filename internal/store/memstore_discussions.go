package store

import (
	"context"

	"agentregistry/internal/protocol"
)

func (m *MemStore) CreateGroup(_ context.Context, g protocol.GroupConversation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.groups[g.ID]; ok {
		return discussionConflict("group already exists")
	}
	if g.ActiveDiscussionID != "" {
		return discussionConflict("new group cannot have an active discussion")
	}
	if err := m.validateDiscussionResourcesLocked(groupResources(g)); err != nil {
		return err
	}
	m.groups[g.ID] = cloneGroup(g)
	return nil
}
func (m *MemStore) GroupByID(_ context.Context, id string) (protocol.GroupConversation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	g, ok := m.groups[id]
	if !ok {
		return g, wrapNotFound("group")
	}
	return cloneGroup(g), nil
}
func (m *MemStore) ListGroups(_ context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.GroupConversation], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows := []protocol.GroupConversation{}
	for _, g := range m.groups {
		if g.OwnerUserID == userID {
			rows = append(rows, cloneGroup(g))
		}
	}
	return paginateAggregates(rows, limit, cursor, groupPageKey)
}
func (m *MemStore) UpdateGroup(_ context.Context, g protocol.GroupConversation, expected int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.groups[g.ID]
	if !ok {
		return wrapNotFound("group")
	}
	if err := validateGroupUpdate(old, g, expected); err != nil {
		return err
	}
	if err := m.validateDiscussionResourcesLocked(groupResources(g)); err != nil {
		return err
	}
	g.CreatedAt = old.CreatedAt
	m.groups[g.ID] = cloneGroup(g)
	return nil
}
func (m *MemStore) DeleteGroup(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.groups[id]; !ok {
		return wrapNotFound("group")
	}
	discussionIDs := make([]string, 0)
	sessionIDs := make(map[string]struct{})
	for discussionID, d := range m.discussions {
		if d.GroupID != id {
			continue
		}
		if protocol.DiscussionActive(d.Status) {
			return discussionConflict("group has an active discussion")
		}
		discussionIDs = append(discussionIDs, discussionID)
		for sessionID := range discussionSessionIDs(d) {
			sessionIDs[sessionID] = struct{}{}
		}
	}
	for _, discussionID := range discussionIDs {
		m.saveDiscussionSessionReferencesLocked(m.discussions[discussionID], protocol.Discussion{})
		delete(m.discussionEvents, discussionID)
		delete(m.discussions, discussionID)
	}
	delete(m.groups, id)
	for sessionID := range sessionIDs {
		if m.discussionSessionLocked(sessionID) {
			continue
		}
		if _, ok := m.sessions[sessionID]; !ok {
			continue
		}
		delete(m.sessions, sessionID)
		for turnID, turn := range m.turns {
			if turn.SessionID != sessionID {
				continue
			}
			delete(m.turns, turnID)
			delete(m.turnEvents, turnID)
		}
	}
	return nil
}
func (m *MemStore) CreateDiscussion(_ context.Context, d protocol.Discussion) (protocol.Discussion, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Replay precedes archived/active checks, including after completion.
	if d.IdempotencyKey != "" {
		for _, old := range m.discussions {
			if old.OwnerUserID == d.OwnerUserID && old.GroupID == d.GroupID && old.IdempotencyKey == d.IdempotencyKey {
				if old.RequestHash != d.RequestHash {
					return protocol.Discussion{}, false, discussionConflict("idempotency key has different input")
				}
				return cloneDiscussion(old), true, nil
			}
		}
	}
	g, ok := m.groups[d.GroupID]
	if !ok || g.OwnerUserID != d.OwnerUserID {
		return protocol.Discussion{}, false, wrapNotFound("group")
	}
	if _, ok := m.discussions[d.ID]; ok {
		return protocol.Discussion{}, false, discussionConflict("discussion already exists")
	}
	if g.Status == "archived" || g.ActiveDiscussionID != "" {
		return protocol.Discussion{}, false, discussionConflict("group archived or busy")
	}
	if d.GroupVersion != g.Version {
		return protocol.Discussion{}, false, discussionConflict("group configuration version changed")
	}
	if d.AllowTools != g.AllowTools {
		return protocol.Discussion{}, false, discussionConflict("discussion mode does not match group configuration")
	}
	if d.LastSeq != 0 {
		return protocol.Discussion{}, false, discussionConflict("new discussion must start without events")
	}
	if err := validateExecutions(d); err != nil {
		return protocol.Discussion{}, false, err
	}
	if err := m.validateDiscussionResourcesLocked(d); err != nil {
		return protocol.Discussion{}, false, err
	}
	if protocol.DiscussionActive(d.Status) {
		g.ActiveDiscussionID = d.ID
		g.Version++
		m.groups[g.ID] = g
	}
	m.saveDiscussionSessionReferencesLocked(protocol.Discussion{}, d)
	m.discussions[d.ID] = cloneDiscussion(d)
	return cloneDiscussion(d), false, nil
}
func (m *MemStore) DiscussionByID(_ context.Context, id string) (protocol.Discussion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.discussions[id]
	if !ok {
		return d, wrapNotFound("discussion")
	}
	return cloneDiscussion(d), nil
}
func (m *MemStore) ListDiscussions(_ context.Context, groupID string, limit int, cursor string) (protocol.Page[protocol.Discussion], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows := []protocol.Discussion{}
	for _, d := range m.discussions {
		if d.GroupID == groupID {
			rows = append(rows, cloneDiscussion(d))
		}
	}
	return paginateAggregates(rows, limit, cursor, discussionPageKey)
}
func (m *MemStore) SaveDiscussion(_ context.Context, d protocol.Discussion, expected int, events []protocol.DiscussionEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.discussions[d.ID]
	if !ok {
		return wrapNotFound("discussion")
	}
	if err := validateDiscussionSave(old, d, expected, events); err != nil {
		return err
	}
	if err := m.validateDiscussionResourcesLocked(d); err != nil {
		return err
	}
	g := m.groups[d.GroupID]
	if protocol.DiscussionActive(d.Status) {
		if g.ActiveDiscussionID != d.ID {
			if g.Status == "archived" || g.ActiveDiscussionID != "" {
				return discussionConflict("group archived or busy")
			}
			g.ActiveDiscussionID = d.ID
			g.Version++
		}
	} else if g.ActiveDiscussionID == d.ID {
		g.ActiveDiscussionID = ""
		g.Version++
	}
	m.groups[g.ID] = g
	m.saveDiscussionSessionReferencesLocked(old, d)
	d.CreatedAt = old.CreatedAt
	m.discussions[d.ID] = cloneDiscussion(d)
	for _, e := range events {
		e.Event = nil
		m.discussionEvents[d.ID] = append(m.discussionEvents[d.ID], e)
	}
	return nil
}
func (m *MemStore) ListDiscussionEvents(_ context.Context, id string, after, limit int) ([]protocol.DiscussionEvent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []protocol.DiscussionEvent{}
	limit = ClampLimit(limit)
	for _, e := range m.discussionEvents[id] {
		if e.Seq > after {
			out = append(out, e)
			if len(out) == limit {
				break
			}
		}
	}
	return out, nil
}
func (m *MemStore) ActiveDiscussions(_ context.Context) ([]protocol.Discussion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []protocol.Discussion{}
	for _, d := range m.discussions {
		if protocol.DiscussionActive(d.Status) {
			out = append(out, cloneDiscussion(d))
		}
	}
	return out, nil
}
func (m *MemStore) DiscussionSession(_ context.Context, id string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.discussionSessionLocked(id), nil
}
func (m *MemStore) discussionSessionLocked(id string) bool {
	return id != "" && len(m.discussionSessions[id]) != 0
}

func (m *MemStore) discussionAgentLocked(id string) bool {
	for _, g := range m.groups {
		if referencesAgent(g, id) {
			return true
		}
	}
	for _, d := range m.discussions {
		if discussionReferencesAgent(d, id) {
			return true
		}
	}
	for _, s := range m.sessions {
		if s.AgentID == id && m.discussionSessionLocked(s.ID) {
			return true
		}
	}
	return false
}

func (m *MemStore) DiscussionByIdempotency(_ context.Context, ownerID, groupID, key string) (protocol.Discussion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if key != "" {
		for _, d := range m.discussions {
			if d.OwnerUserID == ownerID && d.GroupID == groupID && d.IdempotencyKey == key {
				return cloneDiscussion(d), nil
			}
		}
	}
	return protocol.Discussion{}, wrapNotFound("discussion idempotency key")
}
