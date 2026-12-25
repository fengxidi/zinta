import type { Agent } from '../types'

export type AgentReadiness = 'ready' | 'offline' | 'disabled' | 'binary-missing'

const BINARY_MISSING_DETAIL = /binary\s+(?:is\s+)?required|binary\s+must\s+not\s+be\s+empty|binary.*not found|not found on path|executable file not found|binary.*(?:missing|unavailable)|(?:未找到|找不到|缺少).*binary/i

export function agentBinaryShortName(agent: Pick<Agent, 'conn'>): string {
  const configured = agent.conn?.native?.binary
  if (typeof configured !== 'string') return ''
  let value = configured.trim()
  if (
    (value.startsWith('"') && value.endsWith('"'))
    || (value.startsWith("'") && value.endsWith("'"))
  ) {
    value = value.slice(1, -1).trim()
  }
  if (!value) return ''
  const parts = value.split(/[\\/]/)
  const name = parts[parts.length - 1]
  return name && name !== '.' && name !== '..' ? name : ''
}

export function agentReadiness(
  agent: Pick<Agent, 'type' | 'status' | 'conn' | 'lastCheck'>,
): AgentReadiness {
  if (agent.status === 'disabled') return 'disabled'
  if (agent.type === 'acp' && !agentBinaryShortName(agent)) return 'binary-missing'
  const failedDetail = agent.lastCheck?.ok === false ? agent.lastCheck.detail ?? '' : ''
  if (BINARY_MISSING_DETAIL.test(failedDetail)) return 'binary-missing'
  return agent.status === 'online' ? 'ready' : 'offline'
}
