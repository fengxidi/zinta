import type { HubClient } from './api'
import { discussionActive, type Discussion, type DiscussionEvent } from './discussion'

/** Owns only the HTTP subscription, never the backend discussion lifecycle. */
export function subscribeDiscussion(client: Pick<HubClient, 'discussionEvents'>, id: string, handlers: {
  onEvent: (event: DiscussionEvent) => void
  onRefresh: () => void
  onError: (message: string) => void
}) {
  const controller = new AbortController()
  let cursor = 0
  let running = false
  let timer: ReturnType<typeof setTimeout> | undefined
  const stream = async () => {
    if (controller.signal.aborted || running) return
    running = true
    let terminal = false
    try {
      const end = await client.discussionEvents(id, cursor, event => {
        if (controller.signal.aborted || event.discussionId !== id || event.seq <= cursor) return
        handlers.onEvent(event)
        cursor = event.seq
        if (event.type !== 'execution_event') handlers.onRefresh()
      }, controller.signal)
      if (controller.signal.aborted) return
      terminal = !!end && !discussionActive(end.status)
      handlers.onError(terminal ? '' : '订阅已断开，正在重新连接；后台讨论继续运行。')
    } catch (error) {
      if (!controller.signal.aborted) handlers.onError(`事件订阅重连中：${String(error)}`)
    } finally { running = false }
    if (controller.signal.aborted) return
    if (!terminal) timer = setTimeout(() => { timer = undefined; void stream() }, 1500)
    // A terminal end's lastSeq is not a replay cursor: only consumed events advance it.
    // Subsequent snapshots wake a stopped stream for new events or an active revision.
    handlers.onRefresh()
  }
  void stream()
  return {
    updateSnapshot(snapshot: Discussion) {
      if (snapshot.id !== id || controller.signal.aborted || running || timer !== undefined) return
      if (snapshot.lastSeq > cursor || discussionActive(snapshot.status)) void stream()
    },
    stop() { controller.abort(); clearTimeout(timer) },
  }
}
