import { describe, expect, it } from 'vitest'
import type { Agent } from '../types'
import { agentBinaryShortName, agentReadiness } from './agentReadiness'

function agent(overrides: Partial<Agent> = {}): Pick<Agent, 'type' | 'status' | 'conn' | 'lastCheck'> {
  return {
    type: 'codex',
    status: 'online',
    conn: { mode: 'ws-connector', native: { binary: '/usr/local/bin/codex' } },
    ...overrides,
  }
}

describe('agent readiness', () => {
  it('shows only the basename of configured binaries', () => {
    expect(agentBinaryShortName(agent())).toBe('codex')
    expect(agentBinaryShortName(agent({
      conn: { mode: 'ws-connector', native: { binary: 'C:\\Program Files\\Zinta\\opencode.exe' } },
    }))).toBe('opencode.exe')
    expect(agentBinaryShortName(agent({
      conn: { mode: 'ws-connector', native: { binary: ' "/opt/tools/claude" ' } },
    }))).toBe('claude')
    expect(agentBinaryShortName(agent({ conn: { mode: 'ws-connector', native: {} } }))).toBe('')
  })

  it('distinguishes ready, offline and disabled Agents', () => {
    expect(agentReadiness(agent())).toBe('ready')
    expect(agentReadiness(agent({ status: 'offline' }))).toBe('offline')
    expect(agentReadiness(agent({ status: 'disabled' }))).toBe('disabled')
  })

  it('detects missing binaries from required configuration and failed checks', () => {
    expect(agentReadiness(agent({
      type: 'acp',
      status: 'offline',
      conn: { mode: 'ws-connector', native: {} },
    }))).toBe('binary-missing')
    expect(agentReadiness(agent({
      status: 'offline',
      lastCheck: { at: '', ok: false, detail: 'codex: /opt/codex not found on PATH' },
    }))).toBe('binary-missing')
    expect(agentReadiness(agent({
      status: 'offline',
      lastCheck: { at: '', ok: false, detail: 'runner not connected' },
    }))).toBe('offline')
  })
})
