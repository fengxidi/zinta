package store

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"zinta/internal/protocol"
)

// MemStore is an in-memory Store used by unit tests, the e2e suite and the
// in-process hub. It mirrors mysql.go semantics, not performance.
type MemStore struct {
	mu                  sync.RWMutex
	groups              map[string]protocol.GroupConversation
	discussions         map[string]protocol.Discussion
	discussionEvents    map[string][]protocol.DiscussionEvent
	discussionSessions  map[string]map[string]struct{}
	projectGroups       map[string]protocol.ProjectGroup
	projectRequirements map[string]protocol.ProjectRequirement
	projectSessions     map[string]string // sessionID -> requirementID

	users    map[string]protocol.User
	userName map[string]string // name -> id

	keys    map[string]protocol.APIKey
	keyHash map[string]string // token hash -> id

	agents    map[string]protocol.Agent
	agentName map[string]string                         // ownerID+"/"+name -> id
	shares    map[string]map[string]protocol.AgentShare // agentID -> userID -> share

	sessions map[string]protocol.Session
	turns    map[string]protocol.Turn
	// turnEvents keeps persisted streaming events per turn in seq order.
	turnEvents map[string][]protocol.TurnEvent
	// idem reserves Idempotency-Key headers: userID+"\x00"+agentID+"\x00"+hash.
	idem map[string]protocol.IdempotencyRecord

	audit    []protocol.AuditEntry
	auditSeq int64

	oauthClients map[string]protocol.OAuthClient
	oauthCodes   map[string]protocol.OAuthCode
	oauthTokens  map[string]protocol.OAuthToken
}

// NewMem returns an empty in-memory store.
func NewMem() *MemStore {
	return &MemStore{
		groups:              map[string]protocol.GroupConversation{},
		discussions:         map[string]protocol.Discussion{},
		discussionEvents:    map[string][]protocol.DiscussionEvent{},
		discussionSessions:  map[string]map[string]struct{}{},
		projectGroups:       map[string]protocol.ProjectGroup{},
		projectRequirements: map[string]protocol.ProjectRequirement{},
		projectSessions:     map[string]string{},
		users:               map[string]protocol.User{},
		userName:            map[string]string{},
		keys:                map[string]protocol.APIKey{},
		keyHash:             map[string]string{},
		agents:              map[string]protocol.Agent{},
		agentName:           map[string]string{},
		shares:              map[string]map[string]protocol.AgentShare{},
		sessions:            map[string]protocol.Session{},
		turns:               map[string]protocol.Turn{},
		turnEvents:          map[string][]protocol.TurnEvent{},
		idem:                map[string]protocol.IdempotencyRecord{},

		oauthClients: map[string]protocol.OAuthClient{},
		oauthCodes:   map[string]protocol.OAuthCode{},
		oauthTokens:  map[string]protocol.OAuthToken{},
	}
}

func agentKeyName(ownerID, name string) string { return ownerID + "/" + name }

// ---- Users ----

func (m *MemStore) CreateUser(_ context.Context, u protocol.User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.userName[u.Name]; dup {
		return fmt.Errorf("%w: user name %q taken", protocol.ErrConflict, u.Name)
	}
	m.users[u.ID] = u
	m.userName[u.Name] = u.ID
	return nil
}

func (m *MemStore) UserByName(_ context.Context, name string) (protocol.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.userName[name]
	if !ok {
		return protocol.User{}, fmt.Errorf("%w: user %q", protocol.ErrNotFound, name)
	}
	return m.users[id], nil
}

func (m *MemStore) UserByID(_ context.Context, id string) (protocol.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[id]
	if !ok {
		return protocol.User{}, fmt.Errorf("%w: user %q", protocol.ErrNotFound, id)
	}
	return u, nil
}

func (m *MemStore) UsersByIDs(_ context.Context, ids []string) (map[string]protocol.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]protocol.User, len(ids))
	for _, id := range ids {
		if u, ok := m.users[id]; ok {
			out[id] = u
		}
	}
	return out, nil
}

func (m *MemStore) UserByGitHubID(_ context.Context, githubID int64) (protocol.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if githubID != 0 {
		for _, u := range m.users {
			if u.GitHubID == githubID {
				return u, nil
			}
		}
	}
	return protocol.User{}, fmt.Errorf("%w: github user %d", protocol.ErrNotFound, githubID)
}

