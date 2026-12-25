import type { Agent, ChatEvent, ChatMessage } from '../types'
import { applyChatEvent } from './chatEvents'

export interface GroupMember { agentId: string; name: string; role: string }
export interface GroupConfig { name: string; members: GroupMember[]; moderatorAgentId: string; maxRounds: number; timeoutSeconds: number; allowTools: boolean }
export interface GroupConversation extends GroupConfig { id: string; ownerUserId: string; status: string; version: number; activeDiscussionId: string; createdAt: string; updatedAt: string }
export interface GroupCapability { agentId: string; supported: boolean; reason: string; toolsSupported?: boolean; toolsReason?: string }
export interface DiscussionInput { topic: string; context: string; expectedOutcome: string; parentDiscussionId?: string; maxRounds: number; timeoutSeconds: number; idempotencyKey: string }
export interface DiscussionExecution { id: string; revision: number; round: number; agentId: string; agentName: string; role: string; kind: string; attempt: number; sessionId: string; turnId: string; status: string; input: string; inputHash: string; output: string; error: string; lastTurnSeq: number; createdAt: string }
export interface DiscussionRevision { revision: number; reason: string; status: string; summary: string; summaryTurnId: string; limitations: string[]; deadline: string }
export interface Discussion extends Omit<DiscussionInput, 'idempotencyKey'> { canResume?: boolean; allowTools: boolean; id: string; groupId: string; ownerUserId: string; members: GroupMember[]; moderatorAgentId: string; status: string; phase: string; activeRevision: number; executions: DiscussionExecution[]; revisions: DiscussionRevision[]; callCount: number; version: number; lastSeq: number; deadline: string; createdAt: string; updatedAt: string }
export interface DiscussionEvent { discussionId: string; seq: number; revision: number; type: string; executionId?: string; agentId?: string; turnId?: string; turnSeq?: number; event?: ChatEvent }
export interface DiscussionEnd { type: 'end'; status: string; lastSeq: number }
export interface DiscussionEvents { discussionId: string; lastSeq: number; messages: Record<string, ChatMessage>; turnSeqs: Record<string, number> }
export const emptyEvents = (discussionId: string): DiscussionEvents => ({ discussionId, lastSeq: 0, messages: {}, turnSeqs: {} })
export const discussionActive = (status: string) => ['pending', 'running', 'canceling'].includes(status)
export const executionActive = (status: string) => ['pending', 'submitted', 'running', 'waiting_approval'].includes(status)
export const discussionRefreshDelay = (status?: string) => status && discussionActive(status) ? 5000 : 15000

export function sameDiscussionSnapshot(left: Discussion, right: Discussion): boolean {
  if (left === right) return true
  if (
    left.id !== right.id
    || left.version !== right.version
    || left.status !== right.status
    || left.phase !== right.phase
    || left.activeRevision !== right.activeRevision
    || left.lastSeq !== right.lastSeq
    || left.callCount !== right.callCount
    || left.canResume !== right.canResume
    || left.updatedAt !== right.updatedAt
    || left.deadline !== right.deadline
  ) return false
  if (left.executions.length !== right.executions.length || left.revisions.length !== right.revisions.length) return false
  for (let index = 0; index < left.executions.length; index += 1) {
    const a = left.executions[index]
    const b = right.executions[index]
    if (
      a.id !== b.id
      || a.revision !== b.revision
      || a.round !== b.round
      || a.agentId !== b.agentId
      || a.kind !== b.kind
      || a.attempt !== b.attempt
      || a.status !== b.status
      || a.output !== b.output
      || a.error !== b.error
      || a.lastTurnSeq !== b.lastTurnSeq
      || a.sessionId !== b.sessionId
      || a.turnId !== b.turnId
    ) return false
  }
  for (let index = 0; index < left.revisions.length; index += 1) {
    const a = left.revisions[index]
    const b = right.revisions[index]
    if (
      a.revision !== b.revision
      || a.reason !== b.reason
      || a.status !== b.status
      || a.summary !== b.summary
    ) return false
  }
  return true
}

