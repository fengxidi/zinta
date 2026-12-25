import { create } from 'zustand'
import type {
  Agent,
  ApiKey,
  ApprovalDecision,
  ApprovalEntry,
  ChatAttachment,
  ChatMessage,
  LocalSessionInfo,
  Profile,
  QuickAgentInput,
  ReadyInfo,
  Session,
  Turn,
} from '../types'
import { HubClient, type UpdateAgentInput } from '../lib/api'
import { buildNativeConfig, validateQuickAgent } from '../lib/agentPresets'
import { applyChatEvent, applyChatEvents } from '../lib/chatEvents'
import { finishTiming } from '../lib/chatTiming'
import { deleteNativeSession as deleteNativeHistorySession, discoverNativeSessions, loadNativeHistory, newestLocalSessions } from '../lib/nativeHistory'
import { sendSystemNotification } from '../lib/notifications'
import { applyLocaleToDocument, initialLocale, LOCALE_STORAGE_KEY, normalizeLocale, type Locale } from '../lib/i18n'
import {
  applyThemeToDocument,
  customThemeKey,
  initialTheme,
  loadCustomThemes,
  normalizeCustomThemeColors,
  normalizeCustomThemeName,
  normalizeTheme,
  saveCustomThemes,
  THEME_STORAGE_KEY,
  type CustomThemeInput,
  type CustomThemePreset,
  type Theme,
} from '../lib/themes'
import {
  isDesktopRuntime,
  loadProfiles,
  runnerControl,
  saveProfiles,
  serviceStatus,
  startLocalService,
  startRemoteRunner,
  stopService,
} from '../lib/tauri'

type Mode = 'local' | 'remote'
export type HistoryStorage = 'sqlite' | 'memory'
type PageName = 'groups' | 'projects' | 'chat' | 'compare' | 'workspace' | 'agents' | 'settings'
export type SettingsTab = 'general' | 'service' | 'remote' | 'keys' | 'logs'
type ServiceState = 'idle' | 'starting' | 'ready' | 'error'

interface AgentConversationState {
  activeSessionId: string | null
  messages: ChatMessage[]
  streaming: boolean
  activeTurnId: string | null
  olderTurnsCursor: string | null
  hasOlderMessages: boolean
  loadingOlderMessages: boolean
}

interface Notice {
  kind: 'info' | 'success' | 'error'
  text: string
}

interface AppState {
  booted: boolean
  mode: Mode
  serviceState: ServiceState
  error: string | null
  notice: Notice | null
  locale: Locale
  theme: Theme
  customThemes: CustomThemePreset[]
  page: PageName
  workspaceRequest: { path: string; worktreePath?: string; token: number } | null
  activeWorkspacePath: string | null
  settingsTab: SettingsTab
  profiles: Profile[]
  activeProfileId: string | null
  currentUser: { id: string; name: string } | null
  localService: ReadyInfo | null
  runnerService: ReadyInfo | null
  runnerSignature: string | null
  agents: Agent[]
  selectedAgentId: string | null
  sessions: Session[]
  sessionsByAgent: Record<string, Session[]>
  nativeSessions: LocalSessionInfo[]
  nativeSessionsByAgent: Record<string, LocalSessionInfo[]>
  nativeSessionsLoading: boolean
  conversations: Record<string, AgentConversationState>
  activeSessionId: string | null
  messages: ChatMessage[]
  streaming: boolean
  activeTurnId: string | null
  keys: ApiKey[]
  logs: string[]
  historyStorage: HistoryStorage

  boot: () => Promise<void>
  activateLocal: () => Promise<void>
  connectRemote: (input: { name: string; hubUrl: string; token: string }) => Promise<void>
  activateRemote: (profile: Profile) => Promise<void>
  removeProfile: (id: string) => Promise<void>
  setPage: (page: PageName) => void
  openWorkspace: (path: string, worktreePath?: string) => void
  setActiveWorkspacePath: (path: string | null) => void
  setSettingsTab: (tab: SettingsTab) => void
  setLocale: (locale: Locale) => void
  setTheme: (theme: Theme) => void
  createCustomTheme: (input: CustomThemeInput) => Theme
  updateCustomTheme: (id: string, input: CustomThemeInput) => Theme
  deleteCustomTheme: (id: string) => void
  setHistoryStorage: (storage: HistoryStorage) => Promise<void>
  refreshAgents: () => Promise<void>
  selectAgent: (id: string, options?: { keepPage?: boolean }) => Promise<void>
  newSession: () => void
  openSession: (id: string) => Promise<void>
  loadOlderMessages: () => Promise<void>
  openAgentSession: (agentId: string, sessionId: string) => Promise<void>
  openNativeSession: (session: LocalSessionInfo) => Promise<void>
  deleteSession: (id: string) => Promise<void>
  deleteNativeSession: (session: LocalSessionInfo) => Promise<void>
  sendMessage: (prompt: string, attachments?: ChatAttachment[]) => Promise<void>
  cancelTurn: () => Promise<void>
  decideApproval: (turnId: string, approvalId: string, decision: ApprovalDecision, scope?: 'once' | 'session') => Promise<void>
  quickStart: (input: QuickAgentInput, options?: { keepPage?: boolean }) => Promise<Agent>
  updateAgent: (id: string, input: UpdateAgentInput) => Promise<Agent>
  updateAgentModel: (id: string, model: string) => Promise<Agent>
  updateAgentThinking: (id: string, thinking: string) => Promise<Agent>
  checkAgent: (id: string) => Promise<void>
  deleteAgent: (id: string) => Promise<void>
  refreshKeys: () => Promise<void>
  createKey: (name: string, scope: 'user' | 'runner') => Promise<string>
  deleteKey: (id: string) => Promise<void>
  appendServiceLog: (line: string) => void
  handleServiceExit: () => void
  clearNotice: () => void
}

const MODE_KEY = 'zinta.desktop.mode'
const PROFILE_KEY = 'zinta.desktop.profile'
const HISTORY_STORAGE_KEY = 'zinta.desktop.historyStorage'
const HISTORY_REPLAY_FLUSH_MS = 100
const HISTORY_REPLAY_CONCURRENCY = 4
const STREAM_EVENT_FLUSH_MS = 50
// Talks are paged newest-first. Five turns give ten messages per page, matching
// the chat view's initial "last few messages" window.
const HISTORY_TURN_PAGE_SIZE = 5
const TERMINAL_TURN_STATUSES = new Set(['done', 'error', 'canceled', 'timeout'])
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

interface HistoryTurnTarget {
  turnId: string
  messageId: string
  terminal: boolean
}

interface HistoryTurnPlan {
  messages: ChatMessage[]
  targets: HistoryTurnTarget[]
  runningTurn: Turn | null
}

function isTerminalTurnStatus(status: string): boolean {
  return TERMINAL_TURN_STATUSES.has(status)
}

function buildHistoryTurnPlan(turns: Turn[]): HistoryTurnPlan {
  const ordered = [...turns].reverse().sort((a, b) => a.seq - b.seq)
  const messages: ChatMessage[] = []
  const targets: HistoryTurnTarget[] = []
  for (const turn of ordered) {
    messages.push({
      id: newId('u'),
      role: 'user',
      content: turn.prompt || turn.promptDigest || '(prompt unavailable)',
      status: 'done',
    })
    const messageId = newId('a')
    const terminal = isTerminalTurnStatus(turn.status)
    messages.push({
      id: messageId,
      role: 'assistant',
      content: '',
      status: terminal ? statusFromTurn(turn.status) : 'streaming',
      statusText: '加载执行记录中…',
      turnId: turn.id,
      startedAt: turn.startedAt || turn.createdAt,
      ...(terminal && turn.finishedAt ? { finishedAt: turn.finishedAt } : {}),
    })
    targets.push({ turnId: turn.id, messageId, terminal })
  }
  const runningTurn = ordered.find((turn) => !isTerminalTurnStatus(turn.status)) ?? null
  return { messages, targets, runningTurn }
}