func (m *MemStore) UserByOIDC(_ context.Context, issuer, subject string) (protocol.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if issuer != "" && subject != "" {
		for _, u := range m.users {
			if u.OIDCIssuer == issuer && u.OIDCSubject == subject {
				return u, nil
			}
		}
	}
	return protocol.User{}, fmt.Errorf("%w: oidc user %s/%s", protocol.ErrNotFound, issuer, subject)
}

func (m *MemStore) ListUsers(_ context.Context, limit int, cursor string) (protocol.Page[protocol.User], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var cur cursorKey
	if cursor != "" {
		k, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.User]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		cur = k
	}
	var all []protocol.User
	for _, u := range m.users {
		if cursor != "" && !after(u.CreatedAt, u.ID, cur) {
			continue
		}
		all = append(all, u)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID > all[j].ID
	})
	limit = ClampLimit(limit)
	page := protocol.Page[protocol.User]{}
	if len(all) > limit {
		last := all[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		all = all[:limit]
	}
	if all == nil {
		all = []protocol.User{}
	}
	page.Items = all
	return page, nil
}

func (m *MemStore) SetUserDisabled(_ context.Context, id string, disabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return fmt.Errorf("%w: user %q", protocol.ErrNotFound, id)
	}
	u.IsDisabled = disabled
	m.users[id] = u
	return nil
}

func (m *MemStore) DeleteUser(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range m.groups {
		if g.OwnerUserID == id {
			return discussionConflict("user owns group discussion history")
		}
	}
	for _, d := range m.discussions {
		if d.OwnerUserID == id {
			return discussionConflict("user owns discussion history")
		}
	}
	for _, a := range m.agents {
		if a.OwnerID == id && m.discussionAgentLocked(a.ID) {
			return discussionConflict("user agent is referenced by group discussion history")
		}
	}
	for _, s := range m.sessions {
		if s.UserID == id && m.discussionSessionLocked(s.ID) {
			return discussionConflict("user session is referenced by group discussion history")
		}
	}
	u, ok := m.users[id]
	if !ok {
		return fmt.Errorf("%w: user %q", protocol.ErrNotFound, id)
	}
	delete(m.users, id)
	delete(m.userName, u.Name)
	for kid, k := range m.keys {
		if k.UserID == id {
			delete(m.keys, kid)
			delete(m.keyHash, k.TokenHash)
		}
	}
	for th, t := range m.oauthTokens {
		if t.UserID == id {
			delete(m.oauthTokens, th)
		}
	}
	for ch, c := range m.oauthCodes {
		if c.UserID == id {
			delete(m.oauthCodes, ch)
		}
	}
	for aid, a := range m.agents {
		if a.OwnerID != id {
			continue
		}
		delete(m.agents, aid)
		delete(m.agentName, agentKeyName(a.OwnerID, a.Name))
		delete(m.shares, aid)
		for sid, s := range m.sessions {
			if s.AgentID == aid {
				delete(m.sessions, sid)
			}
		}
	}
	for _, us := range m.shares {
		delete(us, id)
	}
	for sid, s := range m.sessions {
		if s.UserID == id {
			delete(m.sessions, sid)
		}
	}
	for tid, t := range m.turns {
		if _, ok := m.sessions[t.SessionID]; !ok {
			delete(m.turns, tid)
			delete(m.turnEvents, tid)
		}
	}
	for key, rec := range m.idem {
		_, sessionExists := m.sessions[rec.SessionID]
		if rec.UserID == id || !sessionExists {
			delete(m.idem, key)
		}
	}

	return nil
}

func (m *MemStore) CountAPIKeysByUser(_ context.Context, userID string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, k := range m.keys {
		if k.UserID == userID {
			n++
		}
	}
	return n, nil
}

// ---- API keys ----

func (m *MemStore) CreateAPIKey(_ context.Context, k protocol.APIKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.keyHash[k.TokenHash]; dup {
		return fmt.Errorf("%w: token hash exists", protocol.ErrConflict)
	}
	m.keys[k.ID] = k
	m.keyHash[k.TokenHash] = k.ID
	return nil
}