export function mergeDiscussionHistory(current: Discussion[], incoming: Discussion[]) {
  const byId = new Map(current.map(item => [item.id, item]))
  let changed = false
  for (const item of incoming) {
    const previous = byId.get(item.id)
    if (!previous || item.version > previous.version) {
      byId.set(item.id, item)
      changed = true
    }
  }
  if (!changed) return current
  const next = [...byId.values()].sort((a, b) => b.createdAt.localeCompare(a.createdAt) || b.id.localeCompare(a.id))
  return next.length === current.length && next.every((item, index) => item === current[index])
    ? current
    : next
}
export function resolveDiscussionSelection(selectedId: string, discussions: Discussion[], activeDiscussionId: string) {
  if (selectedId && discussions.some(item => item.id === selectedId)) return selectedId
  if (activeDiscussionId) return activeDiscussionId
  return discussions[0]?.id || ''
}
export function canRetry(d: Discussion, e: DiscussionExecution) {
  const count = (d.executions || []).filter(other => e.kind === 'summary'
    ? other.kind === 'summary' && other.inputHash === e.inputHash
    : other.agentId === e.agentId && other.round === e.round && other.kind === e.kind).length
  const withinAttemptLimit = e.kind === 'summary' || e.attempt < 2
  if (e.kind === 'summary' && e.revision !== d.activeRevision) return false
  return !discussionActive(d.status) && ['failed', 'interrupted', 'timed_out', 'canceled'].includes(e.status) && count < 2 && withinAttemptLimit && d.callCount < (d.members.length * d.maxRounds + 1) * 2
}
export function canResumeDiscussion(d: Discussion) {
  // The backend checks effective material, missing phases and all scheduling constraints.
  // Missing capability on an older server must fail closed.
  return d.status === 'interrupted' && d.canResume === true
}
export function pendingGroupApproval(d: Discussion, e: DiscussionExecution, m?: ChatMessage) {
  return discussionActive(d.status) && d.status !== 'canceling' && e.revision === d.activeRevision && executionActive(e.status) && m?.status !== 'done' ? m?.approvals?.find(a => a.status === 'pending' || a.status === 'submitting') : undefined
}
export function applyDiscussionEvent(state: DiscussionEvents, event: DiscussionEvent): DiscussionEvents {
  if (event.discussionId !== state.discussionId || event.seq <= state.lastSeq) return state
  const next = { ...state, lastSeq: event.seq }
  const id = event.executionId
  if (event.type === 'execution_finished' && id) {
    const message = state.messages[id] || { id, role: 'assistant' as const, content: '' }
    return { ...next, messages: { ...state.messages, [id]: { ...message, status: 'done', statusText: undefined } } }
  }
  if (event.type !== 'execution_event' || !id || !event.event) return next
  const seq = event.turnSeq || event.event.seq || event.seq
  if (seq <= (state.turnSeqs[id] || 0)) return next
  const message = state.messages[id] || { id, role: 'assistant', content: '' }
  return { ...next, messages: { ...state.messages, [id]: applyChatEvent(message, event.event) }, turnSeqs: { ...state.turnSeqs, [id]: seq } }
}
export function orderedExecutions(d: Discussion, revision: number) {
  const order = new Map(d.members.map((m, i) => [m.agentId, i]))
  return [...(d.executions || [])].filter(e => e.revision === revision).sort((a, b) => Number(a.kind === 'summary') - Number(b.kind === 'summary') || a.round - b.round || (order.get(a.agentId) ?? 99) - (order.get(b.agentId) ?? 99) || a.attempt - b.attempt || a.id.localeCompare(b.id))
}
/** Snapshot output is bounded; use it only until child-event replay catches up. */
export function executionMessage(e: DiscussionExecution, events: DiscussionEvents): ChatMessage {
  const streamed = events.messages[e.id]
  const caughtUp = (events.turnSeqs[e.id] ?? 0) >= e.lastTurnSeq
  const content = streamed?.content && (caughtUp || !e.output) ? streamed.content : e.output || ''
  return { ...(streamed || { id: e.id, role: 'assistant' as const }), content }
}

