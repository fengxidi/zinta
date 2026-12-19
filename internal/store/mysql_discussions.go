package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"agentregistry/internal/protocol"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func discussionDBError(err error) error {
	if isNotFound(err) {
		return wrapNotFound("group or discussion")
	}
	if isDup(err) {
		return discussionConflict("duplicate group, discussion or event")
	}
	return err
}

// Lock the group before reading its current state. The write also obtains the
// SQLite writer lock before any read, avoiding deferred read-to-write upgrades.
// Every claim, release and configuration update uses this same database lock;
// this works across Store instances and does not depend on a process mutex.
func lockDiscussionGroup(tx *gorm.DB, id string) (protocol.GroupConversation, error) {
	var g protocol.GroupConversation
	if err := tx.Model(&g).Where("id = ?", id).UpdateColumn("version", gorm.Expr("version")).Error; err != nil {
		return g, err
	}
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&g, "id = ?", id).Error
	return g, discussionDBError(err)
}
func (m *MySQL) CreateGroup(ctx context.Context, g protocol.GroupConversation) error {
	if g.ActiveDiscussionID != "" {
		return discussionConflict("new group cannot have an active discussion")
	}
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDiscussionOwner(tx, g.OwnerUserID); err != nil {
			return err
		}
		if err := lockDiscussionResources(tx, groupResources(g)); err != nil {
			return err
		}
		return discussionDBError(tx.Create(&g).Error)
	})
}
func (m *MySQL) GroupByID(ctx context.Context, id string) (protocol.GroupConversation, error) {
	var g protocol.GroupConversation
	err := m.db.WithContext(ctx).First(&g, "id = ?", id).Error
	return g, discussionDBError(err)
}
func aggregatePage[T any](q *gorm.DB, limit int, cursor string, key func(T) (time.Time, string)) (protocol.Page[T], error) {
	if cursor != "" {
		cur, err := decodeCursor(cursor)
		if err != nil {
			return protocol.Page[T]{}, fmt.Errorf("%w: %v", protocol.ErrBadRequest, err)
		}
		q = q.Where("created_at < ? OR (created_at = ? AND id < ?)", cur.At, cur.At, cur.ID)
	}
	limit = ClampLimit(limit)
	rows := []T{}
	if err := q.Order("created_at DESC, id DESC").Limit(limit + 1).Find(&rows).Error; err != nil {
		return protocol.Page[T]{}, err
	}
	return paginateAggregates(rows, limit, "", key)
}
func (m *MySQL) ListGroups(ctx context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.GroupConversation], error) {
	return aggregatePage(m.db.WithContext(ctx).Where("owner_user_id = ?", userID), limit, cursor, groupPageKey)
}
func (m *MySQL) UpdateGroup(ctx context.Context, g protocol.GroupConversation, expected int) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDiscussionOwner(tx, g.OwnerUserID); err != nil {
			return err
		}
		if err := lockDiscussionResources(tx, groupResources(g)); err != nil {
			return err
		}

		old, err := lockDiscussionGroup(tx, g.ID)
		if err != nil {
			return err
		}
		if err := validateGroupUpdate(old, g, expected); err != nil {
			return err
		}
		return discussionDBError(tx.Model(&protocol.GroupConversation{}).Where("id = ? AND version = ?", g.ID, expected).Select("*").Omit("id", "created_at").Updates(&g).Error)
	})
}

