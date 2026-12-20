import { describe, expect, it } from 'vitest'
import {
  DEFAULT_QUICK_PROMPTS,
  QUICK_PROMPTS_STORAGE_KEY,
  loadQuickPrompts,
  normalizeQuickPrompts,
  saveQuickPrompts,
} from './quickPrompts'

describe('quick prompts', () => {
  it('returns defaults when nothing has been saved', () => {
    expect(loadQuickPrompts({ getItem: () => null, setItem: () => undefined })).toEqual(DEFAULT_QUICK_PROMPTS)
  })

  it('normalizes, deduplicates and limits custom prompts to three', () => {
    expect(normalizeQuickPrompts(['  第一项 ', '第二项', '', '第一项', '第三项', '第四项'])).toEqual(['第一项', '第二项', '第三项'])
  })

  it('loads and saves custom prompts', () => {
    let stored = ''
    const storage = {
      getItem: (key: string) => key === QUICK_PROMPTS_STORAGE_KEY ? stored : null,
      setItem: (_key: string, value: string) => { stored = value },
    }
    const saved = saveQuickPrompts(storage, ['检查日志', '运行测试'])
    expect(saved).toEqual(['检查日志', '运行测试'])
    expect(loadQuickPrompts(storage)).toEqual(['检查日志', '运行测试'])
  })
})
