import { useEffect, useMemo, useState } from 'react'
import type { ModelOption } from '../types'
import type { ThinkingOption } from '../lib/thinkingModes'
import { filterModelOptions, modelPresentation } from '../lib/agentModels'
import { Icon } from './Icon'

const FAVORITES_KEY = 'zinta.desktop.modelFavorites'

function loadFavorites(): Set<string> {
  if (typeof window === 'undefined') return new Set()
  try {
    const raw = window.localStorage.getItem(FAVORITES_KEY)
    if (!raw) return new Set()
    const parsed = JSON.parse(raw) as unknown
    return new Set(Array.isArray(parsed) ? parsed.filter((item): item is string => typeof item === 'string') : [])
  } catch {
    return new Set()
  }
}

function saveFavorites(favorites: Set<string>) {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(FAVORITES_KEY, JSON.stringify([...favorites]))
  } catch {
    // Favorites are a convenience; ignore storage failures.
  }
}

function providerKind(provider: string, model: string): 'claude' | 'deepseek' | 'generic' {
  const value = `${provider} ${model}`.toLowerCase()
  if (value.includes('claude') || value.includes('anthropic')) return 'claude'
  if (value.includes('deepseek')) return 'deepseek'
  return 'generic'
}

function ProviderMark({ provider, model, size = 17 }: { provider: string; model: string; size?: number }) {
  const kind = providerKind(provider, model)
  if (kind === 'claude') {
    return (
      <svg className="model-provider-mark claude" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" aria-hidden="true">
        <path d="M12 3.2v17.6M4.3 7.4l15.4 9.2M19.7 7.4 4.3 16.6M3 12h18" />
      </svg>
    )
  }
  if (kind === 'deepseek') {
    return (
      <svg className="model-provider-mark deepseek" width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
        <path d="M12.5 6.1c-3.8 0-6.9 2.4-7.7 5.9-.6 2.6.4 4.8 2.7 6 1.5.8 3.2 1 4.8.7 2.4-.4 4.2-1.9 5.3-3.8l1.9.9c.5.2 1-.2.9-.7l-.8-3.4c-.1-.4-.4-.6-.8-.5l-1.8.5c-.4-2.8-1.9-4.9-4.5-5.6Z" />
        <circle cx="9.1" cy="11" r="1.05" fill="var(--surface)" />
      </svg>
    )
  }
  const initial = (provider || model || '?').trim().charAt(0).toUpperCase() || '?'
  return (
    <span className="model-provider-mark generic" style={{ width: size, height: size }} aria-hidden="true">
      {initial}
    </span>
  )
}

export interface ModelPickerProps {
  agentType: string
  currentModel: string
  currentThinking: string
  models: ModelOption[]
  modelsLoading: boolean
  modelsError: string
  thinkingChoices: ThinkingOption[]
  disabled: boolean
  modelUpdating: boolean
  thinkingUpdating: boolean
  open: boolean
  onOpenChange: (open: boolean) => void
  onChangeModel: (value: string) => void
  onChangeThinking: (value: string) => void
  onRefreshModels: () => void
}

