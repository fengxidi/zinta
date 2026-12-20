package store

import (
	"context"
	"errors"
	"fmt"

	"agentregistry/internal/protocol"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func projectDBError(err error) error {
	if isNotFound(err) {
		return wrapNotFound("project group or requirement")
	}
	if isDup(err) {
		return discussionConflict("duplicate project group or requirement")
	}
	return err
}

func lockProjectGroup(tx *gorm.DB, id string) (protocol.ProjectGroup, error) {
	var g protocol.ProjectGroup
	if err := tx.Model(&g).Where("id = ?", id).UpdateColumn("version", gorm.Expr("version")).Error; err != nil {
		return g, err
	}
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&g, "id = ?", id).Error
	return g, projectDBError(err)
}

func (m *MySQL) CreateProjectGroup(ctx context.Context, g protocol.ProjectGroup) error {
	if g.ActiveRequirementID != "" {
		return discussionConflict("new project group cannot have an active requirement")
	}
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDiscussionOwner(tx, g.OwnerUserID); err != nil {
			return err
		}
		return projectDBError(tx.Create(&g).Error)
	})
}

func (m *MySQL) ProjectGroupByID(ctx context.Context, id string) (protocol.ProjectGroup, error) {
	var g protocol.ProjectGroup
	err := m.db.WithContext(ctx).First(&g, "id = ?", id).Error
	return g, projectDBError(err)
}

func (m *MySQL) ListProjectGroups(ctx context.Context, userID string, limit int, cursor string) (protocol.Page[protocol.ProjectGroup], error) {
	return aggregatePage(m.db.WithContext(ctx).Where("owner_user_id = ?", userID), limit, cursor, projectGroupPageKey)
}

func (m *MySQL) SaveProjectGroup(ctx context.Context, g protocol.ProjectGroup, expectedVersion int) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDiscussionOwner(tx, g.OwnerUserID); err != nil {
			return err
		}
		old, err := lockProjectGroup(tx, g.ID)
		if err != nil {
			return err
		}
		if err := validateProjectGroupSave(old, g, expectedVersion); err != nil {
			return err
		}
		return projectDBError(tx.Model(&protocol.ProjectGroup{}).Where("id = ? AND version = ?", g.ID, expectedVersion).Select("*").Omit("id", "created_at").Updates(&g).Error)
	})
}

