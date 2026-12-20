export const QUICK_PROMPTS_STORAGE_KEY = 'agent-registry.desktop.quick-prompts'
export const DEFAULT_QUICK_PROMPTS = ['梳理当前项目结构', '检查最近的改动', '运行测试并修复失败']
export const MAX_QUICK_PROMPTS = 3

type StorageLike = Pick<Storage, 'getItem' | 'setItem'>

export function normalizeQuickPrompts(values: unknown): string[] {
  if (!Array.isArray(values)) return []
  const seen = new Set<string>()
  const result: string[] = []
  for (const value of values) {
    if (typeof value !== 'string') continue
    const trimmed = value.trim()
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    result.push(trimmed)
    if (result.length >= MAX_QUICK_PROMPTS) break
  }
  return result
}

export function loadQuickPrompts(storage?: StorageLike): string[] {
  if (!storage) return [...DEFAULT_QUICK_PROMPTS]
  try {
    const raw = storage.getItem(QUICK_PROMPTS_STORAGE_KEY)
    if (raw === null) return [...DEFAULT_QUICK_PROMPTS]
    return normalizeQuickPrompts(JSON.parse(raw))
  } catch {
    return [...DEFAULT_QUICK_PROMPTS]
  }
}

export function saveQuickPrompts(storage: StorageLike | undefined, values: unknown): string[] {
  const normalized = normalizeQuickPrompts(values)
  try {
    storage?.setItem(QUICK_PROMPTS_STORAGE_KEY, JSON.stringify(normalized))
  } catch {
    // Local persistence is best-effort; keep the in-memory value.
  }
  return normalized
}