export function ModelPicker({
  agentType,
  currentModel,
  currentThinking,
  models,
  modelsLoading,
  modelsError,
  thinkingChoices,
  disabled,
  modelUpdating,
  thinkingUpdating,
  open,
  onOpenChange,
  onChangeModel,
  onChangeThinking,
  onRefreshModels,
}: ModelPickerProps) {
  const [query, setQuery] = useState('')
  const [favorites, setFavorites] = useState<Set<string>>(() => loadFavorites())

  useEffect(() => {
    if (!open) setQuery('')
  }, [open])

  const currentOption = useMemo(
    () => models.find((model) => model.value === currentModel) ?? { value: currentModel },
    [models, currentModel],
  )
  const currentPresentation = currentModel ? modelPresentation(currentOption) : { name: '默认模型', provider: '' }
  const currentThinkingLabel = currentThinking
    ? (thinkingChoices.find((option) => option.value === currentThinking)?.label || currentThinking)
    : ''
  const filteredModels = useMemo(() => filterModelOptions(models, query), [models, query])
  const showDefault = useMemo(() => {
    const needle = query.trim().toLowerCase()
    if (!needle) return true
    return '默认模型'.includes(needle) || 'default'.includes(needle)
  }, [query])
  const favoriteKey = (value: string) => `${agentType}:${value}`

  const toggleFavorite = (value: string) => {
    const key = favoriteKey(value)
    setFavorites((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      saveFavorites(next)
      return next
    })
  }

  const renderRow = (value: string, isDefault = false) => {
    const presentation = isDefault
      ? { name: '默认模型', provider: '' }
      : modelPresentation({ value, ...(models.find((model) => model.value === value) ?? {}) })
    const selected = isDefault ? !currentModel : currentModel === value
    const key = favoriteKey(value)
    const favorite = !isDefault && favorites.has(key)
    return (
      <div key={isDefault ? '__default__' : value} className={`model-picker-row${selected ? ' active' : ''}`}>
        <button
          className="model-picker-option"
          type="button"
          role="option"
          aria-selected={selected}
          title={isDefault ? '默认模型' : value}
          disabled={modelUpdating}
          onClick={() => onChangeModel(value)}
        >
          <ProviderMark provider={presentation.provider} model={value || presentation.name} size={17} />
          <span className="model-picker-label">
            <span className="model-picker-name">{presentation.name}</span>
            {selected && <Icon name="check" size={14} className="model-picker-check" />}
          </span>
          {presentation.provider && <span className="model-picker-provider">{presentation.provider}</span>}
        </button>
        {!isDefault && (
          <button
            className={`model-picker-star${favorite ? ' active' : ''}`}
            type="button"
            aria-label={favorite ? `取消收藏 ${presentation.name}` : `收藏 ${presentation.name}`}
            aria-pressed={favorite}
            title={favorite ? '取消收藏' : '收藏模型'}
            onClick={() => toggleFavorite(value)}
          >
            <Icon name="star" size={14} />
          </button>
        )}
      </div>
    )
  }

  return (
    <div className="composer-model-picker">
      <button
        className={`composer-model-trigger${open ? ' active' : ''}`}
        type="button"
        onClick={() => onOpenChange(!open)}
        disabled={disabled}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label="选择模型和推理强度"
        aria-busy={modelUpdating || thinkingUpdating}
        title={modelsError || `模型：${currentPresentation.name}${currentPresentation.provider ? ` · ${currentPresentation.provider}` : ''}${currentThinkingLabel ? ` · 推理强度：${currentThinkingLabel}` : ''}`}
      >
        <ProviderMark provider={currentPresentation.provider} model={currentModel || currentPresentation.name} size={16} />
        <span className="composer-model-trigger-label">
          <span className="composer-model-trigger-name">{currentPresentation.name}</span>
          {currentPresentation.provider && <span className="composer-model-trigger-meta">· {currentPresentation.provider}</span>}
          {currentThinkingLabel && <span className="composer-model-trigger-meta composer-model-trigger-thinking">· {currentThinkingLabel}</span>}
        </span>
        <Icon name="chevron-down" size={14} />
      </button>
      {open && (
        <div className="model-picker-popover" role="dialog" aria-label="模型选择">
          <div className="model-picker-search">
            <Icon name="search" size={15} />
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="搜索模型、连接或来源"
              aria-label="搜索模型"
              autoFocus
            />
          </div>
          <div className="model-picker-list" role="listbox" aria-label="模型列表">
            {showDefault && renderRow('', true)}
            {filteredModels.map((model) => renderRow(model.value))}
            {modelsLoading && <div className="model-picker-empty">读取模型…</div>}
            {!modelsLoading && modelsError && (
              <div className="model-picker-error">
                <span title={modelsError}>{modelsError}</span>
                <button type="button" className="text-button" onClick={onRefreshModels}>重试</button>
              </div>
            )}
            {!modelsLoading && !modelsError && !showDefault && filteredModels.length === 0 && (
              <div className="model-picker-empty">没有匹配的模型</div>
            )}
          </div>
          {thinkingChoices.length > 0 && (
            <div className="model-picker-effort">
              <div className="model-picker-effort-title">推理强度</div>
              <div className="model-picker-effort-options" role="radiogroup" aria-label="推理强度">
                {thinkingChoices.map((option) => {
                  const selected = option.value === currentThinking
                  return (
                    <button
                      key={option.value || '__default__'}
                      className={selected ? 'active' : ''}
                      type="button"
                      role="radio"
                      aria-checked={selected}
                      disabled={thinkingUpdating}
                      onClick={() => onChangeThinking(option.value)}
                    >
                      {option.label}
                    </button>
                  )
                })}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
