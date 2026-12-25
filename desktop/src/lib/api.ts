import type { GroupConfig, GroupConversation, GroupCapability, Discussion, DiscussionInput, DiscussionEvent, DiscussionEnd } from './discussion'
import type { ProjectAgentProposal, ProjectGroup, ProjectGroupConfig, ProjectRequirement, ProjectTask } from './projectGroups'
import { NDJSONBuffer } from './ndjson'
import type {
  Agent,
  ApiKey,
  ApprovalDecision,
  ChatAttachment,
  ChatEvent,
  CreatedKey,
  EndFrame,
  LastCheck,
  Page,
  Session,
  StreamMeta,
  StreamResult,
  Turn,
} from '../types'
import { consumeNDJSON, type NDJSONHandlers } from './ndjson'
import { httpFetch } from './tauri'

// Keep replay pages small enough that one NDJSON read stays interactive on the
// WebView thread. Large turns stream across a few async requests instead.
const TURN_EVENTS_PAGE_LIMIT = 2000

export class ApiError extends Error {
  readonly status: number
  readonly code: string

  constructor(message: string, status = 0, code = 'network_error') {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

export interface AgentQuery {
  owner?: string
  type?: string
  status?: string
  limit?: number
  cursor?: string
}

export interface CreateAgentInput {
  name: string
  type: string
  description: string
  visibility: 'private' | 'public'
  conn: {
    mode: string
    native: Record<string, unknown>
    endpoint?: string
    runnerBinding?: string
  }
  policy: {
    maxTurnsPerSession: number
    maxDurationSeconds: number
  }
}

export interface UpdateAgentInput {
  name?: string
  description?: string
  visibility?: 'private' | 'public'
  conn?: {
    mode?: string
    native?: Record<string, unknown>
    endpoint?: string
  }
  policy?: {
    maxTurnsPerSession: number
    maxDurationSeconds: number
  }
}

export interface StreamHandlers extends NDJSONHandlers {
  onMeta?: (meta: StreamMeta) => void
}

export function normalizeHubUrl(raw: string): string {
  const value = raw.trim().replace(/\/+$/, '')
  if (!value) throw new ApiError('Hub 地址不能为空')
  let parsed: URL
  try {
    parsed = new URL(value)
  } catch {
    throw new ApiError('Hub 地址必须是完整的 http(s) URL')
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new ApiError('Hub 地址只支持 http:// 或 https://')
  }
  return value
}

export class HubClient {
  readonly baseUrl: string
  readonly token: string

  constructor(baseUrl: string, token: string) {
    this.baseUrl = normalizeHubUrl(baseUrl)
    this.token = token
  }

  private headers(hasBody = false): HeadersInit {
    const headers: Record<string, string> = {}
    if (this.token) headers.Authorization = `Bearer ${this.token}`
    if (hasBody) headers['Content-Type'] = 'application/json'
    return headers
  }

  private async request<T>(path: string, init: RequestInit = {}): Promise<T> {
    let response: Response
    try {
      response = await httpFetch(this.baseUrl + path, {
        ...init,
        headers: { ...this.headers(init.body !== undefined), ...(init.headers ?? {}) },
      })
    } catch (error) {
      throw new ApiError(`无法连接 Hub：${error instanceof Error ? error.message : String(error)}`)
    }
    if (!response.ok) throw await errorFromResponse(response)
    if (response.status === 204) return undefined as T
    const text = await response.text()
    if (!text) return undefined as T
    try {
      return JSON.parse(text) as T
    } catch {
      return text as T
    }
  }

  async verify(): Promise<void> {
    await this.me()
  }

  async me(): Promise<{ id: string; name: string }> {
    return this.request('/api/v1/auth/me')
  }

  async listAgents(query: AgentQuery = {}): Promise<Page<Agent>> {
    const params = new URLSearchParams()
    if (query.owner) params.set('owner', query.owner)
    if (query.type) params.set('type', query.type)
    if (query.status) params.set('status', query.status)
    if (query.limit) params.set('limit', String(query.limit))
    if (query.cursor) params.set('cursor', query.cursor)
    const suffix = params.size ? `?${params}` : ''
    return this.request(`/api/v1/agents${suffix}`)
  }

  async getAgent(id: string): Promise<Agent> {
    return this.request(`/api/v1/agents/${encodeURIComponent(id)}`)
  }

  async createAgent(input: CreateAgentInput): Promise<Agent> {
    return this.request('/api/v1/agents', {
      method: 'POST',
      body: JSON.stringify(input),
    })
  }

  async updateAgent(id: string, input: UpdateAgentInput): Promise<Agent> {
    return this.request(`/api/v1/agents/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(input),
    })
  }

  async checkAgent(id: string): Promise<LastCheck> {
    return this.request(`/api/v1/agents/${encodeURIComponent(id)}/check`, {
      method: 'POST',
      body: JSON.stringify({}),
    })
  }

  async deleteAgent(id: string, force = false): Promise<void> {
    const suffix = force ? '?force=1' : ''
    await this.request(`/api/v1/agents/${encodeURIComponent(id)}${suffix}`, { method: 'DELETE' })
  }

  async listSessions(agentId?: string, limit = 50): Promise<Page<Session>> {
    const params = new URLSearchParams()
    if (agentId) params.set('agent', agentId)
    params.set('limit', String(limit))
    return this.request(`/api/v1/sessions?${params}`)
  }

  async getSession(sessionId: string): Promise<Session> {
    return this.request(`/api/v1/sessions/${encodeURIComponent(sessionId)}`)
  }

  async createSession(input: {
    agentId: string
    nativeSessionId?: string
    title?: string
    nativeHistory?: boolean
  }): Promise<Session> {
    return this.request('/api/v1/sessions', {
      method: 'POST',
      body: JSON.stringify(input),
    })
  }

  async deleteSession(sessionId: string): Promise<void> {
    await this.request(`/api/v1/sessions/${encodeURIComponent(sessionId)}`, { method: 'DELETE' })
  }

  async listTurns(sessionId: string, limit = 100, cursor = ''): Promise<Page<Turn>> {
    return this.request(
      `/api/v1/sessions/${encodeURIComponent(sessionId)}/turns?limit=${encodeURIComponent(String(limit))}&cursor=${encodeURIComponent(cursor)}`,
    )
  }

  async cancelTurn(turnId: string): Promise<void> {
    await this.request(`/api/v1/turns/${encodeURIComponent(turnId)}/cancel`, {
      method: 'POST',
      body: JSON.stringify({}),
    })
  }

  async turnEvents(
    turnId: string,
    handlers: NDJSONHandlers = {},
    signal?: AbortSignal,
  ): Promise<EndFrame | null> {
    let cursor = 0
    while (true) {
      signal?.throwIfAborted()
      let response: Response
      try {
        response = await httpFetch(this.baseURL(`/api/v1/turns/${encodeURIComponent(turnId)}/events?limit=${TURN_EVENTS_PAGE_LIMIT}&after=${cursor}`), {
          headers: { ...this.headers(), Accept: 'application/x-ndjson' },
          signal,
        })
      } catch (error) {
        signal?.throwIfAborted()
        if (error instanceof DOMException && error.name === 'AbortError') throw error
        throw new ApiError(`加载执行记录失败：${error instanceof Error ? error.message : String(error)}`)
      }
      signal?.throwIfAborted()
      if (!response.ok) throw await errorFromResponse(response)
      const previousCursor = cursor
      const end = response.body ? await consumeNDJSON(response.body, {
        onEvent: event => {
          if (Number.isSafeInteger(event.seq) && event.seq! > 0) {
            if (event.seq! <= cursor) return
            cursor = event.seq!
          }
          handlers.onEvent?.(event)
        },
      }, signal) : null
      signal?.throwIfAborted()
      if (end) { handlers.onEnd?.(end); return end }
      if (cursor <= previousCursor) throw new ApiError('执行记录回放未推进且缺少结束帧', 0, 'turn_events_no_progress')
    }
  }

  async streamAgentMessage(
    agentId: string,
    prompt: string,
    sessionId: string | null,
    handlers: StreamHandlers,
    signal?: AbortSignal,
    attachments: ChatAttachment[] = [],
  ): Promise<StreamResult> {
    const body: Record<string, unknown> = { prompt }
    if (sessionId) body.sessionId = sessionId
    if (attachments.length > 0) body.attachments = attachments
    return this.stream(
      `/api/v1/agents/${encodeURIComponent(agentId)}/messages`,
      body,
      handlers,
      signal,
    )
  }

  async streamSessionMessage(
    sessionId: string,
    prompt: string,
    handlers: StreamHandlers,
    signal?: AbortSignal,
    attachments: ChatAttachment[] = [],
  ): Promise<StreamResult> {
    const body: Record<string, unknown> = { prompt }
    if (attachments.length > 0) body.attachments = attachments
    return this.stream(
      `/api/v1/sessions/${encodeURIComponent(sessionId)}/messages`,
      body,
      handlers,
      signal,
    )
  }

  private async stream(
    path: string,
    body: Record<string, unknown>,
    handlers: StreamHandlers,
    signal?: AbortSignal,
  ): Promise<StreamResult> {
    let response: Response
    try {
      response = await httpFetch(this.baseURL(path), {
        method: 'POST',
        headers: {
          ...this.headers(true),
          Accept: 'application/x-ndjson',
        },
        body: JSON.stringify(body),
        signal,
      })
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') throw error
      throw new ApiError(`发送消息失败：${error instanceof Error ? error.message : String(error)}`)
    }
    if (!response.ok) throw await errorFromResponse(response)
    if (!response.body) throw new ApiError('服务端没有返回流式响应体')

    const meta: StreamMeta = {
      turnId: response.headers.get('X-Turn-Id') ?? '',
      sessionId: response.headers.get('X-Session-Id') ?? '',
      replayed: response.headers.get('X-Idempotent-Replay') === 'true',
    }
    handlers.onMeta?.(meta)
    const end = await consumeNDJSON(response.body, handlers)
    if (!end) throw new ApiError('流式响应缺少结束帧')
    return { meta, end }
  }

  async listGroups(cursor = ''): Promise<Page<GroupConversation>> {
    return this.request(`/api/v1/groups?limit=100&cursor=${encodeURIComponent(cursor)}`)
  }
  async getGroup(id: string): Promise<GroupConversation> {
    return this.request(`/api/v1/groups/${encodeURIComponent(id)}`)
  }
  async groupCapabilities(): Promise<{ items: GroupCapability[] }> {
    return this.request('/api/v1/groups/capabilities')
  }
  async saveGroup(config: GroupConfig, group?: GroupConversation): Promise<GroupConversation> {
    return this.request('/api/v1/groups' + (group ? `/${encodeURIComponent(group.id)}` : ''), {
      method: group ? 'PATCH' : 'POST', body: JSON.stringify({ ...config, ...(group ? { version: group.version } : {}) }),
    })
  }
  async archiveGroup(group: GroupConversation): Promise<GroupConversation> {
    return this.request(`/api/v1/groups/${encodeURIComponent(group.id)}/archive`, { method: 'POST', body: JSON.stringify({ version: group.version }) })
  }
  async deleteGroup(id: string): Promise<void> {
    await this.request(`/api/v1/groups/${encodeURIComponent(id)}`, { method: 'DELETE' })
  }
  async listDiscussions(groupId: string, cursor = ''): Promise<Page<Discussion>> {
    return this.request(`/api/v1/groups/${encodeURIComponent(groupId)}/discussions?limit=100&cursor=${encodeURIComponent(cursor)}`)
  }
  async createDiscussion(groupId: string, input: DiscussionInput): Promise<Discussion> {
    return this.request(`/api/v1/groups/${encodeURIComponent(groupId)}/discussions`, { method: 'POST', body: JSON.stringify(input) })
  }
  async getDiscussion(id: string): Promise<Discussion> {
    return this.request(`/api/v1/discussions/${encodeURIComponent(id)}`)
  }
  async cancelDiscussion(id: string): Promise<Discussion> {
    return this.request(`/api/v1/discussions/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: '{}' })
  }
  async resumeDiscussion(id: string): Promise<Discussion> {
    return this.request(`/api/v1/discussions/${encodeURIComponent(id)}/resume`, { method: 'POST', body: '{}' })
  }
  async retryExecution(id: string, executionId: string): Promise<Discussion> {
    return this.request(`/api/v1/discussions/${encodeURIComponent(id)}/executions/${encodeURIComponent(executionId)}/retry`, { method: 'POST', body: '{}' })
  }
  async discussionEvents(id: string, after: number, onEvent: (event: DiscussionEvent) => void, signal: AbortSignal): Promise<DiscussionEnd | null> {
    const response = await httpFetch(this.baseURL(`/api/v1/discussions/${encodeURIComponent(id)}/events?after=${after}`), {
      headers: { ...this.headers(), Accept: 'application/x-ndjson' }, signal,
    })
    if (!response.ok) throw await errorFromResponse(response)
    if (!response.body) throw new ApiError('服务端没有返回讨论事件流')
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    const buffer = new NDJSONBuffer()
    let end: DiscussionEnd | null = null
    const consume = (line: string) => {
      const value = JSON.parse(line) as DiscussionEvent | DiscussionEnd
      if (value.type === 'end') end = value as DiscussionEnd
      else onEvent(value as DiscussionEvent)
    }
    const abort = () => { void reader.cancel().catch(() => undefined) }
    signal.addEventListener('abort', abort)
    if (signal.aborted) abort()
    try {
      while (!signal.aborted) {
        const { value, done } = await reader.read()
        if (done) break
        buffer.push(decoder.decode(value, { stream: true })).forEach(consume)
      }
      if (!signal.aborted) {
        buffer.push(decoder.decode()).forEach(consume)
        buffer.finish().forEach(consume)
      }
      return end
    } finally { signal.removeEventListener('abort', abort); reader.releaseLock() }
  }

  async listProjectGroups(cursor = ''): Promise<Page<ProjectGroup>> {
    return this.request(`/api/v1/project-groups?limit=100&cursor=${encodeURIComponent(cursor)}`)
  }
  async getProjectGroup(id: string): Promise<ProjectGroup> {
    return this.request(`/api/v1/project-groups/${encodeURIComponent(id)}`)
  }
  async createProjectGroup(config: ProjectGroupConfig): Promise<ProjectGroup> {
    return this.request('/api/v1/project-groups', { method: 'POST', body: JSON.stringify(config) })
  }
  async updateProjectGroup(group: ProjectGroup, config: ProjectGroupConfig): Promise<ProjectGroup> {
    return this.request(`/api/v1/project-groups/${encodeURIComponent(group.id)}`, { method: 'PATCH', body: JSON.stringify({ ...config, version: group.version }) })
  }
  async archiveProjectGroup(group: ProjectGroup): Promise<ProjectGroup> {
    return this.request(`/api/v1/project-groups/${encodeURIComponent(group.id)}/archive`, { method: 'POST', body: JSON.stringify({ version: group.version }) })
  }
  async deleteProjectGroup(id: string): Promise<void> {
    await this.request(`/api/v1/project-groups/${encodeURIComponent(id)}`, { method: 'DELETE' })
  }
  async listProjectRequirements(groupId: string, cursor = ''): Promise<Page<ProjectRequirement>> {
    return this.request(`/api/v1/project-groups/${encodeURIComponent(groupId)}/requirements?limit=100&cursor=${encodeURIComponent(cursor)}`)
  }
  async createProjectRequirement(groupId: string, prompt: string, idempotencyKey: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-groups/${encodeURIComponent(groupId)}/requirements`, { method: 'POST', body: JSON.stringify({ prompt, idempotencyKey }) })
  }
  async getProjectRequirement(id: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}`)
  }
  async sendProjectRequirementMessage(id: string, content: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/messages`, { method: 'POST', body: JSON.stringify({ content }) })
  }
  async confirmProjectSpec(id: string, spec: string, acceptanceCriteria: string[]): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/confirm-spec`, { method: 'POST', body: JSON.stringify({ spec, acceptanceCriteria }) })
  }
  async confirmProjectSolution(id: string, document: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/confirm-solution`, { method: 'POST', body: JSON.stringify({ document }) })
  }
  async updateProjectPlan(id: string, summary: string, tasks: ProjectTask[], agents: ProjectAgentProposal[] = []): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/plan`, { method: 'PUT', body: JSON.stringify({ summary, tasks, agents }) })
  }
  async confirmProjectPlan(id: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/confirm-plan`, { method: 'POST', body: '{}' })
  }
  async retryProjectPlan(id: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/plan/retry`, { method: 'POST', body: '{}' })
  }
  async resolveProjectDisagreement(id: string, taskId: string, decision: string, notes: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/disagreement`, { method: 'POST', body: JSON.stringify({ taskId, decision, notes }) })
  }
  async verifyProjectRequirement(id: string, passed: boolean, notes: string, failedItems: string[]): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/verify`, { method: 'POST', body: JSON.stringify({ passed, notes, failedItems }) })
  }
  async cancelProjectRequirement(id: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: '{}' })
  }
  async cancelProjectTask(id: string, taskId: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}/cancel`, { method: 'POST', body: '{}' })
  }
  async cancelProjectAttempt(id: string, taskId: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}/cancel-attempt`, { method: 'POST', body: '{}' })
  }
  async retryProjectTask(id: string, taskId: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/tasks/${encodeURIComponent(taskId)}/retry`, { method: 'POST', body: '{}' })
  }
  async assignProjectConflictFixer(id: string, agentId: string): Promise<ProjectRequirement> {
    return this.request(`/api/v1/project-requirements/${encodeURIComponent(id)}/conflict-fixer`, { method: 'POST', body: JSON.stringify({ agentId }) })
  }

  async listKeys(): Promise<ApiKey[]> {
    const page = await this.request<Page<ApiKey>>('/api/v1/api-keys')
    return page.items
  }

  async createKey(name: string, scope: 'user' | 'runner' = 'user'): Promise<CreatedKey> {
    return this.request('/api/v1/api-keys', {
      method: 'POST',
      body: JSON.stringify({ name, scope }),
    })
  }

  async decideApproval(
    turnId: string,
    approvalId: string,
    decision: ApprovalDecision,
    scope?: 'once' | 'session',
  ): Promise<void> {
    await this.request(
      `/api/v1/turns/${encodeURIComponent(turnId)}/approvals/${encodeURIComponent(approvalId)}`,
      {
        method: 'POST',
        body: JSON.stringify({ decision, ...(scope ? { scope } : {}) }),
      },
    )
  }

  async deleteKey(id: string): Promise<void> {
    await this.request(`/api/v1/api-keys/${encodeURIComponent(id)}`, { method: 'DELETE' })
  }

  private baseURL(path: string): string {
    return this.baseUrl + path
  }
}

async function errorFromResponse(response: Response): Promise<ApiError> {
  const text = await response.text()
  try {
    const payload = JSON.parse(text) as { error?: { code?: string; message?: string } }
    if (payload.error) {
      return new ApiError(
        payload.error.message || response.statusText,
        response.status,
        payload.error.code || `http_${response.status}`,
      )
    }
  } catch {
    // Fall through to the raw response text.
  }
  return new ApiError(
    text.trim() || response.statusText || `HTTP ${response.status}`,
    response.status,
    `http_${response.status}`,
  )
}

export type { ChatEvent }
