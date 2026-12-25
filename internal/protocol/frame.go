package protocol

import "time"

// FrameType identifies a WS frame on the runner channel (design §7.2).
type FrameType string

const (
	FrameHello            FrameType = "hello"             // R→H open: identity, adapters, claims
	FrameWelcome          FrameType = "welcome"           // H→R claim result
	FrameExecute          FrameType = "execute"           // H→R run one turn
	FrameEvent            FrameType = "event"             // R→H one chat event
	FrameEnd              FrameType = "end"               // R→H turn termination
	FrameCancel           FrameType = "cancel"            // H→R abort a turn
	FrameHeartbeat        FrameType = "heartbeat"         // R→H probe / H→R reply with serverNow
	FrameReplaced         FrameType = "replaced"          // H→R another runner took over
	FrameCheck            FrameType = "check"             // H→R live health probe
	FrameCheckResult      FrameType = "check_result"      // R→H probe result
	FrameApprovalDecision FrameType = "approval_decision" // H→R user decision for a pending request
)

// Caps declares what an agent driver supports (design §6.1/6.3).
type Caps struct {
	Discussion bool `json:"discussion,omitempty"` // task-scoped tools and MCP disabled
	Streaming  bool `json:"streaming"`
	Sessions   bool `json:"sessions"`
}

// AdapterInfo is one local driver announced in hello.
type AdapterInfo struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Caps    Caps   `json:"caps"`
}

// Claim asks the hub to bind one agent record to this runner.
type Claim struct {
	AgentName string `json:"agentName"` // unique per owner
	Type      string `json:"type"`
}

// FailedClaim explains a rejected claim.
type FailedClaim struct {
	AgentName string `json:"agentName"`
	Reason    string `json:"reason"`
}

// AssignedAgent is one accepted binding reported in welcome.
type AssignedAgent struct {
	AgentName string `json:"agentName"`
	AgentID   string `json:"agentId"`
	Type      string `json:"type"`
}

// Frame is the single envelope for all runner-channel frames. Unused fields
// stay empty thanks to omitempty; the frame is small enough that a tagged
// union beats a dozen types.
type Frame struct {
	Type FrameType `json:"type"`

	// hello
	ProtocolVersion int           `json:"protocolVersion,omitempty"`
	RunnerID        string        `json:"runnerId,omitempty"`
	Hostname        string        `json:"hostname,omitempty"`
	Adapters        []AdapterInfo `json:"adapters,omitempty"`
	Claims          []Claim       `json:"claims,omitempty"`

	// welcome
	Assigned      []AssignedAgent  `json:"assigned,omitempty"`
	FailedClaims  []FailedClaim    `json:"failedClaims,omitempty"`
	ServerVersion string           `json:"serverVersion,omitempty"`
	Caps          *HubCapabilities `json:"caps,omitempty"`

	// execute / check / cancel
	Discussion       bool         `json:"discussion,omitempty"`
	RequestID        string       `json:"requestId,omitempty"`
	AgentName        string       `json:"agentName,omitempty"`
	SessionID        string       `json:"sessionId,omitempty"`
	Prompt           string       `json:"prompt,omitempty"`
	Attachments      []Attachment `json:"attachments,omitempty"`
	NativeSessionID  string       `json:"nativeSessionId,omitempty"`
	Workdir          string       `json:"workdir,omitempty"`
	WorktreeRepoURL  string       `json:"worktreeRepoUrl,omitempty"`
	WorktreeRepoPath string       `json:"worktreeRepoPath,omitempty"`
	WorktreeBranch   string       `json:"worktreeBranch,omitempty"`
	CollectArtifacts bool         `json:"collectArtifacts,omitempty"`
	MCPURL           string       `json:"mcpUrl,omitempty"`
	MCPToken         string       `json:"mcpToken,omitempty"`
	MCPAgentID       string       `json:"mcpAgentId,omitempty"`
	DeadlineAt       *time.Time   `json:"deadlineAt,omitempty"`

	// event
	Event *Event `json:"event,omitempty"`

	// approval_decision
	ApprovalID       string           `json:"approvalId,omitempty"`
	ApprovalDecision ApprovalDecision `json:"approvalDecision,omitempty"`
	ApprovalScope    string           `json:"approvalScope,omitempty"`

	// end: kind is "turn_end" on success, "error" otherwise
	Kind      string   `json:"kind,omitempty"`
	Message   string   `json:"message,omitempty"`
	Artifacts []string `json:"artifacts,omitempty"`

	// check_result
	OK     *bool  `json:"ok,omitempty"`
	Detail string `json:"detail,omitempty"`

	// heartbeat reply
	ServerNow *time.Time `json:"serverNow,omitempty"`
}

// End frame kinds.
const (
	EndKindTurn  = "turn_end"
	EndKindError = "error"
)
