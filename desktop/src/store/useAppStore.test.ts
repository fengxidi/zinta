import { describe, expect, it, vi } from 'vitest'
import {
  selectRunningAgentCount,
  selectRunningAgentIds,
  selectRunningAgentSessions,
  useAppStore,
} from './useAppStore'
import { HubClient } from '../lib/api'
import type { ChatEvent, ChatMessage, EndFrame } from '../types'

const messages: ChatMessage[] = [
  { id: 'u-1', role: 'user', content: '继续任务', status: 'done' },
  { id: 'a-1', role: 'assistant', content: '正在执行', status: 'streaming', turnId: 'tn-1' },
]

function seedSessionStore(overrides: Record<string, unknown> = {}) {
  useAppStore.setState({
    mode: 'local',
    localService: { event: 'ready', mode: 'local', url: 'http://local.test', token: 'token', pid: 1 },
    profiles: [],
    activeProfileId: null,
    agents: [],
    selectedAgentId: 'ag-a',
    sessions: [],
    sessionsByAgent: { 'ag-a': [] },
    activeSessionId: null,
    messages: [],
    streaming: false,
    activeTurnId: null,
    conversations: {},
    page: 'chat',
    ...overrides,
  })
}

function historyTurn(id: string, seq: number, sessionId: string) {
  return {
    id,
    sessionId,
    seq,
    promptDigest: `prompt ${id}`,
    status: 'done',
    eventsCount: 1,
    textLen: 1,
    createdAt: '2026-12-23T00:00:00Z',
  }
}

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

describe('running agent selectors', () => {
  it('stay stable when only streaming message content changes', () => {
    const conversation = {
      activeSessionId: 'cs-a',
      messages: [] as ChatMessage[],
      streaming: true,
      activeTurnId: 'tn-a',
      olderTurnsCursor: null,
      hasOlderMessages: false,
      loadingOlderMessages: false,
    }
    const first = {
      activeSessionId: 'cs-a',
      selectedAgentId: 'ag-a',
      streaming: true,
      conversations: { 'ag-a': conversation },
    }
    const second = {
      ...first,
      conversations: {
        'ag-a': {
          ...conversation,
          messages: [{ id: 'a-1', role: 'assistant' as const, content: 'more tokens', status: 'streaming' as const }],
        },
      },
    }

    expect(selectRunningAgentCount(first)).toBe(1)
    expect(selectRunningAgentIds(first)).toBe(selectRunningAgentIds(second))
    expect(selectRunningAgentSessions(first)).toBe(selectRunningAgentSessions(second))
    expect(selectRunningAgentSessions(first)).toBe('[["ag-a","cs-a"]]')
  })
})

describe('live streaming updates', () => {
  it('coalesces token events instead of updating the store for every event', async () => {
    const streamAgentMessage = vi.spyOn(HubClient.prototype, 'streamAgentMessage').mockImplementation(async (_agentId, _prompt, _sessionId, handlers = {}) => {
      for (let index = 0; index < 500; index += 1) {
        handlers.onEvent?.({ type: 'text', text: 'x' })
      }
      handlers.onEvent?.({ type: 'result', text: 'final answer' })
      const end: EndFrame = { type: 'end', turnId: 'tn-live', sessionId: 'cs-live', status: 'done' }
      handlers.onEnd?.(end)
      return {
        meta: { turnId: 'tn-live', sessionId: 'cs-live', replayed: false },
        end,
      }
    })
    seedSessionStore({ selectedAgentId: 'ag-a', agents: [] })
    let updates = 0
    const unsubscribe = useAppStore.subscribe(() => { updates += 1 })
    try {
      await useAppStore.getState().sendMessage('hello')
    } finally {
      unsubscribe()
      streamAgentMessage.mockRestore()
    }
    const assistant = useAppStore.getState().messages.find((message) => message.role === 'assistant')
    expect(assistant?.content).toBe('final answer')
    expect(assistant?.status).toBe('done')
    // One burst of 500 tokens should collapse to a handful of state commits,
    // not one commit per event.
    expect(updates).toBeLessThanOrEqual(5)
  })
})

