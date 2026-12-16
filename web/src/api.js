// REST API 封装:token 注入、错误归一化、401 统一跳登录。
// 管理面板与 hub 同源部署(/ui),无跨域问题。

import { t } from './i18n.js'

const TOKEN_KEY = 'agent_registry_token'

export class ApiError extends Error {
  constructor(code, message, status) {
    super(message)
    this.code = code
    this.status = status
  }
}

let onUnauthorized = null

/** 注册 401 回调(由 App 设置,触发登出回到登录页)。 */
export function setUnauthorizedHandler(fn) {
  onUnauthorized = fn
}

export function getToken() {
  return localStorage.getItem(TOKEN_KEY) || ''
}

export function setToken(token) {
  localStorage.setItem(TOKEN_KEY, token)
}

export function clearToken() {
  localStorage.removeItem(TOKEN_KEY)
}

/**
 * 发起一次 API 调用。path 形如 "/api/v1/agents?limit=1"。
 * 返回 JSON 对象;204 返回 null;失败抛 ApiError。
 */
export async function api(path, { method = 'GET', body } = {}) {
  const headers = { Authorization: 'Bearer ' + getToken() }
  if (body !== undefined) headers['Content-Type'] = 'application/json'

  let res
  try {
    res = await fetch(path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    })
  } catch (e) {
    throw new ApiError('network_error', t('api.networkError', { msg: e.message }), 0)
  }

  if (res.status === 401) {
    if (onUnauthorized) onUnauthorized()
    throw new ApiError('unauthorized', t('api.unauthorized'), 401)
  }
  if (res.status === 204) return null

  const text = await res.text()
  let data = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = text
    }
  }
  if (!res.ok) {
    const code = (data && data.error && data.error.code) || 'http_' + res.status
    const message = (data && data.error && data.error.message) || res.statusText
    throw new ApiError(code, message, res.status)
  }
  return data
}

/** 登录验证:能通过鉴权即视为成功。 */
export async function verifyToken(token) {
  const res = await fetch('/api/v1/agents?limit=1', {
    headers: { Authorization: 'Bearer ' + token },
  })
  if (res.status === 401 || res.status === 403) {
    throw new ApiError('unauthorized', t('api.tokenInvalid'), res.status)
  }
  if (!res.ok) {
    throw new ApiError('http_' + res.status, t('api.hubError', { msg: res.statusText }), res.status)
  }
}

/** Fetch the current user's info. */
export async function fetchMe() {
  return api('/api/v1/auth/me')
}

/** 探测当前 token 是否具备 admin 能力。 */
export async function detectAdmin() {
  try {
    await api('/api/v1/admin/metrics')
    return true
  } catch {
    return false
  }
}

/** Parse an error response body into an ApiError. */
async function errorFromResponse(res) {
  const text = await res.text()
  let data = null
  try { data = JSON.parse(text) } catch { data = null }
  const code = (data && data.error && data.error.code) || 'http_' + res.status
  const message = (data && data.error && data.error.message) || res.statusText
  return new ApiError(code, message, res.status)
}

/**
 * Read an NDJSON response, invoking onEvent for each non-terminal frame.
 * Returns {endFrame, lastSeq, count}.
 */
async function readNDJSON(res, onEvent) {
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  let endFrame = null
  let lastSeq = 0
  let count = 0

  const consume = (line) => {
    const trimmed = line.trim()
    if (!trimmed) return
    let obj
    try { obj = JSON.parse(trimmed) } catch { return }
    if (obj.type === 'end') {
      endFrame = obj
      return
    }
    if (obj.seq) lastSeq = Math.max(lastSeq, obj.seq)
    count++
    if (onEvent) onEvent(obj)
  }

  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    const lines = buffer.split('\n')
    buffer = lines.pop() // keep the unfinished line
    for (const line of lines) consume(line)
  }
  if (buffer.trim()) consume(buffer)
  return { endFrame, lastSeq, count }
}

/** Read an authenticated NDJSON endpoint (GET). */
async function getNDJSON(path, onEvent, signal) {
  let res
  try {
    res = await fetch(path, {
      headers: { Authorization: 'Bearer ' + getToken(), Accept: 'application/x-ndjson' },
      signal,
    })
  } catch (e) {
    if (e && e.name === 'AbortError') throw e
    throw new ApiError('network_error', t('api.networkError', { msg: e.message }), 0)
  }
  if (res.status === 401) {
    if (onUnauthorized) onUnauthorized()
    throw new ApiError('unauthorized', t('api.unauthorized'), 401)
  }
  if (!res.ok) throw await errorFromResponse(res)
  return readNDJSON(res, onEvent)
}

/**
 * 向 chat 端点发送消息并逐行读取 NDJSON 流式响应。
 * @param {string} path - API 路径,如 /api/v1/agents/{id}/messages
 * @param {object} body - 请求体 {prompt, sessionId?}
 * @param {function} onEvent - 每收到一个事件时调用(event) => void
 * @param {object} opts - {idempotencyKey?: string, onStart?: ({turnId, sessionId, replayed}) => void}
 * @returns {Promise<object>} end frame 对象 {type:'end', turnId, sessionId, status, error?}
 */
