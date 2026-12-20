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