func (m *MemStore) APIKeyByHash(_ context.Context, tokenHash string) (protocol.APIKey, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.keyHash[tokenHash]
	if !ok {
		return protocol.APIKey{}, fmt.Errorf("%w: api key", protocol.ErrNotFound)
	}
	return m.keys[id], nil
}

func (m *MemStore) DeleteAPIKey(_ context.Context, id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[id]
	if !ok || k.UserID != userID {
		return fmt.Errorf("%w: api key %q", protocol.ErrNotFound, id)
	}
	delete(m.keys, id)
	delete(m.keyHash, k.TokenHash)
	return nil
}

func (m *MemStore) ListAPIKeys(_ context.Context, userID string) ([]protocol.APIKey, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.APIKey
	for _, k := range m.keys {
		if k.UserID == userID {
			out = append(out, k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (m *MemStore) TouchAPIKey(_ context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if k, ok := m.keys[id]; ok {
		k.LastUsedAt = &at
		m.keys[id] = k
	}
	return nil
}

func (m *MemStore) ListAllAPIKeys(_ context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.AdminKeyView], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var cur cursorKey
	if cursor != "" {
		k, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.AdminKeyView]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		cur = k
	}
	var all []protocol.AdminKeyView
	for _, k := range m.keys {
		if userID != "" && k.UserID != userID {
			continue
		}
		if cursor != "" && !after(k.CreatedAt, k.ID, cur) {
			continue
		}
		name := ""
		if u, ok := m.users[k.UserID]; ok {
			name = u.Name
		}
		all = append(all, protocol.AdminKeyView{Key: k, UserName: name})
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].Key.CreatedAt.Equal(all[j].Key.CreatedAt) {
			return all[i].Key.CreatedAt.After(all[j].Key.CreatedAt)
		}
		return all[i].Key.ID > all[j].Key.ID
	})
	limit = ClampLimit(limit)
	page := protocol.Page[protocol.AdminKeyView]{}
	if len(all) > limit {
		last := all[limit-1].Key
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		all = all[:limit]
	}
	if all == nil {
		all = []protocol.AdminKeyView{}
	}
	page.Items = all
	return page, nil
}

func (m *MemStore) DeleteAnyAPIKey(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[id]
	if !ok {
		return fmt.Errorf("%w: api key %q", protocol.ErrNotFound, id)
	}
	delete(m.keys, id)
	delete(m.keyHash, k.TokenHash)
	return nil
}

// ---- Agents ----

func (m *MemStore) CreateAgent(_ context.Context, a protocol.Agent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := agentKeyName(a.OwnerID, a.Name)
	if _, dup := m.agentName[key]; dup {
		return fmt.Errorf("%w: agent %q exists", protocol.ErrConflict, key)
	}
	m.agents[a.ID] = a
	m.agentName[key] = a.ID
	return nil
}

func (m *MemStore) AgentByID(_ context.Context, id string) (protocol.Agent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.agents[id]
	if !ok {
		return protocol.Agent{}, fmt.Errorf("%w: agent %q", protocol.ErrNotFound, id)
	}
	return a, nil
}

func (m *MemStore) AgentByName(_ context.Context, ownerID, name string) (protocol.Agent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id, ok := m.agentName[agentKeyName(ownerID, name)]
	if !ok {
		return protocol.Agent{}, fmt.Errorf("%w: agent %q", protocol.ErrNotFound, name)
	}
	return m.agents[id], nil
}