func (m *MySQL) DeleteGroup(ctx context.Context, id string) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var initial protocol.GroupConversation
		if err := tx.Select("id", "owner_user_id").First(&initial, "id = ?", id).Error; err != nil {
			return discussionDBError(err)
		}
		if err := lockDiscussionOwner(tx, initial.OwnerUserID); err != nil {
			return err
		}
		if _, err := lockDiscussionGroup(tx, id); err != nil {
			return err
		}

		var discussions []protocol.Discussion
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("group_id = ?", id).Order("id").Find(&discussions).Error; err != nil {
			return discussionDBError(err)
		}
		sessionSet := make(map[string]struct{})
		for _, d := range discussions {
			if protocol.DiscussionActive(d.Status) {
				return discussionConflict("group has an active discussion")
			}
			for sessionID := range discussionSessionIDs(d) {
				sessionSet[sessionID] = struct{}{}
			}
		}
		sessionIDs := sortedResourceIDs(sessionSet)
		for _, sessionID := range sessionIDs {
			if _, err := lockDiscussionSession(tx, sessionID); err != nil && !errors.Is(err, protocol.ErrNotFound) {
				return err
			}
		}

		groupDiscussions := tx.Model(&protocol.Discussion{}).Select("id").Where("group_id = ?", id)
		if err := tx.Where("discussion_id IN (?)", groupDiscussions).Delete(&protocol.DiscussionEvent{}).Error; err != nil {
			return err
		}
		if err := tx.Where("discussion_id IN (?)", groupDiscussions).Delete(&discussionSessionReference{}).Error; err != nil {
			return err
		}
		if err := tx.Where("group_id = ?", id).Delete(&protocol.Discussion{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ?", id).Delete(&protocol.GroupConversation{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return wrapNotFound("group")
		}

		for _, sessionID := range sessionIDs {
			used, err := discussionSessionCurrentDB(tx, sessionID)
			if err != nil {
				return err
			}
			if used {
				continue
			}
			if err := tx.Exec(`DELETE FROM turn_events WHERE turn_id IN (
				SELECT id FROM turns WHERE session_id = ?
			)`, sessionID).Error; err != nil {
				return err
			}
			if err := tx.Where("session_id = ?", sessionID).Delete(&protocol.Turn{}).Error; err != nil {
				return err
			}
			if err := tx.Where("id = ?", sessionID).Delete(&protocol.Session{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *MySQL) CreateDiscussion(ctx context.Context, d protocol.Discussion) (protocol.Discussion, bool, error) {
	var out protocol.Discussion
	replay := false
	err := m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDiscussionOwner(tx, d.OwnerUserID); err != nil {
			return err
		}
		// The owner lock serializes reservations before resource validation.
		// Empty keys mean no reservation and can be used more than once.
		if d.IdempotencyKey != "" {
			err := discussionIdempotencyQuery(tx, d.OwnerUserID, d.GroupID, d.IdempotencyKey).Clauses(clause.Locking{Strength: "UPDATE"}).First(&out).Error
			if err == nil {
				if out.RequestHash != d.RequestHash {
					return discussionConflict("idempotency key has different input")
				}
				replay = true
				return nil
			}
			if !isNotFound(err) {
				return err
			}
		}
		if err := lockDiscussionResources(tx, d); err != nil {
			return err
		}
		g, err := lockDiscussionGroup(tx, d.GroupID)
		if err != nil {
			return err
		}
		if g.OwnerUserID != d.OwnerUserID {
			return wrapNotFound("group")
		}

		if g.Status == "archived" || g.ActiveDiscussionID != "" {
			return discussionConflict("group archived or busy")
		}
		if d.GroupVersion != g.Version {
			return discussionConflict("group configuration version changed")
		}
		if d.AllowTools != g.AllowTools {
			return discussionConflict("discussion mode does not match group configuration")
		}
		if d.LastSeq != 0 {
			return discussionConflict("new discussion must start without events")
		}
		if err := validateExecutions(d); err != nil {
			return err
		}
		if err := tx.Create(&d).Error; err != nil {
			return discussionDBError(err)
		}
		if err := saveDiscussionSessionReferences(tx, d); err != nil {
			return err
		}
		if protocol.DiscussionActive(d.Status) {
			res := tx.Model(&protocol.GroupConversation{}).Where("id = ? AND version = ? AND active_discussion_id = ? AND status <> ?", g.ID, g.Version, "", "archived").Updates(map[string]any{"active_discussion_id": d.ID, "version": g.Version + 1})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return discussionConflict("group changed while claiming discussion")
			}
		}
		out = d
		return nil
	})
	if err != nil {
		return protocol.Discussion{}, false, err
	}
	return out, replay, nil
}
func (m *MySQL) DiscussionByID(ctx context.Context, id string) (protocol.Discussion, error) {
	var d protocol.Discussion
	err := m.db.WithContext(ctx).First(&d, "id = ?", id).Error
	return d, discussionDBError(err)
}
func (m *MySQL) ListDiscussions(ctx context.Context, groupID string, limit int, cursor string) (protocol.Page[protocol.Discussion], error) {
	return aggregatePage(m.db.WithContext(ctx).Where("group_id = ?", groupID), limit, cursor, discussionPageKey)
}
func (m *MySQL) SaveDiscussion(ctx context.Context, d protocol.Discussion, expected int, events []protocol.DiscussionEvent) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDiscussionOwner(tx, d.OwnerUserID); err != nil {
			return err
		}
		if err := lockDiscussionResources(tx, d); err != nil {
			return err
		}

		g, err := lockDiscussionGroup(tx, d.GroupID)
		if err != nil {
			return err
		}
		var old protocol.Discussion
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&old, "id = ?", d.ID).Error; err != nil {
			return discussionDBError(err)
		}
		if err := validateDiscussionSave(old, d, expected, events); err != nil {
			return err
		}
		activeID := g.ActiveDiscussionID
		if protocol.DiscussionActive(d.Status) {
			if activeID != d.ID {
				if g.Status == "archived" || activeID != "" {
					return discussionConflict("group archived or busy")
				}
				activeID = d.ID
			}
		} else if activeID == d.ID {
			activeID = ""
		}
		if activeID != g.ActiveDiscussionID {
			res := tx.Model(&protocol.GroupConversation{}).Where("id = ? AND version = ?", g.ID, g.Version).Updates(map[string]any{"active_discussion_id": activeID, "version": g.Version + 1})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return discussionConflict("group version changed")
			}
		}
		res := tx.Model(&protocol.Discussion{}).Where("id = ? AND version = ?", d.ID, expected).Select("*").Omit("id", "created_at").Updates(&d)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return discussionConflict("discussion version changed")
		}
		if err := saveDiscussionSessionReferences(tx, d); err != nil {
			return err
		}
		if len(events) > 0 {
			rows := append([]protocol.DiscussionEvent(nil), events...)
			if err := tx.Create(&rows).Error; err != nil {
				return discussionDBError(err)
			}
		}
		return nil
	})
}
func (m *MySQL) ListDiscussionEvents(ctx context.Context, id string, after, limit int) ([]protocol.DiscussionEvent, error) {
	rows := []protocol.DiscussionEvent{}
	err := m.db.WithContext(ctx).Where("discussion_id = ? AND seq > ?", id, after).Order("seq ASC").Limit(ClampLimit(limit)).Find(&rows).Error
	return rows, err
}
func (m *MySQL) ActiveDiscussions(ctx context.Context) ([]protocol.Discussion, error) {
	rows := []protocol.Discussion{}
	err := m.db.WithContext(ctx).Where("status IN ?", []string{"pending", "running", "canceling"}).Order("created_at, id").Find(&rows).Error
	return rows, err
}
func (m *MySQL) DiscussionSession(ctx context.Context, id string) (bool, error) {
	return discussionSessionDB(m.db.WithContext(ctx), id)
}
func discussionSessionDB(tx *gorm.DB, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	var n int64
	err := tx.Model(&discussionSessionReference{}).Where("session_id = ?", id).Count(&n).Error
	return n > 0, err
}
func discussionAgentDB(tx *gorm.DB, id string) (bool, error) {
	var groups []protocol.GroupConversation
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("members", "moderator_agent_id").Order("id").Find(&groups).Error; err != nil {
		return false, err
	}
	for _, g := range groups {
		if referencesAgent(g, id) {
			return true, nil
		}
	}
	var rows []protocol.Discussion
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("members", "moderator_agent_id").Order("id").Find(&rows).Error; err != nil {
		return false, err
	}
	for _, d := range rows {
		if discussionReferencesAgent(d, id) {
			return true, nil
		}
	}
	var refs []discussionSessionReference
	err := tx.Table("discussion_session_references AS refs").Clauses(clause.Locking{Strength: "UPDATE"}).Select("refs.session_id, refs.discussion_id").Joins("JOIN sessions ON sessions.id = refs.session_id").Where("sessions.agent_id = ?", id).Limit(1).Find(&refs).Error
	return len(refs) > 0, err
}

