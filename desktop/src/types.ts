export type AgentStatus = 'online' | 'offline' | 'disabled'
export type Visibility = 'private' | 'public'
export type AgentType = 'claudecode' | 'codex' | 'opencode' | 'pi' | 'omp' | 'acp'
export type ApprovalPolicy = 'ask' | 'ai' | 'never'
export type ApprovalDecision = 'accept' | 'acceptForSession' | 'decline' | 'cancel'

export interface Conn {
  mode: 'ws-connector' | 'http-direct' | string
  native?: Record<string, unknown>
  endpoint?: string
  runnerBinding?: string
}

export interface AgentPolicy {
  maxTurnsPerSession?: number
  maxDurationSeconds?: number
}

export interface LastCheck {
  at: string
  ok: boolean
  detail?: string
}

export interface ModelOption {
  value: string
  label?: string
  provider?: string
}

export interface Agent {
  id: string
  name: string
  ownerId: string
  owner?: string
  type: AgentType | string
  description: string
  visibility: Visibility
  conn: Conn
  policy: AgentPolicy
  status: AgentStatus
  runnerId?: string
  lastCheck?: LastCheck
  createdAt: string
  updatedAt: string
}

export interface Session {
  id: string
  agentId: string
  userId: string
  nativeSessionId?: string
  nativeHistory?: boolean
  status: 'active' | 'closed' | string
  title: string
  turns: number
  readOnly?: boolean
  createdAt: string
  updatedAt: string
}

export interface Turn {
  id: string
  sessionId: string
  seq: number
  promptDigest: string
  prompt?: string
  status: 'queued' | 'streaming' | 'done' | 'error' | 'canceled' | 'timeout' | string
  error?: string
  eventsCount: number
  textLen: number
  createdAt: string
  startedAt?: string
  finishedAt?: string
}

export interface ChatAttachment {
  name: string
  path: string
  kind: 'image' | 'file' | string
  mimeType?: string
  size?: number
}

export interface ChatEvent {
  type: 'text' | 'thinking' | 'user_message' | 'tool_call' | 'tool_result' | 'approval_request' | 'approval_resolved' | 'result' | 'error' | 'status' | string
  text: string
  toolName?: string
  toolCallId?: string
  toolStatus?: 'running' | 'completed' | 'failed' | string
  sessionId?: string
  approval?: ApprovalInfo
  seq?: number
  turnId?: string
  messageId?: string
  at?: string
}

export interface ApprovalOption {
  id: string
  label?: string
  kind?: string
  description?: string
}

export interface ApprovalInfo {
  id: string
  kind?: 'command' | 'file_change' | 'permission' | 'tool' | string
  title?: string
  command?: string
  cwd?: string
  toolName?: string
  reason?: string
  options?: ApprovalOption[]
  decision?: ApprovalDecision
  scope?: string
}

export interface ApprovalEntry extends ApprovalInfo {
  status: 'pending' | 'submitting' | 'accepted' | 'acceptForSession' | 'declined' | 'canceled'
}

export interface EndFrame {
  type: 'end'
  turnId: string
  sessionId: string
  status: 'done' | 'error' | 'canceled' | 'timeout' | string
  error?: string
}

export interface Page<T> {
  items: T[]
  nextCursor?: string
}

export interface ApiKey {
  id: string
  userId: string
  name: string
  scope: 'user' | 'runner' | string
  scopes?: string[]
  createdAt: string
  lastUsedAt?: string
}

export interface CreatedKey {
  key: ApiKey
  token: string
}

export interface ReadyInfo {
  event: 'ready'
  mode: 'local' | 'remote-runner' | string
  url?: string
  token?: string
  controlSocket?: string
  pid: number
  historyStorage?: 'sqlite' | 'memory' | string
}

export interface Profile {
  id: string
  name: string
  hubUrl: string
  token: string
  runnerKey?: string
}

export interface StreamMeta {
  turnId: string
  sessionId: string
  replayed: boolean
}

export interface StreamResult {
  meta: StreamMeta
  end: EndFrame
}

export interface QuickAgentInput {
  type: AgentType
  name: string
  description: string
  visibility: Visibility
  workdir: string
  binary: string
  model: string
  provider: string
  thinking: string
  permission: string
  approvalPolicy: ApprovalPolicy
  argsText: string
  runnerKeyMode: 'auto' | 'manual'
  runnerKey: string
  rememberRunnerKey: boolean
}

export interface ToolCallEntry {
  id: string
  name: string
  detail?: string
  output?: string
  status?: 'running' | 'completed' | 'failed'
  startedAt?: string
  finishedAt?: string
  durationMs?: number
}

export interface ChatMessage {
  id: string
  role: 'user' | 'assistant'
  content: string
  status?: 'streaming' | 'done' | 'error' | 'canceled' | 'timeout'
  statusText?: string
  turnId?: string
  thinking?: string
  toolCalls?: ToolCallEntry[]
  approvals?: ApprovalEntry[]
  startedAt?: string
  finishedAt?: string
  durationMs?: number
}

export interface LocalSessionInfo {
  id: string
  title?: string
  cwd?: string
  updatedAt?: string
  deletable?: boolean
}

export interface GitWorktree {
  path: string
  head: string
  branch: string
  isMain: boolean
  isCurrent: boolean
  isDetached: boolean
  dirty: boolean
  changedFiles: number
  ahead?: number
  behind?: number
}

export interface GitWorkspace {
  repoPath: string
  repoName: string
  currentBranch: string
  currentHead: string
  worktrees: GitWorktree[]
}

export interface GitDiffFile {
  path: string
  oldPath?: string
  status: string
  indexStatus: string
  worktreeStatus: string
  additions: number
  deletions: number
  binary: boolean
  untracked: boolean
  conflicted: boolean
}

export interface TurnChange {
  turnId: string
  checkpointId?: string
  worktreePath?: string
  files: GitDiffFile[]
}

export interface GitDiffSnapshot {
  path: string
  branch: string
  head: string
  clean: boolean
  files: GitDiffFile[]
}

export interface GitFileDiff {
  path: string
  patch: string
  additions: number
  deletions: number
  binary: boolean
  truncated: boolean
}

export interface ProjectEntry {
  name: string
  path: string
  kind: 'file' | 'directory'
  size?: number
  symlink: boolean
}

export interface ProjectDirectory {
  path: string
  entries: ProjectEntry[]
  truncated: boolean
}

export interface ProjectFile {
  path: string
  content: string
  binary: boolean
  truncated: boolean
  size: number
}

export interface GitMergeResult {
  ok: boolean
  conflict: boolean
  message: string
  output: string
  conflictFiles: string[]
}

export interface TerminalStartResult {
  id: string
  shell: string
  cwd: string
}

export interface TerminalOutputEvent {
  id: string
  data: string
}

export interface TerminalExitEvent {
  id: string
  exitCode: number | null
  signal: string | null
  error: string | null
}
