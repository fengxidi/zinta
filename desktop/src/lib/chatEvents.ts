import type { ApprovalDecision, ApprovalEntry, ChatEvent, ChatMessage, ToolCallEntry } from '../types'

function approvalStatus(decision?: ApprovalDecision): ApprovalEntry['status'] {
  switch (decision) {
    case 'accept': return 'accepted'
    case 'acceptForSession': return 'acceptForSession'
    case 'cancel': return 'canceled'
    default: return 'declined'
  }
}

/**
 * Fold one protocol event into an assistant message.
 * Tool calls are kept out of the Markdown body so a terminal `result` event
 * cannot overwrite their history.
 */
export function applyChatEvent(message: ChatMessage, event: ChatEvent): ChatMessage {
  switch (event.type) {
    case 'text':
      return { ...message, content: message.content + (event.text || '') }
    case 'thinking':
      return { ...message, thinking: (message.thinking ?? '') + (event.text || '') }
    case 'result':
      return { ...message, content: event.text || message.content }
    case 'tool_call': {
      const name = event.toolName?.trim() || 'tool'
      const existing = message.toolCalls ?? []
      const id = event.toolCallId || `tool-${event.turnId || 'turn'}-${event.seq ?? existing.length}-${existing.length}`
      const current = existing.find((tool) => tool.id === id)
      if (current) {
        return {
          ...message,
          toolCalls: existing.map((tool) => tool.id === id
            ? {
                ...tool,
                name: event.toolName?.trim() || tool.name,
                detail: event.text || tool.detail,
                status: (event.toolStatus as ToolCallEntry['status']) || tool.status || 'running',
              }
            : tool),
        }
      }
      const entry: ToolCallEntry = {
        id,
        name,
        detail: event.text || undefined,
        ...(event.toolStatus ? { status: event.toolStatus as ToolCallEntry['status'] } : {}),
      }
      return { ...message, toolCalls: [...existing, entry] }
    }
    case 'tool_result': {
      const existing = message.toolCalls ?? []
      const id = event.toolCallId || `tool-result-${event.turnId || 'turn'}-${event.seq ?? existing.length}`
      const current = existing.find((tool) => tool.id === id)
      if (current) {
        return {
          ...message,
          toolCalls: existing.map((tool) => tool.id === id
            ? {
                ...tool,
                name: event.toolName?.trim() || tool.name,
                output: event.text || tool.output,
                status: (event.toolStatus as ToolCallEntry['status']) || tool.status,
              }
            : tool),
        }
      }
      return {
        ...message,
        toolCalls: [...existing, {
          id,
          name: event.toolName?.trim() || 'tool',
          output: event.text || undefined,
          status: (event.toolStatus as ToolCallEntry['status']) || 'completed',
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
      return {
        ...message,
        content: `${message.content}${message.content ? '\n\n' : ''}**错误：** ${event.text || '未知错误'}`,
      }
    case 'status':
      if (event.text === 'queued' && !message.content) {
        return { ...message, content: '排队中…' }
      }
      return message
    default:
      return message
  }
}
