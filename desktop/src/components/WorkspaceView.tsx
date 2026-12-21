import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import type { PointerEvent as ReactPointerEvent } from 'react'
import type { GitDiffFile, GitDiffSnapshot, GitMergeResult, GitWorktree, GitWorkspace, LocalSessionInfo, Session, TurnChange } from '../types'
import {
  abortGitMerge,
  captureGitCheckpoint,
  createGitWorktree,
  loadGitDiff,
  mergeGitWorktree,
  openGitWorkspace,
  pickDirectory,
  removeGitWorktree,
  restoreGitCheckpoint,
} from '../lib/tauri'
import { agentMatchesWorkdir, changeSummary, displayBranch, shortHead } from '../lib/workspace'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'
import { Modal } from './Modal'
import { TerminalPane } from './TerminalPane'
import { ChatView } from './ChatView'
import { WorkspaceInspector } from './workspace/WorkspaceInspector'
import { useAppStore } from '../store/useAppStore'

const REPO_STORAGE_KEY = 'agent-registry.desktop.workspace.repo'
const PROJECTS_STORAGE_KEY = 'agent-registry.desktop.workspace.projects'
const RIGHT_PANEL_WIDTH_KEY = 'agent-registry.desktop.workspace.right-width'
const RIGHT_PANEL_OPEN_KEY = 'agent-registry.desktop.workspace.right-open'
const workspaceCache = new Map<string, GitWorkspace>()
const workspaceDiffCache = new Map<string, GitDiffSnapshot>()
const workspaceLoadedAt = new Map<string, number>()
const WORKSPACE_CACHE_TTL_MS = 30_000
const LEFT_PANEL_OPEN_KEY = 'agent-registry.desktop.workspace.left-open'
const TURN_CHANGES_STORAGE_KEY = 'agent-registry.desktop.workspace.turn-changes'

interface WorkspaceViewProps {
  onQuickStart: (workdir: string) => void
  requestPath?: string
  requestWorktreePath?: string
  requestToken?: number
}

type SessionDeleteTarget =
  | { kind: 'hub'; session: Session }
  | { kind: 'native'; session: LocalSessionInfo }

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

function storedProjectPaths(): string[] {
  try {
    const raw = window.localStorage.getItem(PROJECTS_STORAGE_KEY)
    const parsed: unknown = raw ? JSON.parse(raw) : []
    if (Array.isArray(parsed)) {
      const paths = parsed.filter((value): value is string => typeof value === 'string' && value.trim().length > 0)
      if (paths.length > 0) return [...new Set(paths)]
    }
  } catch {
    // Fall through to the legacy single-repository value.
  }
  const legacy = window.localStorage.getItem(REPO_STORAGE_KEY)
  return legacy ? [legacy] : []
}

function persistProjectPaths(paths: string[]): void {
  window.localStorage.setItem(PROJECTS_STORAGE_KEY, JSON.stringify([...new Set(paths)]))
}

function clampRightPanelWidth(value: number): number {
  const max = typeof window === 'undefined' ? 900 : Math.max(420, Math.min(1000, window.innerWidth * 0.72))
  return Math.min(max, Math.max(360, value))
}

function fileFingerprint(file: GitDiffFile): string {
  return [
    file.status,
    file.indexStatus,
    file.worktreeStatus,
    file.additions,
    file.deletions,
    file.binary ? 'binary' : 'text',
    file.untracked ? 'untracked' : 'tracked',
    file.conflicted ? 'conflict' : 'normal',
  ].join('|')
}

function chooseWorktree(workspace: GitWorkspace, preferredPath?: string): GitWorktree | null {
  return workspace.worktrees.find((item) => item.path === preferredPath)
    ?? workspace.worktrees.find((item) => item.isCurrent)
    ?? workspace.worktrees[0]
    ?? null
}

function loadTurnChanges(): Record<string, TurnChange> {
  try {
    const raw = window.localStorage.getItem(TURN_CHANGES_STORAGE_KEY)
    const parsed: unknown = raw ? JSON.parse(raw) : {}
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? parsed as Record<string, TurnChange>
      : {}
  } catch {
    return {}
  }
}

