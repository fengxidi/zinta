import { describe, expect, it } from 'vitest'
import { featureDocs, getFeatureDoc, parseFeatureSections } from './featureDocs'

describe('desktop feature docs', () => {
  it('bundles a non-empty guide for every desktop feature page', () => {
    expect(featureDocs.map((doc) => doc.id)).toEqual(['chat', 'groups', 'projects', 'compare', 'workspace', 'agents', 'settings'])
    for (const doc of featureDocs) {
      expect(doc.content.length).toBeGreaterThan(120)
    }
    expect(getFeatureDoc('workspace').content).toContain('Worktree')
    expect(getFeatureDoc('groups').content).toContain('纯文本')
    expect(getFeatureDoc('projects').content).toContain('负责人')
    expect(getFeatureDoc('compare').content).toContain('并行运行')
  })

  it('routes legacy API Keys and unknown pages to a valid guide', () => {
    expect(getFeatureDoc('keys').id).toBe('settings')
    expect(getFeatureDoc('unknown').id).toBe('chat')
  })

  it('splits feature sections by h2 headings', () => {
    const sections = parseFeatureSections('intro\n## 快速开始\nIntro\n## 对话\nBody A\n## 群聊\nBody B\n')
    expect(sections).toEqual({ chat: 'Body A', groups: 'Body B' })
  })
})
