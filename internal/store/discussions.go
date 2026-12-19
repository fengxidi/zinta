package store

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"agentregistry/internal/protocol"
)

func cloneGroup(g protocol.GroupConversation) protocol.GroupConversation {
	g.Members = slices.Clone(g.Members)
	return g
}
func cloneDiscussion(d protocol.Discussion) protocol.Discussion {
	d.Members = slices.Clone(d.Members)
	d.Executions = slices.Clone(d.Executions)
	d.Revisions = slices.Clone(d.Revisions)
	for i := range d.Revisions {
		d.Revisions[i].Limitations = slices.Clone(d.Revisions[i].Limitations)
	}
	return d
}
func discussionConflict(reason string) error {
	return fmt.Errorf("%w: %s", protocol.ErrConflict, reason)
}

func validateGroupUpdate(old, g protocol.GroupConversation, expected int) error {
	if old.Version != expected || g.Version != expected+1 {
		return discussionConflict("group version changed")
	}
	if old.OwnerUserID != g.OwnerUserID || old.ActiveDiscussionID != g.ActiveDiscussionID {
		return discussionConflict("group ownership and active discussion are managed by the store")
	}
	if old.ActiveDiscussionID != "" {
		return discussionConflict("group has an active discussion")
	}
	return nil
}
func validateDiscussionSave(old, d protocol.Discussion, expected int, events []protocol.DiscussionEvent) error {
	if old.Version != expected || d.Version != expected+1 {
		return discussionConflict("discussion version changed")
	}
	if old.GroupVersion != d.GroupVersion || old.GroupID != d.GroupID || old.OwnerUserID != d.OwnerUserID || old.IdempotencyKey != d.IdempotencyKey || old.RequestHash != d.RequestHash || old.AllowTools != d.AllowTools {
		return discussionConflict("discussion identity is immutable")
	}
	if d.LastSeq != old.LastSeq+len(events) {
		return discussionConflict("discussion event sequence does not match snapshot")
	}
	for i, e := range events {
		if e.DiscussionID != d.ID || e.Seq != old.LastSeq+i+1 {
			return discussionConflict("discussion events must be sequential")
		}
	}
	return validateExecutions(d)
}
func validateExecutions(d protocol.Discussion) error {
	ids, turns := map[string]bool{}, map[string]bool{}
	type key struct {
		revision, round, attempt int
		agent, kind              string
	}
	keys := map[key]bool{}
	for _, e := range d.Executions {
		k := key{e.Revision, e.Round, e.Attempt, e.AgentID, e.Kind}
		if ids[e.ID] || keys[k] || (e.TurnID != "" && turns[e.TurnID]) {
			return discussionConflict("duplicate discussion execution or turn")
		}
		ids[e.ID], keys[k] = true, true
		if e.TurnID != "" {
			turns[e.TurnID] = true
		}
	}
	return nil
}
func referencesAgent(g protocol.GroupConversation, id string) bool {
	if g.ModeratorAgentID == id {
		return true
	}
	for _, member := range g.Members {
		if member.AgentID == id {
			return true
		}
	}
	return false
}
func discussionReferencesAgent(d protocol.Discussion, id string) bool {
	if referencesAgent(protocol.GroupConversation{Members: d.Members, ModeratorAgentID: d.ModeratorAgentID}, id) {
		return true
	}
	for _, e := range d.Executions {
		if e.AgentID == id {
			return true
		}
	}
	return false
}
func discussionReferencesSession(d protocol.Discussion, id string) bool {
	if id == "" {
		return false
	}
	for _, e := range d.Executions {
		if e.SessionID == id {
			return true
		}
	}
	return false
}

// paginateAggregates keeps the same ordering/cursor contract in both backends.
func paginateAggregates[T any](items []T, limit int, cursor string, key func(T) (time.Time, string)) (protocol.Page[T], error) {
	var cur cursorKey
	if cursor != "" {
		var err error
		cur, err = decodeCursor(cursor)
		if err != nil {
			return protocol.Page[T]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
	}
	out := make([]T, 0, len(items))
	for _, item := range items {
		at, id := key(item)
		if cursor == "" || after(at, id, cur) {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, ai := key(out[i])
		b, bi := key(out[j])
		if a.Equal(b) {
			return ai > bi
		}
		return a.After(b)
	})
	limit = ClampLimit(limit)
	page := protocol.Page[T]{Items: out}
	if len(out) > limit {
		at, id := key(out[limit-1])
		page.NextCursor = encodeCursor(cursorKey{At: at, ID: id})
		page.Items = out[:limit]
	}
	return page, nil
}
func groupPageKey(g protocol.GroupConversation) (time.Time, string) { return g.CreatedAt, g.ID }
func discussionPageKey(d protocol.Discussion) (time.Time, string)   { return d.CreatedAt, d.ID }
