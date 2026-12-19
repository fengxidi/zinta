import type { ToolCallEntry } from '../types'

export interface TimingFields {
  startedAt?: string
  finishedAt?: string
  durationMs?: number
}

export function timestampMs(value?: string): number | undefined {
  if (!value) return undefined
  const parsed = Date.parse(value)
  return Number.isFinite(parsed) ? parsed : undefined
}

export function durationBetween(start?: string, end?: string): number | undefined {
  const from = timestampMs(start)
  const to = timestampMs(end)
  if (from === undefined || to === undefined || to < from) return undefined
  return to - from
}

export function finishTiming<T extends TimingFields>(value: T, endAt?: string): T {
  if (!endAt || !value.startedAt) return value
  return {
    ...value,
    finishedAt: value.finishedAt || endAt,
    durationMs: value.durationMs ?? durationBetween(value.startedAt, value.finishedAt || endAt),
  }
}

export function formatDuration(durationMs?: number): string {
  if (durationMs === undefined || !Number.isFinite(durationMs) || durationMs < 0) return ''
  if (durationMs < 1000) return `${Math.max(1, Math.round(durationMs))}ms`
  const seconds = durationMs / 1000
  if (seconds < 60) return `${seconds < 10 ? seconds.toFixed(1) : Math.round(seconds)}s`
  const minutes = Math.floor(seconds / 60)
  const remaining = Math.round(seconds % 60)
  if (minutes < 60) return `${minutes}m ${remaining}s`
  const hours = Math.floor(minutes / 60)
  return `${hours}h ${minutes % 60}m`
}

function compact(value: unknown, limit = 140): string {
  const text = typeof value === 'string' ? value : JSON.stringify(value)
  return (text || '').replace(/\s+/g, ' ').trim().slice(0, limit)
}

/** Human-readable one-line command/action shown while a tool call is folded. */
export function toolSummary(tool: Pick<ToolCallEntry, 'name' | 'detail'>): string {
  const name = tool.name.trim() || 'tool'
  const detail = tool.detail?.trim()
  if (!detail || detail === name) return name
  try {
    const parsed = JSON.parse(detail) as Record<string, unknown>
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      for (const key of ['command', 'cmd']) {
        if (typeof parsed[key] === 'string' && parsed[key].trim()) return compact(parsed[key])
      }
      for (const key of ['file_path', 'filePath', 'path']) {
        if (typeof parsed[key] === 'string' && parsed[key].trim()) return `${name} ${parsed[key].trim()}`
      }
      if (typeof parsed.input === 'string') {
        const opened = parsed.input.match(/@@:open\s+([^\n]+)/)?.[1]?.trim()
        if (opened) return `${name} ${opened}`
      }
      for (const key of ['description', 'query', 'pattern', 'url']) {
        if (typeof parsed[key] === 'string' && parsed[key].trim()) return `${name} ${compact(parsed[key])}`
      }
      return name
    }
  } catch {
    // Plain-text tool input is already the most useful compact summary.
  }
  return detail.split('\n')[0].slice(0, 180)
}
