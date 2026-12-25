import { useEffect, useMemo, useRef, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { HubClient } from '../lib/api'
import { Icon } from './Icon'
import { FeedbackState, LoadingState } from './FeedbackState'
import { translate } from '../lib/i18n'
import { connectionScope, discussionActive, effectiveStageExecutions, executionActive, mergeDiscussionHistory, resolveDiscussionSelection, sameDiscussionSnapshot, statusLabel, type Discussion, type DiscussionExecution, type DiscussionInput, type GroupConversation } from '../lib/discussion'
import { useAppStore } from '../store/useAppStore'
import { readGroupNavigation, writeGroupNavigation } from '../store/groupNavigation'
import { GroupDialog } from './group/GroupDialog'
import { DiscussionTimeline } from './group/DiscussionTimeline'
import { TopicForm } from './group/TopicForm'
import { TranscriptDialog } from './group/TranscriptDialog'
import { DiscussionActions } from './group/DiscussionActions'
import { useDiscussion } from './group/useDiscussion'
import { ConfirmDialog } from './ConfirmDialog'
import type { ApprovalDecision, ApprovalEntry, Page } from '../types'
import './group/group.css'

async function allPages<T>(load: (cursor: string) => Promise<Page<T>>) {
  const items: T[] = []
  let cursor = ''
  const seen = new Set<string>()
  do { seen.add(cursor); const page = await load(cursor); items.push(...(page.items || [])); cursor = page.nextCursor || '' } while (cursor && !seen.has(cursor))
  return items
}
export function GroupChatView() {
  const { locale = 'zh-CN', mode, activeProfileId, profiles, localService, currentUser, serviceState } = useAppStore(useShallow((state) => ({
    locale: state.locale,
    mode: state.mode,
    activeProfileId: state.activeProfileId,
    profiles: state.profiles,
    localService: state.localService,
    currentUser: state.currentUser,
    serviceState: state.serviceState,
  })))
  const profile = profiles.find(p => p.id === activeProfileId)
  const url = mode === 'local' ? localService?.url : profile?.hubUrl
  const token = mode === 'local' ? localService?.token : profile?.token
  const identity = useMemo(() => ({ mode, profile: activeProfileId || '', url, token, userId: currentUser?.id, ready: serviceState === 'ready' }), [mode, activeProfileId, url, token, currentUser?.id, serviceState])
  const [resolved, setResolved] = useState<{ identity: typeof identity; scope: string; client: HubClient } | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    let active = true
    if (identity.ready && identity.url && identity.userId) {
      void connectionScope(identity.mode, identity.profile, identity.url, identity.userId, identity.token || '').then(scope => {
        if (active) { setResolved({ identity, scope, client: new HubClient(identity.url!, identity.token || '') }); setError('') }
      }).catch(e => { if (active) setError(String(e)) })
    }
    return () => { active = false }
  }, [identity])
  // Synchronously hide the previous connection before asynchronous scope hashing completes.
  if (!resolved || resolved.identity !== identity) return (
    <div className="feedback-page-shell">
      <FeedbackState panel icon="agents" title={translate(locale, 'groups.title')} description={error || (identity.ready ? translate(locale, 'common.connecting') : translate(locale, 'common.connectFirst'))} error={Boolean(error)} />
    </div>
  )
  return <GroupWorkspace key={resolved.scope} scope={resolved.scope} client={resolved.client} />
}

function memberSummary(group: GroupConversation) {
  const names = group.members.slice(0, 3).map((member) => member.name)
  return names.join(' · ') + (group.members.length > 3 ? ` +${group.members.length - 3}` : '')
}

