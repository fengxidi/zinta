export type ThemeMode = 'dark' | 'light'
export type BuiltInTheme =
  | 'graphite'
  | 'midnight'
  | 'plum'
  | 'dusk'
  | 'obsidian'
  | 'neon'
  | 'electro'
  | 'paper'
  | 'mist'
  | 'clay'
  | 'cheese'
  | 'crimson'
  | 'pepper'
  | 'sprout'
  | 'parchment'
  | 'klein'
export type Theme = BuiltInTheme | `custom:${string}`

export interface ThemeOption {
  id: Theme
  name: string
  mode: ThemeMode
  description: string
  icon: 'sun' | 'moon'
  preview: {
    background: string
    sidebar: string
    accent: string
    surface: string
  }
  palette: string[]
}

export interface CustomThemeColors {
  background: string
  surface: string
  text: string
  accent: string
}

export interface CustomThemePreset {
  id: string
  name: string
  colors: CustomThemeColors
  createdAt: string
  updatedAt: string
}

export interface CustomThemeInput {
  name: string
  colors: CustomThemeColors
}

export interface CustomThemeContrast {
  textOnBackground: number
  textOnSurface: number
  accentOnBackground: number
  accentOnSurface: number
  accentInkOnFill: number
}

export interface CustomThemeTokens {
  mode: ThemeMode
  background: string
  surface: string
  surface2: string
  surface3: string
  text: string
  textSoft: string
  muted: string
  faint: string
  accent: string
  accentBright: string
  accentFill: string
  accentFillHover: string
  accentInk: string
  secondary: string
  success: string
  warning: string
  danger: string
  codeText: string
  contrast: CustomThemeContrast
}

export const THEME_STORAGE_KEY = 'agent-registry.desktop.theme'
export const CUSTOM_THEMES_STORAGE_KEY = 'agent-registry.desktop.customThemes'
export const THEME_RUNTIME_STORAGE_KEY = 'agent-registry.desktop.themeRuntime'
export const CUSTOM_THEME_NAME_MAX_LENGTH = 24

export const DEFAULT_CUSTOM_COLORS: CustomThemeColors = {
  background: '#eef3f7',
  surface: '#ffffff',
  text: '#18222d',
  accent: '#2563eb',
}

