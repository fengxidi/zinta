import { useEffect, useRef, useState } from 'react'
import type { HubClient } from '../../lib/api'
import { applyDiscussionEvent, discussionRefreshDelay, emptyEvents, type Discussion } from '../../lib/discussion'
import { subscribeDiscussion } from '../../lib/discussionSubscription'

export function useDiscussion(client: HubClient, id: string) {
  const [discussion, setDiscussion] = useState<Discussion | null>(null)
  const [events, setEvents] = useState(() => emptyEvents(id))
  const [error, setError] = useState('')
  const alive = useRef(true)
  const latest = useRef<Discussion | null>(null)
  const subscription = useRef<ReturnType<typeof subscribeDiscussion> | null>(null)
  const refreshRef = useRef<Promise<void> | null>(null)
  const accept = (next: Discussion) => {
    if (!alive.current || next.id !== id || (latest.current && latest.current.version > next.version)) return
    if (JSON.stringify(latest.current) !== JSON.stringify(next)) { latest.current = next; setDiscussion(next) }
    setError('')
    subscription.current?.updateSnapshot(next)
  }
  const refresh = () => {
    if (refreshRef.current) return refreshRef.current
    const request = client.getDiscussion(id).then(accept).catch(e => { if (alive.current) setError(String(e)) }).finally(() => { refreshRef.current = null })
    refreshRef.current = request
    return request
  }
  useEffect(() => {
    alive.current = true
    subscription.current = subscribeDiscussion(client, id, {
      onEvent: event => { setError(''); setEvents(old => applyDiscussionEvent(old, event)) },
      onRefresh: () => { void refresh() },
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
    return () => { alive.current = false; subscription.current?.stop(); subscription.current = null; clearTimeout(poll) }
    // Keyed by connection + discussion ID; cleanup never cancels the backend.
  }, [client, id])
  return { discussion, events, error, accept, refresh }
}
