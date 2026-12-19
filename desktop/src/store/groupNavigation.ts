export interface GroupNavigation { groupId: string; discussions: Record<string, string> }
const cache = new Map<string, GroupNavigation>()
export function readGroupNavigation(scope: string): GroupNavigation {
  if (cache.has(scope)) return cache.get(scope)!
  try {
    const value = JSON.parse(localStorage.getItem(scope) || 'null')
    if (value && typeof value.groupId === 'string' && value.discussions && typeof value.discussions === 'object') {
      const navigation = { groupId: value.groupId, discussions: Object.fromEntries(Object.entries(value.discussions).filter(([, id]) => typeof id === 'string')) } as GroupNavigation
      cache.set(scope, navigation)
      return navigation
    }
  } catch { /* Storage may be disabled; memory navigation still works. */ }
  return { groupId: '', discussions: {} }
}
export function writeGroupNavigation(scope: string, navigation: GroupNavigation) {
  cache.set(scope, navigation)
  try { localStorage.setItem(scope, JSON.stringify(navigation)) } catch { /* No credentials or transcripts are persisted. */ }
}