export const THEME_OPTIONS: ThemeOption[] = [
  {
    id: 'graphite',
    name: '暖石墨',
    mode: 'dark',
    description: '暖灰分层与琥珀主色，适合长时间编码和终端监控。',
    icon: 'moon',
    preview: { background: '#20242b', sidebar: '#2a303a', accent: '#e8ae5a', surface: '#343b47' },
    palette: ['#20242b', '#f6f3ed', '#e8ae5a'],
  },
  {
    id: 'midnight',
    name: '深海蓝',
    mode: 'dark',
    description: '深海军蓝与清冷青色，适合专注分析和多 Agent 编排。',
    icon: 'moon',
    preview: { background: '#111b2b', sidebar: '#1b2b44', accent: '#70c9e8', surface: '#243956' },
    palette: ['#111b2b', '#f1f7ff', '#70c9e8'],
  },
  {
    id: 'plum',
    name: '暮光紫',
    mode: 'dark',
    description: '低饱和茄紫与玫瑰主色，层次柔和但保持清晰对比。',
    icon: 'moon',
    preview: { background: '#1f1a2a', sidebar: '#2f273c', accent: '#e7a0b7', surface: '#3a304a' },
    palette: ['#1f1a2a', '#f8f2fc', '#e7a0b7'],
  },
  {
    id: 'dusk',
    name: '落日丁香',
    mode: 'dark',
    description: '落日暖橙、电光丁香紫与樱花粉，浪漫柔和，氛围感十足。',
    icon: 'moon',
    preview: { background: '#1e1825', sidebar: '#292131', accent: '#e57c46', surface: '#33283b' },
    palette: ['#f28a54', '#a186ff', '#f4a7c2'],
  },
  {
    id: 'obsidian',
    name: '曜石电紫',
    mode: 'dark',
    description: '曜石深黑、银月冷白与电光紫罗兰，冷调克制，自带神秘感。',
    icon: 'moon',
    preview: { background: '#111217', sidebar: '#1d1f27', accent: '#895cff', surface: '#292b35' },
    palette: ['#111217', '#eef2fa', '#895cff'],
  },
  {
    id: 'neon',
    name: '荧光墨黑',
    mode: 'dark',
    description: '饱和黄、碳素墨黑与荧光橘，大胆高对比，一眼抓住视线。',
    icon: 'moon',
    preview: { background: '#14130f', sidebar: '#29231a', accent: '#ffd62e', surface: '#3a3020' },
    palette: ['#ffd62e', '#151515', '#ff6a1a'],
  },
  {
    id: 'electro',
    name: '生物电蓝',
    mode: 'dark',
    description: '生物电蓝、月光白与热力橘，科技感强，适配数据界面。',
    icon: 'moon',
    preview: { background: '#0b1726', sidebar: '#14273e', accent: '#1b7cff', surface: '#213650' },
    palette: ['#1b7cff', '#f4f7ff', '#ff7a30'],
  },
  {
    id: 'paper',
    name: '暖纸白',
    mode: 'light',
    description: '暖纸白背景与琥珀点缀，适合明亮环境和白天办公。',
    icon: 'sun',
    preview: { background: '#f2f0eb', sidebar: '#f7f4ee', accent: '#e6a853', surface: '#fffdf9' },
    palette: ['#f2f0eb', '#1d222a', '#e6a853'],
  },
  {
    id: 'mist',
    name: '雾海蓝',
    mode: 'light',
    description: '清冷雾白与海蓝主色，信息密集时依然清爽易读。',
    icon: 'sun',
    preview: { background: '#edf3f7', sidebar: '#f7fbfd', accent: '#3288b5', surface: '#fbfdff' },
    palette: ['#edf3f7', '#172632', '#3288b5'],
  },
  {
    id: 'clay',
    name: '砂岩橙',
    mode: 'light',
    description: '浅砂底色与陶土橙，适合偏暖的工作空间和展示环境。',
    icon: 'sun',
    preview: { background: '#f4ede5', sidebar: '#f8f1e9', accent: '#c56a43', surface: '#fffaf4' },
    palette: ['#f4ede5', '#2b211b', '#c56a43'],
  },
  {
    id: 'cheese',
    name: '芝士奶黄',
    mode: 'light',
    description: '芝士奶黄、糯米白与灵动绿，柔和干净，看着就很治愈。',
    icon: 'sun',
    preview: { background: '#f7e3a3', sidebar: '#fff9ed', accent: '#2dbe76', surface: '#fffdf8' },
    palette: ['#f7e3a3', '#fff9ed', '#35c77b'],
  },
  {
    id: 'crimson',
    name: '纸白绯红',
    mode: 'light',
    description: '冷感纸白、科技炭黑与信号绯红，简洁干脆，视觉冲击力强。',
    icon: 'sun',
    preview: { background: '#f2f5f8', sidebar: '#fafbfd', accent: '#d72440', surface: '#ffffff' },
    palette: ['#f2f5f8', '#181c22', '#e12643'],
  },
  {
    id: 'pepper',
    name: '椒芽皇家',
    mode: 'light',
    description: '椒芽黄、皇家蓝与朱砂红，亮眼大气，气场很足。',
    icon: 'sun',
    preview: { background: '#f4e77b', sidebar: '#fbf4d4', accent: '#2445c7', surface: '#fffbec' },
    palette: ['#f4e77b', '#2445c7', '#c93d32'],
  },
  {
    id: 'sprout',
    name: '元气草木',
    mode: 'light',
    description: '草木鲜绿、柠檬亮黄与泡泡糖粉，清爽活泼，元气感拉满。',
    icon: 'sun',
    preview: { background: '#f7f3cf', sidebar: '#fdfbed', accent: '#40be70', surface: '#fffff5' },
    palette: ['#42b96b', '#f5ef57', '#ff7cad'],
  },
  {
    id: 'parchment',
    name: '羊皮抹茶',
    mode: 'light',
    description: '羊皮纸米、书卷浓黑与抹茶荧光绿，复古但不沉闷，带点新鲜感。',
    icon: 'sun',
    preview: { background: '#efe3c8', sidebar: '#faf4e9', accent: '#b8f53d', surface: '#fffaf0' },
    palette: ['#efe3c8', '#211d17', '#b8f53d'],
  },
  {
    id: 'klein',
    name: '杏沙克莱因',
    mode: 'light',
    description: '暖杏沙色、灰紫调与克莱因蓝，温柔之中又很有力量感。',
    icon: 'sun',
    preview: { background: '#ebd4bc', sidebar: '#f9f0e6', accent: '#1746c8', surface: '#fffaf4' },
    palette: ['#ebd4bc', '#6a5d78', '#1746c8'],
  },
]

