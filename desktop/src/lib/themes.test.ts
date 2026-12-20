import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  CUSTOM_THEMES_STORAGE_KEY,
  DEFAULT_CUSTOM_COLORS,
  THEME_OPTIONS,
  THEME_STORAGE_KEY,
  contrastRatio,
  customThemeCssVariables,
  customThemeKey,
  customThemeMode,
  customThemeOption,
  deriveCustomThemeTokens,
  initialTheme,
  normalizeCustomThemeColors,
  normalizeHexColor,
  normalizeTheme,
  parseCustomThemes,
  suggestCustomThemeName,
  themeMode,
  themeOption,
  type CustomThemePreset,
} from './themes'

afterEach(() => vi.unstubAllGlobals())

const customPreset: CustomThemePreset = {
  id: 'night-blue',
  name: '夜航蓝',
  colors: { background: '#101827', surface: '#1b2a42', text: '#edf4ff', accent: '#3b82f6' },
  createdAt: '2026-12-20T00:00:00.000Z',
  updatedAt: '2026-12-20T00:00:00.000Z',
}

describe('theme catalog', () => {
  it('provides sixteen distinct dark and light built-in palettes', () => {
    expect(THEME_OPTIONS).toHaveLength(16)
    expect(THEME_OPTIONS.filter((item) => item.mode === 'dark')).toHaveLength(7)
    expect(THEME_OPTIONS.filter((item) => item.mode === 'light')).toHaveLength(9)
    expect(new Set(THEME_OPTIONS.map((item) => item.id)).size).toBe(16)
    for (const option of THEME_OPTIONS) {
      expect(option.palette).toHaveLength(3)
      for (const color of option.palette) expect(color).toMatch(/^#[0-9a-f]{6}$/)
    }
  })

  it('migrates legacy dark/light values', () => {
    expect(normalizeTheme('dark')).toBe('graphite')
    expect(normalizeTheme('light')).toBe('paper')
    expect(normalizeTheme('midnight')).toBe('midnight')
    expect(normalizeTheme('electro')).toBe('electro')
    expect(normalizeTheme('unknown')).toBe('graphite')
  })

  it('restores built-in and custom selections and falls back to the system preference', () => {
    vi.stubGlobal('window', {
      localStorage: { getItem: () => 'mist' },
      matchMedia: () => ({ matches: false }),
    })
    expect(initialTheme()).toBe('mist')

    vi.stubGlobal('window', {
      localStorage: { getItem: (key: string) => key === THEME_STORAGE_KEY ? customThemeKey(customPreset.id) : null },
      matchMedia: () => ({ matches: false }),
    })
    expect(initialTheme([customPreset])).toBe('custom:night-blue')

    vi.stubGlobal('window', {
      localStorage: { getItem: () => null },
      matchMedia: () => ({ matches: true }),
    })
    expect(initialTheme()).toBe('paper')
  })

  it('resolves built-in and custom theme families and display names', () => {
    expect(themeMode('midnight')).toBe('dark')
    expect(themeMode('dusk')).toBe('dark')
    expect(themeMode('electro')).toBe('dark')
    expect(themeMode('mist')).toBe('light')
    expect(themeMode('clay')).toBe('light')
    expect(themeMode('parchment')).toBe('light')
    expect(themeOption('clay').name).toBe('砂岩橙')
    expect(themeOption('cheese').name).toBe('芝士奶黄')
    expect(themeOption(customThemeKey(customPreset.id), [customPreset]).name).toBe('夜航蓝')
    expect(themeMode(customThemeKey(customPreset.id), [customPreset])).toBe('dark')
    expect(normalizeTheme(customThemeKey(customPreset.id), [customPreset])).toBe('custom:night-blue')
    expect(normalizeTheme(customThemeKey('missing'), [customPreset])).toBe('graphite')
  })
})

describe('custom theme colors', () => {
  it('normalizes hex values and rejects invalid input', () => {
    expect(normalizeHexColor('abc')).toBe('#aabbcc')
    expect(normalizeHexColor('#ABCDEF')).toBe('#abcdef')
    expect(normalizeHexColor('#12')).toBeNull()
    expect(normalizeHexColor('not-a-color')).toBeNull()
    expect(normalizeCustomThemeColors(DEFAULT_CUSTOM_COLORS)).toEqual(DEFAULT_CUSTOM_COLORS)
    expect(normalizeCustomThemeColors({ ...DEFAULT_CUSTOM_COLORS, background: 'oops' })).toBeNull()
  })

  it('derives light/dark modes and readable accent tokens', () => {
    expect(customThemeMode(DEFAULT_CUSTOM_COLORS)).toBe('light')
    expect(customThemeMode(customPreset.colors)).toBe('dark')
    expect(contrastRatio('#000000', '#ffffff')).toBeCloseTo(21, 1)

    const tokens = deriveCustomThemeTokens(DEFAULT_CUSTOM_COLORS)
    expect(tokens.mode).toBe('light')
    expect(tokens.contrast.accentOnSurface).toBeGreaterThanOrEqual(4.49)
    expect(tokens.contrast.accentInkOnFill).toBeGreaterThanOrEqual(4.5)
    expect(tokens.textSoft).toMatch(/^#[0-9a-f]{6}$/)
    expect(tokens.surface2).not.toBe(tokens.surface)

    const vars = customThemeCssVariables(DEFAULT_CUSTOM_COLORS)
    expect(vars['--bg']).toBe(DEFAULT_CUSTOM_COLORS.background)
    expect(vars['--surface']).toBe(DEFAULT_CUSTOM_COLORS.surface)
    expect(vars['--text']).toBe(DEFAULT_CUSTOM_COLORS.text)
    expect(vars['--accent-fill']).toBe(DEFAULT_CUSTOM_COLORS.accent)
    expect(vars['--accent-ink']).toMatch(/^#(?:000000|ffffff)$/)
  })

  it('builds custom theme options with four palette colors', () => {
    const option = customThemeOption(customPreset)
    expect(option.id).toBe('custom:night-blue')
    expect(option.icon).toBe('moon')
    expect(option.palette).toEqual([customPreset.colors.background, customPreset.colors.surface, customPreset.colors.text, customPreset.colors.accent])
    expect(option.preview.background).toBe(customPreset.colors.background)
  })

  it('sanitizes stored presets and suggests unique names', () => {
    const parsed = parseCustomThemes(JSON.stringify({
      version: 1,
      themes: [
        customPreset,
        { ...customPreset, name: '重复 ID' },
        { ...customPreset, id: 'bad id' },
        { ...customPreset, id: 'broken', colors: { ...customPreset.colors, text: 'nope' } },
      ],
    }))
    expect(parsed).toHaveLength(1)
    expect(parsed[0].name).toBe('夜航蓝')
    expect(parseCustomThemes('{invalid')).toEqual([])
    expect(CUSTOM_THEMES_STORAGE_KEY).toContain('customThemes')
    expect(suggestCustomThemeName([customPreset])).toBe('我的配色')
    expect(suggestCustomThemeName([customPreset, { ...customPreset, id: 'mine', name: '我的配色' }])).toBe('我的配色 2')
  })
})
