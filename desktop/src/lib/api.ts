import type {
  Agent,
  ApiKey,
  ApprovalDecision,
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

  async listTurns(sessionId: string, limit = 100): Promise<Page<Turn>> {
    return this.request(
      `/api/v1/sessions/${encodeURIComponent(sessionId)}/turns?limit=${encodeURIComponent(String(limit))}`,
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
    let response: Response
    try {
      response = await httpFetch(this.baseURL(`/api/v1/turns/${encodeURIComponent(turnId)}/events`), {
        headers: { ...this.headers(), Accept: 'application/x-ndjson' },
        signal,
      })
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') throw error
      throw new ApiError(`加载 Turn 事件失败：${error instanceof Error ? error.message : String(error)}`)
    }
    if (!response.ok) throw await errorFromResponse(response)
    if (!response.body) return null
    return consumeNDJSON(response.body, handlers)
  }

  async streamAgentMessage(
    agentId: string,
    prompt: string,
    sessionId: string | null,
    handlers: StreamHandlers,
    signal?: AbortSignal,
  ): Promise<StreamResult> {
    const body: Record<string, string> = { prompt }
    if (sessionId) body.sessionId = sessionId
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
  ): Promise<StreamResult> {
    return this.stream(
      `/api/v1/sessions/${encodeURIComponent(sessionId)}/messages`,
      { prompt },
      handlers,
      signal,
    )
  }

  private async stream(
    path: string,
    body: Record<string, string>,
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
