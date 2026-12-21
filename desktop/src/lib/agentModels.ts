import { useEffect, useState } from 'react'
import type { ModelOption } from '../types'
import { runnerControl } from './tauri'

export function normalizeModelOptions(value: unknown): ModelOption[] {
  if (!Array.isArray(value)) return []
  const seen = new Set<string>()
  const out: ModelOption[] = []
  for (const item of value) {
    if (!item || typeof item !== 'object') continue
    const record = item as Record<string, unknown>
    const raw = typeof record.value === 'string' ? record.value.trim() : ''
    if (!raw || seen.has(raw)) continue
    const provider = typeof record.provider === 'string' ? record.provider.trim() : ''
    const label = typeof record.label === 'string' && record.label.trim()
      ? record.label.trim()
      : provider && raw.includes('/') ? `${provider} / ${raw.slice(raw.indexOf('/') + 1)}` : raw
    out.push({ value: raw, label, ...(provider ? { provider } : {}) })
    seen.add(raw)
  }
  return out
}

export interface ModelPresentation {
  name: string
  provider: string
}

const MODEL_BRAND_TOKENS: Record<string, string> = {
  anthropic: 'Anthropic',
  claude: 'Claude',
  deepseek: 'DeepSeek',
  gemini: 'Gemini',
  glm: 'GLM',
  gpt: 'GPT',
  grok: 'Grok',
  kimi: 'Kimi',
  llama: 'Llama',
  minimax: 'MiniMax',
  mistral: 'Mistral',
  ollama: 'Ollama',
  openai: 'OpenAI',
  openrouter: 'OpenRouter',
  openwebui: 'OpenWebUI',
  qwen: 'Qwen',
}

function looksLikeDisplayName(value: string): boolean {
  return /\s/.test(value) || /[A-Z]/.test(value)
}

export function humanizeModelName(raw: string): string {
  const value = raw.trim()
  if (!value) return ''
  if (looksLikeDisplayName(value)) return value
  return value
    .split(/[-_]+/)
    .filter(Boolean)
    .map((token) => {
      const lower = token.toLowerCase()
      if (MODEL_BRAND_TOKENS[lower]) return MODEL_BRAND_TOKENS[lower]
      if (/^([a-z])\d/.test(lower)) return lower.charAt(0).toUpperCase() + lower.slice(1)
      if (/^\d/.test(token)) return token
      if (/^o\d/.test(lower)) return lower
      return token.charAt(0).toUpperCase() + token.slice(1)
    })
    .join(' ')
}

// modelPresentation turns adapter model metadata into the compact name and
// connection/provider shown in the composer picker. Adapter labels are kept
// when they are already human readable; provider-prefixed ids are shortened
// and title-cased.
export function modelPresentation(option: ModelOption): ModelPresentation {
  const rawValue = option.value.trim()
  const rawLabel = (option.label ?? '').trim().replace(/（当前配置）$/, '')
  let provider = (option.provider ?? '').trim()
  if (!provider) {
    const slash = rawValue.indexOf('/')
    if (slash > 0) provider = rawValue.slice(0, slash)
    else if (rawLabel.includes(' / ')) provider = rawLabel.split(' / ')[0].trim()
  }

  let source = rawLabel || rawValue
  if (provider) {
    const prefixes = [`${provider} / `, `${provider}/`]
    for (const prefix of prefixes) {
      if (source.toLowerCase().startsWith(prefix.toLowerCase())) {
        source = source.slice(prefix.length).trim()
        break
      }
    }
  }
  if (source.includes('/')) {
    const [head, ...rest] = source.split('/')
    if (!provider && head.trim()) provider = head.trim()
    source = rest.join('/').trim()
  }
  const name = humanizeModelName(source) || rawValue || '默认模型'
  return { name, provider }
}

export function filterModelOptions(models: ModelOption[], query: string): ModelOption[] {
  const needle = query.trim().toLowerCase()
  if (!needle) return models
  return models.filter((model) => {
    const { name, provider } = modelPresentation(model)
    return [model.value, model.label ?? '', name, provider]
      .some((part) => part.toLowerCase().includes(needle))
  })
}

const exactModelCache = new Map<string, ModelOption[]>()
const typeModelCache = new Map<string, ModelOption[]>()

function modelDiscoveryKey(type: string, config: Record<string, unknown>): string {
  const { model: _model, thinking: _thinking, ...rest } = config
  return `${type}:${JSON.stringify(rest)}`
}

export async function discoverAgentModels(type: string, config: Record<string, unknown>): Promise<ModelOption[]> {
  const response = await runnerControl({ op: 'models', type, config })
  if (response.ok === false) throw new Error(String(response.error || '读取模型列表失败'))
  return normalizeModelOptions(response.models)
}

export function withCurrentModel(models: ModelOption[], current: string): ModelOption[] {
  const value = current.trim()
  if (!value || models.some((model) => model.value === value)) return models
  return [{ value, label: `${value}（当前配置）` }, ...models]
}

export function useAgentModels(
  type: string,
  config: Record<string, unknown>,
  enabled = true,
): { models: ModelOption[]; loading: boolean; error: string; refresh: () => void } {
  const [models, setModels] = useState<ModelOption[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [revision, setRevision] = useState(0)
  const configKey = modelDiscoveryKey(type, config)

  useEffect(() => {
    let active = true
    if (!enabled) {
      setModels([])
      setLoading(false)
      setError('')
      return () => { active = false }
    }

    const exact = exactModelCache.get(configKey)
    const cached = exact ?? typeModelCache.get(type)
    if (cached) {
      setModels(cached)
      setLoading(false)
    } else {
      setModels([])
      setLoading(true)
    }
    setError('')

    const timer = setTimeout(() => {
      void discoverAgentModels(type, config).then((next) => {
        exactModelCache.set(configKey, next)
        typeModelCache.set(type, next)
        if (active) {
          setModels(next)
          setError('')
        }
      }).catch((reason: unknown) => {
        if (!active) return
        if (!cached) setModels([])
        setError(reason instanceof Error ? reason.message : String(reason))
      }).finally(() => {
        if (active) setLoading(false)
      })
    }, cached && revision === 0 ? 1200 : 50)
    return () => {
      active = false
      clearTimeout(timer)
    }
  }, [type, configKey, enabled, revision])

  return { models, loading, error, refresh: () => setRevision((value) => value + 1) }
}