func (m *MemStore) ListAgents(_ context.Context, f AgentFilter) (protocol.Page[protocol.Agent], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var cur cursorKey
	if f.Cursor != "" {
		k, err := decodeCursor(f.Cursor)
		if err != nil {
			return protocol.Page[protocol.Agent]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		cur = k
	}
	var all []protocol.Agent
	for _, a := range m.agents {
		if a.Visibility != protocol.VisibilityPublic && a.OwnerID != f.ViewerID && !m.sharedWithLocked(a.ID, f.ViewerID) {
			continue
		}
		if f.OwnerID != "" && a.OwnerID != f.OwnerID {
			continue
		}
		if f.Type != "" && a.Type != f.Type {
			continue
		}
		if f.Status != "" && a.Status != f.Status {
			continue
		}
		if f.Cursor != "" && !after(a.CreatedAt, a.ID, cur) {
			continue
		}
		all = append(all, a)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID > all[j].ID
	})
	limit := ClampLimit(f.Limit)
	page := protocol.Page[protocol.Agent]{}
	if len(all) > limit {
		last := all[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		all = all[:limit]
	}
	if all == nil {
		all = []protocol.Agent{}
	}
	page.Items = all
	return page, nil
}

func (m *MemStore) ListOwnAgents(_ context.Context, ownerID string) ([]protocol.Agent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.Agent
	for _, a := range m.agents {
		if a.OwnerID == ownerID {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *MemStore) CountAgentsByOwner(_ context.Context, ownerID string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, a := range m.agents {
		if a.OwnerID == ownerID {
			n++
		}
	}
	return n, nil
}

func (m *MemStore) CountAgentsByStatus(_ context.Context, status string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, a := range m.agents {
		if a.Status == status {
			n++
		}
	}
	return n, nil
}

func (m *MemStore) BatchCountAgentsByOwner(_ context.Context, ownerIDs []string) (map[string]int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]int, len(ownerIDs))
	for _, id := range ownerIDs {
		out[id] = 0
	}
	for _, a := range m.agents {
		if _, ok := out[a.OwnerID]; ok {
			out[a.OwnerID]++
		}
	}
	return out, nil
}

func (m *MemStore) BatchCountAPIKeysByUser(_ context.Context, userIDs []string) (map[string]int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]int, len(userIDs))
	for _, id := range userIDs {
		out[id] = 0
	}
	for _, k := range m.keys {
		if _, ok := out[k.UserID]; ok {
			out[k.UserID]++
		}
	}
	return out, nil
}

func (m *MemStore) UpdateAgent(_ context.Context, a protocol.Agent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.agents[a.ID]
	if !ok {
		return fmt.Errorf("%w: agent %q", protocol.ErrNotFound, a.ID)
	}
	if old.Name != a.Name {
		key := agentKeyName(a.OwnerID, a.Name)
		if _, dup := m.agentName[key]; dup {
			return fmt.Errorf("%w: agent %q exists", protocol.ErrConflict, key)
		}
		delete(m.agentName, agentKeyName(old.OwnerID, old.Name))
		m.agentName[key] = a.ID
	}
	m.agents[a.ID] = a
	return nil
}

func (m *MemStore) UpdateAgentStatus(_ context.Context, id, status, runnerID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.agents[id]
	if !ok {
		return fmt.Errorf("%w: agent %q", protocol.ErrNotFound, id)
	}
	a.Status = status
	a.RunnerID = runnerID
	a.UpdatedAt = at
	m.agents[id] = a
	return nil
}

func (m *MemStore) ResetAllOnlineAgents(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := protocol.Now()
	for id, a := range m.agents {
		if a.Status == protocol.StatusOnline {
			a.Status = protocol.StatusOffline
			a.RunnerID = ""
			a.UpdatedAt = now
			m.agents[id] = a
		}
	}
	return nil
}