func guardDiscussionUserDeletion(tx *gorm.DB, id string) error {
	var groups []protocol.GroupConversation
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("owner_user_id = ?", id).Limit(1).Find(&groups).Error; err != nil {
		return err
	}
	if len(groups) > 0 {
		return discussionConflict("user owns group discussion history")
	}
	var discussions []protocol.Discussion
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("owner_user_id = ?", id).Limit(1).Find(&discussions).Error; err != nil {
		return err
	}
	if len(discussions) > 0 {
		return discussionConflict("user owns discussion history")
	}
	var agents []protocol.Agent
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("owner_id = ?", id).Order("id").Find(&agents).Error; err != nil {
		return err
	}
	for _, a := range agents {
		if used, err := discussionAgentDB(tx, a.ID); err != nil {
			return err
		} else if used {
			return discussionConflict("user agent is referenced by group discussion history")
		}
	}
	var sessions []protocol.Session
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", id).Order("id").Find(&sessions).Error; err != nil {
		return err
	}
	for _, s := range sessions {
		if used, err := discussionSessionCurrentDB(tx, s.ID); err != nil {
			return err
		} else if used {
			return discussionConflict("user session is referenced by group discussion history")
		}
	}
	return nil
}

func discussionIdempotencyQuery(tx *gorm.DB, ownerID, groupID, key string) *gorm.DB {
	q := tx.Where("owner_user_id = ? AND group_id = ? AND idempotency_key = ?", ownerID, groupID, key)
	// MySQL installations commonly default to case-insensitive collations.
	// Keep the indexed predicate, then compare keys byte-for-byte like MemStore.
	if tx.Dialector.Name() == "mysql" {
		q = q.Where("BINARY idempotency_key = BINARY ?", key)
	}
	return q
}
func (m *MySQL) DiscussionByIdempotency(ctx context.Context, ownerID, groupID, key string) (protocol.Discussion, error) {
	if key == "" {
		return protocol.Discussion{}, wrapNotFound("discussion idempotency key")
	}
	var d protocol.Discussion
	err := discussionIdempotencyQuery(m.db.WithContext(ctx), ownerID, groupID, key).First(&d).Error
	return d, discussionDBError(err)
}
