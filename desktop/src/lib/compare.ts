import type { Agent, ChatEvent, ChatMessage } from '../types'
import { applyChatEvent } from './chatEvents'

export type CompareRunStatus = 'streaming' | 'done' | 'error' | 'canceled' | 'timeout'

export interface CompareRunState {
  id: string
  agent: Agent
  prompt: string
  message: ChatMessage
  sessionId?: string
  turnId?: string
  status: CompareRunStatus
  error?: string
  startedAt: number
  finishedAt?: number
}

export function createCompareRun(agent: Agent, prompt: string, now = Date.now()): CompareRunState {
  const id = `compare-${agent.id}-${now}`
  return {
    id,
    agent,
    prompt,
    message: {
      id: `assistant-${id}`,
      role: 'assistant',
      content: '',
      status: 'streaming',
    },
    status: 'streaming',
    startedAt: now,
  }
}

export function applyCompareEvent(run: CompareRunState, event: ChatEvent): CompareRunState {
  return { ...run, message: applyChatEvent(run.message, event) }
}

export function compareStatusFromEnd(status: string): CompareRunStatus {
  if (status === 'done') return 'done'
  if (status === 'canceled') return 'canceled'
  if (status === 'timeout') return 'timeout'
  return 'error'
}