async function runHistoryWorkers(
  targets: HistoryTurnTarget[],
  worker: (target: HistoryTurnTarget) => Promise<void>,
  shouldContinue: () => boolean = () => true,
): Promise<void> {
  const queue = [...targets]
  const workers = Math.min(HISTORY_REPLAY_CONCURRENCY, queue.length)
  await Promise.all(Array.from({ length: workers }, async () => {
    while (queue.length > 0 && shouldContinue()) {
      const target = queue.shift()
      if (!target) return
      await worker(target)
    }
  }))
}

async function replayHistoryTurn(
  client: HubClient,
  target: HistoryTurnTarget,
  initial: ChatMessage,
  signal: AbortSignal,
  onProgress?: (message: ChatMessage) => void,
): Promise<ChatMessage> {
  let local: ChatMessage = { ...initial }
  const pending: Array<Parameters<typeof applyChatEvent>[1]> = []
  const flush = () => {
    if (pending.length === 0) return
    local = applyChatEvents(local, pending.splice(0, pending.length))
    onProgress?.(local)
  }
  try {
    const end = await client.turnEvents(target.turnId, {
      onEvent: (event) => {
        if (signal.aborted) return
        pending.push(event)
        if (pending.length >= 100) flush()
      },
    }, signal)
    flush()
    if (signal.aborted) return local
    local = finishTiming({
      ...local,
      status: end ? statusFromEnd(end.status) : 'done',
      statusText: undefined,
    }, local.finishedAt || new Date().toISOString())
    return local
  } catch (error) {
    if (signal.aborted) return local
    return {
      ...local,
      status: 'error',
      statusText: undefined,
      content: `${local.content}\n\n${errText(error)}`.trim(),
    }
  }
}

function initialHistoryStorage(): HistoryStorage {
  if (typeof localStorage === 'undefined') return 'sqlite'
  return localStorage.getItem(HISTORY_STORAGE_KEY) === 'memory' ? 'memory' : 'sqlite'
}

function errText(error: unknown): string {
  if (error instanceof Error) return error.message
  return String(error)
}

function clientFor(state: Pick<AppState, 'mode' | 'localService' | 'profiles' | 'activeProfileId'>): HubClient | null {
  if (state.mode === 'local') {
    if (!state.localService?.url || !state.localService.token) return null
    return new HubClient(state.localService.url, state.localService.token)
  }
  const profile = state.profiles.find((item) => item.id === state.activeProfileId)
  if (!profile) return null
  return new HubClient(profile.hubUrl, profile.token)
}

