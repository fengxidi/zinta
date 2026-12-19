import type {
  Agent,
  GitDiffSnapshot,
  GitFileDiff,
  GitMergeResult,
  GitWorktree,
  GitWorkspace,
  ProjectDirectory,
  ProjectFile,
  TerminalExitEvent,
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

export function normalizeWorkspacePath(value: string): string {
  const raw = value.trim().replace(/\\/g, '/')
  if (!raw) return ''
  const absolute = raw.startsWith('/')
  const drive = /^[A-Za-z]:/.test(raw)
  const prefix = absolute ? '/' : drive ? `${raw.slice(0, 2).toLowerCase()}/` : ''
  const rest = drive ? raw.slice(2) : raw
  const parts: string[] = []
  for (const part of rest.split('/')) {
    if (!part || part === '.') continue
    if (part === '..') {
      if (parts.length > 0) parts.pop()
      continue
    }
    parts.push(part)
  }
  return `${prefix}${parts.join('/')}`
}

export function workspacePathsEqual(left: string, right: string): boolean {
  const normalizedLeft = normalizeWorkspacePath(left)
  const normalizedRight = normalizeWorkspacePath(right)
  if (!normalizedLeft || !normalizedRight) return false
  const windowsPath = /^[a-z]:\//.test(normalizedLeft) && /^[a-z]:\//.test(normalizedRight)
  return windowsPath
    ? normalizedLeft.toLowerCase() === normalizedRight.toLowerCase()
    : normalizedLeft === normalizedRight
}

export function agentMatchesWorkdir(
  agent: Pick<Agent, 'conn'>,
  workdir: string,
): boolean {
  const configured = agent.conn?.native?.workdir
  return typeof configured === 'string' && workspacePathsEqual(configured, workdir)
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

export interface FileTreeNode<T> {
  name: string
  path: string
  kind: 'directory' | 'file'
  children: FileTreeNode<T>[]
  data?: T
}

const fileNameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

function sortFileTree<T>(nodes: FileTreeNode<T>[]): void {
  nodes.sort((left, right) => {
    if (left.kind !== right.kind) return left.kind === 'directory' ? -1 : 1
    return fileNameCollator.compare(left.name, right.name)
  })
  for (const node of nodes) sortFileTree(node.children)
}

export function buildFileTree<T>(items: Array<{ path: string; data: T }>): FileTreeNode<T>[] {
  const roots: FileTreeNode<T>[] = []
  const directories = new Map<string, FileTreeNode<T>>()

  for (const item of items) {
    const parts = item.path.split('/').filter(Boolean)
    if (parts.length === 0) continue
    let children = roots
    let currentPath = ''
    parts.forEach((part, index) => {
      currentPath = currentPath ? `${currentPath}/${part}` : part
      if (index === parts.length - 1) {
        children.push({ name: part, path: currentPath, kind: 'file', children: [], data: item.data })
        return
      }
      let directory = directories.get(currentPath)
      if (!directory) {
        directory = { name: part, path: currentPath, kind: 'directory', children: [] }
        directories.set(currentPath, directory)
        children.push(directory)
      }
      children = directory.children
    })
  }

  sortFileTree(roots)
  return roots
}

export type DiffLineKind = 'meta' | 'hunk' | 'add' | 'del' | 'context' | 'note'

export interface DiffLine {
  kind: DiffLineKind
  oldLine: number | null
  newLine: number | null
  text: string
}

const HUNK_HEADER = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/

export function parseDiffLines(patch: string, maxLines = Number.POSITIVE_INFINITY): DiffLine[] {
  if (!patch || maxLines <= 0) return []
  let rawLines: string[]
  if (Number.isFinite(maxLines)) {
    const limit = Math.max(0, Math.floor(maxLines))
    rawLines = patch.split('\n', limit + 1)
    if (patch.endsWith('\n') && rawLines.length <= limit) rawLines.pop()
    rawLines = rawLines.slice(0, limit)
  } else {
    rawLines = patch.endsWith('\n') ? patch.slice(0, -1).split('\n') : patch.split('\n')
  }
  const result: DiffLine[] = []
  let oldLine: number | null = null
  let newLine: number | null = null

  for (const line of rawLines) {
    const hunk = line.match(HUNK_HEADER)
    if (hunk) {
      oldLine = Number(hunk[1])
      newLine = Number(hunk[2])
      result.push({ kind: 'hunk', oldLine: null, newLine: null, text: line })
      continue
    }
    if (
      line.startsWith('diff --git ') ||
      line.startsWith('index ') ||
      line.startsWith('new file mode ') ||
      line.startsWith('deleted file mode ') ||
      line.startsWith('similarity index ') ||
      line.startsWith('rename from ') ||
      line.startsWith('rename to ') ||
      line.startsWith('--- ') ||
      line.startsWith('+++ ') ||
      line.startsWith('Binary files ') ||
      line.startsWith('GIT binary patch')
    ) {
      oldLine = null
      newLine = null
      result.push({ kind: 'meta', oldLine: null, newLine: null, text: line })
      continue
    }
    if (line.startsWith('\\')) {
      result.push({ kind: 'note', oldLine: null, newLine: null, text: line })
      continue
    }
    if (line.startsWith('+')) {
      result.push({ kind: 'add', oldLine: null, newLine, text: line })
      newLine = newLine === null ? null : newLine + 1
      continue
    }
    if (line.startsWith('-')) {
      result.push({ kind: 'del', oldLine, newLine: null, text: line })
      oldLine = oldLine === null ? null : oldLine + 1
      continue
    }
    if (line.startsWith(' ')) {
      result.push({ kind: 'context', oldLine, newLine, text: line })
      oldLine = oldLine === null ? null : oldLine + 1
      newLine = newLine === null ? null : newLine + 1
      continue
    }
    result.push({ kind: 'meta', oldLine: null, newLine: null, text: line })
  }

  return result
}

export interface WorkspaceApi {
  open: (repoPath: string) => Promise<GitWorkspace>
  createWorktree: (repoPath: string, branch: string, base?: string) => Promise<GitWorktree>
  removeWorktree: (path: string, force?: boolean) => Promise<void>
  diff: (path: string) => Promise<GitDiffSnapshot>
  combinedDiff: (path: string) => Promise<GitFileDiff>
  fileDiff: (path: string, filePath: string, untracked: boolean) => Promise<GitFileDiff>
  listDirectory: (worktreePath: string, relativePath: string) => Promise<ProjectDirectory>
  readFile: (worktreePath: string, relativePath: string) => Promise<ProjectFile>
  merge: (sourcePath: string, targetPath: string) => Promise<GitMergeResult>
  abortMerge: (targetPath: string) => Promise<void>
  startTerminal: (
    cwd: string,
    onOutput: (event: TerminalOutputEvent) => void,
    onExit: (event: TerminalExitEvent) => void,
  ) => Promise<TerminalStartResult>
  writeTerminal: (id: string, data: string) => Promise<void>
  resizeTerminal: (id: string, cols: number, rows: number) => Promise<void>
  stopTerminal: (id: string) => Promise<void>
}

export type { GitWorkspace, GitWorktree, GitDiffSnapshot, GitMergeResult }
