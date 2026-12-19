package store

import (
	"agentregistry/internal/protocol"
	"gorm.io/gorm"
)

// deleteUserChildren mirrors MemStore even on databases created by AutoMigrate,
// which do not have the legacy schema's cascading foreign keys. The caller
// checks discussion references before deleting anything, in the same transaction.
func deleteUserChildren(tx *gorm.DB, id string) error {
	agents := tx.Model(&protocol.Agent{}).Select("id").Where("owner_id = ?", id)
	sessions := tx.Model(&protocol.Session{}).Select("id").Where("user_id = ? OR agent_id IN (?)", id, agents)
	turns := tx.Model(&protocol.Turn{}).Select("id").Where("session_id IN (?)", sessions)
	if err := tx.Where("turn_id IN (?)", turns).Delete(&protocol.TurnEvent{}).Error; err != nil {
		return err
	}
	if err := tx.Where("user_id = ? OR agent_id IN (?) OR session_id IN (?)", id, agents, sessions).Delete(&protocol.IdempotencyRecord{}).Error; err != nil {
		return err
	}
	if err := tx.Where("session_id IN (?)", sessions).Delete(&protocol.Turn{}).Error; err != nil {
		return err
	}
	if err := tx.Where("user_id = ? OR agent_id IN (?)", id, agents).Delete(&protocol.Session{}).Error; err != nil {
		return err
	}
	if err := tx.Where("user_id = ? OR agent_id IN (?)", id, agents).Delete(&protocol.AgentShareRecord{}).Error; err != nil {
		return err
	}
	if err := tx.Where("owner_id = ?", id).Delete(&protocol.Agent{}).Error; err != nil {
		return err
	}
	return tx.Where("user_id = ?", id).Delete(&protocol.APIKey{}).Error
}
