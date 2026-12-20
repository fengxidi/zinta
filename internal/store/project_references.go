package store

// projectSessionReference marks a Session owned by a project requirement so
// ordinary private-chat APIs cannot submit turns into it.
type projectSessionReference struct {
	SessionID     string `gorm:"primaryKey;size:64"`
	RequirementID string `gorm:"index;size:64"`
}

func (projectSessionReference) TableName() string { return "project_session_references" }
