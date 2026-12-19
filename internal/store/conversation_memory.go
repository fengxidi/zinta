package store

import (
	"context"
	"time"

	"agentregistry/internal/protocol"
)

// EphemeralConversations keeps registry/configuration records in the embedded
// store while routing private conversation state through memory. It is used by
// desktop local mode when the user opts out of writing chats to SQLite.
type EphemeralConversations struct {
	Store
	mem *MemStore
}

func WithEphemeralConversations(base Store) Store {
	return &EphemeralConversations{Store: base, mem: NewMem()}
}

func (s *EphemeralConversations) CreateSession(ctx context.Context, v protocol.Session) error {
	return s.mem.CreateSession(ctx, v)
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
	return s.mem.SessionByID(ctx, id)
}

func (s *EphemeralConversations) ListSessions(ctx context.Context, userID, agentID string, limit int, cursor string) (protocol.Page[protocol.Session], error) {
	return s.mem.ListSessions(ctx, userID, agentID, limit, cursor)
}

func (s *EphemeralConversations) CountActiveSessionsByAgent(ctx context.Context, agentID string) (int, error) {
	return s.mem.CountActiveSessionsByAgent(ctx, agentID)
}

func (s *EphemeralConversations) CloseSession(ctx context.Context, id string) error {
	return s.mem.CloseSession(ctx, id)
}

func (s *EphemeralConversations) DeleteSession(ctx context.Context, id string) error {
	return s.mem.DeleteSession(ctx, id)
}

func (s *EphemeralConversations) SetSessionShare(ctx context.Context, sessionID, token string, expires *time.Time) error {
	return s.mem.SetSessionShare(ctx, sessionID, token, expires)
}

func (s *EphemeralConversations) SessionByShareToken(ctx context.Context, token string) (protocol.Session, error) {
	return s.mem.SessionByShareToken(ctx, token)
}

func (s *EphemeralConversations) RecordTurnDone(ctx context.Context, sessionID, nativeSessionID string, at time.Time) error {
	return s.mem.RecordTurnDone(ctx, sessionID, nativeSessionID, at)
}

func (s *EphemeralConversations) CreateTurn(ctx context.Context, v protocol.Turn) error {
	return s.mem.CreateTurn(ctx, v)
}

func (s *EphemeralConversations) TurnByID(ctx context.Context, id string) (protocol.Turn, error) {
	return s.mem.TurnByID(ctx, id)
}

func (s *EphemeralConversations) ListTurns(ctx context.Context, sessionID string, limit int, cursor string) (protocol.Page[protocol.Turn], error) {
	return s.mem.ListTurns(ctx, sessionID, limit, cursor)
}

func (s *EphemeralConversations) MaxTurnSeq(ctx context.Context, sessionID string) (int, error) {
	return s.mem.MaxTurnSeq(ctx, sessionID)
}

func (s *EphemeralConversations) MarkTurnStarted(ctx context.Context, id string, at time.Time) error {
	return s.mem.MarkTurnStarted(ctx, id, at)
}

func (s *EphemeralConversations) FinishTurn(ctx context.Context, id, status, errMsg string, events, textLen int, at time.Time) error {
	return s.mem.FinishTurn(ctx, id, status, errMsg, events, textLen, at)
}

func (s *EphemeralConversations) FinishTurnAndSession(ctx context.Context, turnID, sessionID, status, errMsg string, events, textLen int, at time.Time, nativeSessionID string) error {
	return s.mem.FinishTurnAndSession(ctx, turnID, sessionID, status, errMsg, events, textLen, at, nativeSessionID)
}

func (s *EphemeralConversations) AppendTurnEvent(ctx context.Context, ev protocol.TurnEvent) error {
	return s.mem.AppendTurnEvent(ctx, ev)
}

func (s *EphemeralConversations) ListTurnEvents(ctx context.Context, turnID string, afterSeq, limit int) ([]protocol.TurnEvent, error) {
	return s.mem.ListTurnEvents(ctx, turnID, afterSeq, limit)
}

func (s *EphemeralConversations) FailInterruptedTurns(ctx context.Context, at time.Time) (int, error) {
	return s.mem.FailInterruptedTurns(ctx, at)
}

func (s *EphemeralConversations) IdempotencyByKey(ctx context.Context, userID, agentID, keyHash string) (protocol.IdempotencyRecord, error) {
	return s.mem.IdempotencyByKey(ctx, userID, agentID, keyHash)
}

func (s *EphemeralConversations) CreateTurnIdempotent(ctx context.Context, t protocol.Turn, rec protocol.IdempotencyRecord) (protocol.IdempotencyRecord, bool, error) {
	return s.mem.CreateTurnIdempotent(ctx, t, rec)
}