describe('session history loading', () => {
  it('batches event replay instead of updating the store for every event', async () => {
    const listTurns = vi.spyOn(HubClient.prototype, 'listTurns').mockResolvedValue({
      items: [1, 2].map(seq => ({
        id: `tn-${seq}`, sessionId: 'cs-heavy', seq, promptDigest: `prompt ${seq}`,
        status: 'done', eventsCount: 501, textLen: 2, createdAt: '2026-12-23T00:00:00Z',
      })),
      nextCursor: '',
    } as never)
    const turnEvents = vi.spyOn(HubClient.prototype, 'turnEvents').mockImplementation(async (turnId, handlers = {}) => {
      const events: ChatEvent[] = []
      for (let i = 0; i < 500; i += 1) events.push({ type: 'thinking', text: 'x' })
      events.push({ type: 'result', text: `answer ${turnId}` })
      for (const event of events) handlers.onEvent?.(event)
      const end: EndFrame = { type: 'end', turnId, sessionId: 'cs-heavy', status: 'done' }
      handlers.onEnd?.(end)
      return end
    })
    useAppStore.setState({
      mode: 'local',
      localService: { event: 'ready', mode: 'local', url: 'http://local.test', token: 'token', pid: 1 },
      profiles: [],
      activeProfileId: null,
      agents: [],
      selectedAgentId: 'ag-a',
      sessions: [],
      sessionsByAgent: { 'ag-a': [] },
      activeSessionId: 'cs-heavy',
      messages: [],
      streaming: false,
      activeTurnId: null,
      conversations: {},
      page: 'chat',
    })
    let updates = 0
    const unsubscribe = useAppStore.subscribe(() => { updates += 1 })
    try {
      await useAppStore.getState().openSession('cs-heavy')
      expect(listTurns).toHaveBeenCalledWith('cs-heavy', 5, '')
    } finally {
      unsubscribe()
      listTurns.mockRestore()
      turnEvents.mockRestore()
    }
    const state = useAppStore.getState()
    const assistants = state.messages.filter(message => message.role === 'assistant')
    expect(assistants).toHaveLength(2)
    expect(assistants.every(message => message.status === 'done')).toBe(true)
    expect(assistants[0].content).toContain('answer tn-1')
    expect(assistants[1].content).toContain('answer tn-2')
    expect(updates).toBeLessThan(30)
  })

  it('ignores an older session load that finishes after the user switches sessions', async () => {
    let releaseSlow: (() => void) | undefined
    const listTurns = vi.spyOn(HubClient.prototype, 'listTurns').mockImplementation(async (sessionId) => {
      if (sessionId === 'cs-slow') {
        await new Promise<void>((resolve) => { releaseSlow = resolve })
      }
      return {
        items: [{
          id: sessionId === 'cs-slow' ? 'tn-slow' : 'tn-fast',
          sessionId,
          seq: 1,
          promptDigest: `prompt ${sessionId}`,
          status: 'done',
          eventsCount: 1,
          textLen: 1,
          createdAt: '2026-12-23T00:00:00Z',
        }],
        nextCursor: '',
      } as never
    })
    const turnEvents = vi.spyOn(HubClient.prototype, 'turnEvents').mockImplementation(async (turnId, handlers = {}) => {
      handlers.onEvent?.({ type: 'result', text: `answer ${turnId}` })
      const end: EndFrame = {
        type: 'end',
        turnId,
        sessionId: turnId === 'tn-slow' ? 'cs-slow' : 'cs-fast',
        status: 'done',
      }
      handlers.onEnd?.(end)
      return end
    })
    useAppStore.setState({
      mode: 'local',
      localService: { event: 'ready', mode: 'local', url: 'http://local.test', token: 'token', pid: 1 },
      profiles: [],
      activeProfileId: null,
      agents: [],
      selectedAgentId: 'ag-a',
      sessions: [],
      sessionsByAgent: { 'ag-a': [] },
      activeSessionId: null,
      messages: [],
      streaming: false,
      activeTurnId: null,
      conversations: {},
      page: 'chat',
    })
    try {
      const slow = useAppStore.getState().openSession('cs-slow')
      await useAppStore.getState().openSession('cs-fast')
      releaseSlow?.()
      await slow
    } finally {
      listTurns.mockRestore()
      turnEvents.mockRestore()
    }
    const state = useAppStore.getState()
    expect(state.activeSessionId).toBe('cs-fast')
    const assistant = state.messages.find((message) => message.role === 'assistant')
    expect(assistant?.content).toContain('answer tn-fast')
    expect(state.messages.some((message) => message.content.includes('cs-slow'))).toBe(false)
  })

  it('loads only the newest turn page and fetches older turns on demand', async () => {
    const listTurns = vi.spyOn(HubClient.prototype, 'listTurns')
      .mockResolvedValueOnce({
        items: [historyTurn('tn-5', 5, 'cs-paged'), historyTurn('tn-4', 4, 'cs-paged')],
        nextCursor: 'cursor-3',
      } as never)
      .mockResolvedValueOnce({
        items: [historyTurn('tn-3', 3, 'cs-paged'), historyTurn('tn-2', 2, 'cs-paged')],
        nextCursor: '',
      } as never)
    const turnEvents = vi.spyOn(HubClient.prototype, 'turnEvents').mockImplementation(async (turnId, handlers = {}) => {
      handlers.onEvent?.({ type: 'result', text: `answer ${turnId}` })
      return { type: 'end', turnId, sessionId: 'cs-paged', status: 'done' } as EndFrame
    })
    seedSessionStore()
    try {
      await useAppStore.getState().openSession('cs-paged')
      expect(listTurns).toHaveBeenCalledTimes(1)
      expect(listTurns).toHaveBeenCalledWith('cs-paged', 5, '')
      expect(turnEvents.mock.calls.map(([turnId]) => turnId)).toEqual(['tn-4', 'tn-5'])

      let state = useAppStore.getState()
      let conversation = state.conversations['ag-a']
      expect(conversation.hasOlderMessages).toBe(true)
      expect(conversation.olderTurnsCursor).toBe('cursor-3')
      expect(conversation.loadingOlderMessages).toBe(false)
      expect(state.messages.map((message) => message.content)).toEqual([
        'prompt tn-4', 'answer tn-4',
        'prompt tn-5', 'answer tn-5',
      ])

      await useAppStore.getState().loadOlderMessages()
      expect(listTurns).toHaveBeenCalledTimes(2)
      expect(listTurns).toHaveBeenLastCalledWith('cs-paged', 5, 'cursor-3')
      state = useAppStore.getState()
      conversation = state.conversations['ag-a']
      expect(conversation.hasOlderMessages).toBe(false)
      expect(conversation.olderTurnsCursor).toBeNull()
      expect(conversation.loadingOlderMessages).toBe(false)
      expect(state.messages.map((message) => message.content)).toEqual([
        'prompt tn-2', 'answer tn-2',
        'prompt tn-3', 'answer tn-3',
        'prompt tn-4', 'answer tn-4',
        'prompt tn-5', 'answer tn-5',
      ])
    } finally {
      listTurns.mockRestore()
      turnEvents.mockRestore()
    }
  })

  it('opens a project session by fetching its metadata and keeps it read-only', async () => {
    const projectSession = {
      id: 'ps-proj', agentId: 'ag-a', userId: 'u-1', status: 'active',
      title: '项目开发 · Core', turns: 1, createdAt: '', updatedAt: '',
    }
    const listSessions = vi.spyOn(HubClient.prototype, 'listSessions').mockResolvedValue({ items: [], nextCursor: '' } as never)
    const getSession = vi.spyOn(HubClient.prototype, 'getSession').mockResolvedValue(projectSession as never)
    const listTurns = vi.spyOn(HubClient.prototype, 'listTurns').mockResolvedValue({
      items: [historyTurn('tn-1', 1, 'ps-proj')], nextCursor: '',
    } as never)
    const turnEvents = vi.spyOn(HubClient.prototype, 'turnEvents').mockImplementation(async (turnId, handlers = {}) => {
      handlers.onEvent?.({ type: 'result', text: `answer ${turnId}` })
      return { type: 'end', turnId, sessionId: 'ps-proj', status: 'done' } as EndFrame
    })
    seedSessionStore({ selectedAgentId: null, sessions: [], sessionsByAgent: {} })
    try {
      await useAppStore.getState().openAgentSession('ag-a', 'ps-proj')
      expect(getSession).toHaveBeenCalledWith('ps-proj')
      let state = useAppStore.getState()
      expect(state.page).toBe('chat')
      expect(state.selectedAgentId).toBe('ag-a')
      expect(state.activeSessionId).toBe('ps-proj')
      expect(state.sessions).toContainEqual({ ...projectSession, readOnly: true })
      expect(state.messages.map((message) => message.content)).toEqual(['prompt tn-1', 'answer tn-1'])

      await useAppStore.getState().selectAgent('ag-a', { keepPage: true })
      state = useAppStore.getState()
      expect(state.activeSessionId).toBe('ps-proj')
      expect(state.sessions.some((session) => session.id === 'ps-proj' && session.readOnly)).toBe(true)
      expect(state.sessionsByAgent['ag-a'].some((session) => session.id === 'ps-proj' && session.readOnly)).toBe(true)
    } finally {
      listSessions.mockRestore()
      getSession.mockRestore()
      listTurns.mockRestore()
      turnEvents.mockRestore()
    }
  })

  it('shows the complete stored prompt instead of the truncated digest', async () => {
    const fullPrompt = `[PROJECT_STAGE:rework]\n负责人审查意见：${'修复问题；'.repeat(80)}`
    const listTurns = vi.spyOn(HubClient.prototype, 'listTurns').mockResolvedValue({
      items: [{ ...historyTurn('tn-full', 1, 'cs-full'), promptDigest: fullPrompt.slice(0, 80), prompt: fullPrompt }],
      nextCursor: '',
    } as never)
    const turnEvents = vi.spyOn(HubClient.prototype, 'turnEvents').mockResolvedValue({
      type: 'end', turnId: 'tn-full', sessionId: 'cs-full', status: 'done',
    } as EndFrame)
    seedSessionStore()
    try {
      await useAppStore.getState().openSession('cs-full')
      const userMessage = useAppStore.getState().messages.find((message) => message.role === 'user')
      expect(userMessage?.content).toBe(fullPrompt)
    } finally {
      listTurns.mockRestore()
      turnEvents.mockRestore()
    }
  })

  it('drops an older-page load when the user switches sessions before it finishes', async () => {
    let releaseOlder: (() => void) | undefined
    const listTurns = vi.spyOn(HubClient.prototype, 'listTurns').mockImplementation(async (sessionId, _limit, cursor) => {
      if (sessionId === 'cs-a' && cursor) {
        await new Promise<void>((resolve) => { releaseOlder = resolve })
        return { items: [historyTurn('tn-a0', 0, 'cs-a')], nextCursor: '' } as never
      }
      if (sessionId === 'cs-a') {
        return { items: [historyTurn('tn-a1', 1, 'cs-a')], nextCursor: 'cursor-a0' } as never
      }
      return { items: [historyTurn('tn-b1', 1, 'cs-b')], nextCursor: '' } as never
    })
    const turnEvents = vi.spyOn(HubClient.prototype, 'turnEvents').mockImplementation(async (turnId, handlers = {}) => {
      handlers.onEvent?.({ type: 'result', text: `answer ${turnId}` })
      return { type: 'end', turnId, sessionId: 'cs', status: 'done' } as EndFrame
    })
    seedSessionStore()
    try {
      await useAppStore.getState().openSession('cs-a')
      const older = useAppStore.getState().loadOlderMessages()
      expect(useAppStore.getState().conversations['ag-a'].loadingOlderMessages).toBe(true)
      await useAppStore.getState().openSession('cs-b')
      releaseOlder?.()
      await older
    } finally {
      listTurns.mockRestore()
      turnEvents.mockRestore()
    }
    const state = useAppStore.getState()
    const conversation = state.conversations['ag-a']
    expect(state.activeSessionId).toBe('cs-b')
    expect(conversation.activeSessionId).toBe('cs-b')
    expect(conversation.loadingOlderMessages).toBe(false)
    expect(state.messages.map((message) => message.content)).toEqual([
      'prompt tn-b1', 'answer tn-b1',
    ])
  })
})
