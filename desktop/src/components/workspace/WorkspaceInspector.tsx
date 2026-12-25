import { Fragment, useEffect, useMemo, useRef, useState } from 'react'
import type { CSSProperties, PointerEvent as ReactPointerEvent } from 'react'
import type {
  GitDiffFile,
  GitDiffSnapshot,
  GitFileDiff,
  GitWorktree,
  ProjectDirectory,
  ProjectEntry,
  ProjectFile,
} from '../../types'
import {
  listProjectDirectory,
  loadGitCombinedDiff,
  loadGitFileDiff,
  readProjectFile,
} from '../../lib/tauri'
import { useElementWidth } from '../../lib/layout'
import {
  buildFileTree,
  diffFileLabel,
  displayBranch,
  shortHead,
  type FileTreeNode,
} from '../../lib/workspace'
import { DiffViewer } from './DiffViewer'
import { FileContentViewer } from './FileContentViewer'
import { Icon } from '../Icon'

interface WorkspaceInspectorProps {
  worktree: GitWorktree
  diff: GitDiffSnapshot | null
  diffLoading: boolean
  openFileRequest?: { path: string | null; token: number } | null
  initialTab?: InspectorTab
  onTabChange?: (tab: InspectorTab) => void
  hideTabs?: boolean
  onRefreshDiff: () => void
  onClosePanel?: () => void
}

export type InspectorTab = 'changes' | 'files'

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

function statusCode(file: GitDiffFile): string {
  if (file.conflicted) return 'U'
  if (file.untracked) return '?'
  return file.status.replace(/\s/g, '') || 'M'
}

function statusGlyph(file: GitDiffFile): string {
  if (file.conflicted) return '!'
  if (file.untracked) return '?'
  return file.status.replace(/\s/g, '') || 'M'
}

function fileStateLabel(file: GitDiffFile): string {
  if (file.conflicted) return '存在冲突'
  if (file.untracked) return '未跟踪'
  if (file.indexStatus.trim() && file.worktreeStatus.trim()) return '部分暂存'
  if (file.indexStatus.trim()) return '已暂存'
  return '未暂存'
}

function countFiles(node: FileTreeNode<GitDiffFile>): number {
  if (node.kind === 'file') return 1
  return node.children.reduce((sum, child) => sum + countFiles(child), 0)
}

