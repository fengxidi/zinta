import type { AgentType } from '../types'

export interface ThinkingOption {
  value: string
  label: string
}

const DEFAULT_OPTION: ThinkingOption = { value: '', label: '默认' }

const OPTIONS: Record<AgentType, ThinkingOption[]> = {
  claudecode: [
    DEFAULT_OPTION,
    { value: 'low', label: '低' },
    { value: 'medium', label: '中' },
    { value: 'high', label: '高' },
    { value: 'max', label: '最高' },
  ],
  codex: [
    DEFAULT_OPTION,
    { value: 'minimal', label: '最低' },
    { value: 'low', label: '低' },
    { value: 'medium', label: '中' },
    { value: 'high', label: '高' },
    { value: 'xhigh', label: '极高' },
  ],
  opencode: [
    DEFAULT_OPTION,
    { value: 'minimal', label: '最低' },
    { value: 'low', label: '低' },
    { value: 'medium', label: '中' },
    { value: 'high', label: '高' },
    { value: 'max', label: '最高' },
  ],
  pi: [
    DEFAULT_OPTION,
    { value: 'off', label: '关闭' },
    { value: 'minimal', label: '最低' },
    { value: 'low', label: '低' },
    { value: 'medium', label: '中' },
    { value: 'high', label: '高' },
    { value: 'xhigh', label: '极高' },
    { value: 'max', label: '最高' },
  ],
  omp: [
    DEFAULT_OPTION,
    { value: 'off', label: '关闭' },
    { value: 'minimal', label: '最低' },
    { value: 'low', label: '低' },
    { value: 'medium', label: '中' },
    { value: 'high', label: '高' },
    { value: 'xhigh', label: '极高' },
    { value: 'max', label: '最高' },
  ],
  acp: [],
}

export function thinkingOptions(type: string): ThinkingOption[] {
  return OPTIONS[type as AgentType] ?? []
}

export function supportsThinking(type: string): boolean {
  return thinkingOptions(type).length > 0
}

export function withCurrentThinking(type: string, current: string): ThinkingOption[] {
  const options = thinkingOptions(type)
  const value = current.trim()
  if (!value || options.some((option) => option.value === value)) return options
  return [...options, { value, label: `${value}（当前配置）` }]
}