func (m *MemStore) ListOnlineAgentIDs(_ context.Context) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var ids []string
	for id, a := range m.agents {
		if a.Status == protocol.StatusOnline {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (m *MemStore) DeleteAgent(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.discussionAgentLocked(id) {
		return discussionConflict("agent is referenced by group discussion history")
	}
	a, ok := m.agents[id]
	if !ok {
		return fmt.Errorf("%w: agent %q", protocol.ErrNotFound, id)
	}
	delete(m.agents, id)
	delete(m.agentName, agentKeyName(a.OwnerID, a.Name))
	delete(m.shares, id)
	for sid, s := range m.sessions {
		if s.AgentID == id {
			delete(m.sessions, sid)
		}
	}
	for tid, t := range m.turns {
		if _, ok := m.sessions[t.SessionID]; !ok {
			delete(m.turns, tid)
			delete(m.turnEvents, tid)
		}
	}
	return nil
}

// ---- agent shares (design: user-sharing-design.md) ----

func (m *MemStore) AddAgentShare(_ context.Context, agentID, userID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.agents[agentID]; !ok {
		return fmt.Errorf("%w: agent %q", protocol.ErrNotFound, agentID)
	}
	if _, ok := m.users[userID]; !ok {
		return fmt.Errorf("%w: user %q", protocol.ErrNotFound, userID)
	}
	if m.shares[agentID] == nil {
		m.shares[agentID] = map[string]protocol.AgentShare{}
	}
	if _, exists := m.shares[agentID][userID]; !exists {
		m.shares[agentID][userID] = protocol.AgentShare{UserID: userID, CreatedAt: at}
	}
	return nil
}

func (m *MemStore) RemoveAgentShare(_ context.Context, agentID, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	us := m.shares[agentID]
	if us == nil {
		return fmt.Errorf("%w: share", protocol.ErrNotFound)
	}
	if _, ok := us[userID]; !ok {
		return fmt.Errorf("%w: share", protocol.ErrNotFound)
	}
	delete(us, userID)
	return nil
}

func (m *MemStore) ListAgentShares(_ context.Context, agentID string) ([]protocol.AgentShare, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []protocol.AgentShare{}
	for _, sh := range m.shares[agentID] {
		if u, ok := m.users[sh.UserID]; ok {
			sh.UserName = u.Name
		}
		out = append(out, sh)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (m *MemStore) IsAgentSharedWith(_ context.Context, agentID, userID string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sharedWithLocked(agentID, userID), nil
}

// sharedWithLocked reports whether userID has a share on agentID.
// Caller must hold m.mu (read or write).
func (m *MemStore) sharedWithLocked(agentID, userID string) bool {
	us := m.shares[agentID]
	if us == nil || userID == "" {
		return false
	}
	_, ok := us[userID]
	return ok
}

func (m *MemStore) AgentByShareToken(_ context.Context, token string) (protocol.Agent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, a := range m.agents {
		if a.ShareToken != "" && a.ShareToken == token {
			return a, nil
		}
	}
	return protocol.Agent{}, fmt.Errorf("%w: agent", protocol.ErrNotFound)
}

// ---- Sessions ----

func (m *MemStore) CreateSession(_ context.Context, s protocol.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[s.ID] = s
	return nil
}

func (m *MemStore) SessionByID(_ context.Context, id string) (protocol.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	if !ok {
		return protocol.Session{}, fmt.Errorf("%w: session %q", protocol.ErrNotFound, id)
	}
	return s, nil
}

func (m *MemStore) ListSessions(_ context.Context, userID, agentID string, limit int, cursor string) (protocol.Page[protocol.Session], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var cur cursorKey
	if cursor != "" {
		k, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.Session]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		cur = k
	}
	var all []protocol.Session
	for _, s := range m.sessions {
		if s.UserID != userID {
			continue
		}
		if agentID != "" && s.AgentID != agentID {
			continue
		}
		// Group discussion and project sessions are reached through their
		// parent aggregates, never as private-chat sessions.
		if len(m.discussionSessions[s.ID]) > 0 {
			continue
		}
		if _, linked := m.projectSessions[s.ID]; linked {
			continue
		}
		if cursor != "" && !after(s.CreatedAt, s.ID, cur) {
			continue
		}
		all = append(all, s)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID > all[j].ID
	})
	limit = ClampLimit(limit)
	page := protocol.Page[protocol.Session]{}
	if len(all) > limit {
		last := all[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		all = all[:limit]
	}
	if all == nil {
		all = []protocol.Session{}
	}
	page.Items = all
	return page, nil
}

func (m *MemStore) CountActiveSessionsByAgent(_ context.Context, agentID string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, s := range m.sessions {
		if s.AgentID == agentID && s.Status == protocol.SessionActive {
			n++
		}
	}
	return n, nil
}

func (m *MemStore) CloseSession(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return fmt.Errorf("%w: session %q", protocol.ErrNotFound, id)
	}
	s.Status = protocol.SessionClosed
	s.UpdatedAt = protocol.Now()
	m.sessions[id] = s
	return nil
}

// DeleteSession removes a session with its turns and persisted events.
func (m *MemStore) DeleteSession(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.discussionSessionLocked(id) {
		return discussionConflict("session is referenced by group discussion history")
	}
	if _, ok := m.sessions[id]; !ok {
		return fmt.Errorf("%w: session %q", protocol.ErrNotFound, id)
	}
	delete(m.sessions, id)
	for tid, t := range m.turns {
		if t.SessionID == id {
			delete(m.turns, tid)
			delete(m.turnEvents, tid)
		}
	}
	return nil
}

func (m *MemStore) SetSessionShare(_ context.Context, sessionID, token string, expires *time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return fmt.Errorf("%w: session %q", protocol.ErrNotFound, sessionID)
	}
	s.ShareToken = token
	s.ShareExpiresAt = expires
	m.sessions[sessionID] = s
	return nil
}

func (m *MemStore) SessionByShareToken(_ context.Context, token string) (protocol.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if token == "" {
		return protocol.Session{}, fmt.Errorf("%w: session", protocol.ErrNotFound)
	}
	for _, s := range m.sessions {
		if s.ShareToken != token {
			continue
		}
		if s.ShareExpiresAt != nil && protocol.Now().After(*s.ShareExpiresAt) {
			return protocol.Session{}, fmt.Errorf("%w: share link expired", protocol.ErrGone)
		}
		return s, nil
	}
	return protocol.Session{}, fmt.Errorf("%w: session", protocol.ErrNotFound)
}

func (m *MemStore) RecordTurnDone(_ context.Context, sessionID, nativeSessionID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok {
		return fmt.Errorf("%w: session %q", protocol.ErrNotFound, sessionID)
	}
	s.Turns++
	if nativeSessionID != "" {
		s.NativeSessionID = nativeSessionID
	}
	s.UpdatedAt = at
	m.sessions[sessionID] = s
	return nil
}

// ---- Turns ----

func (m *MemStore) CreateTurn(_ context.Context, t protocol.Turn) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turns[t.ID] = t
	return nil
}