function newCheckpointId(): string {
  const random = typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(36).slice(2)}`
  return `cp-${random}`
}

export function WorkspaceView({ onQuickStart, requestPath, requestWorktreePath, requestToken }: WorkspaceViewProps) {
  const [projects, setProjects] = useState<GitWorkspace[]>([])
  const [activeRepoPath, setActiveRepoPath] = useState(() => window.localStorage.getItem(REPO_STORAGE_KEY) ?? '')
  const [selectedPath, setSelectedPath] = useState('')
  const [selectedByRepo, setSelectedByRepo] = useState<Record<string, string>>({})
  const [diff, setDiff] = useState<GitDiffSnapshot | null>(null)
  const [loading, setLoading] = useState(false)
  const [diffLoading, setDiffLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [createOpen, setCreateOpen] = useState(false)
  const [branchName, setBranchName] = useState('')
  const [baseRef, setBaseRef] = useState('')
  const [createBusy, setCreateBusy] = useState(false)
  const [createError, setCreateError] = useState<string | null>(null)
  const [removeTarget, setRemoveTarget] = useState<GitWorktree | null>(null)
  const [mergeOpen, setMergeOpen] = useState(false)
  const [mergeResult, setMergeResult] = useState<GitMergeResult | null>(null)
  const [terminalOpen, setTerminalOpen] = useState(false)
  const [terminalMounted, setTerminalMounted] = useState(false)
  const [changeRequest, setChangeRequest] = useState<{ path: string | null; token: number } | null>(null)
  const [conversationChangedPaths, setConversationChangedPaths] = useState<Set<string>>(new Set())
  const [turnChanges, setTurnChanges] = useState<Record<string, TurnChange>>(loadTurnChanges)
  const [reviewBusy, setReviewBusy] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<SessionDeleteTarget | null>(null)
  const agents = useAppStore((state) => state.agents)
  const selectedAgentId = useAppStore((state) => state.selectedAgentId)
  const sessionsByAgent = useAppStore((state) => state.sessionsByAgent)
  const nativeSessionsByAgent = useAppStore((state) => state.nativeSessionsByAgent)
  const activeSessionId = useAppStore((state) => state.activeSessionId)
  const streaming = useAppStore((state) => state.streaming)
  const conversations = useAppStore((state) => state.conversations)
  const selectAgent = useAppStore((state) => state.selectAgent)
  const setActiveWorkspacePath = useAppStore((state) => state.setActiveWorkspacePath)
  const newSession = useAppStore((state) => state.newSession)
  const openSession = useAppStore((state) => state.openSession)
  const openNativeSession = useAppStore((state) => state.openNativeSession)
  const deleteSession = useAppStore((state) => state.deleteSession)
  const deleteNativeSession = useAppStore((state) => state.deleteNativeSession)
  const [leftPanelOpen, setLeftPanelOpen] = useState(() => window.localStorage.getItem(LEFT_PANEL_OPEN_KEY) !== '0')
  const [rightPanelOpen, setRightPanelOpen] = useState(() => window.localStorage.getItem(RIGHT_PANEL_OPEN_KEY) !== '0')
  const [rightPanelWidth, setRightPanelWidth] = useState(() => {
    const stored = Number(window.localStorage.getItem(RIGHT_PANEL_WIDTH_KEY))
    return clampRightPanelWidth(Number.isFinite(stored) && stored > 0 ? stored : 480)
  })
  const initialLoadStarted = useRef(false)
  const diffRequest = useRef(0)
  const turnBaselineRef = useRef<Map<string, string> | null>(null)
  const turnCheckpointRef = useRef<string | null>(null)
  const conversationFilesRef = useRef(new Map<string, Set<string>>())

  useEffect(() => {
    window.localStorage.setItem(TURN_CHANGES_STORAGE_KEY, JSON.stringify(turnChanges))
  }, [turnChanges])

  useEffect(() => {
    setActiveWorkspacePath(selectedPath || null)
  }, [selectedPath, setActiveWorkspacePath])

  const workspace = projects.find((item) => item.repoPath === activeRepoPath) ?? null
  const repoPath = activeRepoPath
  const selectedWorktree = workspace?.worktrees.find((item) => item.path === selectedPath) ?? null
  const mainWorktree = workspace?.worktrees.find((item) => item.isMain) ?? null
  const streamingStateByAgent = useMemo(() => {
    const map = new Map<string, { sessionId?: string; nativeSessionId?: string }>()
    for (const [id, conversation] of Object.entries(conversations)) {
      if (!conversation.streaming) continue
      const sessionId = conversation.activeSessionId ?? (id === selectedAgentId ? activeSessionId : null)
      const nativeSessionId = sessionId
        ? (sessionsByAgent[id] ?? []).find((session) => session.id === sessionId)?.nativeSessionId
        : undefined
      map.set(id, { sessionId: sessionId ?? undefined, nativeSessionId })
    }
    if (selectedAgentId && streaming && !map.has(selectedAgentId)) {
      const sessionId = activeSessionId ?? undefined
      const nativeSessionId = sessionId
        ? (sessionsByAgent[selectedAgentId] ?? []).find((session) => session.id === sessionId)?.nativeSessionId
        : undefined
      map.set(selectedAgentId, { sessionId, nativeSessionId })
    }
    return map
  }, [conversations, selectedAgentId, streaming, activeSessionId, sessionsByAgent])

  const loadDiff = useCallback(async (path: string) => {
    const request = diffRequest.current + 1
    diffRequest.current = request
    if (!path) {
      setDiff(null)
      setDiffLoading(false)
      return
    }
    setError(null)
    const cached = workspaceDiffCache.get(path)
    if (cached) {
      setDiff(cached)
      setDiffLoading(false)
    } else {
      setDiff(null)
      setDiffLoading(true)
    }
    try {
      const next = await loadGitDiff(path)
      workspaceDiffCache.set(path, next)
      if (request === diffRequest.current) {
        setDiff(next)
        setDiffLoading(false)
      }
    } catch (err) {
      if (request === diffRequest.current) {
        setError(errorText(err))
        setDiffLoading(false)
      }
    }
  }, [])

  const openProject = useCallback(async (path: string, preferredPath?: string) => {
    const trimmed = path.trim()
    if (!trimmed) return
    setLoading(true)
    setError(null)
    try {
      const next = await openGitWorkspace(trimmed)
      workspaceCache.set(next.repoPath, next)
      workspaceLoadedAt.set(next.repoPath, Date.now())
      const selected = chooseWorktree(next, preferredPath)
      setProjects((current) => {
        const exists = current.some((item) => item.repoPath === next.repoPath)
        const updated = exists
          ? current.map((item) => item.repoPath === next.repoPath ? next : item)
          : [...current, next]
        persistProjectPaths(updated.map((item) => item.repoPath))
        return updated
      })
      setActiveRepoPath(next.repoPath)
      window.localStorage.setItem(REPO_STORAGE_KEY, next.repoPath)
      setDiff(selected?.path ? workspaceDiffCache.get(selected.path) ?? null : null)
      setSelectedPath(selected?.path ?? '')
      setSelectedByRepo((current) => ({ ...current, [next.repoPath]: selected?.path ?? '' }))
      setTerminalOpen(false)
      setTerminalMounted(false)
      setChangeRequest(null)
      setMergeResult(null)
      await loadDiff(selected?.path ?? '')
    } catch (err) {
      setError(errorText(err))
      if (projects.length === 0) {
        setSelectedPath('')
        setDiff(null)
      }
    } finally {
      setLoading(false)
    }
  }, [loadDiff, projects.length])

  const loadStoredProjects = useCallback(async () => {
    const paths = storedProjectPaths()
    if (paths.length === 0) return
    const preferredActive = window.localStorage.getItem(REPO_STORAGE_KEY) ?? ''
    const cached = paths
      .map((path) => workspaceCache.get(path))
      .filter((item): item is GitWorkspace => Boolean(item))
    const loadedByPath = new Map<string, GitWorkspace>()
    for (const project of cached) loadedByPath.set(project.repoPath, project)

    setError(null)
    if (cached.length > 0) {
      const active = cached.find((item) => item.repoPath === preferredActive) ?? cached[0]
      const selections: Record<string, string> = {}
      for (const project of cached) selections[project.repoPath] = chooseWorktree(project)?.path ?? ''
      const selected = chooseWorktree(active, selections[active.repoPath])
      setProjects(cached)
      setSelectedByRepo(selections)
      setActiveRepoPath(active.repoPath)
      setSelectedPath(selected?.path ?? '')
      setDiff(selected?.path ? workspaceDiffCache.get(selected.path) ?? null : null)
      setLoading(false)
    } else {
      setLoading(true)
    }

    let selectionInitialized = cached.length > 0
    if (cached.length === 0) {
      const activePath = paths.includes(preferredActive) ? preferredActive : paths[0]
      try {
        const first = await openGitWorkspace(activePath)
        workspaceCache.set(first.repoPath, first)
        workspaceLoadedAt.set(first.repoPath, Date.now())
        loadedByPath.set(first.repoPath, first)
        const selected = chooseWorktree(first)
        setProjects([first])
        setSelectedByRepo({ [first.repoPath]: selected?.path ?? '' })
        setActiveRepoPath(first.repoPath)
        window.localStorage.setItem(REPO_STORAGE_KEY, first.repoPath)
        setSelectedPath(selected?.path ?? '')
        setDiff(selected?.path ? workspaceDiffCache.get(selected.path) ?? null : null)
        setLoading(false)
        selectionInitialized = true
        void loadDiff(selected?.path ?? '')
      } catch {
        // Let the all-project refresh below report a useful aggregate error.
      }
    }

    try {
      const activeRepo = cached.length > 0
        ? (cached.find((item) => item.repoPath === preferredActive) ?? cached[0]).repoPath
        : ''
      const now = Date.now()
      const refreshPaths = paths.filter((path) => {
        const known = workspaceCache.get(path)
        if (!known) return !loadedByPath.has(path)
        if (cached.length > 0 && known.repoPath !== activeRepo) return false
        return now - (workspaceLoadedAt.get(known.repoPath) ?? 0) > WORKSPACE_CACHE_TTL_MS
      })
      let failed = 0
      if (refreshPaths.length > 0) {
        const results = await Promise.allSettled(refreshPaths.map((path) => openGitWorkspace(path)))
        for (const result of results) {
          if (result.status === 'fulfilled') {
            loadedByPath.set(result.value.repoPath, result.value)
            workspaceCache.set(result.value.repoPath, result.value)
            workspaceLoadedAt.set(result.value.repoPath, Date.now())
          } else {
            failed += 1
          }
        }
      }

      const loaded = [...loadedByPath.values()]
      if (loaded.length === 0) {
        setError('已保存的项目路径无法打开，请重新选择项目。')
        return
      }
      setProjects(loaded)
      persistProjectPaths(loaded.map((item) => item.repoPath))

      if (!selectionInitialized) {
        const active = loaded.find((item) => item.repoPath === preferredActive) ?? loaded[0]
        const selections: Record<string, string> = {}
        for (const project of loaded) {
          selections[project.repoPath] = chooseWorktree(project)?.path ?? ''
        }
        const selected = chooseWorktree(active, selections[active.repoPath])
        setSelectedByRepo(selections)
        setActiveRepoPath(active.repoPath)
        window.localStorage.setItem(REPO_STORAGE_KEY, active.repoPath)
        setSelectedPath(selected?.path ?? '')
        setDiff(selected?.path ? workspaceDiffCache.get(selected.path) ?? null : null)
        setTerminalOpen(false)
        setTerminalMounted(false)
        setChangeRequest(null)
        setMergeResult(null)
        await loadDiff(selected?.path ?? '')
      }
      if (failed > 0) setError(`有 ${failed} 个项目路径无法打开，已跳过。`)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setLoading(false)
    }
  }, [loadDiff])

  useEffect(() => {
    if (requestPath || initialLoadStarted.current) return
    initialLoadStarted.current = true
    void loadStoredProjects()
  }, [loadStoredProjects, requestPath])

  useEffect(() => {
    if (requestPath) void openProject(requestPath, requestWorktreePath || requestPath)
  }, [requestToken])

  useEffect(() => {
    window.localStorage.setItem(LEFT_PANEL_OPEN_KEY, leftPanelOpen ? '1' : '0')
  }, [leftPanelOpen])

  useEffect(() => {
    window.localStorage.setItem(RIGHT_PANEL_WIDTH_KEY, String(Math.round(rightPanelWidth)))
  }, [rightPanelWidth])

  useEffect(() => {
    window.localStorage.setItem(RIGHT_PANEL_OPEN_KEY, rightPanelOpen ? '1' : '0')
  }, [rightPanelOpen])

  const conversationKey = `${selectedPath}:${selectedAgentId ?? 'none'}:${activeSessionId ?? 'draft'}`
  useEffect(() => {
    setConversationChangedPaths(new Set(conversationFilesRef.current.get(conversationKey) ?? []))
  }, [conversationKey])

  const startRightResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return
    event.preventDefault()
    const startX = event.clientX
    const startWidth = rightPanelWidth
    const move = (moveEvent: PointerEvent) => {
      setRightPanelWidth(clampRightPanelWidth(startWidth + (startX - moveEvent.clientX)))
    }
    const stop = () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', stop)
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', stop, { once: true })
  }

  const resizeRightPanelWithKeyboard = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'ArrowLeft') {
      event.preventDefault()
      setRightPanelWidth((width) => clampRightPanelWidth(width + 20))
    } else if (event.key === 'ArrowRight') {
      event.preventDefault()
      setRightPanelWidth((width) => clampRightPanelWidth(width - 20))
    }
  }

  const openCreate = () => {
    setBranchName('')
    setBaseRef(selectedWorktree && !selectedWorktree.isDetached ? selectedWorktree.branch : '')
    setCreateError(null)
    setCreateOpen(true)
  }

  const chooseRepository = async () => {
    try {
      const picked = await pickDirectory()
      if (picked) await openProject(picked)
    } catch (err) {
      setError(errorText(err))
    }
  }

  const selectProject = (project: GitWorkspace) => {
    if (project.repoPath === activeRepoPath) return
    setActiveRepoPath(project.repoPath)
    window.localStorage.setItem(REPO_STORAGE_KEY, project.repoPath)
    const selected = chooseWorktree(project, selectedByRepo[project.repoPath])
    setDiff(selected?.path ? workspaceDiffCache.get(selected.path) ?? null : null)
    setSelectedPath(selected?.path ?? '')
    setSelectedByRepo((current) => ({ ...current, [project.repoPath]: selected?.path ?? '' }))
    setTerminalOpen(false)
    setTerminalMounted(false)
    setChangeRequest(null)
    setMergeResult(null)
    void loadDiff(selected?.path ?? '')
    if (Date.now() - (workspaceLoadedAt.get(project.repoPath) ?? 0) > WORKSPACE_CACHE_TTL_MS) {
      void openGitWorkspace(project.repoPath).then((next) => {
        workspaceCache.set(next.repoPath, next)
        workspaceLoadedAt.set(next.repoPath, Date.now())
        setProjects((current) => current.map((item) => item.repoPath === next.repoPath ? next : item))
      }).catch(() => undefined)
    }
  }

  const selectWorktree = (worktree: GitWorktree) => {
    setDiff(workspaceDiffCache.get(worktree.path) ?? null)
    setSelectedPath(worktree.path)
    if (workspace) {
      setSelectedByRepo((current) => ({ ...current, [workspace.repoPath]: worktree.path }))
    }
    setTerminalOpen(false)
    setTerminalMounted(false)
    setChangeRequest(null)
    setMergeResult(null)
    void loadDiff(worktree.path)
  }

  const removeProject = (project: GitWorkspace) => {
    const remaining = projects.filter((item) => item.repoPath !== project.repoPath)
    setProjects(remaining)
    persistProjectPaths(remaining.map((item) => item.repoPath))
    if (project.repoPath !== activeRepoPath) return

    const next = remaining[0] ?? null
    if (!next) {
      setActiveRepoPath('')
      window.localStorage.removeItem(REPO_STORAGE_KEY)
      setSelectedPath('')
      setDiff(null)
      setTerminalOpen(false)
      setTerminalMounted(false)
      setChangeRequest(null)
      setMergeResult(null)
      return
    }
    setActiveRepoPath(next.repoPath)
    window.localStorage.setItem(REPO_STORAGE_KEY, next.repoPath)
    const selected = chooseWorktree(next, selectedByRepo[next.repoPath])
    setDiff(selected?.path ? workspaceDiffCache.get(selected.path) ?? null : null)
    setSelectedPath(selected?.path ?? '')
    setSelectedByRepo((current) => ({ ...current, [next.repoPath]: selected?.path ?? '' }))
    setTerminalOpen(false)
    setTerminalMounted(false)
    setChangeRequest(null)
    setMergeResult(null)
    void loadDiff(selected?.path ?? '')
  }

  const submitCreate = async () => {
    if (!workspace) return
    if (!branchName.trim()) {
      setCreateError('请输入新分支名。')
      return
    }
    setCreateBusy(true)
    setCreateError(null)
    try {
      const created = await createGitWorktree(workspace.repoPath, branchName.trim(), baseRef.trim() || undefined)
      setCreateOpen(false)
      setBranchName('')
      setBaseRef('')
      await openProject(workspace.repoPath, created.path)
    } catch (err) {
      setCreateError(errorText(err))
    } finally {
      setCreateBusy(false)
    }
  }

  const submitMerge = async () => {
    if (!workspace || !selectedWorktree || !mainWorktree) return
    const result = await mergeGitWorktree(selectedWorktree.path, mainWorktree.path)
    setMergeResult(result)
    if (result.ok) {
      await openProject(workspace.repoPath, mainWorktree.path)
      setMergeResult(result)
    }
  }

  const abortMerge = async () => {
    if (!workspace || !mainWorktree) return
    try {
      await abortGitMerge(mainWorktree.path)
      setMergeResult(null)
      await openProject(workspace.repoPath, mainWorktree.path)
    } catch (err) {
      setError(errorText(err))
    }
  }

  const branchSuggestions = useMemo(() => {
    if (!workspace) return []
    return workspace.worktrees.map((item) => displayBranch(item)).filter((value) => value !== 'detached HEAD')
  }, [workspace])

  const beforeConversationSend = async () => {
    if (!selectedWorktree) return
    const checkpointId = newCheckpointId()
    turnCheckpointRef.current = checkpointId
    try {
      await captureGitCheckpoint(selectedWorktree.path, checkpointId)
    } catch (err) {
      // A checkpoint failure must not block the user's message; the turn can
      // still be shown, but its undo action is omitted.
      turnCheckpointRef.current = null
      console.warn('capture turn checkpoint failed', err)
    }
    const snapshot = await loadGitDiff(selectedWorktree.path)
    workspaceDiffCache.set(selectedWorktree.path, snapshot)
    setDiff(snapshot)
    turnBaselineRef.current = new Map(snapshot.files.map((file) => [file.path, fileFingerprint(file)]))
  }

  const afterConversationSend = async () => {
    if (!selectedWorktree || !turnBaselineRef.current) return
    const baseline = turnBaselineRef.current
    const checkpointId = turnCheckpointRef.current
    turnBaselineRef.current = null
    turnCheckpointRef.current = null
    const snapshot = await loadGitDiff(selectedWorktree.path)
    workspaceDiffCache.set(selectedWorktree.path, snapshot)
    setDiff(snapshot)
    const changed = new Set<string>()
    for (const file of snapshot.files) {
      if (baseline.get(file.path) !== fileFingerprint(file)) changed.add(file.path)
    }
    const state = useAppStore.getState()
    const key = `${selectedWorktree.path}:${state.selectedAgentId ?? 'none'}:${state.activeSessionId ?? 'draft'}`
    const existing = conversationFilesRef.current.get(key) ?? new Set<string>()
    for (const path of changed) existing.add(path)
    conversationFilesRef.current.set(key, existing)
    setConversationChangedPaths(new Set(existing))
    const assistant = [...state.messages].reverse().find((message) => message.role === 'assistant' && message.turnId)
    const changedFiles = snapshot.files.filter((file) => changed.has(file.path))
    if (assistant?.turnId && changedFiles.length > 0) {
      setTurnChanges((current) => ({
        ...current,
        [assistant.turnId!]: {
          turnId: assistant.turnId!,
          checkpointId: checkpointId ?? undefined,
          worktreePath: selectedWorktree.path,
          files: changedFiles,
        },
      }))
    }
  }

  const undoTurnChange = async (change: TurnChange) => {
    if (!selectedWorktree || !change.checkpointId) return
    const overlapping = Object.values(turnChanges).some((other) =>
      other.worktreePath === change.worktreePath &&
      other.turnId !== change.turnId &&
      other.files.some((file) => change.files.some((current) => current.path === file.path)),
    )
    if (overlapping) {
      const message = '该文件在其它轮次也有修改，请先撤销后续轮次，再撤销本轮。'
      setError(message)
      return
    }
    try {
      await restoreGitCheckpoint(change.checkpointId, change.files.map((file) => file.path))
    } catch (err) {
      setError(errorText(err))
      return
    }
    const snapshot = await loadGitDiff(selectedWorktree.path)
    workspaceDiffCache.set(selectedWorktree.path, snapshot)
    setDiff(snapshot)
    setTurnChanges((current) => {
      const next = { ...current }
      delete next[change.turnId]
      return next
    })
    const remaining = new Set(
      Object.values(turnChanges)
        .filter((item) => item.worktreePath === change.worktreePath && item.turnId !== change.turnId)
        .flatMap((item) => item.files.map((file) => file.path)),
    )
    setConversationChangedPaths((current) => {
      const next = new Set(current)
      for (const file of change.files) {
        if (!remaining.has(file.path)) next.delete(file.path)
      }
      return next
    })
    setError(null)
  }

  const openWorkspaceChanges = (filePath?: string) => {
    setRightPanelOpen(true)
    setChangeRequest({ path: filePath ?? null, token: Date.now() })
  }

  const conversationChangedFiles = (diff?.files ?? []).filter((file) => conversationChangedPaths.has(file.path))

  const removeReviewedPaths = (paths: string[]) => {
    const reviewed = new Set(paths)
    for (const existing of conversationFilesRef.current.values()) {
      for (const path of reviewed) existing.delete(path)
    }
    setConversationChangedPaths((current) => {
      const next = new Set(current)
      for (const path of reviewed) next.delete(path)
      return next
    })
    setTurnChanges((current) => {
      const next: Record<string, TurnChange> = {}
      for (const [turnId, change] of Object.entries(current)) {
        if (change.worktreePath !== selectedWorktree?.path) {
          next[turnId] = change
          continue
        }
        const files = change.files.filter((file) => !reviewed.has(file.path))
        if (files.length > 0) next[turnId] = { ...change, files }
      }
      return next
    })
  }

  const applyWorkspaceChange = (path?: string) => {
    const paths = path ? [path] : conversationChangedFiles.map((file) => file.path)
    if (paths.length === 0) return
    removeReviewedPaths(paths)
    setError(null)
  }

  const rejectWorkspaceChange = async (path?: string) => {
    if (!selectedWorktree) return
    const paths = path ? [path] : conversationChangedFiles.map((file) => file.path)
    if (paths.length === 0) return
    const groups = new Map<string, string[]>()
    for (const filePath of paths) {
      const source = Object.values(turnChanges).find((change) =>
        change.worktreePath === selectedWorktree.path &&
        change.checkpointId &&
        change.files.some((file) => file.path === filePath),
      )
      if (!source?.checkpointId) {
        const message = `找不到 ${filePath} 的 Turn checkpoint，无法拒绝该变更。`
        setError(message)
        return
      }
      const group = groups.get(source.checkpointId) ?? []
      group.push(filePath)
      groups.set(source.checkpointId, group)
    }
    setReviewBusy(true)
    try {
      for (const [checkpointId, group] of groups) {
        await restoreGitCheckpoint(checkpointId, group)
      }
      const snapshot = await loadGitDiff(selectedWorktree.path)
      workspaceDiffCache.set(selectedWorktree.path, snapshot)
      setDiff(snapshot)
      removeReviewedPaths(paths)
      setError(null)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setReviewBusy(false)
    }
  }

  if (!workspace && !loading) {
    return (
      <div className="workspace-empty panel">
        <span className="workspace-empty-icon"><Icon name="workspace" size={30} /></span>
        <h2>把多个项目放进同一个工作区</h2>
        <p>可以同时打开多个本地 Git 仓库；每个项目管理自己的 Worktree、Diff、项目目录和终端。</p>
        {error && <div className="inline-error">{error}</div>}
        <button className="primary-button" type="button" onClick={() => void chooseRepository()}>
          <Icon name="workspace" size={16} />选择 Git 仓库
        </button>
        <small>Worktree 与终端只在本机运行，不会把路径或 Diff 发送到远程 Hub。</small>
      </div>
    )
  }

  return (
    <div className="workspace-view">
      {error && <div className="inline-error workspace-error">{error}</div>}

      <div className="workspace-workbench">
        {leftPanelOpen ? (
          <aside className="workspace-side panel">
            <div className="panel-heading">
              <div>
                <h3>项目</h3>
                <p>{projects.length} 个本地仓库</p>
              </div>
              <div className="workspace-panel-actions">
                <button
                  className="icon-button workspace-panel-collapse"
                  type="button"
                  onClick={() => setLeftPanelOpen(false)}
                  title="收起项目栏"
                  aria-label="收起项目栏"
                >
                  <Icon name="chevron-right" size={14} className="rotate-180" />
                </button>
                <button
                  className={`icon-button workspace-panel-refresh${loading ? ' active' : ''}`}
                  type="button"
                  onClick={() => void openProject(repoPath, selectedPath)}
                  disabled={loading || !repoPath}
                  title="刷新当前项目"
                  aria-label="刷新当前项目"
                >
                  <Icon name="refresh" size={14} />
                </button>
                <button className="mini-button" type="button" onClick={() => void chooseRepository()} disabled={loading}>
                  <Icon name="plus" size={13} />添加
                </button>
              </div>
            </div>
            <div className="workspace-project-list">
              {projects.map((project) => {
                const projectProcessing = agents.some((agent) => (
                  streamingStateByAgent.has(agent.id)
                  && project.worktrees.some((worktree) => agentMatchesWorkdir(agent, worktree.path))
                ))
                return (
                <div
                  key={project.repoPath}
                  className={`workspace-project-item${project.repoPath === activeRepoPath ? ' active' : ''}`}
                >
                  <button
                    className="workspace-project-button"
                    type="button"
                    onClick={() => selectProject(project)}
                    title={project.repoPath}
                  >
                    <span className="workspace-project-mark"><Icon name="workspace" size={15} /></span>
                    <span className="workspace-project-copy">
                      <strong>{project.repoName}</strong>
                      <code>{project.repoPath}</code>
                    </span>
                    {projectProcessing && (
                      <span className="workspace-project-processing" title="有任务正在处理">
                        <span className="processing-spinner" />
                      </span>
                    )}
                    <small title={`${project.worktrees.length} 个 Worktree`}>{project.worktrees.length}</small>
                  </button>
                  <button
                    className="workspace-project-remove"
                    type="button"
                    onClick={() => removeProject(project)}
                    title="从列表移除（不删除磁盘文件）"
                    aria-label={`从列表移除 ${project.repoName}`}
                  >
                    <Icon name="close" size={12} />
                  </button>
                </div>
                )
              })}
              {projects.length === 0 && <div className="workspace-project-empty">还没有打开的项目</div>}
            </div>
            <div className="panel-heading workspace-worktrees-heading">
              <div>
                <h3>Worktrees</h3>
                <p>{workspace ? `${workspace.repoName} · ${workspace.worktrees.length} 个` : '选择一个项目'}</p>
              </div>
              <button className="mini-button" type="button" onClick={openCreate} disabled={!workspace}>
                <Icon name="plus" size={13} />新建
              </button>
            </div>
            <div className="worktree-list">
              {workspace?.worktrees.map((worktree) => {
                const active = worktree.path === selectedPath
                const worktreeAgents = agents.filter((agent) => agentMatchesWorkdir(agent, worktree.path))
                const ownsSessions = worktreeAgents.length > 0
                const selectedAgentInWorktree = Boolean(selectedAgentId && worktreeAgents.some((agent) => agent.id === selectedAgentId))
                const worktreeProcessing = worktreeAgents.some((agent) => streamingStateByAgent.has(agent.id))
                const worktreeHubSessions = worktreeAgents.flatMap((agent) => (
                  (sessionsByAgent[agent.id] ?? [])
                    .filter((session) => !session.nativeHistory)
                    .map((session) => ({ agent, session }))
                ))
                const worktreeNativeSessions = worktreeAgents.flatMap((agent) => (
                  (nativeSessionsByAgent[agent.id] ?? []).map((session) => ({ agent, session }))
                ))
                const openSessionFor = (agentId: string, open: () => Promise<void>) => {
                  if (!active) selectWorktree(worktree)
                  if (agentId === selectedAgentId) void open()
                  else void selectAgent(agentId, { keepPage: true }).then(open)
                }
                return (
                  <div key={worktree.path} className={`workspace-worktree-group${active ? ' active' : ''}`}>
                    <div className="workspace-worktree-head">
                      <button
                        type="button"
                        className="worktree-item"
                        onClick={() => selectWorktree(worktree)}
                      >
                        <span className={`status-dot ${worktree.dirty ? '' : 'online'}`} />
                        <span className="worktree-copy">
                          <span className="worktree-title">
                            <strong>{displayBranch(worktree)}</strong>
                            {worktree.isMain && <em>主</em>}
                            {worktree.isCurrent && <em>当前</em>}
                            {worktreeProcessing && <em className="worktree-processing"><span className="processing-spinner" />处理中</em>}
                          </span>
                          <small className={worktree.dirty ? 'dirty' : 'clean'}>
                            {changeSummary(worktree)} <b>{shortHead(worktree.head)}</b>
                          </small>
                          <code title={worktree.path}>{worktree.path}</code>
                        </span>
                      </button>
                      {ownsSessions && (
                        <button
                          className={`worktree-new-chat${selectedAgentInWorktree && !activeSessionId ? ' active' : ''}`}
                          type="button"
                          onClick={() => {
                            if (!active) selectWorktree(worktree)
                            const target = worktreeAgents.find((agent) => agent.id === selectedAgentId) ?? worktreeAgents[0]
                            if (!target) return
                            if (target.id === selectedAgentId) newSession()
                            else void selectAgent(target.id, { keepPage: true }).then(() => newSession())
                          }}
                          disabled={!ownsSessions}
                          title="新建对话"
                          aria-label={`在 ${displayBranch(worktree)} 新建对话`}
                        >
                          <Icon name="plus" size={14} />
                        </button>
                      )}
                    </div>
                    {ownsSessions && (
                      <div className="worktree-sessions" aria-label="当前分支会话">
                        {worktreeHubSessions.map(({ agent, session }) => {
                          const processing = streamingStateByAgent.get(agent.id)?.sessionId === session.id
                          const sessionActive = selectedAgentId === agent.id && activeSessionId === session.id
                          const title = session.title || '未命名会话'
                          return (
                          <div key={`hub-${agent.id}-${session.id}`} className="worktree-session-row">
                            <button
                              type="button"
                              className={`worktree-session${sessionActive ? ' active' : ''}${processing ? ' processing' : ''}`}
                              onClick={() => openSessionFor(agent.id, () => openSession(session.id))}
                              title={worktreeAgents.length > 1 ? `${agent.name} · ${title}` : title}
                            >
                              <span className="worktree-session-dot" />
                              <span className="worktree-session-title">{title}</span>
                              {processing && <span className="worktree-session-processing"><span className="processing-spinner" />处理中</span>}
                            </button>
                            <button
                              type="button"
                              className="worktree-session-delete"
                              onClick={() => setDeleteTarget({ kind: 'hub', session })}
                              disabled={processing}
                              title={processing ? '请先停止当前回复' : '删除会话'}
                              aria-label={`删除会话 ${title}`}
                            >
                              <Icon name="trash" size={12} />
                            </button>
                          </div>
                          )
                        })}
                        {worktreeNativeSessions.map(({ agent, session }) => {
                          const processing = streamingStateByAgent.get(agent.id)?.nativeSessionId === session.id
                          const sessionActive = selectedAgentId === agent.id && (sessionsByAgent[agent.id] ?? []).some((item) => (
                            item.id === activeSessionId && item.nativeHistory && item.nativeSessionId === session.id
                          ))
                          const title = session.title || session.id
                          return (
                          <div key={`native-${agent.id}-${session.id}`} className="worktree-session-row">
                            <button
                              type="button"
                              className={`worktree-session${sessionActive ? ' active' : ''}${processing ? ' processing' : ''}`}
                              onClick={() => openSessionFor(agent.id, () => openNativeSession(session))}
                              title={worktreeAgents.length > 1 ? `${agent.name} · ${title}` : title}
                            >
                              <span className="worktree-session-dot native" />
                              <span className="worktree-session-title">{title}</span>
                              {processing && <span className="worktree-session-processing"><span className="processing-spinner" />处理中</span>}
                            </button>
                            {session.deletable !== false && (
                              <button
                                type="button"
                                className="worktree-session-delete"
                                onClick={() => setDeleteTarget({ kind: 'native', session })}
                                disabled={processing}
                                title={processing ? '请先停止当前回复' : '删除本地会话'}
                                aria-label={`删除会话 ${title}`}
                              >
                                <Icon name="trash" size={12} />
                              </button>
                            )}
                          </div>
                          )
                        })}
                      </div>
                    )}
                  </div>
                )
              })}
              {!workspace && <div className="workspace-project-empty">选择项目查看 Worktree</div>}
            </div>
          </aside>
        ) : (
          <aside className="workspace-side-rail panel" aria-label="项目栏已收起">
            <button
              className="icon-button workspace-rail-button"
              type="button"
              onClick={() => setLeftPanelOpen(true)}
              title="展开项目栏"
              aria-label="展开项目栏"
            >
              <Icon name="chevron-right" size={15} />
            </button>
            <span className="workspace-rail-mark"><Icon name="workspace" size={17} /></span>
            <span className="workspace-rail-label">项目</span>
          </aside>
        )}

        <section className="workspace-center">
          {selectedWorktree ? (
            <>
              <header className="workspace-detail-head panel">
                <div className="workspace-detail-title">
                  <div className="workspace-detail-name-row">
                    <span className="workspace-detail-branch-mark"><Icon name="git-branch" size={16} /></span>
                    <h2>{displayBranch(selectedWorktree)}</h2>
                    {selectedWorktree.isMain && <em>主 Worktree</em>}
                    <span className="workspace-detail-path" title={selectedWorktree.path}>{selectedWorktree.path}</span>
                  </div>
                  <div className="workspace-detail-meta">
                    <span className={`workspace-detail-chip ${selectedWorktree.dirty ? 'dirty' : 'clean'}`}>
                      <span className={`status-dot ${selectedWorktree.dirty ? '' : 'online'}`} />
                      {changeSummary(selectedWorktree)}
                    </span>
                    {((selectedWorktree.ahead ?? 0) > 0 || (selectedWorktree.behind ?? 0) > 0) && (
                      <span className="workspace-detail-chip sync" title="与上游分支的同步状态">
                        {(selectedWorktree.ahead ?? 0) > 0 && <b>↑ {selectedWorktree.ahead}</b>}
                        {(selectedWorktree.behind ?? 0) > 0 && <b>↓ {selectedWorktree.behind}</b>}
                      </span>
                    )}
                  </div>
                </div>
                <div className="workspace-detail-actions">
                  <button
                    className="primary-button"
                    type="button"
                    onClick={() => onQuickStart(selectedWorktree.path)}
                    title="为当前 Worktree 启动 Agent"
                  >
                    <Icon name="play" size={15} />启动 Agent
                  </button>
                  <button
                    className={`secondary-button${terminalOpen ? ' active' : ''}`}
                    type="button"
                    onClick={() => {
                      if (terminalOpen) {
                        setTerminalOpen(false)
                      } else {
                        setTerminalMounted(true)
                        setTerminalOpen(true)
                      }
                    }}
                    title={terminalOpen ? '返回对话' : '打开终端'}
                  >
                    <Icon name="terminal" size={15} />{terminalOpen ? '对话' : '终端'}
                  </button>
                  <button
                    className={`secondary-button${rightPanelOpen ? ' active' : ''}`}
                    type="button"
                    onClick={() => setRightPanelOpen((open) => !open)}
                    title={rightPanelOpen ? '收起变更侧栏' : '显示变更侧栏'}
                  >
                    <Icon name="workspace" size={15} />变更
                  </button>
                  {!selectedWorktree.isMain && mainWorktree && (
                    <button
                      className="secondary-button"
                      type="button"
                      onClick={() => setMergeOpen(true)}
                      title="合并到主 Worktree"
                    >
                      <Icon name="merge" size={15} />合并
                    </button>
                  )}
                </div>
              </header>

              {mergeResult && (
                <div className={`merge-result ${mergeResult.ok ? 'success' : mergeResult.conflict ? 'conflict' : 'error'}`}>
                  <div>
                    <strong>{mergeResult.message}</strong>
                    {mergeResult.conflictFiles.length > 0 && (
                      <span>冲突文件：{mergeResult.conflictFiles.join('、')}</span>
                    )}
                  </div>
                  {mergeResult.conflict && (
                    <button className="danger-button compact" type="button" onClick={() => void abortMerge()}>
                      中止合并
                    </button>
                  )}
                </div>
              )}

              <div className="workspace-center-body">
                <div className={`workspace-center-pane${terminalOpen ? ' is-hidden' : ''}`}>
                  <ChatView
                    workspaceMode
                    workdir={selectedWorktree.path}
                    changedFiles={conversationChangedFiles}
                    onBeforeSend={beforeConversationSend}
                    onAfterSend={afterConversationSend}
                    onOpenChanges={openWorkspaceChanges}
                    turnChanges={turnChanges}
                    onUndoTurnChange={undoTurnChange}
                    onApplyFile={(path) => applyWorkspaceChange(path)}
                    onRejectFile={(path) => void rejectWorkspaceChange(path)}
                    onApplyAll={() => applyWorkspaceChange()}
                    onRejectAll={() => void rejectWorkspaceChange()}
                    reviewBusy={reviewBusy}
                    onQuickStart={() => onQuickStart(selectedWorktree.path)}
                  />
                </div>
                {terminalMounted && (
                  <div className={`workspace-center-pane workspace-terminal-pane${terminalOpen ? '' : ' is-hidden'}`}>
                    <TerminalPane
                      cwd={selectedWorktree.path}
                      active={terminalOpen}
                      onClose={() => setTerminalOpen(false)}
                    />
                  </div>
                )}
              </div>

              {!selectedWorktree.isMain && (
                <button
                  className="worktree-remove-link"
                  type="button"
                  onClick={() => setRemoveTarget(selectedWorktree)}
                >
                  <Icon name="trash" size={13} />移除这个 Worktree（保留分支）
                </button>
              )}
            </>
          ) : (
            <div className="workspace-placeholder panel">选择一个 Worktree 开始对话。</div>
          )}
        </section>

        {rightPanelOpen && selectedWorktree && (
          <aside className="workspace-right" style={{ width: rightPanelWidth }}>
            <div
              className="workspace-right-resize"
              role="separator"
              tabIndex={0}
              aria-orientation="vertical"
              aria-label="调整右侧面板宽度"
              title="拖动调整宽度，双击收起"
              onPointerDown={startRightResize}
              onKeyDown={resizeRightPanelWithKeyboard}
              onDoubleClick={() => setRightPanelOpen(false)}
            />
            <div className="workspace-right-panel panel">
              <WorkspaceInspector
                key={selectedWorktree.path}
                worktree={selectedWorktree}
                diff={diff}
                diffLoading={diffLoading}
                openFileRequest={changeRequest}
                onRefreshDiff={() => void loadDiff(selectedWorktree.path)}
                onClosePanel={() => setRightPanelOpen(false)}
              />
            </div>
          </aside>
        )}
      </div>
      {createOpen && workspace && (
        <Modal
          title="新建隔离 Worktree"
          subtitle={`将基于 ${workspace.repoName} 创建一个独立目录和分支，不会改动当前工作区。`}
          onClose={() => { if (!createBusy) setCreateOpen(false) }}
        >
          <div className="workspace-form">
            <label className="field">
              <span>新分支名</span>
              <input
                autoFocus
                value={branchName}
                onChange={(event) => setBranchName(event.target.value)}
                placeholder="feature/agent-worktree"
              />
              <small>允许斜杠；桌面端会生成安全的目录名。分支名会经过 Git 校验。</small>
            </label>
            <label className="field">
              <span>基线引用（可选）</span>
              <input
                value={baseRef}
                onChange={(event) => setBaseRef(event.target.value)}
                placeholder="留空使用当前 HEAD"
                list="workspace-branches"
              />
              <datalist id="workspace-branches">
                {branchSuggestions.map((branch) => <option key={branch} value={branch} />)}
              </datalist>
            </label>
            {createError && <div className="inline-error">{createError}</div>}
            <div className="modal-actions">
              <button className="secondary-button" type="button" onClick={() => setCreateOpen(false)} disabled={createBusy}>取消</button>
              <button className="primary-button" type="button" onClick={() => void submitCreate()} disabled={createBusy}>
                <Icon name="plus" size={15} />{createBusy ? '创建中…' : '创建 Worktree'}
              </button>
            </div>
          </div>
        </Modal>
      )}

      {removeTarget && workspace && (
        <ConfirmDialog
          title="移除 Worktree"
          message={`确定移除 ${displayBranch(removeTarget)} 吗？`}
          detail={`目录 ${removeTarget.path} 将被删除，但 Git 分支会保留。未提交改动会阻止删除。`}
          confirmLabel="移除 Worktree"
          onClose={() => setRemoveTarget(null)}
          onConfirm={async () => {
            await removeGitWorktree(removeTarget.path)
            await openProject(workspace.repoPath)
          }}
        />
      )}

      {mergeOpen && selectedWorktree && mainWorktree && (
        <ConfirmDialog
          title="合并到主 Worktree"
          message={`将 ${displayBranch(selectedWorktree)} 合并到 ${displayBranch(mainWorktree)}？`}
          detail="合并前会检查主 Worktree 是否干净。发生冲突时不会自动解决或覆盖，你可以解决或中止合并。"
          confirmLabel="开始合并"
          tone="primary"
          icon="merge"
          onClose={() => setMergeOpen(false)}
          onConfirm={submitMerge}
        />
      )}
      {deleteTarget && (
        <ConfirmDialog
          title={deleteTarget.kind === 'native' ? '删除本地会话' : '删除会话'}
          message={`确定删除${deleteTarget.kind === 'native' ? '本地会话' : ''}“${deleteTarget.session.title || '未命名会话'}”吗？`}
          detail={deleteTarget.kind === 'native'
            ? '该 Agent 的本地会话文件将被永久删除，无法恢复。'
            : '会话内容和执行记录将被永久删除，无法恢复。'}
          confirmLabel="删除会话"
          onClose={() => setDeleteTarget(null)}
          onConfirm={() => deleteTarget.kind === 'native'
            ? deleteNativeSession(deleteTarget.session)
            : deleteSession(deleteTarget.session.id)}
        />
      )}
    </div>
  )
}
