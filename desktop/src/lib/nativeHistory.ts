import type { Agent, ChatEvent, ChatMessage, LocalSessionInfo } from '../types'
import { applyChatEvent } from './chatEvents'
import { finishTiming, timestampMs } from './chatTiming'
import { runnerControl } from './tauri'

function nativeConfig(agent: Agent): Record<string, unknown> {
  return (agent.conn.native ?? {}) as Record<string, unknown>
}

export async function discoverNativeSessions(agent: Agent): Promise<LocalSessionInfo[]> {
  const response = await runnerControl({
    op: 'sessions',
    type: agent.type,
    config: nativeConfig(agent),
  })
  if (response.ok === false) throw new Error(String(response.error || '读取 Agent 本地会话失败'))
  const raw = Array.isArray(response.sessions) ? response.sessions : []
  return raw.flatMap((item) => {
    if (!item || typeof item !== 'object') return []
    const value = item as Record<string, unknown>
    const id = typeof value.id === 'string' ? value.id : ''
    if (!id) return []
    return [{
      id,
      title: typeof value.title === 'string' ? value.title : undefined,
      cwd: typeof value.cwd === 'string' ? value.cwd : undefined,
      updatedAt: typeof value.updatedAt === 'string' ? value.updatedAt : undefined,
      deletable: typeof value.deletable === 'boolean' ? value.deletable : undefined,
    }]
  })
}

export async function loadNativeHistory(agent: Agent, sessionId: string): Promise<ChatMessage[]> {
  const response = await runnerControl({
    op: 'history',
    type: agent.type,
    config: nativeConfig(agent),
    sessionId,
  })
  if (response.ok === false) throw new Error(String(response.error || '读取 Agent 本地对话失败'))
  const events = Array.isArray(response.history) ? response.history as ChatEvent[] : []
  return messagesFromNativeHistory(events)
}

export async function deleteNativeSession(agent: Agent, sessionId: string): Promise<void> {
  const response = await runnerControl({
    op: 'delete-session',
    type: agent.type,
    config: nativeConfig(agent),
    sessionId,
  })
  if (response.ok === false) throw new Error(String(response.error || '删除 Agent 本地会话失败'))
}

/** Convert replayed ACP events into the same transcript model used by live chat. */
export function messagesFromNativeHistory(events: ChatEvent[]): ChatMessage[] {
  const messages: ChatMessage[] = []
  const assistants = new Map<string, ChatMessage>()
  const lastEventAt = new Map<ChatMessage, string>()
  let currentAssistant: ChatMessage | undefined
  let currentUserKey = ''
  let lastAt: string | undefined

  const ensureAssistant = (messageId?: string, at?: string): ChatMessage => {
    const key = messageId || 'assistant-current'
    const existing = messageId ? assistants.get(key) : currentAssistant
    if (existing) {
      currentAssistant = existing
      if (!existing.startedAt && at) existing.startedAt = at
      return existing
    }
    const created: ChatMessage = {
      id: `native-a-${messages.length}`,
      role: 'assistant',
      content: '',
      status: 'streaming',
      ...(at ? { startedAt: at } : {}),
    }
    messages.push(created)
    assistants.set(key, created)
    currentAssistant = created
    return created
  }

  for (const event of events) {
    if (!event || typeof event.type !== 'string') continue
    if (event.at) lastAt = event.at
    if (event.type === 'user_message') {
      const key = event.messageId || `user-${messages.length}`
      const last = messages[messages.length - 1]
      if (last?.role === 'user' && currentUserKey === key) {
        last.content += event.text || ''
        if (event.at) last.finishedAt = event.at
      } else {
        messages.push({
          id: `native-u-${messages.length}`,
          role: 'user',
          content: event.text || '',
          status: 'done',
          ...(event.at ? { startedAt: event.at, finishedAt: event.at } : {}),
        })
        currentUserKey = key
      }
      currentAssistant = undefined
      continue
    }
    const target = ensureAssistant(event.messageId, event.at)
    Object.assign(target, applyChatEvent(target, event))
    if (event.at) {
      const previous = lastEventAt.get(target)
      if (!previous || (timestampMs(event.at) ?? 0) >= (timestampMs(previous) ?? 0)) lastEventAt.set(target, event.at)
    }
  }

  for (const message of messages) {
    if (message.role !== 'assistant') continue
    message.status = 'done'
    if (message.startedAt && !message.finishedAt) message.finishedAt = lastEventAt.get(message) || lastAt
    if (message.startedAt && message.finishedAt) {
      const finished = finishTiming(message, message.finishedAt)
      message.finishedAt = finished.finishedAt
      message.durationMs = finished.durationMs
    }
  }
  return messages
}

export function newestLocalSessions(sessions: LocalSessionInfo[]): LocalSessionInfo[] {
  return [...sessions].sort((a, b) => {
    const at = timestampMs(a.updatedAt) ?? 0
    const bt = timestampMs(b.updatedAt) ?? 0
    return bt - at
  })
}
