package protocol

import "time"

// GroupMember is snapshotted at discussion submission; edits never rewrite history.
type GroupMember struct {
	AgentID string `json:"agentId"`
	Name    string `json:"name"`
	Role    string `json:"role"`
}

type GroupConversation struct {
	ID                 string        `json:"id" gorm:"primaryKey;size:64"`
	OwnerUserID        string        `json:"ownerUserId" gorm:"index;size:64"`
	Name               string        `json:"name"`
	Status             string        `json:"status"`
	Members            []GroupMember `json:"members" gorm:"serializer:json;type:text"`
	ModeratorAgentID   string        `json:"moderatorAgentId"`
	MaxRounds          int           `json:"maxRounds"`
	TimeoutSeconds     int           `json:"timeoutSeconds"`
	AllowTools         bool          `json:"allowTools"`
	Version            int           `json:"version"`
	ActiveDiscussionID string        `json:"activeDiscussionId"`
	CreatedAt          time.Time     `json:"createdAt"`
	UpdatedAt          time.Time     `json:"updatedAt"`
}

type DiscussionExecution struct {
	ID          string    `json:"id"`
	Revision    int       `json:"revision"`
	Round       int       `json:"round"`
	AgentID     string    `json:"agentId"`
	AgentName   string    `json:"agentName"`
	Role        string    `json:"role"`
	Kind        string    `json:"kind"`
	Attempt     int       `json:"attempt"`
	SessionID   string    `json:"sessionId"`
	TurnID      string    `json:"turnId"`
	Status      string    `json:"status"`
	Input       string    `json:"input"`
	InputHash   string    `json:"inputHash"`
	Output      string    `json:"output"`
	Error       string    `json:"error"`
	LastTurnSeq int       `json:"lastTurnSeq"`
	CreatedAt   time.Time `json:"createdAt"`
}

type DiscussionRevision struct {
	Revision      int       `json:"revision"`
	Reason        string    `json:"reason"`
	Status        string    `json:"status"`
	Summary       string    `json:"summary"`
	SummaryTurnID string    `json:"summaryTurnId"`
	Limitations   []string  `json:"limitations"`
	Deadline      time.Time `json:"deadline"`
}

type Discussion struct {
	CanResume bool   `json:"canResume" gorm:"-"`
	ID        string `json:"id" gorm:"primaryKey;size:64"`
	GroupID   string `json:"groupId" gorm:"index;index:idx_discussion_idempotency,priority:2;size:64"`
	// GroupVersion records the configuration version used for the initial snapshot.
	GroupVersion       int                   `json:"groupVersion"`
	OwnerUserID        string                `json:"ownerUserId" gorm:"index;index:idx_discussion_idempotency,priority:1;size:64"`
	ParentDiscussionID string                `json:"parentDiscussionId"`
	Topic              string                `json:"topic" gorm:"type:text"`
	Context            string                `json:"context" gorm:"type:text"`
	ExpectedOutcome    string                `json:"expectedOutcome" gorm:"type:text"`
	Members            []GroupMember         `json:"members" gorm:"serializer:json;type:text"`
	ModeratorAgentID   string                `json:"moderatorAgentId"`
	MaxRounds          int                   `json:"maxRounds"`
	TimeoutSeconds     int                   `json:"timeoutSeconds"`
	AllowTools         bool                  `json:"allowTools"`
	Status             string                `json:"status"`
	Phase              string                `json:"phase"`
	ActiveRevision     int                   `json:"activeRevision"`
	Executions         []DiscussionExecution `json:"executions" gorm:"serializer:json;type:longtext"`
	Revisions          []DiscussionRevision  `json:"revisions" gorm:"serializer:json;type:longtext"`
	CallCount          int                   `json:"callCount"`
	Version            int                   `json:"version"`
	LastSeq            int                   `json:"lastSeq"`
	IdempotencyKey     string                `json:"-" gorm:"index:idx_discussion_idempotency,priority:3;size:128"`
	RequestHash        string                `json:"-"`
	Deadline           time.Time             `json:"deadline"`
	CreatedAt          time.Time             `json:"createdAt"`
	UpdatedAt          time.Time             `json:"updatedAt"`
}

func DiscussionActive(status string) bool {
	return status == "pending" || status == "running" || status == "canceling"
}
func ExecutionActive(status string) bool {
	return status == "pending" || status == "submitted" || status == "running" || status == "waiting_approval"
}

type DiscussionEvent struct {
	DiscussionID string    `json:"discussionId" gorm:"primaryKey;size:64"`
	Seq          int       `json:"seq" gorm:"primaryKey"`
	Revision     int       `json:"revision"`
	Type         string    `json:"type"`
	ExecutionID  string    `json:"executionId,omitempty"`
	AgentID      string    `json:"agentId,omitempty"`
	TurnID       string    `json:"turnId,omitempty"`
	TurnSeq      int       `json:"turnSeq,omitempty"`
	Event        *Event    `json:"event,omitempty" gorm:"-"`
	CreatedAt    time.Time `json:"createdAt"`
}
