package protocol

import "time"

// EventKind classifies one streaming item of a chat turn (design §6.1).
type EventKind string

const (
	EventText             EventKind = "text"              // incremental assistant text
	EventToolCall         EventKind = "tool_call"         // the agent invoked a tool
	EventToolResult       EventKind = "tool_result"       // output/status for an invoked tool
	EventThinking         EventKind = "thinking"          // model reasoning/thinking trace
	EventUserMessage      EventKind = "user_message"      // replayed user message from native history
	EventApprovalRequest  EventKind = "approval_request"  // agent is blocked waiting for a decision
	EventApprovalResolved EventKind = "approval_resolved" // decision was delivered to the agent
	EventResult           EventKind = "result"            // terminal: full answer
	EventError            EventKind = "error"             // terminal: failure message
	EventStatus           EventKind = "status"            // transport-level note, e.g. "queued"
)

// ApprovalDecision is the user's decision for one approval request. It is
// intentionally transport-neutral; adapters translate it to their native
// protocol (for example ACP option ids or Codex app-server decision strings).
type ApprovalDecision string

const (
	ApprovalAccept           ApprovalDecision = "accept"
	ApprovalAcceptForSession ApprovalDecision = "acceptForSession"
	ApprovalDecline          ApprovalDecision = "decline"
	ApprovalCancel           ApprovalDecision = "cancel"
)

// Valid reports whether d is one of the four decisions accepted over the API
// and runner channel.
func (d ApprovalDecision) Valid() bool {
	switch d {
	case ApprovalAccept, ApprovalAcceptForSession, ApprovalDecline, ApprovalCancel:
		return true
	default:
		return false
	}
}

// ApprovalOption is one native option the agent offered. UI clients normally
// use the three semantic actions (allow once/session, deny), while adapters
// can inspect Options to choose the closest native option.
type ApprovalOption struct {
	ID          string `json:"id"`
	Label       string `json:"label,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Description string `json:"description,omitempty"`
}

// Approval describes an agent permission request and, on resolution events,
// the decision that was delivered back to the agent.
type Approval struct {
	ID       string           `json:"id"`
	Kind     string           `json:"kind,omitempty"` // command | file_change | permission | tool
	Title    string           `json:"title,omitempty"`
	Command  string           `json:"command,omitempty"`
	Cwd      string           `json:"cwd,omitempty"`
	ToolName string           `json:"toolName,omitempty"`
	Reason   string           `json:"reason,omitempty"`
	Options  []ApprovalOption `json:"options,omitempty"`

	Decision ApprovalDecision `json:"decision,omitempty"`
	Scope    string           `json:"scope,omitempty"`
}

// Event is one streaming item of a chat turn, shared by adapters, the WS
// frames and the NDJSON endpoint.
//
// Seq and TurnID are assigned by the hub when an event is persisted, so a
// client that reconnects can resume from the last seq it saw and always know
// which turn an event belongs to.
type Event struct {
	Type       EventKind `json:"type"`
	Text       string    `json:"text"`
	ToolName   string    `json:"toolName,omitempty"`   // tool_call / tool_result
	ToolCallID string    `json:"toolCallId,omitempty"` // correlates tool_call and tool_result
	ToolStatus string    `json:"toolStatus,omitempty"` // running | completed | failed
	SessionID  string    `json:"sessionId,omitempty"`  // native session id when known
	MessageID  string    `json:"messageId,omitempty"`  // native message id for replayed history grouping
	Approval   *Approval `json:"approval,omitempty"`   // approval_request / approval_resolved
	Seq        int       `json:"seq,omitempty"`        // 1-based position inside the turn
	TurnID     string    `json:"turnId,omitempty"`
	At         time.Time `json:"at,omitempty"` // event timestamp used for replay durations
}

// EndFrame terminates every NDJSON message stream; exactly one per response
// (design §7.1.3). It never appears inside adapters' event sequences.
type EndFrame struct {
	Type      string `json:"type"` // always "end"
	TurnID    string `json:"turnId"`
	SessionID string `json:"sessionId"`
	Status    string `json:"status"` // done | error | canceled | timeout
	Error     string `json:"error,omitempty"`
}

// NewEndFrame builds the terminal frame of a message stream.
func NewEndFrame(turnID, sessionID, status, errMsg string) EndFrame {
	return EndFrame{Type: "end", TurnID: turnID, SessionID: sessionID, Status: status, Error: errMsg}
}
