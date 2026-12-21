import { describe, expect, it } from 'vitest'
import { filterModelOptions, humanizeModelName, modelPresentation, normalizeModelOptions, withCurrentModel } from './agentModels'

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

  it('separates provider metadata and presents readable model names', () => {
    expect(humanizeModelName('deepseek-v4.1-flash')).toBe('DeepSeek V4.1 Flash')
    expect(modelPresentation({ value: 'openwebui/deepseek-v4.1-flash', label: 'openwebui / deepseek-v4.1-flash', provider: 'openwebui' })).toEqual({
      name: 'DeepSeek V4.1 Flash',
      provider: 'openwebui',
    })
    expect(modelPresentation({ value: 'deepseek-v4.1-flash', label: 'DeepSeek V4.1 Flash' })).toEqual({
      name: 'DeepSeek V4.1 Flash',
      provider: '',
    })
    expect(modelPresentation({ value: 'openai/gpt-5.4' })).toEqual({ name: 'GPT 5.4', provider: 'openai' })
    expect(modelPresentation({ value: 'legacy-model', label: 'legacy-model（当前配置）' })).toEqual({ name: 'Legacy Model', provider: '' })
  })

  it('filters models by name, provider, and raw value', () => {
    const models = [
      { value: 'openwebui/claude-opus-4.7', label: 'openwebui / claude-opus-4.7', provider: 'openwebui' },
      { value: 'openwebui/deepseek-v4.1-flash', label: 'openwebui / deepseek-v4.1-flash', provider: 'openwebui' },
    ]
    expect(filterModelOptions(models, 'deepseek').map((item) => item.value)).toEqual(['openwebui/deepseek-v4.1-flash'])
    expect(filterModelOptions(models, 'CLAUDE')).toHaveLength(1)
    expect(filterModelOptions(models, 'openwebui')).toHaveLength(2)
    expect(filterModelOptions(models, '')).toHaveLength(2)
  })
})
