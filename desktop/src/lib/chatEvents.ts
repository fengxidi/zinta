import type { ApprovalDecision, ApprovalEntry, ChatEvent, ChatMessage, ToolCallEntry } from '../types'
import { durationBetween, finishTiming } from './chatTiming'

function approvalStatus(decision?: ApprovalDecision): ApprovalEntry['status'] {
  switch (decision) {
    case 'accept': return 'accepted'
    case 'acceptForSession': return 'acceptForSession'
    case 'cancel': return 'canceled'
    default: return 'declined'
  }
}

function toolTiming(current: ToolCallEntry | undefined, event: ChatEvent, final: boolean) {
  const startedAt = current?.startedAt || event.at
  const finishedAt = current?.finishedAt || (final ? event.at : undefined)
  const durationMs = current?.durationMs ?? durationBetween(startedAt, finishedAt)
  return { startedAt, finishedAt, durationMs }
}

/**
 * Fold one protocol event into an assistant message.
 * Tool calls are kept out of the Markdown body so a terminal `result` event
 * cannot overwrite their history.
 */
export function applyChatEvent(message: ChatMessage, event: ChatEvent): ChatMessage {
  const clearStatusText = message.statusText ? { ...message, statusText: undefined } : message
  switch (event.type) {
    case 'text':
      return { ...clearStatusText, content: message.content + (event.text || '') }
    case 'thinking':
      return { ...clearStatusText, thinking: (message.thinking ?? '') + (event.text || '') }
    case 'result':
      return finishTiming({ ...clearStatusText, content: event.text || message.content }, event.at)
    case 'tool_call': {
      const name = event.toolName?.trim() || 'tool'
      const existing = message.toolCalls ?? []
      const id = event.toolCallId || `tool-${event.turnId || 'turn'}-${event.seq ?? existing.length}-${existing.length}`
      const current = existing.find((tool) => tool.id === id)
      if (current) {
        const final = event.toolStatus === 'completed' || event.toolStatus === 'failed'
        return {
          ...clearStatusText,
          toolCalls: existing.map((tool) => tool.id === id
            ? {
                ...tool,
                name: event.toolName?.trim() || tool.name,
                detail: event.text || tool.detail,
                status: (event.toolStatus as ToolCallEntry['status']) || tool.status || 'running',
                ...toolTiming(tool, event, final),
              }
            : tool),
        }
      }
      const final = event.toolStatus === 'completed' || event.toolStatus === 'failed'
      const entry: ToolCallEntry = {
        id,
        name,
        detail: event.text || undefined,
        ...(event.toolStatus ? { status: event.toolStatus as ToolCallEntry['status'] } : {}),
        ...toolTiming(undefined, event, final),
      }
      return { ...clearStatusText, toolCalls: [...existing, entry] }
    }
    case 'tool_result': {
      const existing = message.toolCalls ?? []
      const id = event.toolCallId || `tool-result-${event.turnId || 'turn'}-${event.seq ?? existing.length}`
      const current = existing.find((tool) => tool.id === id)
      if (current) {
        const nextStatus = (event.toolStatus as ToolCallEntry['status']) || current.status
        const final = nextStatus === 'completed' || nextStatus === 'failed'
        return {
          ...clearStatusText,
          toolCalls: existing.map((tool) => tool.id === id
            ? {
                ...tool,
                name: event.toolName?.trim() || tool.name,
                output: event.text || tool.output,
                status: nextStatus,
                ...toolTiming(tool, event, final),
              }
            : tool),
        }
      }
      const nextStatus = (event.toolStatus as ToolCallEntry['status']) || 'completed'
      return {
        ...clearStatusText,
        toolCalls: [...existing, {
          id,
          name: event.toolName?.trim() || 'tool',
          output: event.text || undefined,
          status: nextStatus,
          ...toolTiming(undefined, event, nextStatus === 'completed' || nextStatus === 'failed'),
        }],
      }
    }
    case 'approval_request': {
      if (!event.approval?.id) return message
      const existing = message.approvals ?? []
      if (existing.some((item) => item.id === event.approval?.id)) return message
      return {
        ...message,
        approvals: [...existing, { ...event.approval, status: 'pending' }],
      }
    }
    case 'approval_resolved': {
      if (!event.approval?.id) return message
      const existing = message.approvals ?? []
      const next = existing.map((item) => item.id === event.approval?.id
        ? { ...item, ...event.approval, status: approvalStatus(event.approval?.decision) }
        : item)
      return { ...message, approvals: next }
    }
    case 'error':
      return finishTiming({
        ...clearStatusText,
        content: `${message.content}${message.content ? '\n\n' : ''}**错误：** ${event.text || '未知错误'}`,
      }, event.at)
    case 'status':
      return { ...message, statusText: event.text === 'queued' ? '排队中…' : event.text || undefined }
    default:
      return message
  }
}

/** Fold a burst of events while coalescing adjacent text/thinking deltas. */
export function applyChatEvents(message: ChatMessage, events: ChatEvent[]): ChatMessage {
  let next = message
  const segments: Array<{ type: 'text' | 'thinking'; parts: string[] }> = []
  const flushSegments = () => {
    for (const segment of segments) {
      next = applyChatEvent(next, { type: segment.type, text: segment.parts.join('') })
    }
    segments.length = 0
  }
  for (const event of events) {
    if (event.type === 'text' || event.type === 'thinking') {
      const text = event.text || ''
      const last = segments[segments.length - 1]
      if (last?.type === event.type) last.parts.push(text)
      else segments.push({ type: event.type, parts: [text] })
      continue
    }
    flushSegments()
    next = applyChatEvent(next, event)
  }
  flushSegments()
  return next
}