const BUILT_IN_THEME_IDS = new Set<string>(THEME_OPTIONS.map((item) => item.id))
const CUSTOM_CSS_VARIABLES = [
  '--bg',
  '--surface',
  '--text',
  '--accent',
  '--accent-bright',
  '--accent-fill',
  '--accent-fill-hover',
  '--accent-ink',
  '--teal',
  '--success',
  '--warning',
  '--danger',
  '--code-text',
] as const

type Rgb = [number, number, number]

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value))
}

function hexToRgb(value: string): Rgb {
  const normalized = normalizeHexColor(value) ?? '#000000'
  return [
    Number.parseInt(normalized.slice(1, 3), 16),
    Number.parseInt(normalized.slice(3, 5), 16),
    Number.parseInt(normalized.slice(5, 7), 16),
  ]
}

function rgbToHex(rgb: Rgb): string {
  return `#${rgb.map((channel) => clamp(Math.round(channel), 0, 255).toString(16).padStart(2, '0')).join('')}`
}

function mixHex(first: string, second: string, firstWeight: number): string {
  const a = hexToRgb(first)
  const b = hexToRgb(second)
  const weight = clamp(firstWeight, 0, 1)
  return rgbToHex([
    a[0] * weight + b[0] * (1 - weight),
    a[1] * weight + b[1] * (1 - weight),
    a[2] * weight + b[2] * (1 - weight),
  ])
}