function GroupWorkspace({ client, scope }: { client: HubClient; scope: string }) {
  const locale = useAppStore((s) => s.locale) ?? 'zh-CN'
  const [groups, setGroups] = useState<GroupConversation[]>([])
  const [navigation, setNavigation] = useState(() => readGroupNavigation(scope))
  const [dialog, setDialog] = useState(false)
  const [error, setError] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [latest, setLatest] = useState<Record<string, Discussion>>({})
  const loading = useRef(false)
  const alive = useRef(true)
  const loadRevision = useRef(0)
  const load = async () => {
    if (loading.current) return
    loading.current = true
    const requestRevision = loadRevision.current
    try {
      const result = await allPages(cursor => client.listGroups(cursor))
      if (!alive.current || requestRevision !== loadRevision.current) return
      setGroups(current => {
        const unchanged = current.length === result.length && current.every((group, index) => (
          group.id === result[index].id
          && group.version === result[index].version
          && group.status === result[index].status
          && group.activeDiscussionId === result[index].activeDiscussionId
        ))
        return unchanged ? current : result
      })
      setLoaded(true); setError('')
      const recent = await Promise.allSettled(result.map(async group => {
        const page = await client.listDiscussions(group.id)
        const item = (page.items || []).find(d => discussionActive(d.status)) || page.items?.[0]
        return item ? [group.id, item] as const : null
      }))
      if (alive.current && requestRevision === loadRevision.current) {
        const fetched = new Map<string, Discussion>()
        const answered = new Set<string>()
        recent.forEach((item, index) => {
          if (item.status !== 'fulfilled') return
          const groupId = result[index].id
          answered.add(groupId)
          if (item.value) fetched.set(groupId, item.value[1])
        })
        setLatest(old => {
          const next: Record<string, Discussion> = {}
          let changed = false
          for (const group of result) {
            const fetchedItem = fetched.get(group.id) || (!answered.has(group.id) ? old[group.id] : undefined)
            if (!fetchedItem) {
              if (old[group.id]) changed = true
              continue
            }
            const previous = old[group.id]
            if (previous && sameDiscussionSnapshot(previous, fetchedItem)) {
              next[group.id] = previous
            } else {
              next[group.id] = fetchedItem
              changed = true
            }
          }
          return changed || Object.keys(next).length !== Object.keys(old).length ? next : old
        })
      }
    } catch (e) { if (alive.current) setError(String(e)) }
    finally { loading.current = false }
  }
  useEffect(() => {
    alive.current = true
    void load()
    const timer = setInterval(() => {
      if (document.visibilityState !== 'hidden') void load()
    }, 10000)
    return () => { alive.current = false; clearInterval(timer) }
  }, [client])
  useEffect(() => { writeGroupNavigation(scope, navigation) }, [scope, navigation])
  useEffect(() => {
    if (!navigation.groupId && groups.length) setNavigation((old) => old.groupId ? old : { ...old, groupId: groups[0].id })
  }, [groups, navigation.groupId])
  const group = groups.find(g => g.id === navigation.groupId)
  const createButton = <button className="primary-button compact group-create-button" onClick={() => setDialog(true)}><Icon name="plus" size={14} />{translate(locale, 'groups.create')}</button>
  const deleteGroup = (id: string) => {
    loadRevision.current += 1
    const remaining = groups.filter(item => item.id !== id)
    setGroups(remaining)
    setLatest(old => {
      const next = { ...old }
      delete next[id]
      return next
    })
    setNavigation(old => {
      const discussions = { ...old.discussions }
      delete discussions[id]
      return { groupId: old.groupId === id ? remaining[0]?.id || '' : old.groupId, discussions }
    })
  }

  return <div className="group-workspace">
    <aside className="group-list">
      <header className="group-list-header">
        <div><small>GROUP CHATS</small><h2>{translate(locale, 'groups.title')}</h2></div>
        {createButton}
      </header>
      {error && <p role="alert" className="group-warning group-list-error">{error}<button className="text-button" onClick={() => void load()}>重新加载</button></p>}
      {!loaded && !error && <LoadingState compact label={translate(locale, 'groups.loading')} className="group-list-loading" />}
      {loaded && !groups.length && <FeedbackState compact icon="agents" title={translate(locale, 'groups.emptyTitle')} description={translate(locale, 'groups.emptyDesc')} action={createButton} className="group-list-feedback" />}
      <div className="group-list-items">
        {groups.map(g => {
          const recent = latest[g.id]
          const waiting = recent?.executions?.some(e => e.status === 'waiting_approval')
          const state = g.status === 'archived' ? translate(locale, 'groups.state.archived') : waiting ? translate(locale, 'groups.state.waiting') : g.activeDiscussionId ? translate(locale, 'groups.state.running') : translate(locale, 'groups.state.idle')
          return <button className={`group-list-item ${g.id === navigation.groupId ? 'selected' : ''}`} key={g.id} aria-current={g.id === navigation.groupId ? 'true' : undefined} onClick={() => setNavigation(old => ({ ...old, groupId: g.id }))}>
            <span className="group-list-top">
              <span className={`group-mode-badge ${g.allowTools ? 'tools' : ''}`}>{g.allowTools ? translate(locale, 'groups.mode.tools') : translate(locale, 'groups.mode.text')}</span>
              <span className={`group-state ${waiting ? 'waiting' : g.activeDiscussionId ? 'running' : ''}`}>{state}</span>
            </span>
            <strong>{g.name}</strong>
            <small className="group-list-members">{memberSummary(g)}</small>
            {recent && <small className="group-list-latest">{recent.topic} · {statusLabel(recent.status)}</small>}
          </button>
        })}
      </div>
    </aside>
    {group
      ? <GroupPane key={group.id} client={client} group={group} selectedId={navigation.discussions[group.id] || ''} onSelect={id => setNavigation(old => ({ ...old, discussions: { ...old.discussions, [group.id]: id } }))} onGroupChanged={g => { if (alive.current) setGroups(old => {
        const index = old.findIndex(item => item.id === g.id)
        if (index < 0) return [g, ...old]
        const previous = old[index]
        if (
          g.version <= previous.version
          && g.status === previous.status
          && g.activeDiscussionId === previous.activeDiscussionId
          && g.name === previous.name
          && g.allowTools === previous.allowTools
        ) return old
        const next = [...old]
        next[index] = g
        return next
      }) }} onDiscussionChanged={d => setLatest(old => {
        const current = old[group.id]
        return !current || current.id === d.id || discussionActive(d.status) ? { ...old, [group.id]: d } : old
      })} onDeleted={() => deleteGroup(group.id)} />
      : <FeedbackState className="group-welcome" icon="agents" title={translate(locale, 'groups.welcomeTitle')} description={translate(locale, 'groups.welcomeDesc')} action={!!groups.length ? createButton : undefined} />}
    {dialog && <GroupDialog client={client} onClose={() => setDialog(false)} onSaved={g => { if (!alive.current) return; loadRevision.current += 1; setGroups(old => [g, ...old]); setNavigation(old => ({ ...old, groupId: g.id })); setDialog(false) }} />}
  </div>
}

