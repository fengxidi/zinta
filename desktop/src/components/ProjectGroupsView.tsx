import { useEffect, useMemo, useRef, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { HubClient } from '../lib/api'
import { connectionScope } from '../lib/discussion'
import { mergeProjectRequirements, requirementStatusLabel, roleLabel, summarizeGroupMembers, type ProjectGroup, type ProjectRequirement } from '../lib/projectGroups'
import { useAppStore } from '../store/useAppStore'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'
import { FeedbackState, LoadingState } from './FeedbackState'
import { translate } from '../lib/i18n'
import { ProjectGroupDialog } from './project/ProjectGroupDialog'
import { RequirementPanel } from './project/RequirementPanel'
import type { Page } from '../types'
import './project/project.css'

async function allPages<T>(load: (cursor: string) => Promise<Page<T>>) {
  const items: T[] = []
  const seen = new Set<string>()
  let cursor = ''
  do {
    seen.add(cursor)
    const page = await load(cursor)
    items.push(...(page.items || []))
    cursor = page.nextCursor || ''
  } while (cursor && !seen.has(cursor))
  return items
}

export function ProjectGroupsView() {
  const { locale = 'zh-CN', mode, activeProfileId, profiles, localService, currentUser, serviceState } = useAppStore(useShallow((state) => ({
    locale: state.locale,
    mode: state.mode,
    activeProfileId: state.activeProfileId,
    profiles: state.profiles,
    localService: state.localService,
    currentUser: state.currentUser,
    serviceState: state.serviceState,
  })))
  const profile = profiles.find(item => item.id === activeProfileId)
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
  if (!resolved || resolved.identity !== identity) return (
    <div className="feedback-page-shell">
      <FeedbackState panel icon="workspace" title={translate(locale, 'projects.title')} description={error || (identity.ready ? translate(locale, 'common.connecting') : translate(locale, 'common.connectFirst'))} error={Boolean(error)} />
    </div>
  )
  return <ProjectWorkspace key={resolved.scope} scope={resolved.scope} client={resolved.client} />
}

function navigationKey(scope: string) { return `zinta.project-groups.nav.${scope}` }

function ProjectWorkspace({ scope, client }: { scope: string; client: HubClient }) {
  const locale = useAppStore((s) => s.locale) ?? 'zh-CN'
  const [groups, setGroups] = useState<ProjectGroup[]>([])
  const [selectedGroupId, setSelectedGroupId] = useState(() => window.localStorage.getItem(navigationKey(scope)) || '')
  const [requirements, setRequirements] = useState<ProjectRequirement[]>([])
  const [selectedRequirementId, setSelectedRequirementId] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editing, setEditing] = useState<ProjectGroup | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<ProjectGroup | null>(null)
  const [prompt, setPrompt] = useState('')
  const [busy, setBusy] = useState(false)
  const [sidebarHidden, setSidebarHidden] = useState(false)
  const alive = useRef(true)
  useEffect(() => { alive.current = true; return () => { alive.current = false } }, [])
  useEffect(() => { window.localStorage.setItem(navigationKey(scope), selectedGroupId) }, [scope, selectedGroupId])

  const selectedGroup = groups.find(group => group.id === selectedGroupId)
  const selectedRequirement = requirements.find(item => item.id === selectedRequirementId)
  const activeRequirement = requirements.find(item => !['accepted', 'canceled'].includes(item.status))

  const loadGroups = async () => {
    try {
      const items = await allPages(cursor => client.listProjectGroups(cursor))
      if (!alive.current) return
      setGroups(items); setLoaded(true); setError('')
      setSelectedGroupId(current => items.some(group => group.id === current) ? current : items[0]?.id || '')
    } catch (e) { if (alive.current) setError(String(e)) }
  }
  useEffect(() => { void loadGroups() }, [client])

  const loadRequirements = async (groupId: string, keepSelection = false) => {
    try {
      const items = await allPages(cursor => client.listProjectRequirements(groupId, cursor))
      if (!alive.current) return
      setRequirements(items)
      setSelectedRequirementId(current => {
        if (keepSelection && items.some(item => item.id === current)) return current
        return items.find(item => !['accepted', 'canceled'].includes(item.status))?.id || items[0]?.id || ''
      })
    } catch (e) { if (alive.current) setError(String(e)) }
  }
  useEffect(() => {
    if (!selectedGroupId) { setRequirements([]); setSelectedRequirementId(''); return }
    void loadRequirements(selectedGroupId)
  }, [client, selectedGroupId])

  useEffect(() => {
    if (!selectedGroup) return
    let stopped = false
    let inFlight = false
    let timer: number | undefined
    const pollDelay = activeRequirement ? 2500 : 10000
    const poll = async () => {
      if (inFlight || stopped) return
      inFlight = true
      try {
        const [group, page] = await Promise.all([client.getProjectGroup(selectedGroup.id), client.listProjectRequirements(selectedGroup.id)])
        if (stopped || !alive.current) return
        setGroups(current => {
          const index = current.findIndex(item => item.id === group.id)
          if (index < 0) return [group, ...current]
          const previous = current[index]
          if (group.version <= previous.version) return current
          const next = [...current]
          next[index] = group
          return next
        })
        const latest = page.items || []
        setRequirements(current => mergeProjectRequirements(current, latest))
        if (selectedRequirementId) {
          const fresh = await client.getProjectRequirement(selectedRequirementId)
          if (!stopped && alive.current) {
            setRequirements(current => mergeProjectRequirements(current, [fresh]))
          }
        }
      } catch (e) { if (!stopped && alive.current) setError(String(e)) }
      finally { inFlight = false }
    }
    const schedule = () => {
      if (stopped) return
      timer = window.setTimeout(() => {
        if (document.visibilityState === 'hidden') {
          schedule()
          return
        }
        void poll().finally(schedule)
      }, pollDelay)
    }
    void poll().finally(schedule)
    return () => {
      stopped = true
      if (timer !== undefined) window.clearTimeout(timer)
    }
  }, [client, selectedGroup?.id, selectedRequirementId, activeRequirement?.id])

  const updateGroup = (saved: ProjectGroup) => setGroups(current => current.some(group => group.id === saved.id) ? current.map(group => group.id === saved.id ? saved : group) : [saved, ...current])
  const updateRequirement = (saved: ProjectRequirement) => {
    setRequirements(current => current.some(item => item.id === saved.id) ? current.map(item => item.id === saved.id ? saved : item) : [saved, ...current])
    setSelectedRequirementId(saved.id)
  }

  useEffect(() => {
    if (!requirements.length) return
    const onRequirementShortcut = (event: KeyboardEvent) => {
      if (!event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
      const key = event.key.toLowerCase()
      if (key !== 'j' && key !== 'k') return
      const target = event.target as HTMLElement | null
      if (target && (target.matches('input, textarea, select, [contenteditable="true"]') || target.closest('.terminal-host'))) return
      event.preventDefault()
      const current = requirements.findIndex((item) => item.id === selectedRequirementId)
      const step = key === 'j' ? 1 : -1
      const next = current < 0 ? 0 : (current + step + requirements.length) % requirements.length
      setSelectedRequirementId(requirements[next].id)
    }
    window.addEventListener('keydown', onRequirementShortcut)
    return () => window.removeEventListener('keydown', onRequirementShortcut)
  }, [requirements, selectedRequirementId])

  const startRequirement = async () => {
    if (!selectedGroup || !prompt.trim() || busy) return
    setBusy(true); setError('')
    try {
      const created = await client.createProjectRequirement(selectedGroup.id, prompt.trim(), crypto.randomUUID())
      updateRequirement(created); setPrompt('')
    } catch (e) { setError(String(e)) } finally { setBusy(false) }
  }

  return <div className={`project-workspace${sidebarHidden ? ' sidebar-hidden' : ''}`}>
    <aside className="project-sidebar">
      <header className="project-sidebar-header"><div><small>PROJECT GROUPS</small><h2>{translate(locale, 'projects.title')}</h2></div><button className="primary-button compact" onClick={() => { setEditing(null); setDialogOpen(true) }}><Icon name="plus" size={13} />新建</button></header>
      {error && <p role="alert" className="project-banner warning">{error}</p>}
      {!loaded && !error && <LoadingState compact label={translate(locale, 'projects.loading')} className="project-sidebar-loading" />}
      {loaded && !groups.length && <FeedbackState compact icon="workspace" title={translate(locale, 'projects.emptyTitle')} description={translate(locale, 'projects.emptyDesc')} className="project-list-feedback" />}
      <div className="project-group-list">
        {groups.map(group => <button key={group.id} className={`project-group-item ${group.id === selectedGroupId ? 'selected' : ''}`} aria-current={group.id === selectedGroupId ? 'true' : undefined} onClick={() => setSelectedGroupId(group.id)}>
          <span className="project-group-item-top"><strong>{group.name}</strong><span className={`project-status-pill status-${group.status}`}>{group.status === 'archived' ? '已归档' : group.activeRequirementId ? '需求进行中' : '空闲'}</span></span>
          <small>{group.repositories.length} 个仓库 · {summarizeGroupMembers(group.members).length} 位成员</small>
          <small className="project-group-members">{summarizeGroupMembers(group.members).map(member => member.name).join(' · ')}</small>
        </button>)}
      </div>
    </aside>

    <main className="project-main">
      {!selectedGroup ? <FeedbackState icon="workspace" title={translate(locale, 'projects.title')} description={translate(locale, 'projects.selectTitle')} className="project-empty-main" /> : <>
        <header className="project-header">
          <div><div className="project-title-line"><button type="button" className="icon-button project-sidebar-toggle" onClick={() => setSidebarHidden(v => !v)} title={sidebarHidden ? "显示项目组列表" : "收起项目组列表"} aria-label={sidebarHidden ? "显示项目组列表" : "收起项目组列表"}><Icon name="panel" size={15} /></button><h2>{selectedGroup.name}</h2><span className="group-mode-badge">{translate(locale, 'projects.modeBadge')}</span></div><p>{selectedGroup.description || '通过分支和工作目录协调多个 Agent 协作。'}</p><div className="project-member-line">{summarizeGroupMembers(selectedGroup.members).map(member => <span key={member.agentId} className="project-member-chip"><strong>{member.name}</strong><em>{roleLabel(member.role)}{member.repositoryCount > 1 ? ` · ${member.repositoryCount} 个仓库` : ''}</em></span>)}</div></div>
          <div className="project-header-actions"><button className="secondary-button compact" disabled={!!selectedGroup.activeRequirementId || selectedGroup.status === 'archived'} onClick={() => { setEditing(selectedGroup); setDialogOpen(true) }}><Icon name="edit" size={13} />{translate(locale, 'projects.edit')}</button><button className="secondary-button compact" disabled={!!selectedGroup.activeRequirementId || selectedGroup.status === 'archived'} onClick={() => void client.archiveProjectGroup(selectedGroup).then(updateGroup).catch(e => setError(String(e)))}>{selectedGroup.status === 'archived' ? translate(locale, 'projects.archived') : translate(locale, 'projects.archive')}</button><button className="danger-button compact" disabled={!!selectedGroup.activeRequirementId} onClick={() => setDeleteTarget(selectedGroup)}><Icon name="trash" size={13} />{translate(locale, 'projects.delete')}</button></div>
        </header>

        <div className="project-requirement-bar">
          <label><span>{translate(locale, 'projects.requirements')}</span><select value={selectedRequirementId} onChange={event => setSelectedRequirementId(event.target.value)} aria-keyshortcuts="Alt+K Alt+J" title="Alt+K / Alt+J 切换需求"><option value="">{translate(locale, 'projects.selectRequirement')}</option>{requirements.map(item => <option key={item.id} value={item.id}>{item.title} · {requirementStatusLabel(item.status)}</option>)}</select></label>
          <div className="project-requirement-bar-actions">
            {requirements.length > 0 && <span className="project-muted">{requirements.length} 个需求 · 同一时间只运行一个</span>}
            {!activeRequirement && selectedRequirementId && (
              <button type="button" className="primary-button compact" onClick={() => setSelectedRequirementId('')}>
                <Icon name="plus" size={13} />新需求
              </button>
            )}
            <button type="button" className="secondary-button compact" onClick={() => void loadRequirements(selectedGroup.id, true)} title="刷新需求状态">
              <Icon name="refresh" size={13} />刷新
            </button>
          </div>
        </div>

        {selectedRequirement
          ? <RequirementPanel key={selectedRequirement.id} client={client} group={selectedGroup} requirement={selectedRequirement} onChanged={updateRequirement} />
          : <div className="project-new-requirement"><span className="group-empty-mark"><Icon name="chat" size={22} /></span><h3>{activeRequirement ? translate(locale, 'projects.selectReqTitle') : translate(locale, 'projects.newReqTitle')}</h3><p>{activeRequirement ? '当前项目仍有进行中的需求，完成或取消后才能发起新需求。' : '负责人会先与你确认需求，再生成团队和任务计划，由你确认后开始执行。'}</p>{!activeRequirement && <div className="project-requirement-composer"><textarea rows={4} value={prompt} onChange={event => setPrompt(event.target.value)} placeholder={translate(locale, 'projects.reqPlaceholder')} /><button className="primary-button" disabled={busy || !prompt.trim()} onClick={() => void startRequirement()}><Icon name="play" size={14} />{busy ? translate(locale, 'projects.sending') : translate(locale, 'projects.sendToLeader')}</button></div>}</div>}
      </>}
    </main>

    {dialogOpen && <ProjectGroupDialog client={client} group={editing || undefined} onClose={() => { setDialogOpen(false); setEditing(null) }} onSaved={saved => { updateGroup(saved); setSelectedGroupId(saved.id); setDialogOpen(false); setEditing(null) }} />}
    {deleteTarget && <ConfirmDialog title="删除项目组" message={`确认永久删除项目组「${deleteTarget.name}」？`} detail="项目组、需求记录和项目会话引用将被删除；已推送的 Git 分支保留。" confirmLabel="删除项目组" onClose={() => setDeleteTarget(null)} onConfirm={async () => { await client.deleteProjectGroup(deleteTarget.id); setGroups(current => current.filter(group => group.id !== deleteTarget.id)); setDeleteTarget(null) }} />}
  </div>
}