export async function streamMessage(path, body, onEvent, opts = {}) {
  const headers = {
    Authorization: 'Bearer ' + getToken(),
    'Content-Type': 'application/json',
    Accept: 'application/x-ndjson',
  }
  if (opts.idempotencyKey) headers['Idempotency-Key'] = opts.idempotencyKey

  let res
  try {
    res = await fetch(path, { method: 'POST', headers, body: JSON.stringify(body) })
  } catch (e) {
    throw new ApiError('network_error', t('api.networkError', { msg: e.message }), 0)
  }

  if (res.status === 401) {
    if (onUnauthorized) onUnauthorized()
    throw new ApiError('unauthorized', t('api.unauthorized'), 401)
  }
  if (!res.ok) throw await errorFromResponse(res)

  if (opts.onStart) {
    opts.onStart({
      turnId: res.headers.get('X-Turn-Id') || '',
      sessionId: res.headers.get('X-Session-Id') || '',
      replayed: res.headers.get('X-Idempotent-Replay') === 'true',
    })
  }

  const { endFrame } = await readNDJSON(res, onEvent)
  if (!endFrame) {
    throw new ApiError('stream_error', t('api.streamError'), 0)
  }
  return endFrame
}

/**
 * Replay (or live-attach to) a turn's events from `after`. Follows pagination
 * when the server truncated the response (no end frame), so callers always
 * observe every event and the terminal end frame.
 */
export async function replayTurnEvents(turnId, onEvent, { after = 0, limit = 5000, signal } = {}) {
  let cursor = after
  let lastEnd = null
  for (;;) {
    const q = new URLSearchParams({ limit: String(limit) })
    if (cursor) q.set('after', String(cursor))
    const { endFrame, lastSeq } = await getNDJSON(
      `/api/v1/turns/${encodeURIComponent(turnId)}/events?${q.toString()}`,
      onEvent,
      signal,
    )
    if (endFrame) lastEnd = endFrame
    if (endFrame || lastSeq <= cursor) return lastEnd || endFrame
    cursor = lastSeq
  }
}

/** Paginated turn list of one of the caller's sessions. */
export async function listSessionTurns(sessionId, { limit = 100, cursor = '' } = {}) {
  const q = new URLSearchParams({ limit: String(limit) })
  if (cursor) q.set('cursor', cursor)
  return api(`/api/v1/sessions/${encodeURIComponent(sessionId)}/turns?${q.toString()}`)
}

/** Request cancellation of a running turn. */
export async function cancelTurn(turnId) {
  return api(`/api/v1/turns/${encodeURIComponent(turnId)}/cancel`, { method: 'POST' })
}

/** Pause a session: the transcript is kept and further turns are refused. */
export async function pauseSession(sessionId) {
  return api(`/api/v1/sessions/${encodeURIComponent(sessionId)}/close`, { method: 'POST' })
}

/** Permanently delete a session together with its transcript. */
export async function deleteSession(sessionId) {
  await api(`/api/v1/sessions/${encodeURIComponent(sessionId)}`, { method: 'DELETE' })
}

/** Create / rotate the expiring read-only share link of a session. */
export async function shareSession(sessionId, ttlSeconds) {
  return api(`/api/v1/sessions/${encodeURIComponent(sessionId)}/share`, {
    method: 'PUT',
    body: { ttlSeconds },
  })
}

/** Revoke the share link of a session. */
export async function unshareSession(sessionId) {
  await api(`/api/v1/sessions/${encodeURIComponent(sessionId)}/share`, { method: 'DELETE' })
}

/** Public capability document (no auth). */
export async function fetchMeta() {
  const res = await fetch('/api/v1/meta')
  if (!res.ok) throw await errorFromResponse(res)
  return res.json()
}

/** Public read-only session transcript (no auth). */
export async function fetchSharedSession(token) {
  const res = await fetch(`/api/v1/shared/sessions/${encodeURIComponent(token)}`)
  if (!res.ok) throw await errorFromResponse(res)
  return res.json()
}

/** Public replay of one turn's events (no auth; terminal turns end with `end`). */
export async function replaySharedTurnEvents(token, turnId, onEvent) {
  const res = await fetch(
    `/api/v1/shared/sessions/${encodeURIComponent(token)}/turns/${encodeURIComponent(turnId)}/events`,
    { headers: { Accept: 'application/x-ndjson' } },
  )
  if (!res.ok) throw await errorFromResponse(res)
  const { endFrame } = await readNDJSON(res, onEvent)
  return endFrame
}

/** Generate or regenerate a share link token for an agent. */
export async function generateShareLink(agentId) {
  const data = await api(`/api/v1/agents/${agentId}/share-link`, { method: 'PUT' })
  return data.shareToken
}

/** Remove the share link token for an agent. */
export async function deleteShareLink(agentId) {
  await api(`/api/v1/agents/${agentId}/share-link`, { method: 'DELETE' })
}

/** Accept a share via token (from a share link). */
export async function acceptShare(token) {
  return api(`/api/v1/shares/${token}/accept`, { method: 'POST' })
}