function GroupPane({ client, group, selectedId, onSelect, onGroupChanged, onDiscussionChanged, onDeleted }: { client: HubClient; group: GroupConversation; selectedId: string; onSelect: (id: string) => void; onGroupChanged: (g: GroupConversation) => void; onDiscussionChanged: (d: Discussion) => void; onDeleted: () => void }) {
  const [history, setHistory] = useState<Discussion[]>([])
  const [editing, setEditing] = useState(false)
  const [parentId, setParentId] = useState<string>()
  const [draftVersion, setDraftVersion] = useState(0)
  const [composerOpen, setComposerOpen] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const alive = useRef(true)
  const pending = useRef(false)
  const historyItems = useRef<Discussion[]>([])
  const historyLoaded = useRef(false)
  const syncHistory = (incoming: Discussion[], replace = false) => {
    const next = replace ? mergeDiscussionHistory([], incoming) : mergeDiscussionHistory(historyItems.current, incoming)
    historyItems.current = next
    setHistory(next)
    return next
  }
  useEffect(() => {
    alive.current = true
    let loading = false
    let canceled = false
    const refresh = async () => {
      if (loading) return
      loading = true
      try {
        const discussions = historyLoaded.current
          ? client.listDiscussions(group.id).then(page => page.items || [])
          : allPages(cursor => client.listDiscussions(group.id, cursor))
        const [items, fresh] = await Promise.all([discussions, client.getGroup(group.id)])
        if (!canceled) {
          historyLoaded.current = true
          const merged = syncHistory(items, !historyItems.current.length)
          onGroupChanged(fresh)
          const resolved = resolveDiscussionSelection(selectedId, merged, fresh.activeDiscussionId)
          if (resolved !== selectedId) onSelect(resolved)
        }
      } catch (e) { if (!canceled) setError(String(e)) } finally { loading = false }
    }
    void refresh()
    const timer = setInterval(() => {
      if (document.visibilityState !== 'hidden') void refresh()
    }, 10000)
    return () => { canceled = true; alive.current = false; clearInterval(timer) }
  }, [client, group.id, selectedId])
  const active = !!group.activeDiscussionId || history.some(d => discussionActive(d.status))
  const archived = group.status === 'archived'
  const run = async (operation: () => Promise<void>) => {
    if (pending.current) return
    pending.current = true; setBusy(true); setError('')
    try { await operation() } catch (e) { if (alive.current) setError(String(e)) } finally { pending.current = false; if (alive.current) setBusy(false) }
  }
  const submit = async (input: DiscussionInput) => {
    let success = false
    await run(async () => {
      const discussion = await client.createDiscussion(group.id, input)
      if (!alive.current) return
      syncHistory([discussion])
      onDiscussionChanged(discussion)
      onGroupChanged({ ...group, activeDiscussionId: discussion.id })
      onSelect(discussion.id); setParentId(undefined); setComposerOpen(false); success = true
    })
    return success
  }
  const moderator = group.members.find(member => member.agentId === group.moderatorAgentId)
  const otherMembers = group.members.filter(member => member.agentId !== group.moderatorAgentId).map(member => member.name)
  const memberDetails = group.members.map(member => `${member.name} · ${member.role}${member.agentId === group.moderatorAgentId ? '（主持人）' : ''}`).join('\n')
  return <section className="group-main">
    <header className="group-header">
      <div className="group-title-block">
        <div className="group-title-line">
          <h2>{group.name}</h2>
          <span className={`group-mode-badge ${group.allowTools ? 'tools' : ''}`}>{group.allowTools ? '允许工具' : '纯文本'}</span>
          {archived && <span className="group-state">已归档</span>}
        </div>
        <div className="group-member-line" title={memberDetails}>
          <span className="group-member-avatars" aria-hidden="true">
            {group.members.map(member => <span key={member.agentId}>{member.name.slice(0, 1).toUpperCase()}</span>)}
          </span>
          <strong>主持人 {moderator?.name || group.moderatorAgentId}</strong>
          {moderator?.role && <span className="group-member-moderator-role">{moderator.role}</span>}
          {!!otherMembers.length && <span className="group-member-names">{otherMembers.join(' · ')}</span>}
        </div>
      </div>
      <div className="group-actions">
        <button className="secondary-button compact" disabled={active || archived || busy} onClick={() => setEditing(true)}><Icon name="edit" size={14} />编辑</button>
        <button className="secondary-button compact" disabled={active || archived || busy} onClick={() => void run(async () => { const saved = await client.archiveGroup(group); if (alive.current) onGroupChanged(saved) })}>{archived ? '已归档' : '归档'}</button>
        <button className="danger-button compact" disabled={active || busy} title={active ? '请先停止当前讨论' : undefined} onClick={() => setConfirmDelete(true)}><Icon name="trash" size={14} />删除</button>
      </div>
    </header>
    {error && <p className="group-warning group-inline-error" role="alert">{error}</p>}
    {selectedId
      ? <DiscussionPane key={selectedId} client={client} id={selectedId} history={history} onSelect={id => { onSelect(id); setParentId(undefined) }} archived={archived} onChanged={d => { syncHistory([d]); onDiscussionChanged(d) }} />
      : archived
        ? <div className="group-empty group-empty-pane"><span className="group-empty-mark"><Icon name="chat" size={22} /></span><h3>群聊已归档</h3><p>归档后不再接受新讨论；已有的历史讨论仍可继续查看。</p></div>
        : <div className="group-empty group-empty-pane"><span className="group-empty-mark"><Icon name="chat" size={22} /></span><h3>{group.allowTools ? '填写第一个工具讨论话题' : '填写第一个纯文本讨论话题'}</h3><p>在下方写清目标、已知材料和预期结果，成员会按要求独立分析并形成结论。</p></div>}
    {!archived && (!selectedId || composerOpen)
      ? <TopicForm key={`${group.id}-${draftVersion}`} group={group} parentId={parentId} disabled={active} busy={busy} onSubmit={submit} onCancel={selectedId ? () => setComposerOpen(false) : undefined} />
      : !archived && <div className="group-composer-launcher">
        <div><strong>准备下一次讨论？</strong><small>可以基于当前结论继续追问，或发起一个全新话题。</small></div>
        <div className="group-composer-launcher-actions">
          <button className="secondary-button compact" onClick={() => { setParentId(selectedId); setDraftVersion(v => v + 1); setComposerOpen(true) }}>基于结论追问</button>
          <button className="primary-button compact" onClick={() => { setParentId(undefined); setDraftVersion(v => v + 1); setComposerOpen(true) }}><Icon name="plus" size={13} />发起新话题</button>
        </div>
      </div>}
    {editing && <GroupDialog client={client} group={group} onClose={() => setEditing(false)} onSaved={g => { if (alive.current) { onGroupChanged(g); setEditing(false) } }} />}
    {confirmDelete && <ConfirmDialog
      title="删除群聊"
      message={`确认永久删除群聊「${group.name}」？`}
      detail="群聊下的全部讨论记录、子会话和运行事件都会被删除，此操作无法撤销。"
      confirmLabel="删除群聊"
      onClose={() => { if (alive.current) setConfirmDelete(false) }}
      onConfirm={async () => { await client.deleteGroup(group.id); onDeleted() }}
    />}
  </section>
}

