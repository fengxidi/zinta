import { describe, expect, it } from 'vitest'
import { buildNativeConfig, defaultQuickAgent, parseArgs, validateQuickAgent } from './agentPresets'

describe('agent presets', () => {
  it('builds native config for Claude Code', () => {
    const input = {
      ...defaultQuickAgent('claudecode'),
      name: 'my-claude',
      workdir: '/workspace/project',
      model: 'opus',
      argsText: '--dangerously-skip-permissions\n--verbose',
    }
    expect(buildNativeConfig(input)).toEqual({
      binary: 'claude',
      workdir: '/workspace/project',
      model: 'opus',
      approvalPolicy: 'ask',
      args: ['--dangerously-skip-permissions', '--verbose'],
    })
  })

  it('supports JSON argument arrays and ACP permission defaults', () => {
    expect(parseArgs('["acp", "--stdio"]')).toEqual(['acp', '--stdio'])
    const input = {
      ...defaultQuickAgent('acp'),
      name: 'my-acp',
      binary: 'opencode',
      workdir: '/workspace',
      argsText: '["acp"]',
    }
    expect(buildNativeConfig(input)).toMatchObject({
      binary: 'opencode',
      workdir: '/workspace',
      permission: 'allow',
      approvalPolicy: 'ask',
      args: ['acp'],
    })
  })

  it('allows Unicode display names and validates only required fields and length', () => {
    const input = defaultQuickAgent('acp')
    input.name = 'Luca 财务分析 / 智能体'
    input.binary = 'opencode'
    input.workdir = '/tmp'
    expect(validateQuickAgent(input)).toBeNull()
    input.name = '   '
    expect(validateQuickAgent(input)).toContain('Agent 名称')
    input.name = '名'.repeat(65)
    expect(validateQuickAgent(input)).toContain('64')
    input.name = 'my-acp'
    input.binary = ''
    input.workdir = ''
    expect(validateQuickAgent(input)).toContain('工作目录')
    input.binary = 'opencode'
    input.workdir = '/tmp'
    input.runnerKeyMode = 'manual'
    expect(validateQuickAgent(input)).toContain('Runner Key')
  })

  it('forces the no-approval policy for Pi and rejects unsupported interactive choices', () => {
    const input = defaultQuickAgent('pi')
    expect(input.approvalPolicy).toBe('never')
    expect(buildNativeConfig(input).approvalPolicy).toBe('never')
    input.workdir = '/tmp'
    input.approvalPolicy = 'ask'
    expect(validateQuickAgent(input)).toContain('Pi')
    const acp = { ...defaultQuickAgent('acp'), binary: 'opencode', workdir: '/tmp', approvalPolicy: 'ai' as const }
    expect(validateQuickAgent(acp)).toContain('ACP')
  })

  it('supports oh-my-pi through its ACP preset with provider and thinking', () => {
    const input = {
      ...defaultQuickAgent('omp'),
      workdir: '/workspace',
      provider: 'anthropic',
      model: 'claude-sonnet',
      thinking: 'high',
    }
    expect(input.binary).toBe('omp')
    expect(input.approvalPolicy).toBe('ask')
    expect(buildNativeConfig(input)).toEqual({
      binary: 'omp',
      workdir: '/workspace',
      provider: 'anthropic',
      model: 'claude-sonnet',
      thinking: 'high',
      approvalPolicy: 'ask',
    })
    input.approvalPolicy = 'ai'
    expect(validateQuickAgent(input)).toContain('oh-my-pi')
  })

  it('persists thinking mode for every adapter that supports it', () => {
    for (const type of ['codex', 'claudecode', 'opencode', 'pi', 'omp'] as const) {
      const input = { ...defaultQuickAgent(type), workdir: '/workspace', thinking: 'high' }
      expect(buildNativeConfig(input).thinking).toBe('high')
    }
    const acp = { ...defaultQuickAgent('acp'), binary: 'opencode', workdir: '/workspace', thinking: 'high' }
    expect(buildNativeConfig(acp)).not.toHaveProperty('thinking')
  })
})
