package protocol

// EventKind classifies one streaming item of a chat turn (design §6.1).
type EventKind string

const (
	EventText     EventKind = "text"      // incremental assistant text
	EventToolCall EventKind = "tool_call" // the agent invoked a tool
	EventResult   EventKind = "result"    // terminal: full answer
	EventError    EventKind = "error"     // terminal: failure message
	EventStatus   EventKind = "status"    // transport-level note, e.g. "queued"
)

// Event is one streaming item of a chat turn, shared by adapters, the WS
// frames and the NDJSON endpoint.
//
// Seq and TurnID are assigned by the hub when an event is persisted, so a
// client that reconnects can resume from the last seq it saw and always know
// which turn an event belongs to.
type Event struct {
	Type      EventKind `json:"type"`
	Text      string    `json:"text"`
	ToolName  string    `json:"toolName,omitempty"`  // tool_call
	SessionID string    `json:"sessionId,omitempty"` // result: native session id for backfill
	Seq       int       `json:"seq,omitempty"`       // 1-based position inside the turn
	TurnID    string    `json:"turnId,omitempty"`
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
