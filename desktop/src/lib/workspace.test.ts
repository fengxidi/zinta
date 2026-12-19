import { describe, expect, it } from 'vitest'
import { agentMatchesWorkdir, buildFileTree, changeSummary, diffFileLabel, displayBranch, parseDiffLines, shortHead, splitPatch, workspacePathsEqual } from './workspace'

describe('workspace helpers', () => {
  it('formats detached and normal branches', () => {
    expect(displayBranch({ branch: 'feature/ui', isDetached: false })).toBe('feature/ui')
    expect(displayBranch({ branch: 'HEAD', isDetached: true })).toBe('detached HEAD')
  })

  it('shortens heads and summarizes changes', () => {
    expect(shortHead('1234567890abcdef')).toBe('12345678')
    expect(changeSummary({ dirty: true, changedFiles: 3, ahead: 1 })).toBe('3 个文件有变更')
    expect(changeSummary({ dirty: false, changedFiles: 0, ahead: 2, behind: 1 })).toBe('领先 2 · 落后 1')
  })

  it('formats renamed files and splits a patch into sections', () => {
    expect(diffFileLabel({ path: 'b.ts', oldPath: 'a.ts', status: 'R', indexStatus: 'R', worktreeStatus: ' ', additions: 1, deletions: 1, binary: false, untracked: false, conflicted: false })).toBe('a.ts → b.ts')
    const sections = splitPatch('diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1 +1 @@\n-old\n+new\ndiff --git a/b.ts b/b.ts\n--- a/b.ts\n+++ b/b.ts\n@@ -0,0 +1 @@\n+new')
    expect(sections.map((item) => item.path)).toEqual(['a.ts', 'b.ts'])
    expect(sections[1].text).toContain('+new')
  })

  it('matches agents only when their workdir is the active workspace', () => {
    expect(workspacePathsEqual('/repo/', '/repo')).toBe(true)
    expect(workspacePathsEqual('/repo/./wt/../wt', '/repo/wt')).toBe(true)
    expect(workspacePathsEqual('C:\\Repo\\wt', 'c:/repo/wt')).toBe(true)
    expect(workspacePathsEqual('/repo/a', '/repo/b')).toBe(false)
    expect(agentMatchesWorkdir({ conn: { mode: 'http-direct', native: { workdir: '/repo/' } } }, '/repo')).toBe(true)
    expect(agentMatchesWorkdir({ conn: { mode: 'http-direct', native: { workdir: '/other' } } }, '/repo')).toBe(false)
  })

  it('builds a directory-first natural tree', () => {
    const tree = buildFileTree([
      { path: 'src/file10.ts', data: 10 },
      { path: 'src/file2.ts', data: 2 },
      { path: 'README.md', data: 0 },
    ])
    expect(tree.map((node) => node.name)).toEqual(['src', 'README.md'])
    expect(tree[0].children.map((node) => node.name)).toEqual(['file2.ts', 'file10.ts'])
  })

  it('parses unified diff lines with old and new line numbers', () => {
    const lines = parseDiffLines('diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2,2 +2,2 @@\n old\n-old\n+new\n tail')
    expect(lines.map((line) => line.kind)).toEqual(['meta', 'meta', 'meta', 'hunk', 'context', 'del', 'add', 'context'])
    expect(lines[4]).toMatchObject({ oldLine: 2, newLine: 2 })
    expect(lines[5]).toMatchObject({ oldLine: 3, newLine: null })
    expect(lines[6]).toMatchObject({ oldLine: null, newLine: 3 })
    expect(lines[7]).toMatchObject({ oldLine: 4, newLine: 4 })
    expect(parseDiffLines('diff --git a/a b/a\n@@ -1 +1 @@\n-old\n+new', 3)).toHaveLength(3)
  })
})