func (m *MySQL) DeleteProjectGroup(ctx context.Context, id string) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		initial, err := lockProjectGroup(tx, id)
		if err != nil {
			return err
		}
		if err := lockDiscussionOwner(tx, initial.OwnerUserID); err != nil {
			return err
		}
		g, err := lockProjectGroup(tx, id)
		if err != nil {
			return err
		}
		if g.ActiveRequirementID != "" {
			return discussionConflict("project group has an active requirement")
		}
		var reqs []protocol.ProjectRequirement
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("group_id = ?", id).Order("id").Find(&reqs).Error; err != nil {
			return err
		}
		for _, r := range reqs {
			if r.Active() {
				return discussionConflict("project group has an active requirement")
			}
		}
		ids := make([]string, 0, len(reqs))
		for _, r := range reqs {
			ids = append(ids, r.ID)
		}
		if len(ids) > 0 {
			if err := tx.Where("requirement_id IN ?", ids).Delete(&projectSessionReference{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("group_id = ?", id).Delete(&protocol.ProjectRequirement{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ?", id).Delete(&protocol.ProjectGroup{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return wrapNotFound("project group")
		}
		return nil
	})
}

func (m *MySQL) CreateProjectRequirement(ctx context.Context, r protocol.ProjectRequirement) (protocol.ProjectRequirement, bool, error) {
	var out protocol.ProjectRequirement
	replay := false
	err := m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDiscussionOwner(tx, r.OwnerUserID); err != nil {
			return err
		}
		if r.IdempotencyKey != "" {
			err := tx.Where("owner_user_id = ? AND group_id = ? AND idempotency_key = ?", r.OwnerUserID, r.GroupID, r.IdempotencyKey).Clauses(clause.Locking{Strength: "UPDATE"}).First(&out).Error
			if err == nil {
				if out.RequestHash != r.RequestHash {
					return discussionConflict("project requirement idempotency key has different input")
				}
				replay = true
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		g, err := lockProjectGroup(tx, r.GroupID)
		if err != nil {
			return err
		}
		if g.OwnerUserID != r.OwnerUserID {
			return wrapNotFound("project group")
		}
		if g.Status == protocol.ProjectGroupStatusArchived {
			return discussionConflict("project group is archived")
		}
		if g.ActiveRequirementID != "" {
			return discussionConflict("project group already has an active requirement")
		}
		if r.Terminal() {
			return discussionConflict("new requirement must be active")
		}
		if r.Version == 0 {
			r.Version = 1
		}
		if err := tx.Create(&r).Error; err != nil {
			return projectDBError(err)
		}
		if err := tx.Model(&protocol.ProjectGroup{}).Where("id = ? AND version = ?", g.ID, g.Version).Updates(map[string]any{"active_requirement_id": r.ID, "version": g.Version + 1, "updated_at": protocol.Now()}).Error; err != nil {
			return err
		}
		out = r
		return nil
	})
	if err != nil {
		return protocol.ProjectRequirement{}, false, projectDBError(err)
	}
	return out, replay, nil
}

func (m *MySQL) ProjectRequirementByID(ctx context.Context, id string) (protocol.ProjectRequirement, error) {
	var r protocol.ProjectRequirement
	err := m.db.WithContext(ctx).First(&r, "id = ?", id).Error
	return r, projectDBError(err)
}

func (m *MySQL) ProjectRequirementByIdempotency(ctx context.Context, ownerID, groupID, key string) (protocol.ProjectRequirement, error) {
	var r protocol.ProjectRequirement
	err := m.db.WithContext(ctx).Where("owner_user_id = ? AND group_id = ? AND idempotency_key = ?", ownerID, groupID, key).First(&r).Error
	return r, projectDBError(err)
}

func (m *MySQL) ListProjectRequirements(ctx context.Context, groupID string, limit int, cursor string) (protocol.Page[protocol.ProjectRequirement], error) {
	return aggregatePage(m.db.WithContext(ctx).Where("group_id = ?", groupID), limit, cursor, projectRequirementPageKey)
}

func (m *MySQL) SaveProjectRequirement(ctx context.Context, r protocol.ProjectRequirement, expectedVersion int) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var initial protocol.ProjectRequirement
		if err := tx.Select("id", "group_id", "owner_user_id").First(&initial, "id = ?", r.ID).Error; err != nil {
			return projectDBError(err)
		}
		if err := lockDiscussionOwner(tx, initial.OwnerUserID); err != nil {
			return err
		}
		g, err := lockProjectGroup(tx, initial.GroupID)
		if err != nil {
			return err
		}
		var old protocol.ProjectRequirement
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&old, "id = ?", r.ID).Error; err != nil {
			return projectDBError(err)
		}
		if err := validateProjectRequirementSave(old, r, expectedVersion); err != nil {
			return err
		}
		if !r.Terminal() && g.ActiveRequirementID != r.ID {
			return discussionConflict("requirement does not own the active slot")
		}
		if err := tx.Model(&protocol.ProjectRequirement{}).Where("id = ? AND version = ?", r.ID, expectedVersion).Select("*").Omit("id", "created_at").Updates(&r).Error; err != nil {
			return projectDBError(err)
		}
		if r.Terminal() && g.ActiveRequirementID == r.ID {
			if err := tx.Model(&protocol.ProjectGroup{}).Where("id = ? AND version = ?", g.ID, g.Version).Updates(map[string]any{"active_requirement_id": "", "version": g.Version + 1, "updated_at": protocol.Now()}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (m *MySQL) ActiveProjectRequirements(ctx context.Context) ([]protocol.ProjectRequirement, error) {
	var rows []protocol.ProjectRequirement
	err := m.db.WithContext(ctx).Where("status NOT IN ?", []string{protocol.RequirementStatusAccepted, protocol.RequirementStatusCanceled}).Order("id").Find(&rows).Error
	return rows, err
}

func (m *MySQL) LinkProjectSession(ctx context.Context, sessionID, requirementID string) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var session protocol.Session
		if err := tx.Select("id").First(&session, "id = ?", sessionID).Error; err != nil {
			return wrapNotFound(fmt.Sprintf("session %q", sessionID))
		}
		var req protocol.ProjectRequirement
		if err := tx.Select("id").First(&req, "id = ?", requirementID).Error; err != nil {
			return wrapNotFound(fmt.Sprintf("project requirement %q", requirementID))
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&projectSessionReference{SessionID: sessionID, RequirementID: requirementID}).Error
	})
}

func (m *MySQL) ProjectSession(ctx context.Context, sessionID string) (bool, error) {
	var rows []projectSessionReference
	err := m.db.WithContext(ctx).Where("session_id = ?", sessionID).Limit(1).Find(&rows).Error
	return len(rows) > 0, err
}
