import { describe, expect, it } from 'vitest'
import { normalizeModelOptions, withCurrentModel } from './agentModels'

describe('agent model options', () => {
  it('normalizes, labels and deduplicates adapter model options', () => {
    expect(normalizeModelOptions([
      { value: 'openwebui/gemini-4-carbon', provider: 'openwebui' },
      { value: 'openwebui/gemini-4-carbon', label: 'duplicate' },
      { value: ' deepseek-v4.1-flash ' },
      { value: '' },
      null,
    ])).toEqual([
      { value: 'openwebui/gemini-4-carbon', label: 'openwebui / gemini-4-carbon', provider: 'openwebui' },
      { value: 'deepseek-v4.1-flash', label: 'deepseek-v4.1-flash' },
    ])
  })

  it('keeps a legacy configured model selectable until discovery catches up', () => {
    const discovered = [{ value: 'openwebui/gemini-4-carbon', label: 'openwebui / gemini-4-carbon' }]
    expect(withCurrentModel(discovered, 'openwebui/gemini-4-carbon')).toBe(discovered)
    expect(withCurrentModel(discovered, 'legacy-model')[0]).toEqual({ value: 'legacy-model', label: 'legacy-model（当前配置）' })
  })
})