func idemScopeKey(userID, agentID, keyHash string) string {
	return userID + "\x00" + agentID + "\x00" + keyHash
}

func (m *MemStore) IdempotencyByKey(_ context.Context, userID, agentID, keyHash string) (protocol.IdempotencyRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.idem[idemScopeKey(userID, agentID, keyHash)]
	if !ok {
		return protocol.IdempotencyRecord{}, fmt.Errorf("%w: idempotency key", protocol.ErrNotFound)
	}
	return rec, nil
}

func (m *MemStore) CreateTurnIdempotent(_ context.Context, t protocol.Turn, rec protocol.IdempotencyRecord) (protocol.IdempotencyRecord, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	scope := idemScopeKey(rec.UserID, rec.AgentID, rec.KeyHash)
	if existing, ok := m.idem[scope]; ok {
		return existing, true, nil
	}
	m.turns[t.ID] = t
	m.idem[scope] = rec
	return rec, false, nil
}

func (m *MemStore) FailInterruptedTurns(_ context.Context, at time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, t := range m.turns {
		if t.Status != protocol.TurnQueued && t.Status != protocol.TurnStreaming {
			continue
		}
		t.Status = protocol.TurnError
		t.Error = "interrupted by hub restart"
		t.FinishedAt = &at
		m.turns[id] = t
		n++
	}
	return n, nil
}

func (m *MemStore) TurnByID(_ context.Context, id string) (protocol.Turn, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.turns[id]
	if !ok {
		return protocol.Turn{}, fmt.Errorf("%w: turn %q", protocol.ErrNotFound, id)
	}
	return t, nil
}

func (m *MemStore) ListTurns(_ context.Context, sessionID string, limit int, cursor string) (protocol.Page[protocol.Turn], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var cur cursorKey
	if cursor != "" {
		k, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[protocol.Turn]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		cur = k
	}
	var all []protocol.Turn
	for _, t := range m.turns {
		if t.SessionID != sessionID {
			continue
		}
		if cursor != "" && !after(t.CreatedAt, t.ID, cur) {
			continue
		}
		all = append(all, t)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID > all[j].ID
	})
	limit = ClampLimit(limit)
	page := protocol.Page[protocol.Turn]{}
	if len(all) > limit {
		last := all[limit-1]
		page.NextCursor = encodeCursor(cursorKey{At: last.CreatedAt, ID: last.ID})
		all = all[:limit]
	}
	page.Items = all
	return page, nil
}

