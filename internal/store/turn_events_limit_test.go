package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"zinta/internal/protocol"
)

func TestListTurnEventsHonorsReplayLimitAbovePageSize(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		now := time.Now().UTC()
		if err := s.CreateUser(ctx, protocol.User{ID: "u-replay", Name: "u-replay", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateAgent(ctx, protocol.Agent{ID: "a-replay", OwnerID: "u-replay", Name: "a-replay", Type: "mock", Conn: protocol.Conn{Mode: protocol.ConnModeWS}, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateSession(ctx, protocol.Session{ID: "s-replay", AgentID: "a-replay", UserID: "u-replay", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateTurn(ctx, protocol.Turn{ID: "t-replay", SessionID: "s-replay", Seq: 1, PromptDigest: "p", Status: protocol.TurnStreaming, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		const count = 250
		for i := 1; i <= count; i++ {
			if err := s.AppendTurnEvent(ctx, protocol.TurnEvent{TurnID: "t-replay", Seq: i, Type: string(protocol.EventThinking), Text: fmt.Sprintf("e%d", i), CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		events, err := s.ListTurnEvents(ctx, "t-replay", 0, 500)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != count {
			t.Fatalf("ListTurnEvents returned %d events, want %d", len(events), count)
		}
	})
}

func TestTurnPromptPersistsForReplay(t *testing.T) {
	discussionStores(t, func(t *testing.T, s Store) {
		ctx := context.Background()
		now := time.Now().UTC()
		if err := s.CreateUser(ctx, protocol.User{ID: "u-prompt", Name: "u-prompt", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateAgent(ctx, protocol.Agent{ID: "a-prompt", OwnerID: "u-prompt", Name: "a-prompt", Type: "mock", Conn: protocol.Conn{Mode: protocol.ConnModeWS}, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateSession(ctx, protocol.Session{ID: "s-prompt", AgentID: "a-prompt", UserID: "u-prompt", Status: protocol.SessionActive, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		prompt := "[PROJECT_STAGE:rework]\n负责人审查意见：" + fmt.Sprintf("%*s", 1200, "完整内容")
		if err := s.CreateTurn(ctx, protocol.Turn{ID: "t-prompt", SessionID: "s-prompt", Seq: 1, PromptDigest: "short", Prompt: prompt, Status: protocol.TurnQueued, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		got, err := s.TurnByID(ctx, "t-prompt")
		if err != nil {
			t.Fatal(err)
		}
		if got.Prompt != prompt {
			t.Fatalf("TurnByID Prompt len = %d, want %d", len(got.Prompt), len(prompt))
		}
	})
}
