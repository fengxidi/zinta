import { describe, expect, it } from 'vitest'
import { changeSummary, diffFileLabel, displayBranch, shortHead, splitPatch } from './workspace'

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
    expect(diffFileLabel({ path: 'b.ts', oldPath: 'a.ts', status: 'R', additions: 1, deletions: 1, binary: false, untracked: false })).toBe('a.ts → b.ts')
    const sections = splitPatch('diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1 +1 @@\n-old\n+new\ndiff --git a/b.ts b/b.ts\n--- a/b.ts\n+++ b/b.ts\n@@ -0,0 +1 @@\n+new')
    expect(sections.map((item) => item.path)).toEqual(['a.ts', 'b.ts'])
    expect(sections[1].text).toContain('+new')
  })
})
