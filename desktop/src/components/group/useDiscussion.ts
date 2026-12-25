import { useEffect, useRef, useState } from 'react'
import type { HubClient } from '../../lib/api'
import { applyDiscussionEvent, discussionRefreshDelay, emptyEvents, sameDiscussionSnapshot, type Discussion, type DiscussionEvent } from '../../lib/discussion'
import { subscribeDiscussion } from '../../lib/discussionSubscription'
import { createEventBatcher, type EventBatcher } from '../../lib/eventBatcher'

export function useDiscussion(client: HubClient, id: string) {
  const [discussion, setDiscussion] = useState<Discussion | null>(null)
  const [events, setEvents] = useState(() => emptyEvents(id))
  const [error, setError] = useState('')
  const alive = useRef(true)
  const activeId = useRef(id)
  activeId.current = id
  const latest = useRef<Discussion | null>(null)
  const subscription = useRef<ReturnType<typeof subscribeDiscussion> | null>(null)
  const refreshRef = useRef<Promise<void> | null>(null)
  const eventBatcher = useRef<EventBatcher<DiscussionEvent> | null>(null)
  if (!eventBatcher.current) {
    eventBatcher.current = createEventBatcher<DiscussionEvent>((events) => {
      setEvents((old) => events.reduce(applyDiscussionEvent, old))
    }, 50)
  }
  const accept = (next: Discussion) => {
    if (!alive.current || next.id !== activeId.current || (latest.current && latest.current.version > next.version)) return
    if (!latest.current || !sameDiscussionSnapshot(latest.current, next)) {
      latest.current = next
      setDiscussion(next)
    }
    setError('')
    subscription.current?.updateSnapshot(next)
  }
  const refresh = () => {
    if (refreshRef.current) return refreshRef.current
    eventBatcher.current?.flush()
    const request: Promise<void> = client.getDiscussion(id).then(accept).catch(e => {
      if (alive.current) setError(String(e))
    }).finally(() => {
      if (refreshRef.current === request) refreshRef.current = null
    })
    refreshRef.current = request
    return request
  }
  useEffect(() => {
    alive.current = true
    refreshRef.current = null
    latest.current = null
    eventBatcher.current?.clear()
    setDiscussion(null)
    setEvents(emptyEvents(id))
    subscription.current = subscribeDiscussion(client, id, {
      onEvent: event => { setError(''); eventBatcher.current?.push(event) },
      onRefresh: () => { eventBatcher.current?.flush(); void refresh() },
      onError: setError,
    })
    void refresh()
    let poll: ReturnType<typeof setTimeout> | undefined
    const schedule = () => {
      poll = setTimeout(async () => {
        await refresh()
        if (alive.current) schedule()
      }, discussionRefreshDelay(latest.current?.status))
    }
    schedule()
    return () => {
      alive.current = false
      subscription.current?.stop()
      subscription.current = null
      eventBatcher.current?.clear()
      clearTimeout(poll)
    }
    // Keyed by connection + discussion ID; cleanup never cancels the backend.
  }, [client, id])
  return { discussion, events, error, accept, refresh }
}
