package store

import (
	"agentregistry/internal/protocol"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Session IDs are shared across follow-up discussions, so neither column alone
// is unique. The leading primary key serves private-turn membership checks;
// the discussion index serves transactional snapshot replacement.
type discussionSessionReference struct {
	SessionID    string `gorm:"primaryKey;size:64"`
	DiscussionID string `gorm:"primaryKey;index;size:64"`
}

func (discussionSessionReference) TableName() string { return "discussion_session_references" }

func discussionSessionIDs(d protocol.Discussion) map[string]struct{} {
	ids := make(map[string]struct{}, len(d.Executions))
	for _, e := range d.Executions {
		if e.SessionID != "" {
			ids[e.SessionID] = struct{}{}
		}
	}
	return ids
}
func saveDiscussionSessionReferences(tx *gorm.DB, d protocol.Discussion) error {
	if err := tx.Where("discussion_id = ?", d.ID).Delete(&discussionSessionReference{}).Error; err != nil {
		return err
	}
	refs := make([]discussionSessionReference, 0, len(d.Executions))
	for id := range discussionSessionIDs(d) {
		refs = append(refs, discussionSessionReference{SessionID: id, DiscussionID: d.ID})
	}
	if len(refs) == 0 {
		return nil
	}
	return tx.Create(&refs).Error
}

// The marker is committed in the same transaction as the complete backfill.
// Table existence alone does not imply a prior migration finished successfully.
type discussionReferenceMigration struct {
	Name      string `gorm:"primaryKey;size:128"`
	Completed bool
}

func (discussionReferenceMigration) TableName() string { return "store_migrations" }

const discussionReferencesMigrationName = "discussion_session_references_v1"

func migrateDiscussionSessionReferences(db *gorm.DB) error {
	existed := db.Migrator().HasTable(&discussionSessionReference{})
	if err := db.AutoMigrate(&discussionSessionReference{}, &discussionReferenceMigration{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		marker := discussionReferenceMigration{Name: discussionReferencesMigrationName}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&marker).Error; err != nil {
			return err
		}
		// Serialize concurrent openers and acquire the SQLite writer lock first.
		if err := tx.Model(&marker).Where("name = ?", marker.Name).UpdateColumn("completed", gorm.Expr("completed")).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&marker, "name = ?", marker.Name).Error; err != nil {
			return err
		}
		if marker.Completed && existed {
			return nil
		}
		var rows []protocol.Discussion
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "executions").FindInBatches(&rows, 100, func(_ *gorm.DB, _ int) error {
			for _, d := range rows {
				if err := saveDiscussionSessionReferences(tx, d); err != nil {
					return err
				}
			}
			return nil
		}).Error; err != nil {
			return err
		}
		return tx.Model(&marker).Where("name = ?", marker.Name).Update("completed", true).Error
	})
}

// Caller holds m.mu. Replacing one discussion's references preserves other
// discussions that reuse the same Session in a follow-up chain.
func (m *MemStore) saveDiscussionSessionReferencesLocked(old, d protocol.Discussion) {
	for id := range discussionSessionIDs(old) {
		delete(m.discussionSessions[id], old.ID)
		if len(m.discussionSessions[id]) == 0 {
			delete(m.discussionSessions, id)
		}
	}
	for id := range discussionSessionIDs(d) {
		if m.discussionSessions[id] == nil {
			m.discussionSessions[id] = map[string]struct{}{}
		}
		m.discussionSessions[id][d.ID] = struct{}{}
	}
}