func (m *MemStore) MaxTurnSeq(_ context.Context, sessionID string) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var max int
	for _, t := range m.turns {
		if t.SessionID == sessionID && t.Seq > max {
			max = t.Seq
		}
	}
	return max, nil
}

func (m *MemStore) MarkTurnStarted(_ context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.turns[id]
	if !ok {
		return fmt.Errorf("%w: turn %q", protocol.ErrNotFound, id)
	}
	t.Status = protocol.TurnStreaming
	t.StartedAt = &at
	m.turns[id] = t
	return nil
}

func (m *MemStore) FinishTurn(_ context.Context, id, status, errMsg string, events, textLen int, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.turns[id]
	if !ok {
		return fmt.Errorf("%w: turn %q", protocol.ErrNotFound, id)
	}
	t.Status = status
	t.Error = errMsg
	t.EventsCount = events
	t.TextLen = textLen
	t.FinishedAt = &at
	m.turns[id] = t
	return nil
}

func (m *MemStore) FinishTurnAndSession(_ context.Context, turnID, sessionID, status, errMsg string, events, textLen int, at time.Time, nativeSessionID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.turns[turnID]
	if !ok {
		return fmt.Errorf("%w: turn %q", protocol.ErrNotFound, turnID)
	}
	t.Status = status
	t.Error = errMsg
	t.EventsCount = events
	t.TextLen = textLen
	t.FinishedAt = &at
	m.turns[turnID] = t
	s, ok := m.sessions[sessionID]
	if status != protocol.TurnDone {
		if nativeSessionID != "" && ok {
			s.NativeSessionID = nativeSessionID
			m.sessions[sessionID] = s
		}
		return nil
	}
	if !ok {
		return fmt.Errorf("%w: session %q", protocol.ErrNotFound, sessionID)
	}
	s.Turns++
	s.UpdatedAt = at
	if nativeSessionID != "" {
		s.NativeSessionID = nativeSessionID
	}
	m.sessions[sessionID] = s
	return nil
}

func (m *MemStore) AppendTurnEvent(_ context.Context, ev protocol.TurnEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.turnEvents[ev.TurnID]
	for i := range list {
		if list[i].Seq == ev.Seq { // idempotent on retry
			list[i] = ev
			m.turnEvents[ev.TurnID] = list
			return nil
		}
	}
	m.turnEvents[ev.TurnID] = append(list, ev)
	return nil
}

func (m *MemStore) ListTurnEvents(_ context.Context, turnID string, afterSeq, limit int) ([]protocol.TurnEvent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 || limit > MaxTurnEventsLimit {
		limit = MaxTurnEventsLimit
	}
	var out []protocol.TurnEvent
	for _, ev := range m.turnEvents[turnID] {
		if ev.Seq <= afterSeq {
			continue
		}
		out = append(out, ev)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// ---- Audit ----

func (m *MemStore) AppendAudit(_ context.Context, e protocol.AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.auditSeq++
	e.ID = m.auditSeq
	if e.At.IsZero() {
		e.At = protocol.Now()
	}
	m.audit = append(m.audit, e)
	return nil
}

func (m *MemStore) ListAudit(_ context.Context, limit int, cursor string) (protocol.Page[protocol.AuditEntry], error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	limit = ClampLimit(limit)

	var cur int64 = 1<<62 - 1
	if cursor != "" {
		v, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil {
			return protocol.Page[protocol.AuditEntry]{}, fmt.Errorf("%w: invalid cursor", protocol.ErrBadRequest)
		}
		cur = v
	}

	page := protocol.Page[protocol.AuditEntry]{}
	items := []protocol.AuditEntry{}
	for i := len(m.audit) - 1; i >= 0; i-- {
		e := m.audit[i]
		if e.ID >= cur {
			continue
		}
		items = append(items, e)
		if len(items) == limit+1 {
			break
		}
	}
	if len(items) > limit {
		items = items[:limit]
		page.NextCursor = fmt.Sprint(items[limit-1].ID)
	}
	page.Items = items
	return page, nil
}

// Close implements Store.
func (m *MemStore) Close() error { return nil }
