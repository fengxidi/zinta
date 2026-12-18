import { describe, expect, it } from 'vitest'
import { useAppStore } from './useAppStore'
import type { ChatMessage } from '../types'

const messages: ChatMessage[] = [
  { id: 'u-1', role: 'user', content: '继续任务', status: 'done' },
  { id: 'a-1', role: 'assistant', content: '正在执行', status: 'streaming', turnId: 'tn-1' },
]

describe('per-agent conversation state', () => {
  it('restores the active session and streaming task after switching agents', async () => {
    useAppStore.setState({
      agents: [],
      selectedAgentId: 'ag-a',
      sessions: [],
      sessionsByAgent: {},
      conversations: {},
      activeSessionId: 'cs-a',
      messages,
      streaming: true,
      activeTurnId: 'tn-1',
      localService: null,
      profiles: [],
      activeProfileId: null,
    })

    await useAppStore.getState().selectAgent('ag-b')
    expect(useAppStore.getState().selectedAgentId).toBe('ag-b')
    expect(useAppStore.getState().activeSessionId).toBeNull()
    expect(useAppStore.getState().messages).toEqual([])

    await useAppStore.getState().selectAgent('ag-a')
    const restored = useAppStore.getState()
    expect(restored.selectedAgentId).toBe('ag-a')
    expect(restored.activeSessionId).toBe('cs-a')
    expect(restored.messages).toEqual(messages)
    expect(restored.streaming).toBe(true)
    expect(restored.activeTurnId).toBe('tn-1')
  })
})
