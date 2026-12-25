import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { ApprovalDecision, ApprovalEntry } from '../../types'
import { canRetry, discussionActive, effectiveStageExecutions, executionActive, executionMessage, summarySources, orderedExecutions, pendingGroupApproval, statusLabel, type Discussion, type DiscussionEvents, type DiscussionExecution } from '../../lib/discussion'
import { ApprovalDialog } from '../ApprovalDialog'
import { Markdown } from '../Markdown'
import { RichMessage } from './RichMessage'
import { Icon } from '../Icon'

export function DiscussionTimeline({ discussion: d, events, busy, onRetry, onTranscript, onApproval, onCancelTurn }: {
  discussion: Discussion; events: DiscussionEvents; busy: boolean
  onRetry: (e: DiscussionExecution) => void; onTranscript: (e: DiscussionExecution) => void
  onApproval: (e: DiscussionExecution, a: ApprovalEntry, decision: ApprovalDecision, scope?: 'once' | 'session') => void
  onCancelTurn: (e: DiscussionExecution) => void
}) {
  const [selectedRevision, setRevision] = useState<number | null>(null)
  const revision = selectedRevision ?? d.activeRevision
  const entries = orderedExecutions(d, revision)
  const sources = summarySources(d, revision)
  const pendingSource = useRef<string | null>(null)
  const result = d.revisions?.find(r => r.revision === revision)
  const scroller = useRef<HTMLDivElement>(null)
  const following = useRef(discussionActive(d.status))
  const initialized = useRef(false)
  const [newOutput, setNewOutput] = useState(false)
  const [copied, setCopied] = useState('')
  const [search, setSearch] = useState('')
  const searchRef = useRef<HTMLInputElement>(null)
  const memberOrder = new Map(d.members.map((member, index) => [member.agentId, index]))
  const memberEntries = [...effectiveStageExecutions(d, revision).members].sort((a, b) => a.round - b.round || (memberOrder.get(a.agentId) ?? 99) - (memberOrder.get(b.agentId) ?? 99) || a.attempt - b.attempt)
  const summaryExecution = entries.find(e => e.kind === 'summary')
  const summaryStreamed = summaryExecution ? events.messages[summaryExecution.id] : undefined
  const summaryMessage = summaryExecution ? executionMessage(summaryExecution, events) : undefined
  const summaryText = result?.summary || summaryMessage?.content || ''
  const summaryApproval = summaryExecution ? pendingGroupApproval(d, summaryExecution, summaryStreamed) : undefined
  useLayoutEffect(() => {
    const el = scroller.current
    if (!el) return
    if (following.current) el.scrollTop = el.scrollHeight
    else if (!initialized.current) el.scrollTop = 0
    else if (discussionActive(d.status)) setNewOutput(true)
    initialized.current = true
  }, [events, d])
  useEffect(() => {
    let active = true
    if (following.current && typeof document !== 'undefined' && document.fonts) {
      void document.fonts.ready.then(() => {
        if (active && following.current && scroller.current) scroller.current.scrollTop = scroller.current.scrollHeight
      })
    }
    return () => { active = false }
  }, [])
  useLayoutEffect(() => {
    if (!pendingSource.current) return
    document.getElementById(`execution-${pendingSource.current}`)?.scrollIntoView({ block: 'nearest' })
    pendingSource.current = null
  }, [revision])
  useEffect(() => {
    setSearch('')
    following.current = discussionActive(d.status)
  }, [d.id])

  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(''), 2400)
    return () => clearTimeout(timer)
  }, [copied])
  const jumpToSource = (e: DiscussionExecution) => {
    following.current = false
    if (document.getElementById(`execution-${e.id}`)) document.getElementById(`execution-${e.id}`)?.scrollIntoView({ block: 'nearest' })
    else { pendingSource.current = e.id; setRevision(e.revision === d.activeRevision ? null : e.revision) }
  }
  const pauseFollowing = () => { following.current = false }
  const rounds = Array.from(new Set(memberEntries.map(e => String(e.round)))) as string[]
  const normalizedSearch = search.trim().toLowerCase()
  const executionMatches = (e: DiscussionExecution) => {
    if (!normalizedSearch) return true
    const message = executionMessage(e, events)
    return `${e.agentName || ''} ${e.agentId || ''} ${e.role || ''} ${statusLabel(e.status)} ${e.output || ''} ${message.content || ''}`.toLowerCase().includes(normalizedSearch)
  }
  const summaryMatches = !normalizedSearch
    || `${summaryText} ${summaryExecution?.agentName || ''} ${summaryExecution?.agentId || ''}`.toLowerCase().includes(normalizedSearch)
  const searchCount = normalizedSearch
    ? memberEntries.filter(executionMatches).length + (summaryMatches && summaryText ? 1 : 0)
    : null
  const jumpToFirstMatch = () => {
    if (!normalizedSearch) return
    const match = memberEntries.find(executionMatches)
    if (match) {
      jumpToSource(match)
      return
    }
    if (summaryMatches) document.getElementById(`discussion-${d.id}-summary`)?.scrollIntoView({ block: 'start' })
  }
  return <div className="group-timeline-wrap" onKeyDown={event => {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'f') {
      event.preventDefault()
      searchRef.current?.focus()
    }
  }}>
    <div className="group-timeline-bar">
      <label className="group-timeline-search">
        <Icon name="search" size={14} />
        <input
          ref={searchRef}
          value={search}
          onChange={event => { setSearch(event.target.value); following.current = false }}
          onKeyDown={event => {
            if (event.key === 'Escape') {
              setSearch('')
              scroller.current?.focus()
            } else if (event.key === 'Enter') {
              event.preventDefault()
              jumpToFirstMatch()
            }
          }}
          placeholder="搜索讨论内容…"
          aria-label="搜索讨论内容"
        />
        {search && (
          <button type="button" onClick={() => { setSearch(''); scroller.current?.focus() }} aria-label="清除讨论搜索" title="清除讨论搜索">
            <Icon name="close" size={13} />
          </button>
        )}
      </label>
      {searchCount !== null ? <span className="group-search-count">{searchCount} 条匹配</span> : <span className="group-search-hint">Ctrl/⌘+F</span>}
    </div>
    <div ref={scroller} className="group-timeline" tabIndex={0} aria-label="讨论过程" onPointerDown={pauseFollowing} onWheel={event => { if (event.deltaY < 0) pauseFollowing() }} onTouchMove={pauseFollowing} onKeyDown={event => {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'f') {
        event.preventDefault()
        searchRef.current?.focus()
        return
      }
      if (['ArrowUp', 'PageUp', 'Home'].includes(event.key)) pauseFollowing()
    }} onScroll={() => {
      const el = scroller.current!
      following.current = el.scrollHeight - el.scrollTop - el.clientHeight <= 2
      if (following.current) setNewOutput(false)
    }}>
      <article className="group-topic">
        <div className="group-topic-top">
          <div className="group-topic-kind">
            <span>{d.parentDiscussionId ? '追问' : '新话题'}</span>
            <span className={`group-mode-badge ${d.allowTools ? 'tools' : ''}`}>{d.allowTools ? '允许工具' : '纯文本'}</span>
          </div>
          {!!d.revisions?.length && d.revisions.length > 1 && <label className="group-revision-inline">
            <span>修订</span>
            <select value={revision} onChange={event => { const value = +event.target.value; setRevision(value === d.activeRevision ? null : value); following.current = false }}>
              {d.revisions.map(r => <option key={r.revision} value={r.revision}>#{r.revision} · {statusLabel(r.status)}{r.revision === d.activeRevision ? '（当前）' : '（历史）'}</option>)}
              {!d.revisions.some(r => r.revision === revision) && <option value={revision}>#{revision}</option>}
            </select>
          </label>}
        </div>
        <h2>{d.topic}</h2>
        <div className="group-topic-facts">
          <span>{d.maxRounds} 轮讨论</span>
          <span>{Math.max(1, Math.round(d.timeoutSeconds / 60))} 分钟上限</span>
          {d.parentDiscussionId && <span title={d.parentDiscussionId}>承接上一讨论</span>}
        </div>
        {d.expectedOutcome && <div className="group-topic-outcome"><strong>预期产出</strong><p>{d.expectedOutcome}</p></div>}
        {d.context && <details className="group-topic-context"><summary>查看公共资料与约束</summary><pre>{d.context}</pre></details>}
        {!!d.revisions?.length && d.revisions.length > 1 && result?.reason && <p className="group-revision-note">修订说明：{result.reason}</p>}
      </article>

      {normalizedSearch && searchCount === 0 && <div className="group-search-empty">没有匹配的讨论内容</div>}
      {rounds.map(round => {
        const roundNumber = Number(round)
        const roundEntries = memberEntries.filter(e => String(e.round) === round)
        const visibleEntries = normalizedSearch ? roundEntries.filter(executionMatches) : roundEntries
        const roundSettled = roundEntries.filter(e => !executionActive(e.status)).length
        if (normalizedSearch && visibleEntries.length === 0) return null
        return <section key={round} id={`discussion-${d.id}-round-${roundNumber}`} className="group-round">
          <div className="group-round-heading">
            <span className="group-round-index">{String(roundNumber).padStart(2, '0')}</span>
            <div className="group-round-title">
              <h3>{`第 ${roundNumber} 轮 · ${roundNumber === 1 ? '独立分析' : '交叉评议'}`}</h3>
              <p>{roundNumber === 1 ? '成员独立作答，彼此看不到本轮内容' : '读取第一轮观点摘要后，指出支持、反对、补充或修正'}</p>
            </div>
            <span className="group-round-count">{roundSettled}/{roundEntries.length} 已结束</span>
          </div>
          <div className="group-round-body">{visibleEntries.map(e => {
            const streamed = events.messages[e.id]
            const message = executionMessage(e, events)
            const approval = pendingGroupApproval(d, e, streamed)
            return <article className={`group-execution status-${e.status}`} key={e.id} id={`execution-${e.id}`}>
              <div className="group-execution-rail">
                <span className="group-avatar">{(e.agentName || e.agentId || '?').slice(0, 1).toUpperCase()}</span>
              </div>
              <div className="group-execution-main">
                <header>
                  <div className="group-execution-who">
                    <strong title={e.agentId}>{e.agentName || e.agentId}</strong>
                    <div className="group-execution-meta"><em>{e.role}</em>{e.revision !== revision && <small>沿用修订 {e.revision}</small>}{e.attempt > 1 && <small>第 {e.attempt} 次尝试</small>}</div>
                  </div>
                  <span className={`group-status status-${e.status}`}>{statusLabel(e.status)}</span>
                </header>
                <div className="group-execution-content">
                  <RichMessage message={message} active={executionActive(e.status) && streamed?.status !== 'done'} />
                  {e.error && <p role="status" className="group-warning">{e.error}</p>}
                  {!message.content && !message.toolCalls?.length && <p className="muted group-execution-empty">{statusLabel(e.status)}</p>}
                  {approval && <div className="group-approval"><p><strong>{e.agentName}</strong> · 第 {e.round} 轮 · 执行 {e.turnId}</p><ApprovalDialog approval={busy ? { ...approval, status: 'submitting' } : approval} onDecision={(decision, scope) => onApproval(e, approval, decision, scope)} onCancelTurn={() => onCancelTurn(e)} /></div>}
                </div>
                <footer>
                  <button className="text-button" disabled={!e.sessionId} onClick={() => onTranscript(e)}>查看完整子会话</button>
                  {canRetry(d, e) && <button className="secondary-button compact" disabled={busy} onClick={() => onRetry(e)}>重试此执行</button>}
                  <small>{e.turnId ? `执行 ${e.turnId}` : '尚未开始执行'}</small>
                </footer>
              </div>
            </article>
          })}</div>
        </section>
      })}

      {(!!summaryExecution || !!result?.summary || !discussionActive(d.status)) && (!normalizedSearch || summaryMatches) && <article className="group-summary" id={`discussion-${d.id}-summary`}>
        <header>
          <div><small>MODERATOR RESULT</small><h3>{revision === d.activeRevision ? `最终结论${result?.status === 'partial' ? ' · 部分结果' : ''}` : `历史结论 · 修订 ${revision}`}</h3></div>
          {!!summaryText && <button className="secondary-button compact" onClick={() => void navigator.clipboard.writeText(summaryText).then(() => setCopied('已复制')).catch(() => setCopied('复制失败，请手动选择文本'))}>{copied || '复制结论'}</button>}
        </header>
        {summaryExecution && <div className="group-summary-speaker">
          <span className="group-avatar">{(summaryExecution.agentName || summaryExecution.agentId || '?').slice(0, 1).toUpperCase()}</span>
          <div><strong>{summaryExecution.agentName || summaryExecution.agentId}</strong><span><em>{summaryExecution.role}</em><small>{statusLabel(summaryExecution.status)}</small></span></div>
        </div>}
        <div className="group-summary-content">
          {summaryExecution
            ? <RichMessage message={{ ...(summaryMessage || { id: summaryExecution.id, role: 'assistant' as const }), content: summaryText }} active={executionActive(summaryExecution.status) && summaryStreamed?.status !== 'done'} />
            : result?.summary ? <Markdown content={result.summary} /> : null}
          {!summaryText && <p className="group-summary-empty">{discussionActive(d.status) ? '主持人正在整理结论…' : '尚无最终总结，成员发言保留在上方。'}</p>}
          {summaryExecution?.error && <p role="status" className="group-warning">{summaryExecution.error}</p>}
          {summaryExecution && summaryApproval && <div className="group-approval"><p><strong>{summaryExecution.agentName}</strong> · 主持人总结 · 执行 {summaryExecution.turnId}</p><ApprovalDialog approval={busy ? { ...summaryApproval, status: 'submitting' } : summaryApproval} onDecision={(decision, scope) => onApproval(summaryExecution, summaryApproval, decision, scope)} onCancelTurn={() => onCancelTurn(summaryExecution)} /></div>}
        </div>
        {!!result?.limitations?.length && <ul className="group-warning">{result.limitations.map((limitation, i) => <li key={i}>{limitation}</li>)}</ul>}
        <div className="group-summary-meta"><small>依据索引</small><code>{d.id} / 修订 {revision}</code></div>
        {!!sources.length && <details className="group-source-details"><summary>查看结论引用的 {sources.length} 条成员发言</summary><div className="group-source-links">{sources.map(e => <a key={e.id} href={`#execution-${e.id}`} onClick={event => { event.preventDefault(); jumpToSource(e) }}><span>修订 {e.revision}</span><span>第 {e.round} 轮</span><strong>{e.agentName}</strong><code>{e.turnId || e.id}</code>{e.revision !== revision && <em>查看历史发言</em>}</a>)}</div></details>}
        {summaryExecution && <footer className="group-summary-footer">
          <button className="text-button" disabled={!summaryExecution.sessionId} onClick={() => onTranscript(summaryExecution)}>查看总结子会话</button>
          {canRetry(d, summaryExecution) && <button className="secondary-button compact" disabled={busy} onClick={() => onRetry(summaryExecution)}>重试总结</button>}
          <small>{summaryExecution.turnId ? `执行 ${summaryExecution.turnId}` : '尚未开始执行'}</small>
        </footer>}
      </article>}
    </div>
    {newOutput && <button className="primary-button group-new-output" onClick={() => { following.current = true; setNewOutput(false); if (scroller.current) scroller.current.scrollTop = scroller.current.scrollHeight }}>查看最新输出 ↓</button>}
  </div>
}
