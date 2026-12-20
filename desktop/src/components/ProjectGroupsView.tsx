import { useEffect, useMemo, useRef, useState } from 'react'
import { HubClient } from '../lib/api'
import { connectionScope } from '../lib/discussion'
import { requirementStatusLabel, roleLabel, summarizeGroupMembers, type ProjectGroup, type ProjectRequirement } from '../lib/projectGroups'
import { useAppStore } from '../store/useAppStore'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'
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
  const { mode, activeProfileId, profiles, localService, currentUser, serviceState } = useAppStore()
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
  if (!resolved || resolved.identity !== identity) return <div className="empty-state"><h2>项目组</h2><p>{error || (identity.ready ? '正在加载当前连接的项目组…' : '请先连接 Hub。')}</p></div>
  return <ProjectWorkspace key={resolved.scope} scope={resolved.scope} client={resolved.client} />
}

function navigationKey(scope: string) { return `agent-registry.project-groups.nav.${scope}` }

function ProjectWorkspace({ scope, client }: { scope: string; client: HubClient }) {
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
    const poll = async () => {
      try {
        const [group, page] = await Promise.all([client.getProjectGroup(selectedGroup.id), client.listProjectRequirements(selectedGroup.id)])
        if (stopped || !alive.current) return
        setGroups(current => current.map(item => item.id === group.id ? group : item))
        const latest = page.items || []
        setRequirements(current => {
          const byId = new Map(current.map(item => [item.id, item]))
          for (const item of latest) {
            const previous = byId.get(item.id)
            if (!previous || item.version >= previous.version) byId.set(item.id, item)
          }
          return [...byId.values()].sort((a, b) => b.createdAt.localeCompare(a.createdAt))
        })
        if (selectedRequirementId) {
          const fresh = await client.getProjectRequirement(selectedRequirementId)
          if (!stopped && alive.current) {
            setRequirements(current => {
              const byId = new Map(current.map(item => [item.id, item]))
              const previous = byId.get(fresh.id)
              if (!previous || fresh.version >= previous.version) byId.set(fresh.id, fresh)
              return [...byId.values()].sort((a, b) => b.createdAt.localeCompare(a.createdAt))
            })
          }
        }
      } catch (e) { if (!stopped && alive.current) setError(String(e)) }
    }
    void poll()
    const timer = window.setInterval(() => void poll(), 2500)
    return () => { stopped = true; window.clearInterval(timer) }
  }, [client, selectedGroup?.id, selectedRequirementId])

  const updateGroup = (saved: ProjectGroup) => setGroups(current => current.some(group => group.id === saved.id) ? current.map(group => group.id === saved.id ? saved : group) : [saved, ...current])
  const updateRequirement = (saved: ProjectRequirement) => {
    setRequirements(current => current.some(item => item.id === saved.id) ? current.map(item => item.id === saved.id ? saved : item) : [saved, ...current])
    setSelectedRequirementId(saved.id)
  }

  const startRequirement = async () => {
    if (!selectedGroup || !prompt.trim() || busy) return
    setBusy(true); setError('')
    try {
      const created = await client.createProjectRequirement(selectedGroup.id, prompt.trim(), crypto.randomUUID())
      updateRequirement(created); setPrompt('')
    } catch (e) { setError(String(e)) } finally { setBusy(false) }
  }

  return <div className="project-workspace">
    <aside className="project-sidebar">
      <header className="project-sidebar-header"><div><small>PROJECT GROUPS</small><h2>项目组</h2></div><button className="primary-button compact" onClick={() => { setEditing(null); setDialogOpen(true) }}><Icon name="plus" size={13} />新建</button></header>
      {error && <p role="alert" className="project-banner warning">{error}</p>}
      {!loaded && !error && <p className="project-muted">正在读取项目组…</p>}
      {loaded && !groups.length && <div className="project-empty"><span className="group-empty-mark"><Icon name="workspace" size={22} /></span><strong>还没有项目组</strong><p>创建项目组，配置负责人、开发 Agent 和验证环境。</p></div>}
      <div className="project-group-list">
        {groups.map(group => <button key={group.id} className={`project-group-item ${group.id === selectedGroupId ? 'selected' : ''}`} aria-current={group.id === selectedGroupId ? 'true' : undefined} onClick={() => setSelectedGroupId(group.id)}>
          <span className="project-group-item-top"><strong>{group.name}</strong><span className={`project-status-pill status-${group.status}`}>{group.status === 'archived' ? '已归档' : group.activeRequirementId ? '需求进行中' : '空闲'}</span></span>
          <small>{group.repositories.length} 个仓库 · {summarizeGroupMembers(group.members).length} 位成员</small>
          <small className="project-group-members">{summarizeGroupMembers(group.members).map(member => member.name).join(' · ')}</small>
        </button>)}
      </div>
    </aside>

    <main className="project-main">
      {!selectedGroup ? <div className="project-empty project-empty-main"><span className="group-empty-mark"><Icon name="workspace" size={24} /></span><h2>项目组</h2><p>选择一个项目组，或者先创建一个项目组。</p></div> : <>
        <header className="project-header">
          <div><div className="project-title-line"><h2>{selectedGroup.name}</h2><span className="group-mode-badge">单项目 · 多仓库</span></div><p>{selectedGroup.description || '通过分支和工作目录协调多个 Agent 协作。'}</p><div className="project-member-line">{summarizeGroupMembers(selectedGroup.members).map(member => <span key={member.agentId} className="project-member-chip"><strong>{member.name}</strong><em>{roleLabel(member.role)}{member.repositoryCount > 1 ? ` · ${member.repositoryCount} 个仓库` : ''}</em></span>)}</div></div>
          <div className="project-header-actions"><button className="secondary-button compact" disabled={!!selectedGroup.activeRequirementId || selectedGroup.status === 'archived'} onClick={() => { setEditing(selectedGroup); setDialogOpen(true) }}><Icon name="edit" size={13} />编辑</button><button className="secondary-button compact" disabled={!!selectedGroup.activeRequirementId || selectedGroup.status === 'archived'} onClick={() => void client.archiveProjectGroup(selectedGroup).then(updateGroup).catch(e => setError(String(e)))}>{selectedGroup.status === 'archived' ? '已归档' : '归档'}</button><button className="danger-button compact" disabled={!!selectedGroup.activeRequirementId} onClick={() => setDeleteTarget(selectedGroup)}><Icon name="trash" size={13} />删除</button></div>
        </header>

        <div className="project-requirement-bar">
          <label><span>需求记录</span><select value={selectedRequirementId} onChange={event => setSelectedRequirementId(event.target.value)}><option value="">选择需求</option>{requirements.map(item => <option key={item.id} value={item.id}>{item.title} · {requirementStatusLabel(item.status)}</option>)}</select></label>
          {requirements.length > 0 && <span className="project-muted">{requirements.length} 个需求 · 同一时间只运行一个</span>}
        </div>

        {selectedRequirement
          ? <RequirementPanel key={selectedRequirement.id} client={client} group={selectedGroup} requirement={selectedRequirement} onChanged={updateRequirement} />
          : <div className="project-new-requirement"><span className="group-empty-mark"><Icon name="chat" size={22} /></span><h3>{activeRequirement ? '请选择一个需求继续查看' : '发送第一个需求给负责人'}</h3><p>{activeRequirement ? '当前项目仍有进行中的需求，完成或取消后才能发起新需求。' : '负责人会先与你确认需求，再生成团队和任务计划，由你确认后开始执行。'}</p>{!activeRequirement && <div className="project-requirement-composer"><textarea rows={4} value={prompt} onChange={event => setPrompt(event.target.value)} placeholder="描述要完成的功能、范围和期望结果…" /><button className="primary-button" disabled={busy || !prompt.trim()} onClick={() => void startRequirement()}><Icon name="play" size={14} />{busy ? '发送中…' : '发送给负责人'}</button></div>}</div>}
      </>}
    </main>

    {dialogOpen && <ProjectGroupDialog client={client} group={editing || undefined} onClose={() => { setDialogOpen(false); setEditing(null) }} onSaved={saved => { updateGroup(saved); setSelectedGroupId(saved.id); setDialogOpen(false); setEditing(null) }} />}
    {deleteTarget && <ConfirmDialog title="删除项目组" message={`确认永久删除项目组「${deleteTarget.name}」？`} detail="项目组、需求记录和项目会话引用将被删除；已推送的 Git 分支保留。" confirmLabel="删除项目组" onClose={() => setDeleteTarget(null)} onConfirm={async () => { await client.deleteProjectGroup(deleteTarget.id); setGroups(current => current.filter(group => group.id !== deleteTarget.id)); setDeleteTarget(null) }} />}
  </div>
}