function clampExplorerWidth(value: number, containerWidth = 0): number {
  const fallbackMax = typeof window === 'undefined' ? 460 : Math.max(260, Math.min(460, window.innerWidth * 0.45))
  const max = containerWidth > 0
    ? Math.max(160, Math.min(fallbackMax, containerWidth - 6 - 260))
    : fallbackMax
  return Math.min(max, Math.max(160, value))
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`
}

export function WorkspaceInspector({
  worktree,
  diff,
  diffLoading,
  openFileRequest,
  initialTab,
  onTabChange,
  hideTabs = false,
  onRefreshDiff,
  onClosePanel,
}: WorkspaceInspectorProps) {
  const [tab, setTab] = useState<InspectorTab>(initialTab ?? 'changes')
  const [compactExplorerOpen, setCompactExplorerOpen] = useState(true)
  const [changeSearch, setChangeSearch] = useState('')
  const [projectSearch, setProjectSearch] = useState('')
  const [selectedDiffPath, setSelectedDiffPath] = useState<string | null>(null)
  const [collapsedDirs, setCollapsedDirs] = useState<Set<string>>(new Set())
  const [fileDiff, setFileDiff] = useState<GitFileDiff | null>(null)
  const [fileDiffLoading, setFileDiffLoading] = useState(false)
  const [fileDiffError, setFileDiffError] = useState<string | null>(null)
  const [combinedDiff, setCombinedDiff] = useState<GitFileDiff | null>(null)
  const [combinedDiffLoading, setCombinedDiffLoading] = useState(false)
  const [combinedDiffError, setCombinedDiffError] = useState<string | null>(null)

  const [projectRoot, setProjectRoot] = useState<ProjectDirectory | null>(null)
  const [projectChildren, setProjectChildren] = useState<Record<string, ProjectEntry[]>>({})
  const [projectTruncated, setProjectTruncated] = useState<Record<string, boolean>>({})
  const [projectExpanded, setProjectExpanded] = useState<Set<string>>(new Set())
  const [projectLoadingDirs, setProjectLoadingDirs] = useState<Set<string>>(new Set())
  const [projectLoading, setProjectLoading] = useState(false)
  const [projectError, setProjectError] = useState<string | null>(null)
  const [projectRevision, setProjectRevision] = useState(0)
  const [selectedProjectPath, setSelectedProjectPath] = useState('')
  const [projectFile, setProjectFile] = useState<ProjectFile | null>(null)
  const [projectFileLoading, setProjectFileLoading] = useState(false)
  const [projectFileError, setProjectFileError] = useState<string | null>(null)
  const [projectLoadedFor, setProjectLoadedFor] = useState('')
  const [explorerWidth, setExplorerWidth] = useState(() => {
    const stored = Number(window.localStorage.getItem('zinta.desktop.workspace.explorer-width'))
    return clampExplorerWidth(Number.isFinite(stored) && stored > 0 ? stored : 220)
  })
  const projectFileRequest = useRef(0)
  const [inspectorRef, containerWidth] = useElementWidth<HTMLElement>()
  const compactLayout = containerWidth > 0 && containerWidth < 480
  const effectiveExplorerWidth = compactLayout ? explorerWidth : clampExplorerWidth(explorerWidth, containerWidth)

  const files = useMemo(() => diff?.files ?? [], [diff])
  const filteredFiles = useMemo(() => {
    const query = changeSearch.trim().toLowerCase()
    return query ? files.filter((file) => file.path.toLowerCase().includes(query)) : files
  }, [changeSearch, files])
  const selectedFile = selectedDiffPath ? files.find((file) => file.path === selectedDiffPath) ?? null : null
  const selectedIndex = selectedFile ? files.findIndex((file) => file.path === selectedFile.path) : -1
  const viewingAll = selectedDiffPath === ''

  const changeTree = useMemo(
    () => buildFileTree(filteredFiles.map((file) => ({ path: file.path, data: file }))),
    [filteredFiles],
  )
  const totalAdditions = useMemo(() => files.reduce((sum, file) => sum + file.additions, 0), [files])
  const totalDeletions = useMemo(() => files.reduce((sum, file) => sum + file.deletions, 0), [files])
  const stagedCount = useMemo(() => files.filter((file) => !file.untracked && !file.conflicted && file.indexStatus.trim()).length, [files])
  const unstagedCount = useMemo(() => files.filter((file) => !file.untracked && !file.conflicted && file.worktreeStatus.trim()).length, [files])
  const untrackedCount = useMemo(() => files.filter((file) => file.untracked).length, [files])
  const conflictedCount = useMemo(() => files.filter((file) => file.conflicted).length, [files])
  const changedByPath = useMemo(() => new Map(files.map((file) => [file.path, file])), [files])
  const changedDirectories = useMemo(() => {
    const directories = new Set<string>()
    for (const file of files) {
      const parts = file.path.split('/')
      let current = ''
      for (let index = 0; index < parts.length - 1; index += 1) {
        current = current ? `${current}/${parts[index]}` : parts[index]
        directories.add(current)
      }
    }
    return directories
  }, [files])

  useEffect(() => {
    window.localStorage.setItem('zinta.desktop.workspace.explorer-width', String(Math.round(explorerWidth)))
  }, [explorerWidth])

  useEffect(() => {
    if (!openFileRequest) return
    setTab('changes')
    setSelectedDiffPath(openFileRequest.path ?? '')
  }, [openFileRequest?.token])

  useEffect(() => {
    if (initialTab) setTab(initialTab)
  }, [initialTab])

  useEffect(() => {
    onTabChange?.(tab)
  }, [tab])

  const startExplorerResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return
    event.preventDefault()
    const startX = event.clientX
    const startWidth = effectiveExplorerWidth
    const move = (moveEvent: PointerEvent) => {
      setExplorerWidth(clampExplorerWidth(startWidth + (moveEvent.clientX - startX), containerWidth))
    }
    const stop = () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', stop)
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', stop, { once: true })
  }

  const resizeExplorerWithKeyboard = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'ArrowLeft') {
      event.preventDefault()
      setExplorerWidth((width) => clampExplorerWidth(width - 20, containerWidth))
    } else if (event.key === 'ArrowRight') {
      event.preventDefault()
      setExplorerWidth((width) => clampExplorerWidth(width + 20, containerWidth))
    }
  }

  useEffect(() => {
    if (selectedDiffPath === null) {
      if (files.length > 0) setSelectedDiffPath(files[0].path)
      return
    }
    if (selectedDiffPath && files.length > 0 && !files.some((file) => file.path === selectedDiffPath)) {
      setSelectedDiffPath(files[0].path)
    }
  }, [files, selectedDiffPath])

  useEffect(() => {
    setFileDiffError(null)
    if (!selectedFile) {
      setFileDiff(null)
      setFileDiffLoading(false)
      return
    }
    let cancelled = false
    setFileDiffLoading(true)
    void loadGitFileDiff(worktree.path, selectedFile.path, selectedFile.untracked)
      .then((result) => {
        if (!cancelled) setFileDiff(result)
      })
      .catch((error) => {
        if (!cancelled) {
          setFileDiff(null)
          setFileDiffError(errorText(error))
        }
      })
      .finally(() => {
        if (!cancelled) setFileDiffLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [selectedFile, worktree.path])

  useEffect(() => {
    if (!viewingAll || !diff || diff.clean) {
      setCombinedDiff(null)
      setCombinedDiffLoading(false)
      setCombinedDiffError(null)
      return
    }
    let cancelled = false
    setCombinedDiffLoading(true)
    setCombinedDiffError(null)
    void loadGitCombinedDiff(worktree.path)
      .then((result) => {
        if (!cancelled) setCombinedDiff(result)
      })
      .catch((error) => {
        if (!cancelled) {
          setCombinedDiff(null)
          setCombinedDiffError(errorText(error))
        }
      })
      .finally(() => {
        if (!cancelled) setCombinedDiffLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [viewingAll, diff, worktree.path])

  useEffect(() => {
    if (tab !== 'files') return
    const loadKey = `${worktree.path}:${projectRevision}`
    if (projectLoadedFor === loadKey) return
    let cancelled = false
    setProjectLoading(true)
    setProjectError(null)
    setProjectChildren({})
    setProjectTruncated({})
    setProjectExpanded(new Set())
    void listProjectDirectory(worktree.path, '')
      .then((result) => {
        if (!cancelled) {
          setProjectRoot(result)
          setProjectLoadedFor(loadKey)
        }
      })
      .catch((error) => {
        if (!cancelled) {
          setProjectRoot(null)
          setProjectError(errorText(error))
        }
      })
      .finally(() => {
        if (!cancelled) setProjectLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [tab, worktree.path, projectRevision, projectLoadedFor])

  const switchTab = (next: InspectorTab) => {
    setTab(next)
    setCompactExplorerOpen(true)
  }

  const toggleChangeDirectory = (path: string) => {
    setCollapsedDirs((current) => {
      const next = new Set(current)
      if (next.has(path)) next.delete(path)
      else next.add(path)
      return next
    })
  }

  const toggleProjectDirectory = (entry: ProjectEntry) => {
    if (projectExpanded.has(entry.path)) {
      setProjectExpanded((current) => {
        const next = new Set(current)
        next.delete(entry.path)
        return next
      })
      return
    }
    setProjectExpanded((current) => new Set(current).add(entry.path))
    if (projectChildren[entry.path]) return
    setProjectLoadingDirs((current) => new Set(current).add(entry.path))
    void listProjectDirectory(worktree.path, entry.path)
      .then((result) => {
        setProjectChildren((current) => ({ ...current, [entry.path]: result.entries }))
        setProjectTruncated((current) => ({ ...current, [entry.path]: result.truncated }))
      })
      .catch((error) => setProjectError(errorText(error)))
      .finally(() => {
        setProjectLoadingDirs((current) => {
          const next = new Set(current)
          next.delete(entry.path)
          return next
        })
      })
  }

  const selectProjectFile = (entry: ProjectEntry) => {
    const request = projectFileRequest.current + 1
    projectFileRequest.current = request
    setSelectedProjectPath(entry.path)
    if (compactLayout) setCompactExplorerOpen(false)
    setProjectFileLoading(true)
    setProjectFileError(null)
    void readProjectFile(worktree.path, entry.path)
      .then((result) => {
        if (projectFileRequest.current === request) setProjectFile(result)
      })
      .catch((error) => {
        if (projectFileRequest.current === request) {
          setProjectFile(null)
          setProjectFileError(errorText(error))
        }
      })
      .finally(() => {
        if (projectFileRequest.current === request) setProjectFileLoading(false)
      })
  }

  const refreshProject = () => {
    setSelectedProjectPath('')
    setProjectFile(null)
    setProjectFileError(null)
    setProjectRevision((value) => value + 1)
  }

  const navigateFile = (delta: number) => {
    const navigable = changeSearch.trim() ? filteredFiles : files
    if (navigable.length === 0) return
    const currentIndex = selectedFile ? navigable.findIndex((file) => file.path === selectedFile.path) : -1
    const nextIndex = currentIndex < 0
      ? (delta > 0 ? 0 : navigable.length - 1)
      : (currentIndex + delta + navigable.length) % navigable.length
    setSelectedDiffPath(navigable[nextIndex].path)
  }

  const openDiffForProjectFile = () => {
    const changed = changedByPath.get(selectedProjectPath)
    if (!changed) return
    setSelectedDiffPath(changed.path)
    setTab('changes')
    if (compactLayout) setCompactExplorerOpen(false)
  }

  const projectQuery = projectSearch.trim().toLowerCase()
  const matchesProjectQuery = (entry: ProjectEntry): boolean => {
    if (!projectQuery) return true
    if (entry.path.toLowerCase().includes(projectQuery) || entry.name.toLowerCase().includes(projectQuery)) return true
    if (entry.kind !== 'directory') return false
    return Boolean(projectChildren[entry.path]?.some(matchesProjectQuery))
  }

  const renderChangeNodes = (nodes: FileTreeNode<GitDiffFile>[], depth = 0) => nodes.map((node) => {
    if (node.kind === 'directory') {
      const collapsed = collapsedDirs.has(node.path)
      return (
        <Fragment key={node.path}>
          <button
            className="workspace-tree-row is-directory"
            type="button"
            style={{ paddingLeft: 10 + depth * 16 }}
            aria-expanded={!collapsed}
            onClick={() => toggleChangeDirectory(node.path)}
          >
            <Icon name="chevron-right" size={13} className={collapsed ? '' : 'is-open'} />
            <Icon name="folder" size={14} />
            <span className="workspace-tree-name">{node.name}</span>
            <small>{countFiles(node)}</small>
          </button>
          {!collapsed && renderChangeNodes(node.children, depth + 1)}
        </Fragment>
      )
    }
    const file = node.data
    if (!file) return null
    return (
      <button
        className={`workspace-tree-row is-file${selectedDiffPath === file.path ? ' active' : ''}`}
        type="button"
        key={node.path}
        style={{ paddingLeft: 10 + depth * 16 }}
        aria-current={selectedDiffPath === file.path ? 'true' : undefined}
        onClick={() => { setSelectedDiffPath(file.path); if (compactLayout) setCompactExplorerOpen(false) }}
        title={`${diffFileLabel(file)} · ${fileStateLabel(file)}`}
      >
        <span className={`workspace-tree-status status-${statusCode(file)}`}>{statusGlyph(file)}</span>
        <span className="workspace-tree-name">{node.name}</span>
        <small>{file.binary ? 'BIN' : file.untracked ? 'NEW' : `+${file.additions} −${file.deletions}`}</small>
      </button>
    )
  })

  const renderProjectEntries = (entries: ProjectEntry[], depth = 0) => entries.map((entry) => {
    if (entry.kind === 'directory') {
      const expanded = Boolean(projectQuery) || projectExpanded.has(entry.path)
      const changed = changedDirectories.has(entry.path)
      const loading = projectLoadingDirs.has(entry.path)
      const children = projectChildren[entry.path]
      const visibleChildren = projectQuery && children ? children.filter(matchesProjectQuery) : children
      return (
        <Fragment key={entry.path}>
          <button
            className="workspace-tree-row is-directory"
            type="button"
            style={{ paddingLeft: 10 + depth * 16 }}
            aria-expanded={expanded}
            onClick={() => toggleProjectDirectory(entry)}
          >
            <Icon name="chevron-right" size={13} className={expanded ? 'is-open' : ''} />
            <Icon name="folder" size={14} />
            <span className="workspace-tree-name">{entry.name}</span>
            {changed && <span className="workspace-tree-change-dot" title="目录中有 Git 变更" />}
          </button>
          {expanded && loading && (
            <div className="workspace-tree-loading" style={{ paddingLeft: 42 + depth * 16 }}>正在读取…</div>
          )}
          {expanded && !loading && visibleChildren && visibleChildren.length === 0 && !projectQuery && (
            <div className="workspace-tree-loading" style={{ paddingLeft: 42 + depth * 16 }}>空目录</div>
          )}
          {expanded && !loading && visibleChildren && renderProjectEntries(visibleChildren, depth + 1)}
          {expanded && children && projectTruncated[entry.path] && (
            <div className="workspace-tree-loading" style={{ paddingLeft: 42 + depth * 16 }}>仅显示前 500 项</div>
          )}
        </Fragment>
      )
    }

    const changed = changedByPath.get(entry.path)
    const selected = selectedProjectPath === entry.path
    return (
      <button
        className={`workspace-tree-row is-file${selected ? ' active' : ''}`}
        type="button"
        key={entry.path}
        style={{ paddingLeft: 10 + depth * 16 }}
        aria-current={selected ? 'true' : undefined}
        onClick={() => selectProjectFile(entry)}
        title={`${entry.path}${entry.size !== undefined ? ` · ${formatBytes(entry.size)}` : ''}`}
      >
        {changed
          ? <span className={`workspace-tree-status status-${statusCode(changed)}`}>{statusGlyph(changed)}</span>
          : <span className="workspace-tree-file-icon"><Icon name="file" size={14} /></span>}
        <span className="workspace-tree-name">{entry.name}</span>
        {entry.symlink && <small>LINK</small>}
      </button>
    )
  })

  const selectionReady = selectedDiffPath !== null
  const viewerTitle = !selectionReady
    ? '正在读取差异'
    : viewingAll
      ? '全部变更'
      : selectedFile
        ? diffFileLabel(selectedFile)
        : '文件差异'
  const viewerSubtitle = !selectionReady
    ? '正在读取工作区变更…'
    : viewingAll
      ? `${files.length} 个文件 · ${diff?.branch || displayBranch(worktree)}`
      : selectedFile
        ? `${fileStateLabel(selectedFile)} · ${selectedFile.path}`
        : ''
  const viewerPatch = !selectionReady ? '' : viewingAll ? combinedDiff?.patch ?? '' : fileDiff?.patch ?? ''
  const viewerAdditions = !selectionReady ? 0 : viewingAll ? combinedDiff?.additions ?? totalAdditions : fileDiff?.additions
  const viewerDeletions = !selectionReady ? 0 : viewingAll ? combinedDiff?.deletions ?? totalDeletions : fileDiff?.deletions
  const viewerBinary = !selectionReady ? false : viewingAll ? combinedDiff?.binary ?? false : fileDiff?.binary ?? selectedFile?.binary ?? false
  const viewerTruncated = !selectionReady ? false : viewingAll ? combinedDiff?.truncated ?? false : fileDiff?.truncated ?? false
  const viewerLoading = !selectionReady ? diffLoading : viewingAll ? combinedDiffLoading : fileDiffLoading
  const viewerError = !selectionReady ? null : viewingAll ? combinedDiffError : fileDiffError

  const selectedProjectChanged = changedByPath.get(selectedProjectPath)

  return (
    <section ref={inspectorRef} className={`workspace-inspector${compactLayout ? ' is-compact' : ''}`}>
      <header className="workspace-inspector-head">
        {!hideTabs && (
          <div className="workspace-inspector-tabs">
            <button
              className={`workspace-inspector-tab${tab === 'changes' ? ' active' : ''}`}
              type="button"
              onClick={() => switchTab('changes')}
            >
              <Icon name="workspace" size={14} />
              项目变更
              <span className="workspace-tab-count">{files.length}</span>
            </button>
            <button
              className={`workspace-inspector-tab${tab === 'files' ? ' active' : ''}`}
              type="button"
              onClick={() => switchTab('files')}
            >
              <Icon name="folder" size={14} />
              项目目录
            </button>
          </div>
        )}
        <div className="workspace-git-context">
          <span className="workspace-git-branch" title="当前分支">
            <Icon name="git-branch" size={14} />
            <strong>{displayBranch(worktree)}</strong>
            <code>{shortHead(diff?.head || worktree.head)}</code>
          </span>
          {worktree.ahead !== undefined && <span className="workspace-git-sync">↑{worktree.ahead}</span>}
          {worktree.behind !== undefined && <span className="workspace-git-sync">↓{worktree.behind}</span>}
          {compactLayout && (
            <button
              className={`icon-button compact-icon workspace-tree-toggle${compactExplorerOpen ? ' active' : ''}`}
              type="button"
              onClick={() => setCompactExplorerOpen((open) => !open)}
              title={compactExplorerOpen ? '隐藏文件树' : '显示文件树'}
              aria-label={compactExplorerOpen ? '隐藏文件树' : '显示文件树'}
              aria-pressed={compactExplorerOpen}
            >
              <Icon name="panel" size={14} />
            </button>
          )}
          <button
            className="icon-button compact-icon"
            type="button"
            onClick={tab === 'changes' ? onRefreshDiff : refreshProject}
            title={tab === 'changes' ? '刷新 Git 变更' : '刷新项目目录'}
            aria-label={tab === 'changes' ? '刷新 Git 变更' : '刷新项目目录'}
          >
            <Icon name="refresh" size={14} />
          </button>
          {onClosePanel && (
            <button
              className="icon-button compact-icon workspace-panel-close"
              type="button"
              onClick={onClosePanel}
              title="收起右侧栏"
              aria-label="收起右侧栏"
            >
              <Icon name="close" size={14} />
            </button>
          )}
        </div>
      </header>

      {tab === 'changes' ? (
        !diff && diffLoading ? (
          <div className="workspace-placeholder">正在读取 Git 变更…</div>
        ) : diff?.clean ? (
          <div className="workspace-clean">
            <span><Icon name="check" size={22} /></span>
            <strong>没有未提交变更</strong>
            <p>切换到“项目目录”可以浏览当前 Worktree 中的文件，或启动 Agent 继续修改项目。</p>
          </div>
        ) : (
          <div
            className={`workspace-inspector-grid${compactLayout && !compactExplorerOpen ? ' compact-explorer-collapsed' : ''}`}
            style={{ '--explorer-width': `${effectiveExplorerWidth}px` } as CSSProperties}
          >
            <aside className="workspace-explorer">
              <div className="workspace-explorer-head">
                <span>CHANGES</span>
                <div>
                  <b>+{totalAdditions}</b>
                  <i>−{totalDeletions}</i>
                </div>
              </div>
              <label className="workspace-tree-search">
                <Icon name="search" size={13} />
                <input
                  value={changeSearch}
                  onChange={(event) => setChangeSearch(event.target.value)}
                  placeholder="筛选变更文件…"
                  aria-label="筛选变更文件"
                />
                {changeSearch && (
                  <button type="button" onClick={() => setChangeSearch('')} aria-label="清除筛选" title="清除筛选">
                    <Icon name="close" size={12} />
                  </button>
                )}
              </label>
              <div className="workspace-change-scopes">
                {conflictedCount > 0 && <span className="is-conflict">冲突 {conflictedCount}</span>}
                <span className="is-staged">已暂存 {stagedCount}</span>
                <span className="is-unstaged">未暂存 {unstagedCount}</span>
                <span className="is-untracked">未跟踪 {untrackedCount}</span>
              </div>
              <div className="workspace-tree">
                <button
                  className={`workspace-tree-row workspace-tree-all${viewingAll ? ' active' : ''}`}
                  type="button"
                  onClick={() => setSelectedDiffPath('')}
                >
                  <span className="workspace-tree-status status-M"><Icon name="workspace" size={12} /></span>
                  <span className="workspace-tree-name">全部变更</span>
                  <small>{files.length}</small>
                </button>
                {changeSearch && filteredFiles.length === 0
                  ? <div className="workspace-tree-loading">没有匹配的变更文件</div>
                  : renderChangeNodes(changeTree)}
              </div>
            </aside>
            <div
              className="workspace-explorer-resize"
              role="separator"
              tabIndex={0}
              aria-orientation="vertical"
              aria-label="调整变更文件栏宽度"
              title="拖动调整文件栏宽度，双击恢复默认"
              onPointerDown={startExplorerResize}
              onKeyDown={resizeExplorerWithKeyboard}
              onDoubleClick={() => setExplorerWidth(220)}
            />
            {viewerError ? (
              <div className="workspace-viewer-empty error">{viewerError}</div>
            ) : (
              <DiffViewer
                title={viewerTitle}
                subtitle={viewerSubtitle}
                patch={viewerPatch}
                additions={viewerAdditions}
                deletions={viewerDeletions}
                binary={viewerBinary}
                truncated={viewerTruncated}
                loading={viewerLoading}
                emptyMessage={diff?.clean ? '没有可显示的差异。' : '正在读取差异…'}
                onPrevious={() => navigateFile(-1)}
                onNext={() => navigateFile(1)}
                canPrevious={files.length > 0}
                canNext={files.length > 0}
              />
            )}
          </div>
        )
      ) : (
        <div
          className={`workspace-inspector-grid is-files${compactLayout && !compactExplorerOpen ? ' compact-explorer-collapsed' : ''}`}
          style={{ '--explorer-width': `${effectiveExplorerWidth}px` } as CSSProperties}
        >
          <aside className="workspace-explorer">
            <div className="workspace-explorer-head">
              <span>PROJECT</span>
              <small title={worktree.path}>{worktree.path}</small>
            </div>
            <label className="workspace-tree-search">
              <Icon name="search" size={13} />
              <input
                value={projectSearch}
                onChange={(event) => setProjectSearch(event.target.value)}
                placeholder="筛选项目文件…"
                aria-label="筛选项目文件"
              />
              {projectSearch && (
                <button type="button" onClick={() => setProjectSearch('')} aria-label="清除筛选" title="清除筛选">
                  <Icon name="close" size={12} />
                </button>
              )}
            </label>
            {projectError && <div className="inline-error workspace-tree-error">{projectError}</div>}
            <div className="workspace-tree">
              {projectLoading ? (
                <div className="workspace-tree-loading">正在读取项目目录…</div>
              ) : projectRoot ? (
                <>
                  {projectRoot.entries.length === 0 && <div className="workspace-tree-loading">目录为空</div>}
                  {projectQuery && projectRoot.entries.length > 0 && !projectRoot.entries.some(matchesProjectQuery) && (
                    <div className="workspace-tree-loading">没有匹配的项目文件</div>
                  )}
                  {renderProjectEntries(projectQuery ? projectRoot.entries.filter(matchesProjectQuery) : projectRoot.entries)}
                  {projectRoot.truncated && (
                    <div className="workspace-tree-loading">仅显示前 500 项</div>
                  )}
                </>
              ) : (
                <div className="workspace-tree-loading">无法读取项目目录</div>
              )}
            </div>
          </aside>
          <div
            className="workspace-explorer-resize"
            role="separator"
            tabIndex={0}
            aria-orientation="vertical"
            aria-label="调整项目目录栏宽度"
            title="拖动调整目录栏宽度，双击恢复默认"
            onPointerDown={startExplorerResize}
            onKeyDown={resizeExplorerWithKeyboard}
            onDoubleClick={() => setExplorerWidth(220)}
          />
          <FileContentViewer
            title={selectedProjectPath || '文件预览'}
            file={projectFile}
            loading={projectFileLoading}
            error={projectFileError}
            headerActions={selectedProjectChanged ? (
              <button className="workspace-viewer-toggle active" type="button" onClick={openDiffForProjectFile}>
                查看差异
              </button>
            ) : undefined}
          />
        </div>
      )}
    </section>
  )
}
