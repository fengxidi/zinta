package store

import (
	"context"
	"errors"
	"time"

	"agentregistry/internal/protocol"
)

// EphemeralConversations keeps registry/configuration records in the embedded
// store while routing private conversation state through memory. It is used by
// desktop local mode when the user opts out of writing chats to SQLite.
//
// Group discussions and project groups are durable aggregates in the embedded
// store, and their child sessions must live in the same store so resource
// validation can see them. Those sessions are created through
// ScopedSessionCreator and stay durable; only private chats are ephemeral.
type EphemeralConversations struct {
	Store
	mem *MemStore
}

// ScopedSessionCreator is implemented by stores that keep private chats
// ephemeral while group-discussion and project sessions remain durable. The
// aggregate rows that reference those sessions live in the same durable store.
type ScopedSessionCreator interface {
	CreateScopedSession(ctx context.Context, s protocol.Session) error
}

// CreateScopedSession creates a group-discussion or project session in the
// store that owns its parent record. Stores without a separate ephemeral
// conversation backend simply create a normal session.
func CreateScopedSession(ctx context.Context, st Store, s protocol.Session) error {
	if c, ok := st.(ScopedSessionCreator); ok {
		return c.CreateScopedSession(ctx, s)
	}
	return st.CreateSession(ctx, s)
}

func WithEphemeralConversations(base Store) Store {
	return &EphemeralConversations{Store: base, mem: NewMem()}
}

func (s *EphemeralConversations) CreateSession(ctx context.Context, v protocol.Session) error {
	return s.mem.CreateSession(ctx, v)
}

// CreateScopedSession keeps discussion/project child sessions in the durable
// store so the discussion and project aggregates can validate their session
// references.
func (s *EphemeralConversations) CreateScopedSession(ctx context.Context, v protocol.Session) error {
	return s.Store.CreateSession(ctx, v)
}

func (s *EphemeralConversations) ephemeralSession(ctx context.Context, id string) bool {
	if id == "" {
		return false
	}
	_, err := s.mem.SessionByID(ctx, id)
	return err == nil
}

func (s *EphemeralConversations) ephemeralTurn(ctx context.Context, id string) bool {
	if id == "" {
		return false
	}
	_, err := s.mem.TurnByID(ctx, id)
	return err == nil
}

func (s *EphemeralConversations) DeleteAgent(ctx context.Context, id string) error {
	s.mem.purgeSessions(func(session protocol.Session) bool { return session.AgentID == id })
	return s.Store.DeleteAgent(ctx, id)
}

func (s *EphemeralConversations) DeleteUser(ctx context.Context, id string) error {
	s.mem.purgeSessions(func(session protocol.Session) bool { return session.UserID == id })
	return s.Store.DeleteUser(ctx, id)
}

func (m *MemStore) purgeSessions(match func(protocol.Session) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, session := range m.sessions {
		if !match(session) {
			continue
		}
		delete(m.sessions, id)
		for turnID, turn := range m.turns {
			if turn.SessionID == id {
				delete(m.turns, turnID)
				delete(m.turnEvents, turnID)
			}
		}
	}
}

func (s *EphemeralConversations) SessionByID(ctx context.Context, id string) (protocol.Session, error) {
	v, err := s.mem.SessionByID(ctx, id)
	if err == nil {
		return v, nil
	}
	if !errors.Is(err, protocol.ErrNotFound) {
		return protocol.Session{}, err
	}
	return s.Store.SessionByID(ctx, id)
}

// ListSessions lists private conversations only. Scoped sessions (group
// discussion children and project sessions) are reached through their parent
// aggregate and are not part of the private chat list.
func (s *EphemeralConversations) ListSessions(ctx context.Context, userID, agentID string, limit int, cursor string) (protocol.Page[protocol.Session], error) {
	return s.mem.ListSessions(ctx, userID, agentID, limit, cursor)
}

func (s *EphemeralConversations) CountActiveSessionsByAgent(ctx context.Context, agentID string) (int, error) {
	ephemeral, err := s.mem.CountActiveSessionsByAgent(ctx, agentID)
	if err != nil {
		return 0, err
	}
	durable, err := s.Store.CountActiveSessionsByAgent(ctx, agentID)
	if err != nil {
		return 0, err
	}
	return ephemeral + durable, nil
}

func (s *EphemeralConversations) CloseSession(ctx context.Context, id string) error {
	if s.ephemeralSession(ctx, id) {
		return s.mem.CloseSession(ctx, id)
	}
	return s.Store.CloseSession(ctx, id)
}

func (s *EphemeralConversations) DeleteSession(ctx context.Context, id string) error {
	if s.ephemeralSession(ctx, id) {
		return s.mem.DeleteSession(ctx, id)
	}
	return s.Store.DeleteSession(ctx, id)
}

func (s *EphemeralConversations) SetSessionShare(ctx context.Context, sessionID, token string, expires *time.Time) error {
	if s.ephemeralSession(ctx, sessionID) {
		return s.mem.SetSessionShare(ctx, sessionID, token, expires)
	}
	return s.Store.SetSessionShare(ctx, sessionID, token, expires)
}