function relativeLuminance(color: string): number {
  const channels = hexToRgb(color).map((channel) => {
    const value = channel / 255
    return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * channels[0] + 0.7152 * channels[1] + 0.0722 * channels[2]
}

function roundRatio(value: number): number {
  return Math.round(value * 100) / 100
}

export function normalizeHexColor(value: string): string | null {
  const trimmed = value.trim()
  if (!trimmed) return null
  const prefixed = trimmed.startsWith('#') ? trimmed : `#${trimmed}`
  if (/^#[0-9a-f]{3}$/i.test(prefixed)) {
    return `#${prefixed.slice(1).split('').map((character) => character + character).join('').toLowerCase()}`
  }
  if (/^#[0-9a-f]{6}$/i.test(prefixed)) return prefixed.toLowerCase()
  return null
}

export function normalizeCustomThemeColors(value: unknown): CustomThemeColors | null {
  if (!value || typeof value !== 'object') return null
  const input = value as Record<string, unknown>
  const background = typeof input.background === 'string' ? normalizeHexColor(input.background) : null
  const surface = typeof input.surface === 'string' ? normalizeHexColor(input.surface) : null
  const text = typeof input.text === 'string' ? normalizeHexColor(input.text) : null
  const accent = typeof input.accent === 'string' ? normalizeHexColor(input.accent) : null
  if (!background || !surface || !text || !accent) return null
  return { background, surface, text, accent }
}

export function normalizeCustomThemeName(value: string): string {
  return value.trim().replace(/\s+/g, ' ').slice(0, CUSTOM_THEME_NAME_MAX_LENGTH)
}

export function contrastRatio(colorA: string, colorB: string): number {
  const first = relativeLuminance(colorA)
  const second = relativeLuminance(colorB)
  return (Math.max(first, second) + 0.05) / (Math.min(first, second) + 0.05)
}

function bestContrastText(background: string): '#000000' | '#ffffff' {
  return contrastRatio('#000000', background) >= contrastRatio('#ffffff', background)
    ? '#000000'
    : '#ffffff'
}

function ensureContrast(color: string, background: string, minimum: number): string {
  if (contrastRatio(color, background) >= minimum) return color
  const target = bestContrastText(background)
  for (let step = 1; step <= 20; step += 1) {
    const candidate = mixHex(target, color, step / 20)
    if (contrastRatio(candidate, background) >= minimum) return candidate
  }
  return target
}

export function customThemeMode(colors: CustomThemeColors): ThemeMode {
  return bestContrastText(colors.background) === '#000000' ? 'light' : 'dark'
}

function hoverAccent(accent: string): string {
  return relativeLuminance(accent) > 0.68
    ? mixHex('#000000', accent, 0.09)
    : mixHex('#ffffff', accent, 0.1)
}

export function deriveCustomThemeTokens(colors: CustomThemeColors): CustomThemeTokens {
  const safe = normalizeCustomThemeColors(colors) ?? DEFAULT_CUSTOM_COLORS
  const mode = customThemeMode(safe)
  const accent = ensureContrast(safe.accent, safe.surface, 4.5)
  const accentFill = safe.accent
  const accentFillHover = hoverAccent(accentFill)
  const accentInk = bestContrastText(accentFill)
  const accentBright = ensureContrast(safe.accent, safe.background, 3)
  const surface2 = mode === 'light'
    ? mixHex(safe.surface, safe.background, 0.86)
    : mixHex(safe.surface, safe.text, 0.86)
  const surface3 = mode === 'light'
    ? mixHex(safe.surface, safe.background, 0.72)
    : mixHex(safe.surface, safe.text, 0.74)
  const success = mode === 'light' ? '#39785d' : '#79c9b6'
  const warning = mode === 'light' ? '#9a650d' : '#f0bc72'
  const danger = mode === 'light' ? '#b33f47' : '#ff7e8b'
  return {
    mode,
    background: safe.background,
    surface: safe.surface,
    surface2,
    surface3,
    text: safe.text,
    textSoft: mixHex(safe.text, safe.background, 0.84),
    muted: mixHex(safe.text, safe.background, 0.69),
    faint: mixHex(safe.text, safe.background, 0.54),
    accent,
    accentBright,
    accentFill,
    accentFillHover,
    accentInk,
    secondary: accent,
    success,
    warning,
    danger,
    codeText: mode === 'light' ? '#f4f5f2' : '#f0f2f6',
    contrast: {
      textOnBackground: roundRatio(contrastRatio(safe.text, safe.background)),
      textOnSurface: roundRatio(contrastRatio(safe.text, safe.surface)),
      accentOnBackground: roundRatio(contrastRatio(accent, safe.background)),
      accentOnSurface: roundRatio(contrastRatio(accent, safe.surface)),
      accentInkOnFill: roundRatio(contrastRatio(accentInk, accentFill)),
    },
  }
}

export function customThemeCssVariables(colors: CustomThemeColors): Record<string, string> {
  const tokens = deriveCustomThemeTokens(colors)
  return {
    '--bg': tokens.background,
    '--surface': tokens.surface,
    '--text': tokens.text,
    '--accent': tokens.accent,
    '--accent-bright': tokens.accentBright,
    '--accent-fill': tokens.accentFill,
    '--accent-fill-hover': tokens.accentFillHover,
    '--accent-ink': tokens.accentInk,
    '--teal': tokens.secondary,
    '--success': tokens.success,
    '--warning': tokens.warning,
    '--danger': tokens.danger,
    '--code-text': tokens.codeText,
  }
}

export function customThemeKey(id: string): Theme {
  return `custom:${id}`
}

export function isCustomThemeId(value: string): value is `custom:${string}` {
  return value.startsWith('custom:') && value.length > 'custom:'.length
}

export function customThemePreset(theme: Theme, customThemes: CustomThemePreset[] = []): CustomThemePreset | null {
  if (!isCustomThemeId(theme)) return null
  return customThemes.find((item) => customThemeKey(item.id) === theme) ?? null
}

export function customThemeOption(preset: CustomThemePreset): ThemeOption {
  const tokens = deriveCustomThemeTokens(preset.colors)
  return {
    id: customThemeKey(preset.id),
    name: preset.name,
    mode: tokens.mode,
    description: '用户自定义配色，自动适配明暗层次和文字可读性。',
    icon: tokens.mode === 'light' ? 'sun' : 'moon',
    preview: {
      background: tokens.background,
      sidebar: tokens.surface,
      accent: tokens.accentFill,
      surface: tokens.surface2,
    },
    palette: [tokens.background, tokens.surface, tokens.text, tokens.accentFill],
  }
}

export function parseCustomThemes(raw: string | null): CustomThemePreset[] {
  if (!raw) return []
  try {
    const parsed = JSON.parse(raw) as unknown
    const entries = Array.isArray(parsed)
      ? parsed
      : parsed && typeof parsed === 'object' && Array.isArray((parsed as { themes?: unknown }).themes)
        ? (parsed as { themes: unknown[] }).themes
        : []
    const result: CustomThemePreset[] = []
    const seen = new Set<string>()
    for (const entry of entries) {
      if (!entry || typeof entry !== 'object') continue
      const rawPreset = entry as Record<string, unknown>
      const id = typeof rawPreset.id === 'string' ? rawPreset.id.trim() : ''
      const name = typeof rawPreset.name === 'string' ? normalizeCustomThemeName(rawPreset.name) : ''
      const colors = normalizeCustomThemeColors(rawPreset.colors)
      if (!id || !/^[a-zA-Z0-9_-]{1,64}$/.test(id) || seen.has(id) || !name || !colors) continue
      seen.add(id)
      result.push({
        id,
        name,
        colors,
        createdAt: typeof rawPreset.createdAt === 'string' ? rawPreset.createdAt : '',
        updatedAt: typeof rawPreset.updatedAt === 'string' ? rawPreset.updatedAt : '',
      })
    }
    return result
  } catch {
    return []
  }
}

export function loadCustomThemes(): CustomThemePreset[] {
  if (typeof window === 'undefined') return []
  try {
    return parseCustomThemes(window.localStorage.getItem(CUSTOM_THEMES_STORAGE_KEY))
  } catch {
    return []
  }
}

export function saveCustomThemes(themes: CustomThemePreset[]): void {
  if (typeof window === 'undefined') return
  window.localStorage.setItem(CUSTOM_THEMES_STORAGE_KEY, JSON.stringify({ version: 1, themes }))
}

export function suggestCustomThemeName(themes: CustomThemePreset[]): string {
  const names = new Set(themes.map((item) => item.name.toLocaleLowerCase()))
  if (!names.has('我的配色')) return '我的配色'
  for (let index = 2; index < 1000; index += 1) {
    const candidate = `我的配色 ${index}`
    if (!names.has(candidate.toLocaleLowerCase())) return candidate
  }
  return `我的配色 ${Date.now()}`
}

export function themeOption(theme: Theme, customThemes: CustomThemePreset[] = []): ThemeOption {
  const preset = customThemePreset(theme, customThemes)
  if (preset) return customThemeOption(preset)
  return THEME_OPTIONS.find((item) => item.id === theme) ?? THEME_OPTIONS[0]
}

export function themeMode(theme: Theme, customThemes: CustomThemePreset[] = []): ThemeMode {
  return themeOption(theme, customThemes).mode
}

export function normalizeTheme(value: string | null, customThemes: CustomThemePreset[] = []): Theme {
  if (value === 'dark') return 'graphite'
  if (value === 'light') return 'paper'
  if (!value) return 'graphite'
  if (isCustomThemeId(value)) {
    return customThemes.some((item) => customThemeKey(item.id) === value) ? value : 'graphite'
  }
  return BUILT_IN_THEME_IDS.has(value) ? value as BuiltInTheme : 'graphite'
}

export function initialTheme(customThemes: CustomThemePreset[] = []): Theme {
  if (typeof window === 'undefined') return 'graphite'
  try {
    const stored = window.localStorage.getItem(THEME_STORAGE_KEY)
    if (stored) return normalizeTheme(stored, customThemes)
  } catch {
    // Fall back to the system preference when storage is unavailable.
  }
  return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'paper' : 'graphite'
}

export function applyThemeToDocument(theme: Theme, customThemes: CustomThemePreset[] = []): void {
  if (typeof document === 'undefined') return
  const root = document.documentElement
  for (const name of CUSTOM_CSS_VARIABLES) root.style.removeProperty(name)
  const mode = themeMode(theme, customThemes)
  root.dataset.theme = theme
  root.dataset.mode = mode
  const preset = customThemePreset(theme, customThemes)
  const vars = preset ? customThemeCssVariables(preset.colors) : {}
  for (const [name, value] of Object.entries(vars)) root.style.setProperty(name, value)
  if (typeof window !== 'undefined' && window.localStorage) {
    try {
      window.localStorage.setItem(THEME_RUNTIME_STORAGE_KEY, JSON.stringify({ theme, mode, vars }))
    } catch {
      // Theme selection still applies in memory if runtime caching fails.
    }
  }
}
