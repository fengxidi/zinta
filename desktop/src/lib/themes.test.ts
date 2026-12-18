import { afterEach, describe, expect, it, vi } from 'vitest'
import { initialTheme, normalizeTheme, THEME_OPTIONS, themeMode, themeOption } from './themes'

afterEach(() => vi.unstubAllGlobals())

describe('theme catalog', () => {
  it('provides three dark and three light palettes', () => {
    expect(THEME_OPTIONS).toHaveLength(6)
    expect(THEME_OPTIONS.filter((item) => item.mode === 'dark')).toHaveLength(3)
    expect(THEME_OPTIONS.filter((item) => item.mode === 'light')).toHaveLength(3)
  })

  it('migrates legacy dark/light values', () => {
    expect(normalizeTheme('dark')).toBe('graphite')
    expect(normalizeTheme('light')).toBe('paper')
    expect(normalizeTheme('midnight')).toBe('midnight')
    expect(normalizeTheme('unknown')).toBe('graphite')
  })

  it('restores the saved theme and falls back to the system preference', () => {
    vi.stubGlobal('window', {
      localStorage: { getItem: () => 'mist' },
      matchMedia: () => ({ matches: false }),
    })
    expect(initialTheme()).toBe('mist')

    vi.stubGlobal('window', {
      localStorage: { getItem: () => null },
      matchMedia: () => ({ matches: true }),
    })
    expect(initialTheme()).toBe('paper')
  })

  it('resolves the correct theme family', () => {
    expect(themeMode('midnight')).toBe('dark')
    expect(themeMode('plum')).toBe('dark')
    expect(themeMode('mist')).toBe('light')
    expect(themeMode('clay')).toBe('light')
    expect(themeOption('clay').name).toBe('砂岩橙')
  })
})
