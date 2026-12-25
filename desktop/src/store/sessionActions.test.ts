import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { HubClient } from '../lib/api'
import type { Agent, ChatMessage, LocalSessionInfo, Session } from '../types'
import { useAppStore } from './useAppStore'

const nativeMocks = vi.hoisted(() => ({
  deleteNativeSession: vi.fn(),
  discoverNativeSessions: vi.fn(),
}))

const notificationMocks = vi.hoisted(() => ({
  send: vi.fn(),
}))

vi.mock('../lib/nativeHistory', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../lib/nativeHistory')>()
  return {
    ...actual,
    deleteNativeSession: nativeMocks.deleteNativeSession,
    discoverNativeSessions: nativeMocks.discoverNativeSessions,
  }
})

vi.mock('../lib/notifications', () => ({
  sendSystemNotification: notificationMocks.send,
}))

const agent: Agent = {
  id: 'ag-1',
  name: 'alpha',
  ownerId: 'u-1',
  type: 'codex',
  description: '',
  visibility: 'private',
  conn: { mode: 'ws-connector', native: { model: 'gpt-5' } },
  policy: {},
  status: 'online',
  createdAt: '',
  updatedAt: '',
}

const sessionA: Session = {
  id: 'cs-a',
  agentId: agent.id,
  userId: 'u-1',
  status: 'active',
  title: '会话 A',
  turns: 1,
  createdAt: '',
  updatedAt: '',
}

const sessionB: Session = {
  id: 'cs-b',
  agentId: agent.id,
  userId: 'u-1',
  status: 'active',
  title: '会话 B',
  turns: 2,
  createdAt: '',
  updatedAt: '',
}

const message: ChatMessage = { id: 'm-1', role: 'user', content: 'hello', status: 'done' }
const localService = { event: 'ready' as const, mode: 'local', url: 'http://hub', token: 'token', pid: 1 }

