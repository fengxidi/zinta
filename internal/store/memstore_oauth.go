package store

import (
	"context"
	"fmt"
	"time"

	"agentregistry/internal/protocol"
)

// ---- OAuth 2.1 for MCP clients (design §8.2) ----

func (m *MemStore) CreateOAuthClient(_ context.Context, c protocol.OAuthClient) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.oauthClients[c.ID]; dup {
		return fmt.Errorf("%w: oauth client exists", protocol.ErrConflict)
	}
	m.oauthClients[c.ID] = c
	return nil
}

func (m *MemStore) OAuthClientByID(_ context.Context, id string) (protocol.OAuthClient, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.oauthClients[id]
	if !ok {
		return protocol.OAuthClient{}, fmt.Errorf("%w: oauth client", protocol.ErrNotFound)
	}
	return c, nil
}

func (m *MemStore) CreateOAuthCode(_ context.Context, c protocol.OAuthCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.oauthCodes[c.Hash]; dup {
		return fmt.Errorf("%w: authorization code exists", protocol.ErrConflict)
	}
	m.oauthCodes[c.Hash] = c
	return nil
}

func (m *MemStore) ConsumeOAuthCode(_ context.Context, hash string, now time.Time) (protocol.OAuthCode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.oauthCodes[hash]
	if !ok || c.UsedAt != nil || c.Expired(now) {
		return protocol.OAuthCode{}, fmt.Errorf("%w: authorization code", protocol.ErrNotFound)
	}
	used := now
	c.UsedAt = &used
	m.oauthCodes[hash] = c
	return c, nil
}

func (m *MemStore) CreateOAuthToken(_ context.Context, t protocol.OAuthToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.oauthTokens[t.Hash]; dup {
		return fmt.Errorf("%w: oauth token exists", protocol.ErrConflict)
	}
	m.oauthTokens[t.Hash] = t
	return nil
}

func (m *MemStore) OAuthTokenByHash(_ context.Context, hash string, now time.Time) (protocol.OAuthToken, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.oauthTokens[hash]
	if !ok || !t.Active(now) {
		return protocol.OAuthToken{}, fmt.Errorf("%w: oauth token", protocol.ErrNotFound)
	}
	return t, nil
}

func (m *MemStore) RevokeOAuthToken(_ context.Context, hash string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.oauthTokens[hash]
	if !ok {
		return fmt.Errorf("%w: oauth token", protocol.ErrNotFound)
	}
	t.Revoked = true
	m.oauthTokens[hash] = t
	return nil
}
