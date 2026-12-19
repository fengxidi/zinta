import { canResumeDiscussion, discussionActive, type Discussion } from '../../lib/discussion'

export function DiscussionActions({ discussion, busy, archived, onCancel, onResume }: {
  discussion: Discussion; busy: boolean; archived: boolean
  onCancel: () => void; onResume: () => void
}) {
  if (discussionActive(discussion.status)) return <button className="danger-button compact" disabled={busy || discussion.status === 'canceling'} onClick={onCancel}>停止全部</button>
  return canResumeDiscussion(discussion)
    ? <button className="primary-button compact" disabled={busy || archived} onClick={onResume} title="仅继续未完成的阶段，已完成的成员执行不会重跑">继续未完成阶段</button>
    : null
}