function setStore(partial: Partial<ReturnType<typeof useAppStore.getState>>) {
  useAppStore.setState({
    mode: 'local',
    page: 'chat',
    workspaceRequest: null,
    activeWorkspacePath: null,
    localService,
    runnerService: null,
    agents: [agent],
    selectedAgentId: agent.id,
    sessions: [sessionA, sessionB],
    sessionsByAgent: { [agent.id]: [sessionA, sessionB] },
    nativeSessions: [],
    nativeSessionsByAgent: {},
    conversations: {},
    activeSessionId: sessionA.id,
    messages: [message],
    streaming: false,
    activeTurnId: null,
    notice: null,
    ...partial,
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  nativeMocks.deleteNativeSession.mockReset()
  nativeMocks.discoverNativeSessions.mockReset()
  notificationMocks.send.mockReset()
  setStore({})
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
})

describe('session and agent actions', () => {
  it('removes an inactive session without disturbing the current conversation', async () => {
    const deleteSpy = vi.spyOn(HubClient.prototype, 'deleteSession').mockResolvedValue(undefined)
    setStore({
      activeSessionId: sessionB.id,
      conversations: {
        [agent.id]: { activeSessionId: sessionB.id, messages: [message], streaming: false, activeTurnId: null, olderTurnsCursor: null, hasOlderMessages: false, loadingOlderMessages: false },
      },
    })

    await useAppStore.getState().deleteSession(sessionA.id)

    expect(deleteSpy).toHaveBeenCalledWith(sessionA.id)
    const state = useAppStore.getState()
    expect(state.sessions).toEqual([sessionB])
    expect(state.sessionsByAgent[agent.id]).toEqual([sessionB])
    expect(state.activeSessionId).toBe(sessionB.id)
    expect(state.messages).toEqual([message])
  })

  it('clears the current conversation when deleting its active session', async () => {
    vi.spyOn(HubClient.prototype, 'deleteSession').mockResolvedValue(undefined)
    setStore({
      conversations: {
        [agent.id]: { activeSessionId: sessionA.id, messages: [message], streaming: false, activeTurnId: null, olderTurnsCursor: null, hasOlderMessages: false, loadingOlderMessages: false },
      },
    })

    await useAppStore.getState().deleteSession(sessionA.id)

    const state = useAppStore.getState()
    expect(state.sessions).toEqual([sessionB])
    expect(state.activeSessionId).toBeNull()
    expect(state.messages).toEqual([])
    expect(state.conversations[agent.id]).toEqual({ activeSessionId: null, messages: [], streaming: false, activeTurnId: null, olderTurnsCursor: null, hasOlderMessages: false, loadingOlderMessages: false })
  })

  it('refuses to delete a session while its reply is still streaming', async () => {
    const deleteSpy = vi.spyOn(HubClient.prototype, 'deleteSession').mockResolvedValue(undefined)
    setStore({ streaming: true })

    await expect(useAppStore.getState().deleteSession(sessionA.id)).rejects.toThrow('请先停止')
    expect(deleteSpy).not.toHaveBeenCalled()
  })

  it('persists thinking mode in the Agent native configuration', async () => {
    const updated: Agent = {
      ...agent,
      conn: { ...agent.conn, native: { ...agent.conn.native, thinking: 'high' } },
    }
    const updateSpy = vi.spyOn(HubClient.prototype, 'updateAgent').mockResolvedValue(updated)

    await expect(useAppStore.getState().updateAgentThinking(agent.id, 'high')).resolves.toEqual(updated)
    expect(updateSpy).toHaveBeenCalledWith(agent.id, {
      conn: {
        mode: agent.conn.mode,
        endpoint: agent.conn.endpoint,
        native: { model: 'gpt-5', thinking: 'high' },
      },
    })
    expect(useAppStore.getState().agents[0].conn.native?.thinking).toBe('high')
  })

  it('deletes a native session together with its linked Registry history', async () => {
    nativeMocks.deleteNativeSession.mockResolvedValue(undefined)
    nativeMocks.discoverNativeSessions.mockResolvedValue([])
    const deleteSpy = vi.spyOn(HubClient.prototype, 'deleteSession').mockResolvedValue(undefined)
    const nativeSession: LocalSessionInfo = { id: 'native-1', title: '本地会话', deletable: true }
    const linked: Session = {
      ...sessionA,
      id: 'cs-native',
      nativeHistory: true,
      nativeSessionId: nativeSession.id,
      title: nativeSession.title || '本地会话',
    }
    setStore({
      sessions: [linked],
      sessionsByAgent: { [agent.id]: [linked] },
      nativeSessions: [nativeSession],
      nativeSessionsByAgent: { [agent.id]: [nativeSession] },
      activeSessionId: linked.id,
      conversations: {
        [agent.id]: { activeSessionId: linked.id, messages: [message], streaming: false, activeTurnId: null, olderTurnsCursor: null, hasOlderMessages: false, loadingOlderMessages: false },
      },
    })

    await useAppStore.getState().deleteNativeSession(nativeSession)

    expect(nativeMocks.deleteNativeSession).toHaveBeenCalledWith(agent, nativeSession.id)
    expect(deleteSpy).toHaveBeenCalledWith(linked.id)
    const state = useAppStore.getState()
    expect(state.nativeSessions).toEqual([])
    expect(state.nativeSessionsByAgent[agent.id]).toEqual([])
    expect(state.sessions).toEqual([])
    expect(state.activeSessionId).toBeNull()
    expect(state.messages).toEqual([])
  })

  it('switches agents without waiting for native session discovery and coalesces refreshes', async () => {
    const target: Agent = { ...agent, id: 'ag-native-select', name: 'beta' }
    let resolveNative: (sessions: LocalSessionInfo[]) => void = () => undefined
    nativeMocks.discoverNativeSessions.mockImplementation(() => new Promise((resolve) => {
      resolveNative = resolve
    }))
    vi.spyOn(HubClient.prototype, 'listSessions').mockResolvedValue({ items: [] })
    setStore({
      agents: [agent, target],
      selectedAgentId: agent.id,
      sessions: [],
      sessionsByAgent: {},
      nativeSessions: [],
      nativeSessionsByAgent: {},
      activeSessionId: null,
      messages: [],
      conversations: {},
    })

    await useAppStore.getState().selectAgent(target.id, { keepPage: true })
    expect(useAppStore.getState().selectedAgentId).toBe(target.id)
    expect(useAppStore.getState().nativeSessionsLoading).toBe(true)
    expect(nativeMocks.discoverNativeSessions).toHaveBeenCalledTimes(1)

    await useAppStore.getState().selectAgent(target.id, { keepPage: true })
    expect(nativeMocks.discoverNativeSessions).toHaveBeenCalledTimes(1)

    const nativeSession: LocalSessionInfo = { id: 'native-1', title: '本地会话' }
    resolveNative([nativeSession])
    for (let i = 0; i < 4; i++) await Promise.resolve()

    const state = useAppStore.getState()
    expect(state.nativeSessionsLoading).toBe(false)
    expect(state.nativeSessions).toEqual([nativeSession])
    expect(state.nativeSessionsByAgent[target.id]).toEqual([nativeSession])

    await useAppStore.getState().selectAgent(target.id, { keepPage: true })
    expect(nativeMocks.discoverNativeSessions).toHaveBeenCalledTimes(1)
  })

  it('sends system notifications for background approval and completion', async () => {
    nativeMocks.discoverNativeSessions.mockResolvedValue([])
    vi.spyOn(HubClient.prototype, 'listSessions').mockResolvedValue({
      items: [{
        ...sessionA,
        id: 'cs-new',
        title: '修复登录问题',
        turns: 1,
      }],
    })
    vi.spyOn(HubClient.prototype, 'streamAgentMessage').mockImplementation(async (_agentId, _prompt, _sessionId, handlers) => {
      handlers.onMeta?.({ turnId: 'tn-1', sessionId: 'cs-new', replayed: false })
      handlers.onEvent?.({
        type: 'approval_request',
        text: 'run command',
        sessionId: 'cs-new',
        toolName: 'bash',
        approval: { id: 'ap-1', title: '运行命令' },
      })
      return {
        meta: { turnId: 'tn-1', sessionId: 'cs-new', replayed: false },
        end: { type: 'end', turnId: 'tn-1', sessionId: 'cs-new', status: 'done' },
      }
    })
    setStore({ page: 'agents', activeSessionId: null, conversations: {} })

    await useAppStore.getState().sendMessage('hello')

    expect(notificationMocks.send).toHaveBeenNthCalledWith(1, 'alpha · 需要审批', 'hello · 请求执行：运行命令', 'approval')
    expect(notificationMocks.send).toHaveBeenNthCalledWith(2, 'alpha · 回复完成', '修复登录问题', 'success')
  })

  it('does not send a notification while the matching conversation is visible', async () => {
    nativeMocks.discoverNativeSessions.mockResolvedValue([])
    vi.spyOn(HubClient.prototype, 'listSessions').mockResolvedValue({ items: [] })
    vi.spyOn(HubClient.prototype, 'streamAgentMessage').mockImplementation(async (_agentId, _prompt, _sessionId, handlers) => {
      handlers.onMeta?.({ turnId: 'tn-1', sessionId: 'cs-new', replayed: false })
      return {
        meta: { turnId: 'tn-1', sessionId: 'cs-new', replayed: false },
        end: { type: 'end', turnId: 'tn-1', sessionId: 'cs-new', status: 'done' },
      }
    })
    setStore({ page: 'chat', activeSessionId: null, conversations: {} })

    await useAppStore.getState().sendMessage('hello')

    expect(notificationMocks.send).not.toHaveBeenCalled()
  })
})
