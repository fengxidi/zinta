import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  CUSTOM_THEMES_STORAGE_KEY,
  THEME_STORAGE_KEY,
  customThemeKey,
} from '../lib/themes'
import { useAppStore } from './useAppStore'

const storage = new Map<string, string>()
const setProperty = vi.fn()
const removeProperty = vi.fn()
const root = { dataset: {} as Record<string, string>, style: { setProperty, removeProperty } }

beforeEach(() => {
  storage.clear()
  setProperty.mockClear()
  removeProperty.mockClear()
  root.dataset = {}
  vi.stubGlobal('window', {
    localStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => { storage.set(key, value) },
    },
    matchMedia: () => ({ matches: false }),
  })
  vi.stubGlobal('document', { documentElement: root })
  useAppStore.setState({ theme: 'graphite', customThemes: [] })
})

afterEach(() => {
  vi.unstubAllGlobals()
  useAppStore.setState({ theme: 'graphite', customThemes: [] })
})

describe('custom theme store', () => {
  it('creates, names, persists, and applies multiple custom themes', () => {
    const firstTheme = useAppStore.getState().createCustomTheme({
      name: '夜航蓝',
      colors: { background: '#101827', surface: '#1b2a42', text: '#edf4ff', accent: '#3b82f6' },
    })
    const secondTheme = useAppStore.getState().createCustomTheme({
      name: '奶油白',
      colors: { background: '#f4efe4', surface: '#fffdf8', text: '#26231d', accent: '#b45309' },
    })
    const state = useAppStore.getState()
    expect(state.customThemes.map((item) => item.name)).toEqual(['夜航蓝', '奶油白'])
    expect(state.theme).toBe(secondTheme)
    expect(firstTheme).not.toBe(secondTheme)
    expect(storage.get(THEME_STORAGE_KEY)).toBe(secondTheme)
    expect(JSON.parse(storage.get(CUSTOM_THEMES_STORAGE_KEY) || '{}').themes).toHaveLength(2)
    expect(setProperty).toHaveBeenCalledWith('--bg', '#f4efe4')
    expect(root.dataset.theme).toBe(secondTheme)
    expect(root.dataset.mode).toBe('light')
  })

  it('updates a preset and applies its new colors', () => {
    const created = useAppStore.getState().createCustomTheme({
      name: '夜航蓝',
      colors: { background: '#101827', surface: '#1b2a42', text: '#edf4ff', accent: '#3b82f6' },
    })
    const id = useAppStore.getState().customThemes[0].id
    const updated = useAppStore.getState().updateCustomTheme(id, {
      name: '深空紫',
      colors: { background: '#171122', surface: '#251b38', text: '#f4edff', accent: '#9161ff' },
    })
    const state = useAppStore.getState()
    expect(updated).toBe(customThemeKey(id))
    expect(created).toBe(customThemeKey(id))
    expect(state.theme).toBe(customThemeKey(id))
    expect(state.customThemes[0].name).toBe('深空紫')
    expect(state.customThemes[0].colors.background).toBe('#171122')
    expect(setProperty).toHaveBeenCalledWith('--bg', '#171122')
    expect(root.dataset.mode).toBe('dark')
  })

  it('rejects duplicate names and falls back to graphite after deleting the active preset', () => {
    const first = useAppStore.getState().createCustomTheme({
      name: '夜航蓝',
      colors: { background: '#101827', surface: '#1b2a42', text: '#edf4ff', accent: '#3b82f6' },
    })
    expect(() => useAppStore.getState().createCustomTheme({
      name: ' 夜航蓝 ',
      colors: { background: '#111111', surface: '#222222', text: '#ffffff', accent: '#ff5500' },
    })).toThrow('已有同名配色')

    const id = useAppStore.getState().customThemes[0].id
    useAppStore.getState().deleteCustomTheme(id)
    const state = useAppStore.getState()
    expect(state.customThemes).toHaveLength(0)
    expect(state.theme).toBe('graphite')
    expect(first).toBe(customThemeKey(id))
    expect(removeProperty).toHaveBeenCalledWith('--bg')
  })
})
