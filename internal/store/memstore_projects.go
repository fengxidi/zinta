package store

import (
	"context"
	"fmt"

	"agentregistry/internal/protocol"
)

func (m *MemStore) CreateProjectGroup(_ context.Context, g protocol.ProjectGroup) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.projectGroups[g.ID]; ok {
		return discussionConflict("project group already exists")
	}
	if _, ok := m.users[g.OwnerUserID]; !ok {
		return wrapNotFound(fmt.Sprintf("user %q", g.OwnerUserID))
	}
	if g.ActiveRequirementID != "" {
		return discussionConflict("new project group cannot have an active requirement")
	}
	if g.Status == "" {
		g.Status = protocol.ProjectGroupStatusActive
	}
	if g.Version == 0 {
		g.Version = 1
	}
	m.projectGroups[g.ID] = cloneProjectGroup(g)
	return nil
}

func (m *MemStore) ProjectGroupByID(_ context.Context, id string) (protocol.ProjectGroup, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	g, ok := m.projectGroups[id]
	if !ok {
		return g, wrapNotFound("project group")
	}
	return cloneProjectGroup(g), nil
}

func (m *MemStore) ListProjectGroups(_ context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.ProjectGroup], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := make([]protocol.ProjectGroup, 0)
	for _, g := range m.projectGroups {
		if g.OwnerUserID == userID {
			items = append(items, cloneProjectGroup(g))
		}
	}
	return paginateAggregates(items, limit, cursor, projectGroupPageKey)
}

func (m *MemStore) SaveProjectGroup(_ context.Context, g protocol.ProjectGroup, expectedVersion int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.projectGroups[g.ID]
	if !ok {
		return wrapNotFound("project group")
	}
	if err := validateProjectGroupSave(old, g, expectedVersion); err != nil {
		return err
	}
	g.CreatedAt = old.CreatedAt
	m.projectGroups[g.ID] = cloneProjectGroup(g)
	return nil
}

func (m *MemStore) DeleteProjectGroup(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.projectGroups[id]
	if !ok {
		return wrapNotFound("project group")
	}
	if g.ActiveRequirementID != "" {
		return discussionConflict("project group has an active requirement")
	}
	for _, r := range m.projectRequirements {
		if r.GroupID == id && r.Active() {
			return discussionConflict("project group has an active requirement")
		}
	}
	for rid, r := range m.projectRequirements {
		if r.GroupID != id {
			continue
		}
		delete(m.projectRequirements, rid)
		for sessionID, linked := range m.projectSessions {
			if linked == rid {
				delete(m.projectSessions, sessionID)
			}
		}
	}
	delete(m.projectGroups, id)
	return nil
}

func (m *MemStore) CreateProjectRequirement(_ context.Context, r protocol.ProjectRequirement) (protocol.ProjectRequirement, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.IdempotencyKey != "" {
		for _, old := range m.projectRequirements {
			if old.OwnerUserID != r.OwnerUserID || old.GroupID != r.GroupID || old.IdempotencyKey != r.IdempotencyKey {
				continue
			}
			if old.RequestHash != r.RequestHash {
				return protocol.ProjectRequirement{}, false, discussionConflict("project requirement idempotency key has different input")
			}
			return cloneProjectRequirement(old), true, nil
		}
	}
	g, ok := m.projectGroups[r.GroupID]
	if !ok || g.OwnerUserID != r.OwnerUserID {
		return protocol.ProjectRequirement{}, false, wrapNotFound("project group")
	}
	if _, dup := m.projectRequirements[r.ID]; dup {
		return protocol.ProjectRequirement{}, false, discussionConflict("project requirement already exists")
	}
	if g.Status == protocol.ProjectGroupStatusArchived {
		return protocol.ProjectRequirement{}, false, discussionConflict("project group is archived")
	}
	if g.ActiveRequirementID != "" {
		return protocol.ProjectRequirement{}, false, discussionConflict("project group already has an active requirement")
	}
	if r.Terminal() {
		return protocol.ProjectRequirement{}, false, discussionConflict("new requirement must be active")
	}
	if r.Version == 0 {
		r.Version = 1
	}
	g.ActiveRequirementID = r.ID
	g.Version++
	g.UpdatedAt = protocol.Now()
	m.projectGroups[g.ID] = g
	m.projectRequirements[r.ID] = cloneProjectRequirement(r)
	return cloneProjectRequirement(r), false, nil
}

func (m *MemStore) ProjectRequirementByID(_ context.Context, id string) (protocol.ProjectRequirement, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.projectRequirements[id]
	if !ok {
		return r, wrapNotFound("project requirement")
	}
	return cloneProjectRequirement(r), nil
}

func (m *MemStore) ProjectRequirementByIdempotency(_ context.Context, ownerID, groupID, key string) (protocol.ProjectRequirement, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if key != "" {
		for _, r := range m.projectRequirements {
			if r.OwnerUserID == ownerID && r.GroupID == groupID && r.IdempotencyKey == key {
				return cloneProjectRequirement(r), nil
			}
		}
	}
	return protocol.ProjectRequirement{}, wrapNotFound("project requirement idempotency key")
}

func (m *MemStore) ListProjectRequirements(_ context.Context, groupID string, limit int, cursor string) (protocol.Page[protocol.ProjectRequirement], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	items := make([]protocol.ProjectRequirement, 0)
	for _, r := range m.projectRequirements {
		if r.GroupID == groupID {
			items = append(items, cloneProjectRequirement(r))
		}
	}
	return paginateAggregates(items, limit, cursor, projectRequirementPageKey)
}

func (m *MemStore) SaveProjectRequirement(_ context.Context, r protocol.ProjectRequirement, expectedVersion int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.projectRequirements[r.ID]
	if !ok {
		return wrapNotFound("project requirement")
	}
	if err := validateProjectRequirementSave(old, r, expectedVersion); err != nil {
		return err
	}
	g, ok := m.projectGroups[r.GroupID]
	if !ok {
		return wrapNotFound("project group")
	}
	if !r.Terminal() && g.ActiveRequirementID != r.ID {
		return discussionConflict("requirement does not own the active slot")
	}
	if r.Terminal() && g.ActiveRequirementID == r.ID {
		g.ActiveRequirementID = ""
		g.Version++
		g.UpdatedAt = protocol.Now()
		m.projectGroups[g.ID] = g
	}
	r.CreatedAt = old.CreatedAt
	m.projectRequirements[r.ID] = cloneProjectRequirement(r)
	return nil
}

func (m *MemStore) ActiveProjectRequirements(_ context.Context) ([]protocol.ProjectRequirement, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]protocol.ProjectRequirement, 0)
	for _, r := range m.projectRequirements {
		if r.Active() {
			out = append(out, cloneProjectRequirement(r))
		}
	}
	return out, nil
}

func (m *MemStore) LinkProjectSession(_ context.Context, sessionID, requirementID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[sessionID]; !ok {
		return wrapNotFound("session")
	}
	if _, ok := m.projectRequirements[requirementID]; !ok {
		return wrapNotFound("project requirement")
	}
	m.projectSessions[sessionID] = requirementID
	return nil
}

func (m *MemStore) ProjectSession(_ context.Context, sessionID string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.projectSessions[sessionID]
	return ok, nil
}
