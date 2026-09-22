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

/**
 * 向 chat 端点发送消息并逐行读取 NDJSON 流式响应。
 * @param {string} path - API 路径,如 /api/v1/agents/{id}/messages
 * @param {object} body - 请求体 {prompt, sessionId?}
 * @param {function} onEvent - 每收到一个事件时调用(event) => void
 * @returns {Promise<object>} end frame 对象 {type:'end', turnId, sessionId, status, error?}
 */
export async function streamMessage(path, body, onEvent) {
  const headers = {
    Authorization: 'Bearer ' + getToken(),
    'Content-Type': 'application/json',
    Accept: 'application/x-ndjson',
  }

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
  if (!res.ok) {
    const text = await res.text()
    let data = null
    try { data = JSON.parse(text) } catch { data = null }
    const code = (data && data.error && data.error.code) || 'http_' + res.status
    const message = (data && data.error && data.error.message) || res.statusText
    throw new ApiError(code, message, res.status)
  }

  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  let endFrame = null

  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })

    const lines = buffer.split('\n')
    buffer = lines.pop() // 保留未完成的行

    for (const line of lines) {
      const trimmed = line.trim()
      if (!trimmed) continue
      let obj
      try { obj = JSON.parse(trimmed) } catch { continue }
      if (obj.type === 'end') {
        endFrame = obj
      } else if (onEvent) {
        onEvent(obj)
      }
    }
  }

  // 处理 buffer 中剩余内容
  if (buffer.trim()) {
    try {
      const obj = JSON.parse(buffer.trim())
      if (obj.type === 'end') endFrame = obj
      else if (onEvent) onEvent(obj)
    } catch { /* ignore */ }
  }

  if (!endFrame) {
    throw new ApiError('stream_error', t('api.streamError'), 0)
  }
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
