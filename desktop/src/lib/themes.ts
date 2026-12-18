export type ThemeMode = 'dark' | 'light'
export type Theme =
  | 'graphite'
  | 'midnight'
  | 'plum'
  | 'paper'
  | 'mist'
  | 'clay'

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
}

export const THEME_STORAGE_KEY = 'agent-registry.desktop.theme'

export const THEME_OPTIONS: ThemeOption[] = [
  {
    id: 'graphite',
    name: '暖石墨',
    mode: 'dark',
    description: '暖灰分层与琥珀主色，适合长时间编码和终端监控。',
    icon: 'moon',
    preview: { background: '#20242b', sidebar: '#2a303a', accent: '#e8ae5a', surface: '#343b47' },
  },
  {
    id: 'midnight',
    name: '深海蓝',
    mode: 'dark',
    description: '深海军蓝与清冷青色，适合专注分析和多 Agent 编排。',
    icon: 'moon',
    preview: { background: '#111b2b', sidebar: '#1b2b44', accent: '#70c9e8', surface: '#243956' },
  },
  {
    id: 'plum',
    name: '暮光紫',
    mode: 'dark',
    description: '低饱和茄紫与玫瑰主色，层次柔和但保持清晰对比。',
    icon: 'moon',
    preview: { background: '#1f1a2a', sidebar: '#2f273c', accent: '#e7a0b7', surface: '#3a304a' },
  },
  {
    id: 'paper',
    name: '暖纸白',
    mode: 'light',
    description: '暖纸白背景与琥珀点缀，适合明亮环境和白天办公。',
    icon: 'sun',
    preview: { background: '#f2f0eb', sidebar: '#f7f4ee', accent: '#e6a853', surface: '#fffdf9' },
  },
  {
    id: 'mist',
    name: '雾海蓝',
    mode: 'light',
    description: '清冷雾白与海蓝主色，信息密集时依然清爽易读。',
    icon: 'sun',
    preview: { background: '#edf3f7', sidebar: '#f7fbfd', accent: '#3288b5', surface: '#fbfdff' },
  },
  {
    id: 'clay',
    name: '砂岩橙',
    mode: 'light',
    description: '浅砂底色与陶土橙，适合偏暖的工作空间和展示环境。',
    icon: 'sun',
    preview: { background: '#f4ede5', sidebar: '#f8f1e9', accent: '#c56a43', surface: '#fffaf4' },
  },
]

const THEME_IDS = new Set<string>(THEME_OPTIONS.map((item) => item.id))

export function themeMode(theme: Theme): ThemeMode {
  return themeOption(theme).mode
}

export function themeOption(theme: Theme): ThemeOption {
  return THEME_OPTIONS.find((item) => item.id === theme) ?? THEME_OPTIONS[0]
}

export function normalizeTheme(value: string | null): Theme {
  if (value === 'dark') return 'graphite'
  if (value === 'light') return 'paper'
  if (value && THEME_IDS.has(value)) return value as Theme
  return 'graphite'
}

export function initialTheme(): Theme {
  if (typeof window === 'undefined') return 'graphite'
  const stored = window.localStorage.getItem(THEME_STORAGE_KEY)
  if (stored) return normalizeTheme(stored)
  return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'paper' : 'graphite'
}
