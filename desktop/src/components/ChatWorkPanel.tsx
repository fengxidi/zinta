import { useEffect, useState } from 'react'
import type { GitDiffSnapshot, GitWorktree } from '../types'
import { loadGitDiff, openGitWorkspace } from '../lib/tauri'
import { workspacePathsEqual } from '../lib/workspace'
import { Icon } from './Icon'
import { WorkspaceInspector, type InspectorTab } from './workspace/WorkspaceInspector'

interface ChatWorkPanelProps {
  workdir: string
  tab: InspectorTab
  openFileRequest?: { path: string | null; token: number } | null
  onClosePanel: () => void
}

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

export function ChatWorkPanel({ workdir, tab, openFileRequest, onClosePanel }: ChatWorkPanelProps) {
  const [worktree, setWorktree] = useState<GitWorktree | null>(null)
  const [diff, setDiff] = useState<GitDiffSnapshot | null>(null)
  const [loading, setLoading] = useState(false)
  const [diffLoading, setDiffLoading] = useState(false)
  const [error, setError] = useState('')
  const [revision, setRevision] = useState(0)

  useEffect(() => {
    let cancelled = false
    setWorktree(null)
    setDiff(null)
    setError('')
    if (!workdir) {
      setLoading(false)
      return () => { cancelled = true }
    }
    setLoading(true)
    void openGitWorkspace(workdir)
      .then((workspace) => {
        if (cancelled) return
        const current = workspace.worktrees.find((item) => workspacePathsEqual(item.path, workspace.repoPath))
          ?? workspace.worktrees.find((item) => item.isCurrent)
          ?? workspace.worktrees[0]
          ?? null
        if (!current) throw new Error('当前工作目录不是可用的 Git Worktree。')
        setWorktree(current)
        setDiffLoading(true)
        return loadGitDiff(current.path).then((snapshot) => {
          if (!cancelled) setDiff(snapshot)
        })
      })
      .catch((reason) => {
        if (!cancelled) setError(errorText(reason))
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false)
          setDiffLoading(false)
        }
      })
    return () => { cancelled = true }
  }, [workdir, revision])

  const refreshDiff = () => {
    if (!worktree) return
    setDiffLoading(true)
    void loadGitDiff(worktree.path)
      .then((snapshot) => setDiff(snapshot))
      .catch((reason) => setError(errorText(reason)))
      .finally(() => setDiffLoading(false))
  }

  if (!workdir) {
    return (
      <div className="chat-work-empty">
        <Icon name="folder" size={24} />
        <strong>当前 Agent 未配置工作目录</strong>
        <span>配置工作目录后可以浏览项目文件与 Git 变更。</span>
      </div>
    )
  }

  if (loading && !worktree) {
    return <div className="chat-work-empty"><span className="processing-spinner" />正在读取项目目录…</div>
  }

  if (error && !worktree) {
    return (
      <div className="chat-work-empty error">
        <Icon name="workspace" size={24} />
        <strong>无法打开工作目录</strong>
        <span>{error}</span>
        <button className="secondary-button compact" type="button" onClick={() => setRevision((value) => value + 1)}>
          重试
        </button>
      </div>
    )
  }

  if (!worktree) return null

  return (
    <div className="chat-work-panel">
      {error && <div className="inline-error chat-work-error">{error}</div>}
      <WorkspaceInspector
        worktree={worktree}
        diff={diff}
        diffLoading={diffLoading}
        openFileRequest={openFileRequest}
        initialTab={tab}
        hideTabs
        onRefreshDiff={refreshDiff}
        onClosePanel={onClosePanel}
      />
    </div>
  )
}