function newId(prefix: string): string {
  const random = typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(36).slice(2)}`
  return `${prefix}-${random}`
}

function isViewingConversation(
  state: Pick<AppState, 'page' | 'selectedAgentId' | 'activeSessionId' | 'activeWorkspacePath' | 'agents'>,
  agentId: string,
  sessionId?: string,
): boolean {
  if (typeof document !== 'undefined' && (document.visibilityState === 'hidden' || !document.hasFocus())) return false
  if (state.selectedAgentId !== agentId) return false
  if (state.page === 'workspace') {
    const workdir = String(state.agents.find((agent) => agent.id === agentId)?.conn.native?.workdir ?? '')
    if (!workdir || state.activeWorkspacePath !== workdir) return false
  } else if (state.page !== 'chat') {
    return false
  }
  return !sessionId || state.activeSessionId === sessionId
}

function notificationTitleFor(
  state: Pick<AppState, 'sessionsByAgent' | 'sessions'>,
  agentId: string,
  sessionId: string | undefined,
  fallback: string,
): string {
  const session = sessionId
    ? (state.sessionsByAgent[agentId] ?? []).find((item) => item.id === sessionId)
      ?? state.sessions.find((item) => item.id === sessionId)
    : undefined
  const title = session?.title?.trim()
  if (title) return title
  const compact = fallback.replace(/\s+/g, ' ').trim()
  if (!compact) return '当前会话'
  return compact.length > 48 ? `${compact.slice(0, 47)}…` : compact
}

let noticeTimer: ReturnType<typeof setTimeout> | null = null

export const useAppStore = create<AppState>((set, get) => {
  let sessionLoadAbort: AbortController | null = null
  let olderLoadAbort: AbortController | null = null
  let sessionLoadGeneration = 0

  const cancelSessionLoad = () => {
    sessionLoadAbort?.abort()
    sessionLoadAbort = null
    olderLoadAbort?.abort()
    olderLoadAbort = null
    sessionLoadGeneration += 1
  }

  const notify = (kind: Notice['kind'], text: string) => {
    set({ notice: { kind, text } })
    if (noticeTimer) clearTimeout(noticeTimer)
    noticeTimer = setTimeout(() => set({ notice: null }), 5000)
  }

  const requireClient = (): HubClient => {
    const client = clientFor(get())
    if (!client) throw new Error('当前没有已连接的 Hub。')
    return client
  }

  const refreshSessions = async (agentId: string): Promise<void> => {
    const client = clientFor(get())
    if (!client) return
    const page = await client.listSessions(agentId, 50)
    set((state) => {
      const activeSessionId = state.selectedAgentId === agentId
        ? state.activeSessionId
        : conversationFor(state, agentId).activeSessionId
      const existing = state.sessionsByAgent[agentId] ?? []
      const activeScoped = existing.find((session) => session.id === activeSessionId && session.readOnly)
      const items = activeScoped && !page.items.some((session) => session.id === activeScoped.id)
        ? [activeScoped, ...page.items]
        : page.items
      return {
        sessionsByAgent: { ...state.sessionsByAgent, [agentId]: items },
        ...(state.selectedAgentId === agentId ? { sessions: items } : {}),
      }
    })
  }

  const nativeRefreshInFlight = new Map<string, Promise<void>>()
  const nativeRefreshAt = new Map<string, number>()
  const nativeRefreshVersion = new Map<string, number>()
  const NATIVE_SESSION_REFRESH_TTL_MS = 10_000

  const resetNativeRefreshState = () => {
    for (const id of new Set([...nativeRefreshVersion.keys(), ...nativeRefreshInFlight.keys()])) {
      nativeRefreshVersion.set(id, (nativeRefreshVersion.get(id) ?? 0) + 1)
    }
    nativeRefreshInFlight.clear()
    nativeRefreshAt.clear()
  }

  const invalidateNativeSessions = (agentId: string) => {
    nativeRefreshVersion.set(agentId, (nativeRefreshVersion.get(agentId) ?? 0) + 1)
    nativeRefreshInFlight.delete(agentId)
    nativeRefreshAt.delete(agentId)
  }

  const refreshNativeSessions = async (
    agentId: string,
    options: { force?: boolean } = {},
  ): Promise<void> => {
    if (get().mode !== 'local') return
    const agent = get().agents.find((item) => item.id === agentId)
    if (!agent) return
    const inFlight = nativeRefreshInFlight.get(agentId)
    if (inFlight && !options.force) {
      if (get().selectedAgentId === agentId) set({ nativeSessionsLoading: true })
      return inFlight
    }
    const refreshedAt = nativeRefreshAt.get(agentId) ?? 0
    if (!options.force && Date.now() - refreshedAt < NATIVE_SESSION_REFRESH_TTL_MS) {
      if (get().selectedAgentId === agentId) set({ nativeSessionsLoading: false })
      return
    }
    if (options.force) invalidateNativeSessions(agentId)
    const version = (nativeRefreshVersion.get(agentId) ?? 0) + 1
    nativeRefreshVersion.set(agentId, version)
    if (get().selectedAgentId === agentId) set({ nativeSessionsLoading: true })
    const task = (async () => {
      try {
        const sessions = newestLocalSessions(await discoverNativeSessions(agent))
        if (nativeRefreshVersion.get(agentId) !== version) return
        nativeRefreshAt.set(agentId, Date.now())
        set((state) => ({
          nativeSessionsByAgent: { ...state.nativeSessionsByAgent, [agentId]: sessions },
          ...(state.selectedAgentId === agentId ? { nativeSessions: sessions } : {}),
        }))
      } catch {
        // Native history discovery is optional and must not block opening a chat.
        // Keep any cached list so a transient scan failure does not blank the rail.
      } finally {
        if (nativeRefreshVersion.get(agentId) === version) {
          nativeRefreshInFlight.delete(agentId)
          if (get().selectedAgentId === agentId) set({ nativeSessionsLoading: false })
        }
      }
    })()
    nativeRefreshInFlight.set(agentId, task)
    return task
  }

  const applyTheme = (theme: Theme, customThemes = get().customThemes): Theme => {
    const nextTheme = normalizeTheme(theme, customThemes)
    applyThemeToDocument(nextTheme, customThemes)
    try {
      window.localStorage.setItem(THEME_STORAGE_KEY, nextTheme)
    } catch {
      // Keep the in-memory selection even if theme persistence is unavailable.
    }
    set({ theme: nextTheme })
    return nextTheme
  }

  const updateAgentNativeValue = async (
    id: string,
    key: string,
    value: string,
    label: string,
  ): Promise<Agent> => {
    const agent = get().agents.find((item) => item.id === id)
    if (!agent) throw new Error(`找不到要更新${label}的 Agent。`)
    const native = { ...agent.conn.native }
    if (value.trim()) native[key] = value.trim()
    else delete native[key]
    const updated = await requireClient().updateAgent(id, {
      conn: {
        mode: agent.conn.mode,
        endpoint: agent.conn.endpoint,
        native,
      },
    })
    set((state) => ({
      agents: state.agents.map((item) => item.id === id ? updated : item),
    }))
    notify('success', `${label}已更新。`)
    if (get().runnerService) {
      void runnerControl({ op: 'reconcile' }).then((reconciled) => {
        if (reconciled.ok === false) {
          notify('info', `${label}已保存；Runner 暂未刷新，重新连接后生效。`)
          return
        }
        void get().refreshAgents().catch(() => undefined)
      }).catch(() => {
        notify('info', `${label}已保存；Runner 暂未刷新，重新连接后生效。`)
      })
    } else {
      notify('info', `${label}已保存；对应 Runner 重新连接后生效。`)
    }
    return updated
  }

  const initialCustomThemes = loadCustomThemes()

  return {
    booted: false,
    mode: 'local',
    serviceState: 'idle',
    error: null,
    notice: null,
    locale: initialLocale(),
    theme: initialTheme(initialCustomThemes),
    customThemes: initialCustomThemes,
    page: 'chat',
    workspaceRequest: null,
    activeWorkspacePath: null,
    settingsTab: 'general',
    profiles: [],
    activeProfileId: null,
    currentUser: null,
    localService: null,
    runnerService: null,
    runnerSignature: null,
    agents: [],
    selectedAgentId: null,
    sessions: [],
    sessionsByAgent: {},
    nativeSessions: [],
    nativeSessionsByAgent: {},
    nativeSessionsLoading: false,
    conversations: {},
    activeSessionId: null,
    messages: [],
    streaming: false,
    activeTurnId: null,
    keys: [],
    logs: [],
    historyStorage: initialHistoryStorage(),

    boot: async () => {
      // Show the shell immediately while connection settings and the Sidecar are prepared.
      // Startup waits happen in background Tauri tasks, so this state can paint without blocking.
      set({ booted: true, serviceState: 'starting', error: null })
      if (!isDesktopRuntime()) {
        set({
          booted: true,
          serviceState: 'error',
          error: '当前页面未运行在 Tauri 中。请使用 npm run tauri dev 启动桌面端。',
        })
        return
      }
      try {
        const profiles = await loadProfiles()
        const savedMode = (localStorage.getItem(MODE_KEY) as Mode | null) ?? 'local'
        const savedProfile = localStorage.getItem(PROFILE_KEY)
        set({ profiles })
        if (savedMode === 'remote') {
          const profile = profiles.find((item) => item.id === savedProfile) ?? profiles[0]
          if (profile) {
            await get().activateRemote(profile)
            return
          }
        }
        await get().activateLocal()
      } catch (error) {
        set({ booted: true, serviceState: 'error', error: errText(error) })
      }
    },

    activateLocal: async () => {
      resetNativeRefreshState()
      set({ mode: 'local', serviceState: 'starting', error: null, activeProfileId: null, currentUser: null })
      localStorage.setItem(MODE_KEY, 'local')
      try {
        const storage = get().historyStorage
        let ready = await serviceStatus()
        const activeStorage = ready?.historyStorage === 'memory' ? 'memory' : 'sqlite'
        if (ready && ready.mode === 'local' && activeStorage !== storage) {
          await stopService().catch(() => undefined)
          ready = null
        }
        if (!ready || ready.mode !== 'local') ready = await startLocalService(storage)
        if (!ready.url || !ready.token) throw new Error('本地服务没有返回连接凭证')
        const client = new HubClient(ready.url, ready.token)
        const me = await client.me()
        set({
          currentUser: me,
          localService: ready,
          runnerService: ready,
          runnerSignature: 'local',
          serviceState: 'ready',
          page: 'chat',
          workspaceRequest: null,
          activeWorkspacePath: null,
          agents: [],
          selectedAgentId: null,
          sessions: [],
          sessionsByAgent: {},
          nativeSessions: [],
          nativeSessionsByAgent: {},
          nativeSessionsLoading: false,
          conversations: {},
          activeSessionId: null,
          messages: [],
          streaming: false,
          activeTurnId: null,
          keys: [],
        })
        await Promise.all([get().refreshAgents(), get().refreshKeys()])
      } catch (error) {
        set({ serviceState: 'error', error: errText(error), localService: null, runnerService: null })
        throw error
      }
    },

    connectRemote: async ({ name, hubUrl, token }) => {
      const client = new HubClient(hubUrl, token)
      await client.verify()
      const profile: Profile = {
        id: newId('profile'),
        name: name.trim() || new URL(client.baseUrl).host,
        hubUrl: client.baseUrl,
        token: token.trim(),
      }
      const profiles = [...get().profiles, profile]
      await saveProfiles(profiles)
      set({ profiles })
      await get().activateRemote(profile)
    },

    activateRemote: async (profile) => {
      resetNativeRefreshState()
      set({
        mode: 'remote',
        activeProfileId: profile.id,
        currentUser: null,
        serviceState: 'starting',
        error: null,
        localService: null,
        runnerService: null,
        runnerSignature: null,
      })
      try {
        await stopService().catch(() => undefined)
        const client = new HubClient(profile.hubUrl, profile.token)
        const me = await client.me()
        localStorage.setItem(MODE_KEY, 'remote')
        localStorage.setItem(PROFILE_KEY, profile.id)
        set({
          currentUser: me,
          serviceState: 'ready',
          workspaceRequest: null,
          activeWorkspacePath: null,
          agents: [],
          selectedAgentId: null,
          sessions: [],
          sessionsByAgent: {},
          nativeSessions: [],
          nativeSessionsByAgent: {},
          nativeSessionsLoading: false,
          conversations: {},
          activeSessionId: null,
          messages: [],
          streaming: false,
          activeTurnId: null,
          keys: [],
        })
        await Promise.all([get().refreshAgents(), get().refreshKeys()])
      } catch (error) {
        set({ serviceState: 'error', error: errText(error) })
        throw error
      }
    },

    removeProfile: async (id) => {
      const profiles = get().profiles.filter((item) => item.id !== id)
      await saveProfiles(profiles)
      set({ profiles })
      if (get().activeProfileId === id) {
        set({ activeProfileId: null, serviceState: 'idle' })
        await get().activateLocal()
      }
    },

    setPage: (page) => set({ page }),
    openWorkspace: (path, worktreePath) => set({
      page: 'workspace',
      workspaceRequest: { path, ...(worktreePath ? { worktreePath } : {}), token: Date.now() },
    }),
    setActiveWorkspacePath: (activeWorkspacePath) => set({ activeWorkspacePath }),
    setSettingsTab: (settingsTab) => set({ settingsTab }),
    setLocale: (locale) => {
      const next = normalizeLocale(locale)
      if (typeof window !== 'undefined') {
        try {
          window.localStorage.setItem(LOCALE_STORAGE_KEY, next)
        } catch {
          // Ignore storage write failures.
        }
      }
      applyLocaleToDocument(next)
      set({ locale: next })
    },
    setTheme: (theme) => {
      applyTheme(theme)
    },

    createCustomTheme: (input) => {
      const name = normalizeCustomThemeName(input.name)
      if (!name) throw new Error('请输入配色名称。')
      if (get().customThemes.some((item) => item.name.toLocaleLowerCase() === name.toLocaleLowerCase())) {
        throw new Error('已有同名配色，请换一个名称。')
      }
      const colors = normalizeCustomThemeColors(input.colors)
      if (!colors) throw new Error('颜色值无效，请填写完整的 #RRGGBB。')
      const now = new Date().toISOString()
      const preset: CustomThemePreset = { id: newId('ct'), name, colors, createdAt: now, updatedAt: now }
      const customThemes = [...get().customThemes, preset]
      saveCustomThemes(customThemes)
      set({ customThemes })
      return applyTheme(customThemeKey(preset.id), customThemes)
    },

    updateCustomTheme: (id, input) => {
      const current = get().customThemes.find((item) => item.id === id)
      if (!current) throw new Error('找不到要编辑的配色。')
      const name = normalizeCustomThemeName(input.name)
      if (!name) throw new Error('请输入配色名称。')
      if (get().customThemes.some((item) => item.id !== id && item.name.toLocaleLowerCase() === name.toLocaleLowerCase())) {
        throw new Error('已有同名配色，请换一个名称。')
      }
      const colors = normalizeCustomThemeColors(input.colors)
      if (!colors) throw new Error('颜色值无效，请填写完整的 #RRGGBB。')
      const preset: CustomThemePreset = { ...current, name, colors, updatedAt: new Date().toISOString() }
      const customThemes = get().customThemes.map((item) => (item.id === id ? preset : item))
      saveCustomThemes(customThemes)
      set({ customThemes })
      return applyTheme(customThemeKey(id), customThemes)
    },

    deleteCustomTheme: (id) => {
      if (!get().customThemes.some((item) => item.id === id)) return
      const customThemes = get().customThemes.filter((item) => item.id !== id)
      saveCustomThemes(customThemes)
      set({ customThemes })
      if (get().theme === customThemeKey(id)) applyTheme('graphite', customThemes)
    },

    setHistoryStorage: async (historyStorage) => {
      localStorage.setItem(HISTORY_STORAGE_KEY, historyStorage)
      set({ historyStorage })
      if (get().mode !== 'local') {
        notify('info', '已保存；切回本地模式后生效。')
        return
      }
      set({ serviceState: 'starting' })
      await stopService().catch(() => undefined)
      set({ localService: null, runnerService: null, serviceState: 'idle' })
      await get().activateLocal()
      notify('success', historyStorage === 'sqlite'
        ? '本地对话已切换为 SQLite 持久化。'
        : '本地对话已切换为仅内存保存；重启后请从 Agent 原生历史恢复。')
    },

    refreshAgents: async () => {
      const client = clientFor(get())
      if (!client) return
      const page = await client.listAgents({ limit: 200 })
      const selected = get().selectedAgentId
      const nextSelected = selected && page.items.some((agent) => agent.id === selected) ? selected : null
      set((state) => ({
        agents: page.items,
        selectedAgentId: nextSelected,
        ...(nextSelected ? {} : {
          sessions: [],
          nativeSessions: [],
          nativeSessionsLoading: false,
          activeSessionId: null,
          messages: [],
          streaming: false,
          activeTurnId: null,
        }),
      }))
    },

    selectAgent: async (id, options) => {
      cancelSessionLoad()
      const state = get()
      const conversations = { ...state.conversations }
      if (state.selectedAgentId) {
        conversations[state.selectedAgentId] = currentConversation(state)
      }
      const next = conversations[id] ?? emptyConversation()
      set({
        selectedAgentId: id,
        conversations,
        sessions: state.sessionsByAgent[id] ?? [],
        nativeSessions: state.nativeSessionsByAgent[id] ?? [],
        nativeSessionsLoading: false,
        activeSessionId: next.activeSessionId,
        messages: next.messages,
        streaming: next.streaming,
        activeTurnId: next.activeTurnId,
        ...(options?.keepPage ? {} : { page: 'chat' }),
      })
      try {
        await refreshSessions(id)
      } catch (error) {
        notify('error', errText(error))
      }
      void refreshNativeSessions(id)
    },

    newSession: () => {
      const state = get()
      const agentId = state.selectedAgentId
      if (!agentId) return
      if (state.streaming) {
        notify('info', '当前任务仍在运行，请等待完成或先停止。')
        return
      }
      cancelSessionLoad()
      set((current) => withConversation(current, agentId, emptyConversation()))
    },

    openSession: async (id) => {
      const client = requireClient()
      const state = get()
      const agentId = state.selectedAgentId
      if (!agentId) return
      if (state.streaming) {
        notify('info', '当前任务仍在运行，请等待完成或先停止。')
        return
      }
      cancelSessionLoad()
      const loadAbort = new AbortController()
      sessionLoadAbort = loadAbort
      const generation = sessionLoadGeneration
      const isCurrentLoad = () => (
        generation === sessionLoadGeneration
        && !loadAbort.signal.aborted
        && get().selectedAgentId === agentId
      )
      let flushTimer: ReturnType<typeof setTimeout> | null = null
      const pending = new Map<string, ChatMessage>()
      const flushPending = () => {
        if (flushTimer) {
          clearTimeout(flushTimer)
          flushTimer = null
        }
        if (pending.size === 0) return
        if (!isCurrentLoad()) {
          pending.clear()
          return
        }
        const snapshot = new Map(pending)
        pending.clear()
        set((current) => {
          const conversation = conversationFor(current, agentId)
          if (conversation.activeSessionId !== id) return {}
          let changed = false
          const messages = conversation.messages.map((message) => {
            const next = snapshot.get(message.id)
            if (!next) return message
            changed = true
            return next
          })
          if (!changed) return {}
          return withConversation(current, agentId, { ...conversation, messages })
        })
      }
      const queueMessage = (message: ChatMessage) => {
        pending.set(message.id, message)
        if (!flushTimer) flushTimer = setTimeout(flushPending, HISTORY_REPLAY_FLUSH_MS)
      }
      set((current) => withConversation(current, agentId, {
        ...emptyConversation(),
        activeSessionId: id,
      }))
      try {
        const session = state.sessionsByAgent[agentId]?.find((item) => item.id === id)
          ?? state.sessions.find((item) => item.id === id)
        const agent = state.agents.find((item) => item.id === agentId)
        if (session?.nativeHistory && session.nativeSessionId && agent) {
          try {
            const messages = await loadNativeHistory(agent, session.nativeSessionId)
            if (!isCurrentLoad()) return
            set((current) => withConversation(current, agentId, {
              ...emptyConversation(),
              activeSessionId: id,
              messages,
            }))
            return
          } catch (error) {
            if (!isCurrentLoad()) return
            notify('info', `未能回放 Agent 原生历史，已改用本地记录：${errText(error)}`)
          }
        }
        const page = await client.listTurns(id, HISTORY_TURN_PAGE_SIZE, '')
        if (!isCurrentLoad()) return
        const { messages, targets, runningTurn } = buildHistoryTurnPlan(page.items)
        const messageById = new Map(messages.map((message) => [message.id, message]))
        set((current) => withConversation(current, agentId, {
          ...emptyConversation(),
          activeSessionId: id,
          messages,
          streaming: Boolean(runningTurn),
          activeTurnId: runningTurn?.id ?? null,
          olderTurnsCursor: page.nextCursor || null,
          hasOlderMessages: Boolean(page.nextCursor),
        }))

        await runHistoryWorkers(targets, async (target) => {
          if (!isCurrentLoad()) return
          const initial = messageById.get(target.messageId)
          if (!initial) return
          const result = await replayHistoryTurn(
            client,
            target,
            initial,
            loadAbort.signal,
            target.terminal ? undefined : queueMessage,
          )
          if (!isCurrentLoad()) return
          queueMessage(result)
          if (runningTurn?.id === target.turnId) {
            flushPending()
            set((current) => {
              const conversation = conversationFor(current, agentId)
              if (conversation.activeSessionId !== id || conversation.activeTurnId !== target.turnId) return {}
              return withConversation(current, agentId, {
                ...conversation,
                streaming: false,
                activeTurnId: null,
              })
            })
          }
        }, isCurrentLoad)
        if (!isCurrentLoad()) return
        flushPending()
      } catch (error) {
        if (!isCurrentLoad()) return
        notify('error', errText(error))
        throw error
      } finally {
        if (flushTimer) clearTimeout(flushTimer)
        if (sessionLoadAbort === loadAbort) sessionLoadAbort = null
      }
    },

    loadOlderMessages: async () => {
      const state = get()
      const agentId = state.selectedAgentId
      if (!agentId) return
      const conversation = conversationFor(state, agentId)
      const sessionId = conversation.activeSessionId
      const cursor = conversation.olderTurnsCursor
      if (!sessionId || !cursor || !conversation.hasOlderMessages || conversation.loadingOlderMessages) return
      const client = clientFor(state)
      if (!client) return
      const generation = sessionLoadGeneration
      olderLoadAbort?.abort()
      const loadAbort = new AbortController()
      olderLoadAbort = loadAbort
      const isCurrentLoad = () => (
        generation === sessionLoadGeneration
        && !loadAbort.signal.aborted
        && get().selectedAgentId === agentId
        && conversationFor(get(), agentId).activeSessionId === sessionId
      )
      set((current) => {
        const existing = conversationFor(current, agentId)
        if (existing.activeSessionId !== sessionId) return {}
        return withConversation(current, agentId, { ...existing, loadingOlderMessages: true })
      })
      try {
        const page = await client.listTurns(sessionId, HISTORY_TURN_PAGE_SIZE, cursor)
        if (!isCurrentLoad()) return
        const { messages: loadedMessages, targets } = buildHistoryTurnPlan(page.items)
        const messageById = new Map(loadedMessages.map((message) => [message.id, message]))
        const loadedById = new Map(loadedMessages.map((message) => [message.id, message]))
        await runHistoryWorkers(targets, async (target) => {
          if (!isCurrentLoad()) return
          const initial = messageById.get(target.messageId)
          if (!initial) return
          const result = await replayHistoryTurn(client, target, initial, loadAbort.signal)
          if (!isCurrentLoad()) return
          loadedById.set(target.messageId, result)
        }, isCurrentLoad)
        if (!isCurrentLoad()) return
        const loaded = loadedMessages.map((message) => loadedById.get(message.id) ?? message)
        set((current) => {
          const existing = conversationFor(current, agentId)
          if (existing.activeSessionId !== sessionId) return {}
          const existingIds = new Set(existing.messages.map((message) => message.id))
          const older = loaded.filter((message) => !existingIds.has(message.id))
          return withConversation(current, agentId, {
            ...existing,
            messages: [...older, ...existing.messages],
            olderTurnsCursor: page.nextCursor || null,
            hasOlderMessages: Boolean(page.nextCursor),
            loadingOlderMessages: false,
          })
        })
      } catch (error) {
        if (!isCurrentLoad()) return
        set((current) => {
          const existing = conversationFor(current, agentId)
          if (existing.activeSessionId !== sessionId) return {}
          return withConversation(current, agentId, { ...existing, loadingOlderMessages: false })
        })
        notify('error', `加载更早消息失败：${errText(error)}`)
      } finally {
        if (olderLoadAbort === loadAbort) olderLoadAbort = null
      }
    },

    openAgentSession: async (agentId, sessionId) => {
      cancelSessionLoad()
      const state = get()
      const conversations = { ...state.conversations }
      if (state.selectedAgentId) {
        conversations[state.selectedAgentId] = currentConversation(state)
      }
      set({
        selectedAgentId: agentId,
        conversations,
        sessions: state.sessionsByAgent[agentId] ?? [],
        nativeSessions: state.nativeSessionsByAgent[agentId] ?? [],
        activeSessionId: null,
        messages: [],
        streaming: false,
        activeTurnId: null,
        page: 'chat',
      })
      const current = get()
      const client = clientFor(current)
      const needsMetadata = Boolean(client && !(current.sessionsByAgent[agentId] ?? []).some((session) => session.id === sessionId))
      const [, fetchedSession] = await Promise.all([
        refreshSessions(agentId).catch(() => undefined),
        needsMetadata && client ? client.getSession(sessionId).catch(() => null) : Promise.resolve(null),
      ])
      if (fetchedSession) {
        const scoped = { ...fetchedSession, readOnly: true }
        set((latest) => {
          const existing = latest.sessionsByAgent[agentId] ?? []
          if (existing.some((item) => item.id === sessionId)) return {}
          const items = [scoped, ...existing]
          return {
            sessionsByAgent: { ...latest.sessionsByAgent, [agentId]: items },
            ...(latest.selectedAgentId === agentId ? { sessions: items } : {}),
          }
        })
      }
      if (get().selectedAgentId !== agentId) return
      await get().openSession(sessionId)
    },

    openNativeSession: async (nativeSession) => {
      const state = get()
      const agentId = state.selectedAgentId
      if (!agentId) return
      if (state.streaming) {
        notify('info', '当前任务仍在运行，请等待完成或先停止。')
        return
      }
      const client = requireClient()
      let session = (state.sessionsByAgent[agentId] ?? []).find((item) => item.nativeSessionId === nativeSession.id)
      if (!session) {
        session = await client.createSession({
          agentId,
          nativeSessionId: nativeSession.id,
          title: nativeSession.title || nativeSession.id,
          nativeHistory: true,
        })
        await refreshSessions(agentId)
      }
      await get().openSession(session.id)
    },

    deleteSession: async (id) => {
      const state = get()
      if (sessionIsStreaming(state, id)) {
        const message = '当前回复仍在运行，请先停止后再删除会话。'
        notify('info', message)
        throw new Error(message)
      }
      try {
        await requireClient().deleteSession(id)
        set((current) => {
          const sessionsByAgent: Record<string, Session[]> = {}
          for (const [agentId, items] of Object.entries(current.sessionsByAgent)) {
            sessionsByAgent[agentId] = items.filter((session) => session.id !== id)
          }
          const sessions = current.sessions.filter((session) => session.id !== id)
          const conversations = { ...current.conversations }
          for (const [agentId, conversation] of Object.entries(conversations)) {
            if (conversation.activeSessionId === id) conversations[agentId] = emptyConversation()
          }
          if (current.selectedAgentId) {
            const selected = conversations[current.selectedAgentId] ?? currentConversation(current)
            if (selected.activeSessionId === id) conversations[current.selectedAgentId] = emptyConversation()
          }
          const clearSelected = current.activeSessionId === id
          return {
            sessionsByAgent,
            sessions,
            conversations,
            ...(clearSelected ? {
              activeSessionId: null,
              messages: [],
              streaming: false,
              activeTurnId: null,
            } : {}),
          }
        })
        notify('success', '会话已删除。')
      } catch (error) {
        notify('error', errText(error))
        throw error
      }
    },

    deleteNativeSession: async (nativeSession) => {
      const state = get()
      let agentId = state.selectedAgentId
      for (const [id, items] of Object.entries(state.nativeSessionsByAgent)) {
        if (items.some((session) => session.id === nativeSession.id)) {
          agentId = id
          break
        }
      }
      const agent = agentId ? state.agents.find((item) => item.id === agentId) : undefined
      if (!agentId || !agent) throw new Error('请先选择要删除本地会话的 Agent。')
      const linked = (state.sessionsByAgent[agentId] ?? []).filter((session) => (
        session.nativeHistory && session.nativeSessionId === nativeSession.id
      ))
      const linkedIDs = new Set(linked.map((session) => session.id))
      const activeNative = state.activeSessionId === nativeSession.id || linkedIDs.has(state.activeSessionId ?? '')
      if (activeNative && state.streaming) {
        const message = '当前回复仍在运行，请先停止后再删除会话。'
        notify('info', message)
        throw new Error(message)
      }
      try {
        await deleteNativeHistorySession(agent, nativeSession.id)
        const client = clientFor(get())
        if (client) {
          await Promise.allSettled(linked.map((session) => client.deleteSession(session.id)))
        }
        set((current) => {
          const removedIDs = new Set(linkedIDs)
          const sessionsByAgent: Record<string, Session[]> = {}
          for (const [id, items] of Object.entries(current.sessionsByAgent)) {
            sessionsByAgent[id] = items.filter((session) => {
              if (session.nativeHistory && session.nativeSessionId === nativeSession.id) {
                removedIDs.add(session.id)
                return false
              }
              return true
            })
          }
          const sessions = current.sessions.filter((session) => {
            if (session.nativeHistory && session.nativeSessionId === nativeSession.id) {
              removedIDs.add(session.id)
              return false
            }
            return true
          })
          const nativeSessionsByAgent = {
            ...current.nativeSessionsByAgent,
            [agentId]: (current.nativeSessionsByAgent[agentId] ?? []).filter((session) => session.id !== nativeSession.id),
          }
          const conversations = { ...current.conversations }
          for (const [id, conversation] of Object.entries(conversations)) {
            if (removedIDs.has(conversation.activeSessionId ?? '') || conversation.activeSessionId === nativeSession.id) {
              conversations[id] = emptyConversation()
            }
          }
          if (current.selectedAgentId) {
            const selected = conversations[current.selectedAgentId] ?? currentConversation(current)
            if (removedIDs.has(selected.activeSessionId ?? '') || selected.activeSessionId === nativeSession.id) {
              conversations[current.selectedAgentId] = emptyConversation()
            }
          }
          const clearSelected = removedIDs.has(current.activeSessionId ?? '') || current.activeSessionId === nativeSession.id
          return {
            sessionsByAgent,
            sessions,
            nativeSessionsByAgent,
            conversations,
            ...(current.selectedAgentId === agentId ? {
              nativeSessions: current.nativeSessions.filter((session) => session.id !== nativeSession.id),
            } : {}),
            ...(clearSelected ? {
              activeSessionId: null,
              messages: [],
              streaming: false,
              activeTurnId: null,
            } : {}),
          }
        })
        notify('success', '本地会话已删除。')
        void refreshNativeSessions(agentId, { force: true })
      } catch (error) {
        notify('error', errText(error))
        throw error
      }
    },

    sendMessage: async (prompt, attachments = []) => {
      const state = get()
      if (state.streaming) return
      const agentId = state.selectedAgentId
      if (!agentId) {
        notify('error', '请先选择一个 Agent。')
        return
      }
      const agentName = state.agents.find((agent) => agent.id === agentId)?.name || 'Agent'
      const text = prompt.trim()
      if (!text && attachments.length === 0) return
      const client = requireClient()
      const currentConversation = conversationFor(state, agentId)
      const activeSessionId = currentConversation.activeSessionId
      const attachmentContent = attachments.map((attachment) => attachment.kind === 'image'
        ? `![${attachment.name}](<${attachment.path}>)`
        : `- 文件：${attachment.name} — ${attachment.path}`).join('\n')
      const userMessage: ChatMessage = {
        id: newId('u'),
        role: 'user',
        content: [text, attachmentContent].filter(Boolean).join('\n\n'),
        status: 'done',
      }
      const assistantId = newId('a')
      const assistantMessage: ChatMessage = {
        id: assistantId,
        role: 'assistant',
        content: '',
        status: 'streaming',
        startedAt: new Date().toISOString(),
      }
      set((current) => {
        const conversation = conversationFor(current, agentId)
        return withConversation(current, agentId, {
          ...conversation,
          messages: [...conversation.messages, userMessage, assistantMessage],
          streaming: true,
          activeTurnId: null,
        })
      })

      const pendingEvents: Array<Parameters<typeof applyChatEvent>[1]> = []
      let flushTimer: ReturnType<typeof setTimeout> | null = null
      const flushEvents = () => {
        if (flushTimer) {
          clearTimeout(flushTimer)
          flushTimer = null
        }
        if (pendingEvents.length === 0) return
        const events = pendingEvents.splice(0, pendingEvents.length)
        updateMessage(
          set,
          assistantId,
          (message) => applyChatEvents(message, events),
          agentId,
        )
      }
      const queueEvent = (event: Parameters<typeof applyChatEvent>[1]) => {
        pendingEvents.push(event)
        if (!flushTimer) flushTimer = setTimeout(flushEvents, STREAM_EVENT_FLUSH_MS)
      }

      try {
        const handlers = {
          onMeta: (meta: { turnId: string; sessionId: string }) => {
            set((current) => {
              const conversation = conversationFor(current, agentId)
              return withConversation(current, agentId, {
                ...conversation,
                activeTurnId: meta.turnId || conversation.activeTurnId,
                activeSessionId: meta.sessionId || conversation.activeSessionId,
              })
            })
            updateMessage(set, assistantId, (message) => ({ ...message, turnId: meta.turnId }), agentId)
          },
          onEvent: (event: Parameters<typeof applyChatEvent>[1]) => {
            if (event.type === 'approval_request') {
              const sessionId = event.sessionId || get().activeSessionId || undefined
              if (!isViewingConversation(get(), agentId, sessionId)) {
                const detail = event.approval?.title || event.toolName || event.text || '敏感操作'
                const sessionTitle = notificationTitleFor(get(), agentId, sessionId, text)
                sendSystemNotification(
                  `${agentName} · 需要审批`,
                  `${sessionTitle} · 请求执行：${detail}`,
                  'approval',
                )
              }
            }
            queueEvent(event)
          },
        }
        const result = activeSessionId
          ? await client.streamSessionMessage(activeSessionId, text, handlers, undefined, attachments)
          : await client.streamAgentMessage(agentId, text, null, handlers, undefined, attachments)
        flushEvents()
        const status = statusFromEnd(result.end.status)
        updateMessage(set, assistantId, (message) => finishTiming({
          ...message,
          status,
          statusText: undefined,
          turnId: result.meta.turnId,
        }, new Date().toISOString()), agentId)
        set((current) => {
          const conversation = conversationFor(current, agentId)
          return withConversation(current, agentId, {
            ...conversation,
            activeSessionId: result.meta.sessionId || conversation.activeSessionId,
            streaming: false,
            activeTurnId: null,
          })
        })
        await refreshSessions(agentId).catch(() => undefined)
        void refreshNativeSessions(agentId, { force: true })
        const sessionId = result.meta.sessionId || activeSessionId || undefined
        const sessionTitle = notificationTitleFor(get(), agentId, sessionId, text)
        if (!isViewingConversation(get(), agentId, sessionId)) {
          if (status === 'done') {
            sendSystemNotification(`${agentName} · 回复完成`, sessionTitle, 'success')
          } else if (status === 'error' || status === 'timeout') {
            sendSystemNotification(
              `${agentName} · ${status === 'timeout' ? '执行超时' : '回复失败'}`,
              result.end.error ? `${sessionTitle} · ${result.end.error}` : sessionTitle,
              'error',
            )
          }
        }
      } catch (error) {
        flushEvents()
        updateMessage(set, assistantId, (message) => finishTiming({
          ...message,
          status: 'error',
          content: message.content || `发送失败：${errText(error)}`,
        }, new Date().toISOString()), agentId)
        notify('error', errText(error))
        const sessionId = get().activeSessionId || activeSessionId || undefined
        if (!isViewingConversation(get(), agentId, sessionId)) {
          const sessionTitle = notificationTitleFor(get(), agentId, sessionId, text)
          sendSystemNotification(`${agentName} · 回复失败`, `${sessionTitle} · ${errText(error)}`, 'error')
        }
      } finally {
        if (flushTimer) clearTimeout(flushTimer)
        set((current) => {
          const conversation = conversationFor(current, agentId)
          if (!conversation.streaming) return {}
          return withConversation(current, agentId, {
            ...conversation,
            streaming: false,
            activeTurnId: null,
          })
        })
      }
    },

    cancelTurn: async () => {
      const state = get()
      const agentId = state.selectedAgentId
      const turnId = state.activeTurnId
      if (!agentId || !turnId) return
      try {
        await requireClient().cancelTurn(turnId)
        set((current) => {
          const conversation = conversationFor(current, agentId)
          const messages = conversation.messages.map((message) => ({
            ...message,
            approvals: message.approvals?.map((approval) => approval.status === 'pending' || approval.status === 'submitting'
              ? { ...approval, status: 'canceled' as const }
              : approval),
          }))
          return withConversation(current, agentId, { ...conversation, messages })
        })
        notify('info', '已请求停止当前回复。')
      } catch (error) {
        notify('error', errText(error))
      }
    },

    decideApproval: async (turnId, approvalId, decision, scope) => {
      const agentId = get().selectedAgentId
      if (!agentId) return
      const setState = (status: ApprovalEntry['status']) => {
        set((current) => {
          const conversation = conversationFor(current, agentId)
          const messages = conversation.messages.map((message) => ({
            ...message,
            approvals: message.approvals?.map((approval) => approval.id === approvalId
              ? { ...approval, status, decision, scope }
              : approval),
          }))
          return withConversation(current, agentId, { ...conversation, messages })
        })
      }
      setState('submitting')
      try {
        await requireClient().decideApproval(turnId, approvalId, decision, scope)
        const finalStatus: ApprovalEntry['status'] = decision === 'accept'
          ? 'accepted'
          : decision === 'acceptForSession'
            ? 'acceptForSession'
            : decision === 'cancel'
              ? 'canceled'
              : 'declined'
        setState(finalStatus)
        notify('success', decision === 'decline' ? '已拒绝本次操作。' : '审批已发送，Agent 将继续执行。')
      } catch (error) {
        setState('pending')
        notify('error', errText(error))
      }
    },

    quickStart: async (input, options) => {
      const keepPage = options?.keepPage ? get().page : null
      const invalid = validateQuickAgent(input)
      if (invalid) throw new Error(invalid)
      let state = get()
      let client = clientFor(state)
      if (!client) {
        if (state.mode === 'local') await get().activateLocal()
        else throw new Error('请先连接远程 Hub。')
        state = get()
        client = clientFor(state)
      }
      if (!client) throw new Error('当前没有已连接的 Hub。')

      if (state.mode === 'remote') {
        const profile = state.profiles.find((item) => item.id === state.activeProfileId)
        if (!profile) throw new Error('当前远程连接配置不存在。')
        let runnerKey: string
        let profiles = state.profiles
        if (input.runnerKeyMode === 'manual') {
          runnerKey = input.runnerKey.trim()
          if (!runnerKey) throw new Error('Runner Key 不能为空。')
          if (input.rememberRunnerKey) {
            profiles = profiles.map((item) => item.id === profile.id ? { ...item, runnerKey } : item)
            await saveProfiles(profiles)
            set({ profiles })
          }
        } else if (profile.runnerKey) {
          runnerKey = profile.runnerKey
        } else {
          const created = await client.createKey('desktop-runner', 'runner')
          runnerKey = created.token
          profiles = profiles.map((item) => item.id === profile.id ? { ...item, runnerKey } : item)
          await saveProfiles(profiles)
          set({ profiles })
        }

        const signature = `${profile.id}|${runnerKey}`
        if (get().runnerSignature !== signature || get().runnerService?.mode !== 'remote-runner') {
          const ready = await startRemoteRunner({ hubUrl: profile.hubUrl, runnerKey, claimFilter: '' })
          set({ runnerService: ready, runnerSignature: signature })
        }
      } else if (!get().localService || get().serviceState !== 'ready') {
        await get().activateLocal()
        state = get()
        client = clientFor(state)
        if (!client) throw new Error('本地服务未就绪。')
      }

      const native = buildNativeConfig(input)
      const checked = await runnerControl({ op: 'check', type: input.type, config: native })
      if (checked.ok === false) {
        throw new Error(String(checked.error || '本机检测失败'))
      }

      const created = await client.createAgent({
        name: input.name,
        type: input.type,
        description: input.description,
        visibility: input.visibility,
        conn: { mode: 'ws-connector', native },
        policy: { maxTurnsPerSession: 0, maxDurationSeconds: 0 },
      })
      const reconciled = await runnerControl({ op: 'reconcile' })
      if (reconciled.ok === false) {
        throw new Error(String(reconciled.error || 'Runner reconcile 失败'))
      }

      let agent = created
      for (let i = 0; i < 20; i++) {
        await sleep(250)
        agent = await client.getAgent(created.id)
        if (agent.status === 'online') break
      }
      await get().refreshAgents()
      set((current) => {
        const conversations = { ...current.conversations }
        if (current.selectedAgentId) {
          conversations[current.selectedAgentId] = currentConversation(current)
        }
        return {
          conversations,
          selectedAgentId: agent.id,
          activeSessionId: null,
          sessions: current.sessionsByAgent[agent.id] ?? [],
          nativeSessions: current.nativeSessionsByAgent[agent.id] ?? [],
          nativeSessionsLoading: false,
          messages: [],
          streaming: false,
          activeTurnId: null,
          ...(options?.keepPage ? { page: keepPage ?? current.page } : { page: 'chat' }),
        }
      })
      if (agent.status !== 'online') {
        notify('info', 'Agent 已创建，但 Runner 尚未将其标记为在线，可稍后重试。')
      } else {
        notify('success', `已启动 ${agent.owner ? `${agent.owner}/` : ''}${agent.name}`)
      }
      return agent
    },

    updateAgent: async (id, input) => {
      const updated = await requireClient().updateAgent(id, input)
      invalidateNativeSessions(id)
      set((state) => ({
        agents: state.agents.map((agent) => agent.id === id ? updated : agent),
        ...(state.selectedAgentId === id ? { nativeSessionsLoading: false } : {}),
      }))
      if (get().runnerService) {
        const reconciled = await runnerControl({ op: 'reconcile' }).catch((error) => ({
          ok: false,
          error: errText(error),
        }))
        if (reconciled.ok === false) {
          notify('info', 'Agent 配置已保存；Runner 暂未刷新，重新连接后生效。')
        } else {
          notify('success', 'Agent 配置已更新。')
        }
      } else {
        notify('info', 'Agent 配置已更新；对应 Runner 重新连接后生效。')
      }
      await get().refreshAgents()
      return updated
    },

    updateAgentModel: (id, model) => updateAgentNativeValue(id, 'model', model, '模型'),

    updateAgentThinking: (id, thinking) => updateAgentNativeValue(id, 'thinking', thinking, '思考模式'),

    checkAgent: async (id) => {
      try {
        const check = await requireClient().checkAgent(id)
        set((state) => ({
          agents: state.agents.map((agent) => agent.id === id ? { ...agent, lastCheck: check } : agent),
        }))
        notify(check.ok ? 'success' : 'error', check.detail || (check.ok ? '检测通过' : '检测失败'))
      } catch (error) {
        notify('error', errText(error))
      }
    },

    deleteAgent: async (id) => {
      try {
        const client = requireClient()
        if (get().selectedAgentId === id && get().activeTurnId) {
          await client.cancelTurn(get().activeTurnId!).catch(() => undefined)
        }
        await client.deleteAgent(id, true)
        invalidateNativeSessions(id)
        set((state) => {
          const conversations = { ...state.conversations }
          const sessionsByAgent = { ...state.sessionsByAgent }
          const nativeSessionsByAgent = { ...state.nativeSessionsByAgent }
          delete conversations[id]
          delete sessionsByAgent[id]
          delete nativeSessionsByAgent[id]
          if (state.selectedAgentId !== id) return { conversations, sessionsByAgent, nativeSessionsByAgent }
          return {
            conversations,
            sessionsByAgent,
            nativeSessionsByAgent,
            selectedAgentId: null,
            activeSessionId: null,
            messages: [],
            sessions: [],
            nativeSessions: [],
            nativeSessionsLoading: false,
            streaming: false,
            activeTurnId: null,
          }
        })
        await get().refreshAgents()
        notify('success', 'Agent 已删除。')
      } catch (error) {
        notify('error', errText(error))
        throw error
      }
    },

    refreshKeys: async () => {
      const client = clientFor(get())
      if (!client) return
      set({ keys: await client.listKeys() })
    },

    createKey: async (name, scope) => {
      try {
        const created = await requireClient().createKey(name, scope)
        await get().refreshKeys()
        return created.token
      } catch (error) {
        notify('error', errText(error))
        throw error
      }
    },

    deleteKey: async (id) => {
      try {
        await requireClient().deleteKey(id)
        await get().refreshKeys()
        notify('success', 'Key 已删除。')
      } catch (error) {
        notify('error', errText(error))
        throw error
      }
    },

    appendServiceLog: (line) => {
      set((state) => ({ logs: [...state.logs.slice(-99), line] }))
    },

    handleServiceExit: () => {
      const state = get()
      if (state.mode === 'local' && state.serviceState !== 'idle') {
        set({
          serviceState: 'error',
          localService: null,
          runnerService: null,
          error: '本地 Sidecar 已退出，可点击“重启本地服务”。',
        })
        sendSystemNotification('Zinta · 服务已退出', '本地 Sidecar 已退出，可点击“重启本地服务”恢复连接。', 'error')
      } else if (state.runnerService) {
        set({ runnerService: null, runnerSignature: null, error: '远程 Runner Sidecar 已退出。' })
        sendSystemNotification('Zinta · Runner 已退出', '远程 Runner Sidecar 已退出，请重新连接或检查服务状态。', 'error')
      }
    },

    clearNotice: () => set({ notice: null }),
  }
})

function emptyConversation(): AgentConversationState {
  return {
    activeSessionId: null,
    messages: [],
    streaming: false,
    activeTurnId: null,
    olderTurnsCursor: null,
    hasOlderMessages: false,
    loadingOlderMessages: false,
  }
}

function currentConversation(state: AppState): AgentConversationState {
  const stored = state.selectedAgentId ? state.conversations[state.selectedAgentId] : undefined
  return {
    ...emptyConversation(),
    ...stored,
    activeSessionId: state.activeSessionId,
    messages: state.messages,
    streaming: state.streaming,
    activeTurnId: state.activeTurnId,
    // Switching away cancels any in-flight older-page load.
    loadingOlderMessages: false,
  }
}

function conversationFor(state: Pick<AppState, 'conversations'>, agentId: string): AgentConversationState {
  return state.conversations[agentId] ?? emptyConversation()
}

function sessionIsStreaming(state: Pick<AppState, 'activeSessionId' | 'streaming' | 'conversations'>, sessionId: string): boolean {
  if (state.activeSessionId === sessionId && state.streaming) return true
  return Object.values(state.conversations).some((conversation) => (
    conversation.activeSessionId === sessionId && conversation.streaming
  ))
}

function withConversation(
  state: AppState,
  agentId: string,
  conversation: AgentConversationState,
): Partial<AppState> {
  const conversations = { ...state.conversations, [agentId]: conversation }
  if (state.selectedAgentId !== agentId) return { conversations }
  return {
    conversations,
    activeSessionId: conversation.activeSessionId,
    messages: conversation.messages,
    streaming: conversation.streaming,
    activeTurnId: conversation.activeTurnId,
  }
}

function updateMessage(
  set: (partial: Partial<AppState> | ((state: AppState) => Partial<AppState>)) => void,
  id: string,
  updater: (message: ChatMessage) => ChatMessage,
  agentId?: string,
): void {
  set((state) => {
    if (!agentId) {
      return { messages: state.messages.map((message) => message.id === id ? updater(message) : message) }
    }
    const conversation = conversationFor(state, agentId)
    const messages = conversation.messages.map((message) => message.id === id ? updater(message) : message)
    return withConversation(state, agentId, { ...conversation, messages })
  })
}


function statusFromEnd(status: string): ChatMessage['status'] {
  if (status === 'done') return 'done'
  if (status === 'canceled') return 'canceled'
  if (status === 'timeout') return 'timeout'
  return 'error'
}

function statusFromTurn(status: string): ChatMessage['status'] {
  if (status === 'done') return 'done'
  if (status === 'canceled') return 'canceled'
  if (status === 'timeout') return 'timeout'
  if (status === 'error') return 'error'
  return 'streaming'
}

function runningAgentIds(
  state: Pick<AppState, 'conversations' | 'selectedAgentId' | 'streaming'>,
): string[] {
  const ids = new Set<string>()
  for (const [id, conversation] of Object.entries(state.conversations)) {
    if (conversation.streaming) ids.add(id)
  }
  if (state.selectedAgentId && state.streaming) ids.add(state.selectedAgentId)
  return [...ids].sort()
}

export function selectRunningAgentCount(
  state: Pick<AppState, 'conversations' | 'selectedAgentId' | 'streaming'>,
): number {
  return runningAgentIds(state).length
}

export function selectRunningAgentIds(
  state: Pick<AppState, 'conversations' | 'selectedAgentId' | 'streaming'>,
): string {
  return runningAgentIds(state).join('\n')
}

/** Stable, lightweight projection used by the always-mounted workspace view. */
export function selectRunningAgentSessions(
  state: Pick<AppState, 'activeSessionId' | 'conversations' | 'selectedAgentId' | 'streaming'>,
): string {
  const sessions = new Map<string, string>()
  for (const [id, conversation] of Object.entries(state.conversations)) {
    if (!conversation.streaming) continue
    sessions.set(id, conversation.activeSessionId ?? (id === state.selectedAgentId ? state.activeSessionId ?? '' : ''))
  }
  if (state.selectedAgentId && state.streaming && !sessions.has(state.selectedAgentId)) {
    sessions.set(state.selectedAgentId, state.activeSessionId ?? '')
  }
  return JSON.stringify([...sessions.entries()].sort(([left], [right]) => left.localeCompare(right)))
}



export function hubClientForCurrentState(): HubClient | null {
  return clientFor(useAppStore.getState())
}
