import type {
  GitDiffSnapshot,
  GitMergeResult,
  GitWorktree,
  GitWorkspace,
  TerminalOutputEvent,
  TerminalStartResult,
} from '../types'

export interface PatchSection {
  path: string
  text: string
}

export function displayBranch(worktree: Pick<GitWorktree, 'branch' | 'isDetached'>): string {
  if (worktree.isDetached || worktree.branch === 'HEAD') return 'detached HEAD'
  return worktree.branch || 'unknown'
}

export function shortHead(head: string): string {
  return head.trim().slice(0, 8) || '—'
}

export function changeSummary(worktree: Pick<GitWorktree, 'dirty' | 'changedFiles' | 'ahead' | 'behind'>): string {
  if (!worktree.dirty) {
    if (worktree.ahead || worktree.behind) {
      const parts = []
      if (worktree.ahead) parts.push(`领先 ${worktree.ahead}`)
      if (worktree.behind) parts.push(`落后 ${worktree.behind}`)
      return parts.join(' · ')
    }
    return '工作区干净'
  }
  return `${worktree.changedFiles} 个文件有变更`
}

export function diffFileLabel(file: GitDiffSnapshot['files'][number]): string {
  if (file.oldPath && file.oldPath !== file.path) return `${file.oldPath} → ${file.path}`
  return file.path
}

export function splitPatch(patch: string): PatchSection[] {
  if (!patch.trim()) return []
  const starts: number[] = []
  const matcher = /^diff --git a\/(.+?) b\/(.+)$/gm
  let match: RegExpExecArray | null
  while ((match = matcher.exec(patch)) !== null) starts.push(match.index)
  if (starts.length === 0) return [{ path: '变更', text: patch }]
  return starts.map((start, index) => {
    const end = starts[index + 1] ?? patch.length
    const text = patch.slice(start, end).trimEnd()
    const header = text.split('\n', 1)[0] ?? ''
    const path = header.replace(/^diff --git a\//, '').split(' b/')[0] || '变更'
    return { path, text }
  })
}

export interface WorkspaceApi {
  open: (repoPath: string) => Promise<GitWorkspace>
  createWorktree: (repoPath: string, branch: string, base?: string) => Promise<GitWorktree>
  removeWorktree: (path: string, force?: boolean) => Promise<void>
  diff: (path: string) => Promise<GitDiffSnapshot>
  merge: (sourcePath: string, targetPath: string) => Promise<GitMergeResult>
  abortMerge: (targetPath: string) => Promise<void>
  startTerminal: (cwd: string) => Promise<TerminalStartResult>
  writeTerminal: (id: string, data: string) => Promise<void>
  resizeTerminal: (id: string, cols: number, rows: number) => Promise<void>
  stopTerminal: (id: string) => Promise<void>
  onTerminalOutput: (callback: (event: TerminalOutputEvent) => void) => Promise<() => void>
}

export type { GitWorkspace, GitWorktree, GitDiffSnapshot, GitMergeResult }