/** Effective successful material at the selected revision, including unchanged older members. */
export function summarySources(d: Discussion, revision: number): DiscussionExecution[] {
  const latest = new Map<string, DiscussionExecution>()
  for (const e of d.executions || []) {
    if (e.kind !== 'member' || e.revision > revision) continue
    const key = JSON.stringify([e.round, e.agentId])
    const previous = latest.get(key)
    if (!previous || e.revision > previous.revision || (e.revision === previous.revision && e.attempt >= previous.attempt)) latest.set(key, e)
  }
  const order = new Map(d.members.map((m, i) => [m.agentId, i]))
  return [...latest.values()].filter(e => e.status === 'succeeded').sort((a, b) => a.round - b.round || (order.get(a.agentId) ?? 99) - (order.get(b.agentId) ?? 99))
}

/** Latest effective member attempts and summary across revisions up to the selected one. */
export function effectiveStageExecutions(d: Discussion, revision: number) {
  const members = new Map<string, DiscussionExecution>()
  let summary: DiscussionExecution | undefined
  for (const e of d.executions || []) {
    if (e.revision > revision) continue
    if (e.kind === 'summary') {
      if (!summary || e.revision > summary.revision || (e.revision === summary.revision && e.attempt >= summary.attempt)) summary = e
      continue
    }
    if (e.kind !== 'member') continue
    const key = `${e.round}:${e.agentId}`
    const previous = members.get(key)
    if (!previous || e.revision > previous.revision || (e.revision === previous.revision && e.attempt >= previous.attempt)) members.set(key, e)
  }
  return { members: [...members.values()], summary }
}

export function memberDisabledReason(agent: Agent, capabilities: GroupCapability[], allowTools = false) {
  const capability = capabilities.find(c => c.agentId === agent.id)
  if (allowTools) {
    if (!capability?.toolsSupported) return capability?.toolsReason || '当前服务不支持“允许工具”的讨论模式，请升级 Hub'
  } else if (!capability?.supported) {
    return capability?.reason || '当前类型或配置尚未确认支持纯文本群聊'
  }
  return agent.status === 'online' ? '' : 'Agent 不在线'
}
export function validateConfig(config: GroupConfig) {
  if (!config.name.trim()) return '请填写群聊名称'
  if (new TextEncoder().encode(config.name).length > 256) return '群聊名称不能超过 256 UTF-8 字节'
  if (config.members.length < 2 || config.members.length > 4 || new Set(config.members.map(m => m.agentId)).size !== config.members.length) return '请选择 2–4 个不同的 Agent'
  if (!config.members.some(m => m.agentId === config.moderatorAgentId)) return '主持人必须是群聊成员'
  if (config.members.some(m => !m.role.trim())) return '请填写每位成员的职责'
  return validateBudget(config)
}
export function validateBudget(input: { maxRounds: number; timeoutSeconds: number }) {
  return ![1, 2].includes(input.maxRounds) || !Number.isInteger(input.timeoutSeconds) || input.timeoutSeconds < 60 || input.timeoutSeconds > 1800 ? '轮数为 1–2，总超时为 1–30 分钟' : ''
}
export function validateTopic(input: DiscussionInput) {
  if (!input.topic.trim()) return '请填写讨论话题'
  if (new TextEncoder().encode(input.topic + input.context + input.expectedOutcome).length > 32768) return '话题、资料和预期产出合计不能超过 32 KiB'
  return validateBudget(input)
}
export const statusLabel = (status: string) => ({ pending: '等待开始', running: '运行中', canceling: '正在停止', completed: '已完成', partial: '部分结果', failed: '失败', canceled: '已停止', timed_out: '超时', interrupted: '已中断', submitted: '已提交，等待执行或输出', waiting_approval: '等待审批', succeeded: '成功' }[status] || status)

// Credentials are used only to derive a scope; only navigation IDs are persisted.
export async function connectionScope(mode: string, profile: string, url: string, userId: string, token: string) {
  const bytes = new TextEncoder().encode(JSON.stringify([mode, profile, url, userId, token]))
  const digest = await crypto.subtle.digest('SHA-256', bytes)
  return 'groups-' + Array.from(new Uint8Array(digest), b => b.toString(16).padStart(2, '0')).join('')
}
