import { useCallback, useEffect, useMemo, useState } from 'react'
import type { GitDiffSnapshot, GitMergeResult, GitWorktree, GitWorkspace } from '../types'
import {
  abortGitMerge,
  createGitWorktree,
  loadGitDiff,
  mergeGitWorktree,
  openGitWorkspace,
  pickDirectory,
  removeGitWorktree,
} from '../lib/tauri'
import { changeSummary, diffFileLabel, displayBranch, shortHead } from '../lib/workspace'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'
import { Modal } from './Modal'
import { TerminalPane } from './TerminalPane'

const REPO_STORAGE_KEY = 'agent-registry.desktop.workspace.repo'

interface WorkspaceViewProps {
  onQuickStart: (workdir: string) => void
  requestPath?: string
  requestToken?: number
}

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

export function WorkspaceView({ onQuickStart, requestPath, requestToken }: WorkspaceViewProps) {
  const [repoPath, setRepoPath] = useState(() => window.localStorage.getItem(REPO_STORAGE_KEY) ?? '')
  const [workspace, setWorkspace] = useState<GitWorkspace | null>(null)
  const [selectedPath, setSelectedPath] = useState('')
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

  const selectedWorktree = workspace?.worktrees.find((item) => item.path === selectedPath) ?? null
  const mainWorktree = workspace?.worktrees.find((item) => item.isMain) ?? null

  const loadDiff = useCallback(async (path: string) => {
    if (!path) {
      setDiff(null)
      return
    }
    setDiffLoading(true)
    try {
      setDiff(await loadGitDiff(path))
    } catch (err) {
      setError(errorText(err))
    } finally {
      setDiffLoading(false)
    }
  }, [])

  const loadWorkspace = useCallback(async (path: string, preferredPath?: string) => {
    const trimmed = path.trim()
    if (!trimmed) return
    setLoading(true)
    setError(null)
    try {
      const next = await openGitWorkspace(trimmed)
      const selected = next.worktrees.find((item) => item.path === preferredPath)
        ?? next.worktrees.find((item) => item.isCurrent)
        ?? next.worktrees[0]
      setWorkspace(next)
      setRepoPath(next.repoPath)
      window.localStorage.setItem(REPO_STORAGE_KEY, next.repoPath)
      setSelectedPath(selected?.path ?? '')
      setTerminalOpen(false)
      setMergeResult(null)
      await loadDiff(selected?.path ?? '')
    } catch (err) {
      setWorkspace(null)
      setSelectedPath('')
      setDiff(null)
      setError(errorText(err))
    } finally {
      setLoading(false)
    }
  }, [loadDiff])

  useEffect(() => {
    if (!requestPath && repoPath) void loadWorkspace(repoPath)
  }, [])

  useEffect(() => {
    if (requestPath) void loadWorkspace(requestPath)
  }, [requestToken])

  const openCreate = () => {
    setBranchName('')
    setBaseRef(selectedWorktree && !selectedWorktree.isDetached ? selectedWorktree.branch : '')
    setCreateError(null)
    setCreateOpen(true)
  }

  const chooseRepository = async () => {
    try {
      const picked = await pickDirectory()
      if (picked) await loadWorkspace(picked)
    } catch (err) {
      setError(errorText(err))
    }
  }

  const selectWorktree = (worktree: GitWorktree) => {
    setSelectedPath(worktree.path)
    setTerminalOpen(false)
    setMergeResult(null)
    void loadDiff(worktree.path)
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
      await loadWorkspace(workspace.repoPath, created.path)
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
      await loadWorkspace(workspace.repoPath, mainWorktree.path)
      setMergeResult(result)
    }
  }

  const abortMerge = async () => {
    if (!workspace || !mainWorktree) return
    try {
      await abortGitMerge(mainWorktree.path)
      setMergeResult(null)
      await loadWorkspace(workspace.repoPath, mainWorktree.path)
    } catch (err) {
      setError(errorText(err))
    }
  }

  const branchSuggestions = useMemo(() => {
    if (!workspace) return []
    return workspace.worktrees.map((item) => displayBranch(item)).filter((value) => value !== 'detached HEAD')
  }, [workspace])

  if (!workspace && !loading) {
    return (
      <div className="workspace-empty panel">
        <span className="workspace-empty-icon"><Icon name="workspace" size={30} /></span>
        <h2>把多个 Agent 放进隔离工作区</h2>
        <p>选择一个本地 Git 仓库。桌面端会列出 Worktree、展示 Diff、管理合并，并提供真实 PTY 终端。</p>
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
      <section className="workspace-top panel">
        <div className="workspace-repo">
          <span className="workspace-repo-mark"><Icon name="workspace" size={20} /></span>
          <div>
            <span className="chat-toolbar-kicker">LOCAL REPOSITORY</span>
            <strong>{workspace?.repoName ?? '读取仓库中…'}</strong>
            <code>{workspace?.repoPath || repoPath}</code>
          </div>
        </div>
        <div className="workspace-top-actions">
          {workspace && (
            <span className="tag"><Icon name="workspace" size={12} /> {workspace.worktrees.length} 个 Worktree</span>
          )}
          <button className="secondary-button" type="button" onClick={() => void chooseRepository()} disabled={loading}>
            <Icon name="edit" size={14} />切换仓库
          </button>
          <button className="secondary-button" type="button" onClick={() => void loadWorkspace(repoPath, selectedPath)} disabled={loading || !repoPath}>
            <Icon name="refresh" size={14} />{loading ? '刷新中…' : '刷新'}
          </button>
        </div>
      </section>

      {error && <div className="inline-error workspace-error">{error}</div>}

      <div className="workspace-grid">
        <aside className="workspace-side panel">
          <div className="panel-heading">
            <div>
              <h3>Worktrees</h3>
              <p>每个隔离目录对应一个分支</p>
            </div>
            <button className="mini-button" type="button" onClick={openCreate}>
              <Icon name="plus" size={13} />新建
            </button>
          </div>
          <div className="worktree-list">
            {workspace?.worktrees.map((worktree) => (
              <button
                key={worktree.path}
                type="button"
                className={`worktree-item${worktree.path === selectedPath ? ' active' : ''}`}
                onClick={() => selectWorktree(worktree)}
              >
                <span className={`status-dot ${worktree.dirty ? '' : 'online'}`} />
                <span className="worktree-copy">
                  <span className="worktree-title">
                    <strong>{displayBranch(worktree)}</strong>
                    {worktree.isMain && <em>主</em>}
                    {worktree.isCurrent && <em>当前</em>}
                  </span>
                  <small>{changeSummary(worktree)} · {shortHead(worktree.head)}</small>
                  <code>{worktree.path}</code>
                </span>
              </button>
            ))}
          </div>
        </aside>

        <section className="workspace-main panel">
          {selectedWorktree ? (
            <>
              <header className="workspace-detail-head">
                <div>
                  <span className="chat-toolbar-kicker">SELECTED WORKTREE</span>
                  <h2>{displayBranch(selectedWorktree)}</h2>
                  <code>{selectedWorktree.path}</code>
                </div>
                <div className="workspace-detail-actions">
                  <button className="primary-button" type="button" onClick={() => onQuickStart(selectedWorktree.path)}>
                    <Icon name="play" size={15} />在此启动 Agent
                  </button>
                  <button
                    className={`secondary-button${terminalOpen ? ' active' : ''}`}
                    type="button"
                    onClick={() => setTerminalOpen((open) => !open)}
                  >
                    <Icon name="terminal" size={15} />{terminalOpen ? '收起终端' : '打开终端'}
                  </button>
                  {!selectedWorktree.isMain && mainWorktree && (
                    <button className="secondary-button" type="button" onClick={() => setMergeOpen(true)}>
                      <Icon name="merge" size={15} />合并到主 Worktree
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

              {terminalOpen && (
                <TerminalPane cwd={selectedWorktree.path} onClose={() => setTerminalOpen(false)} />
              )}

              <div className="diff-head">
                <div>
                  <h3>工作区变更</h3>
                  <p>{diff?.clean ? '工作区干净，没有待查看变更。' : diff ? `${diff.files.length} 个文件待查看` : '正在读取 Diff…'}</p>
                </div>
                <div className="diff-summary">
                  {diff && !diff.clean && (
                    <>
                      <span className="diff-stat add">+{diff.files.reduce((sum, file) => sum + file.additions, 0)}</span>
                      <span className="diff-stat del">−{diff.files.reduce((sum, file) => sum + file.deletions, 0)}</span>
                    </>
                  )}
                  <button className="icon-button" type="button" onClick={() => void loadDiff(selectedWorktree.path)} aria-label="刷新 Diff" title="刷新 Diff">
                    <Icon name="refresh" size={15} />
                  </button>
                </div>
              </div>

              {diffLoading ? (
                <div className="workspace-placeholder">正在读取工作区变更…</div>
              ) : !diff || diff.clean ? (
                <div className="workspace-clean">
                  <span><Icon name="check" size={22} /></span>
                  <strong>没有未提交变更</strong>
                  <p>在这个 Worktree 中启动 Agent，修改完成后回到这里查看 Diff 并合并。</p>
                </div>
              ) : (
                <div className="diff-layout">
                  <div className="diff-files">
                    {diff.files.map((file) => (
                      <div className="diff-file-row" key={`${file.status}-${file.path}`}>
                        <span className={`diff-file-status status-${file.status.replace(/\s/g, '') || 'M'}`}>{file.status || 'M'}</span>
                        <div>
                          <strong>{diffFileLabel(file)}</strong>
                          <small>
                            {file.untracked ? '未跟踪' : file.binary ? '二进制文件' : `+${file.additions} / −${file.deletions}`}
                          </small>
                        </div>
                      </div>
                    ))}
                  </div>
                  <div className="diff-patch-wrap">
                    {diff.truncated && <div className="diff-truncated">Diff 超过 2 MiB，仅显示前 2 MiB。</div>}
                    <DiffPatch patch={diff.patch} />
                  </div>
                </div>
              )}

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
            <div className="workspace-placeholder">选择一个 Worktree 查看状态。</div>
          )}
        </section>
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
            await loadWorkspace(workspace.repoPath)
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
    </div>
  )
}

function DiffPatch({ patch }: { patch: string }) {
  if (!patch) return <div className="workspace-placeholder">没有可显示的文本 Diff。</div>
  return (
    <pre className="diff-patch">
      {patch.split('\n').map((line, index) => {
        let kind = 'context'
        if (line.startsWith('@@')) kind = 'hunk'
        else if (line.startsWith('diff --git') || line.startsWith('index ') || line.startsWith('--- ') || line.startsWith('+++ ')) kind = 'meta'
        else if (line.startsWith('+')) kind = 'add'
        else if (line.startsWith('-')) kind = 'del'
        return <span className={`diff-line ${kind}`} key={index}>{line}{'\n'}</span>
      })}
    </pre>
  )
}