function DiscussionPane({ client, id, history, onSelect, archived, onChanged }: { client: HubClient; id: string; history: Discussion[]; onSelect: (id: string) => void; archived: boolean; onChanged: (d: Discussion) => void }) {
  const { discussion, events, error: streamError, accept, refresh } = useDiscussion(client, id)
  const [transcript, setTranscript] = useState<DiscussionExecution | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const alive = useRef(true)
  const pending = useRef(false)
  useEffect(() => { alive.current = true; return () => { alive.current = false } }, [])
  useEffect(() => { if (discussion) onChanged(discussion) }, [discussion])
  useEffect(() => {
    if (history.length < 2) return
    const onDiscussionShortcut = (event: KeyboardEvent) => {
      if (!event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
      const key = event.key.toLowerCase()
      if (key !== 'j' && key !== 'k') return
      const target = event.target as HTMLElement | null
      if (target && (target.matches('input, textarea, select, [contenteditable="true"]') || target.closest('.terminal-host'))) return
      event.preventDefault()
      const current = history.findIndex((item) => item.id === id)
      const step = key === 'j' ? 1 : -1
      const next = current < 0 ? 0 : (current + step + history.length) % history.length
      onSelect(history[next].id)
    }
    window.addEventListener('keydown', onDiscussionShortcut)
    return () => window.removeEventListener('keydown', onDiscussionShortcut)
  }, [history, id, onSelect])
  const run = async (operation: () => Promise<void>) => {
    if (pending.current) return
    pending.current = true; setBusy(true); setError('')
    try { await operation(); if (alive.current) await refresh() } catch (e) { if (alive.current) setError(String(e)) } finally { pending.current = false; if (alive.current) setBusy(false) }
  }
  const approval = (e: DiscussionExecution, a: ApprovalEntry, decision: ApprovalDecision, scope?: 'once' | 'session') => void run(() => client.decideApproval(e.turnId, a.id, decision, scope))
  if (!discussion) return <>
    <div className="group-discussion-bar group-discussion-bar-loading">
      <label className="group-discussion-select">
        <Icon name="chat" size={14} />
        <span>讨论</span>
        <select aria-label="切换讨论记录" value={id} onChange={event => onSelect(event.target.value)} aria-keyshortcuts="Alt+K Alt+J" title="Alt+K / Alt+J 切换讨论">
          {history.map(item => <option key={item.id} value={item.id}>{item.topic} · {statusLabel(item.status)}</option>)}
          {!history.some(item => item.id === id) && <option value={id}>{id}</option>}
        </select>
      </label>
    </div>
    <div className="group-empty"><p>{streamError || '正在加载讨论…'}</p><button className="text-button" onClick={() => void refresh()}>刷新</button></div>
  </>
  const currentExecutions = (discussion.executions || []).filter(e => e.revision === discussion.activeRevision)
  const effectiveStages = effectiveStageExecutions(discussion, discussion.activeRevision)
  const currentSummary = currentExecutions.find(e => e.kind === 'summary')
  const settled = currentExecutions.filter(e => !executionActive(e.status)).length
  const total = currentExecutions.length
  const waitingApproval = currentExecutions.some(e => e.status === 'waiting_approval')
  const resultSummary = discussion.revisions?.find(r => r.revision === discussion.activeRevision)?.summary || ''
  const currentPhase = discussion.phase || (discussion.status === 'pending' ? 'round_1' : '')
  const roundOneSuccess = effectiveStages.members.filter(e => e.round === 1 && e.status === 'succeeded').length
  const terminal = !discussionActive(discussion.status)
  const stageDefs = [
    { key: 'round_1', label: '独立分析' },
    ...(discussion.maxRounds === 2 ? [{ key: 'round_2', label: '交叉评议' }] : []),
    { key: 'summary', label: '主持人总结' },
  ]
  const activeStageIndex = stageDefs.findIndex(stage => stage.key === currentPhase)
  const stages = stageDefs.map((stage, index) => {
    const entries = stage.key === 'summary'
      ? (currentSummary ? [currentSummary] : [])
      : effectiveStages.members.filter(e => e.round === Number(stage.key.slice(-1)))
    const stageSettled = entries.filter(e => !executionActive(e.status)).length
    const isActive = !terminal && currentPhase === stage.key
    const skippedRoundTwo = stage.key === 'round_2' && roundOneSuccess < 2 && (discussion.phase === 'summary' || terminal)
    let state: 'active' | 'done' | 'pending' | 'skipped' = entries.length > 0 && stageSettled === entries.length
      ? 'done'
      : isActive
        ? 'active'
        : skippedRoundTwo
          ? 'skipped'
          : 'pending'
    if (stage.key === 'summary' && terminal) {
      if (resultSummary) state = 'done'
      else if (discussion.canResume) state = 'pending'
      else if (!entries.length) state = 'skipped'
    }
    if (!isActive && activeStageIndex > index && entries.length > 0) state = 'done'
    const detail = state === 'skipped'
      ? '未执行'
      : stage.key === 'summary' && resultSummary
        ? '已有结论'
        : terminal && stage.key === 'summary' && discussion.canResume
          ? '待继续'
          : entries.length ? `${stageSettled}/${entries.length}` : '待开始'
    return { ...stage, index, state, detail }
  })
  const jumpToStage = (key: string) => {
    const targetId = key === 'summary'
      ? `discussion-${discussion.id}-summary`
      : `discussion-${discussion.id}-round-${key.slice(-1)}`
    document.getElementById(targetId)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }
  return <>
    <div className="group-discussion-bar">
      <label className="group-discussion-select">
        <Icon name="chat" size={14} />
        <span>讨论</span>
        <select aria-label="切换讨论记录" value={discussion.id} onChange={event => onSelect(event.target.value)} aria-keyshortcuts="Alt+K Alt+J" title="Alt+K / Alt+J 切换讨论">
          {history.map(item => <option key={item.id} value={item.id}>{item.topic} · {statusLabel(item.status)}</option>)}
          {!history.some(item => item.id === discussion.id) && <option value={discussion.id}>{discussion.topic} · {statusLabel(discussion.status)}</option>}
        </select>
      </label>
      <div className="group-stage-rail" aria-label={`讨论阶段，当前修订 ${settled}/${total} 项已结束`}>
        {stages.map(stage => <button type="button" className={`group-stage-step state-${stage.state}`} key={stage.key} disabled={stage.state === 'skipped'} title={stage.state === 'skipped' ? '该阶段未执行' : `查看${stage.label}`} aria-current={stage.state === 'active' ? 'step' : undefined} onClick={() => jumpToStage(stage.key)}>
          <span className="group-stage-index">{stage.index + 1}</span>
          <span className="group-stage-copy"><strong>{stage.label}</strong><small>{stage.detail}</small></span>
        </button>)}
      </div>
      <div className="group-discussion-actions">
        <span className={`group-state ${waitingApproval ? 'waiting' : discussion.status === 'running' ? 'running' : discussion.status === 'completed' ? 'done' : ''}`} title={`当前修订 ${settled}/${total} 项已结束`}>{waitingApproval ? '等待审批' : statusLabel(discussion.status)}</span>
        <DiscussionActions discussion={discussion} busy={busy} archived={archived} onCancel={() => void run(async () => accept(await client.cancelDiscussion(id)))} onResume={() => { if (!archived) void run(async () => accept(await client.resumeDiscussion(id))) }} />
      </div>
    </div>
    {(error || streamError) && <p role="status" className="group-warning group-inline-error">{error || streamError}</p>}
    <DiscussionTimeline discussion={discussion} events={events} busy={busy || archived} onRetry={e => { if (!archived) void run(async () => accept(await client.retryExecution(id, e.id))) }} onTranscript={setTranscript} onApproval={approval} onCancelTurn={e => void run(() => client.cancelTurn(e.turnId))} />
    {transcript && <TranscriptDialog client={client} discussion={discussion} execution={transcript} onClose={() => setTranscript(null)} />}
  </>
}
