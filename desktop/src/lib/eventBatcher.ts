export interface EventBatcher<T> {
  push: (event: T) => void
  flush: () => void
  clear: () => void
}

/**
 * Coalesces rapid stream events into one delivery per window while preserving
 * their original order. Callers must flush before applying terminal state.
 */
export function createEventBatcher<T>(
  deliver: (events: T[]) => void,
  delayMs = 50,
): EventBatcher<T> {
  let pending: T[] = []
  let timer: ReturnType<typeof setTimeout> | null = null

  const flush = () => {
    if (timer) {
      clearTimeout(timer)
      timer = null
    }
    if (pending.length === 0) return
    const events = pending
    pending = []
    deliver(events)
  }

  return {
    push(event) {
      pending.push(event)
      if (!timer) timer = setTimeout(flush, delayMs)
    },
    flush,
    clear() {
      if (timer) {
        clearTimeout(timer)
        timer = null
      }
      pending = []
    },
  }
}