func (s *EphemeralConversations) SessionByShareToken(ctx context.Context, token string) (protocol.Session, error) {
	v, err := s.mem.SessionByShareToken(ctx, token)
	if err == nil {
		return v, nil
	}
	if !errors.Is(err, protocol.ErrNotFound) {
		return protocol.Session{}, err
	}
	return s.Store.SessionByShareToken(ctx, token)
}

func (s *EphemeralConversations) RecordTurnDone(ctx context.Context, sessionID, nativeSessionID string, at time.Time) error {
	if s.ephemeralSession(ctx, sessionID) {
		return s.mem.RecordTurnDone(ctx, sessionID, nativeSessionID, at)
	}
	return s.Store.RecordTurnDone(ctx, sessionID, nativeSessionID, at)
}

func (s *EphemeralConversations) CreateTurn(ctx context.Context, v protocol.Turn) error {
	if s.ephemeralSession(ctx, v.SessionID) {
		return s.mem.CreateTurn(ctx, v)
	}
	return s.Store.CreateTurn(ctx, v)
}

func (s *EphemeralConversations) TurnByID(ctx context.Context, id string) (protocol.Turn, error) {
	v, err := s.mem.TurnByID(ctx, id)
	if err == nil {
		return v, nil
	}
	if !errors.Is(err, protocol.ErrNotFound) {
		return protocol.Turn{}, err
	}
	return s.Store.TurnByID(ctx, id)
}

func (s *EphemeralConversations) ListTurns(ctx context.Context, sessionID string, limit int, cursor string) (protocol.Page[protocol.Turn], error) {
	if s.ephemeralSession(ctx, sessionID) {
		return s.mem.ListTurns(ctx, sessionID, limit, cursor)
	}
	return s.Store.ListTurns(ctx, sessionID, limit, cursor)
}

func (s *EphemeralConversations) MaxTurnSeq(ctx context.Context, sessionID string) (int, error) {
	if s.ephemeralSession(ctx, sessionID) {
		return s.mem.MaxTurnSeq(ctx, sessionID)
	}
	return s.Store.MaxTurnSeq(ctx, sessionID)
}

func (s *EphemeralConversations) MarkTurnStarted(ctx context.Context, id string, at time.Time) error {
	if s.ephemeralTurn(ctx, id) {
		return s.mem.MarkTurnStarted(ctx, id, at)
	}
	return s.Store.MarkTurnStarted(ctx, id, at)
}

func (s *EphemeralConversations) FinishTurn(ctx context.Context, id, status, errMsg string, events, textLen int, at time.Time) error {
	if s.ephemeralTurn(ctx, id) {
		return s.mem.FinishTurn(ctx, id, status, errMsg, events, textLen, at)
	}
	return s.Store.FinishTurn(ctx, id, status, errMsg, events, textLen, at)
}

func (s *EphemeralConversations) FinishTurnAndSession(ctx context.Context, turnID, sessionID, status, errMsg string, events, textLen int, at time.Time, nativeSessionID string) error {
	if s.ephemeralTurn(ctx, turnID) {
		return s.mem.FinishTurnAndSession(ctx, turnID, sessionID, status, errMsg, events, textLen, at, nativeSessionID)
	}
	return s.Store.FinishTurnAndSession(ctx, turnID, sessionID, status, errMsg, events, textLen, at, nativeSessionID)
}

func (s *EphemeralConversations) AppendTurnEvent(ctx context.Context, ev protocol.TurnEvent) error {
	if s.ephemeralTurn(ctx, ev.TurnID) {
		return s.mem.AppendTurnEvent(ctx, ev)
	}
	return s.Store.AppendTurnEvent(ctx, ev)
}

func (s *EphemeralConversations) ListTurnEvents(ctx context.Context, turnID string, afterSeq, limit int) ([]protocol.TurnEvent, error) {
	if s.ephemeralTurn(ctx, turnID) {
		return s.mem.ListTurnEvents(ctx, turnID, afterSeq, limit)
	}
	return s.Store.ListTurnEvents(ctx, turnID, afterSeq, limit)
}

func (s *EphemeralConversations) FailInterruptedTurns(ctx context.Context, at time.Time) (int, error) {
	ephemeral, err := s.mem.FailInterruptedTurns(ctx, at)
	if err != nil {
		return 0, err
	}
	durable, err := s.Store.FailInterruptedTurns(ctx, at)
	if err != nil {
		return 0, err
	}
	return ephemeral + durable, nil
}

func (s *EphemeralConversations) IdempotencyByKey(ctx context.Context, userID, agentID, keyHash string) (protocol.IdempotencyRecord, error) {
	return s.mem.IdempotencyByKey(ctx, userID, agentID, keyHash)
}

func (s *EphemeralConversations) CreateTurnIdempotent(ctx context.Context, t protocol.Turn, rec protocol.IdempotencyRecord) (protocol.IdempotencyRecord, bool, error) {
	if s.ephemeralSession(ctx, t.SessionID) {
		return s.mem.CreateTurnIdempotent(ctx, t, rec)
	}
	return s.Store.CreateTurnIdempotent(ctx, t, rec)
}
