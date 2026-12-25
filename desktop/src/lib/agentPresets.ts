import type { AgentType, QuickAgentInput } from '../types'
import { supportsThinking } from './thinkingModes'

export interface AgentPreset {
  type: AgentType
  label: string
  description: string
  defaultBinary: string
  binaryRequired?: boolean
}

export const AGENT_PRESETS: AgentPreset[] = [
  {
    type: 'claudecode',
    label: 'Claude Code',
    description: '使用 Claude Code 双向 stream-json，支持原生工具审批。',
    defaultBinary: 'claude',
  },
  {
    type: 'codex',
    label: 'Codex',
    description: '使用 Codex app-server 双向协议，支持真实审批与自动审查。',
    defaultBinary: 'codex',
  },
  {
    type: 'opencode',
    label: 'OpenCode',
    description: '请求批准时走 ACP，完全访问时使用 JSON 事件流。',
    defaultBinary: 'opencode',
  },
  {
    type: 'pi',
    label: 'Pi',
    description: '使用 Pi CLI 的 JSON 事件流。',
    defaultBinary: 'pi',
  },
  {
    type: 'omp',
    label: 'oh-my-pi',
    description: '通过 OMP 原生 ACP 入口连接，支持真实审批、会话续接和 Registry MCP。',
    defaultBinary: 'omp',
  },
  {
    type: 'acp',
    label: 'ACP Agent',
    description: '启动任意 ACP（Agent Client Protocol）兼容 Agent。',
    defaultBinary: '',
    binaryRequired: true,
  },
]

export function presetFor(type: AgentType): AgentPreset {
  return AGENT_PRESETS.find((item) => item.type === type) ?? AGENT_PRESETS[0]
}

export function defaultQuickAgent(type: AgentType = 'claudecode'): QuickAgentInput {
  return {
    type,
    name: `local-${type}`,
    description: '',
    visibility: 'private',
    workdir: '',
    binary: presetFor(type).defaultBinary,
    model: '',
    provider: '',
    thinking: '',
    permission: 'allow',
    approvalPolicy: type === 'pi' ? 'never' : 'ask',
    argsText: '',
    runnerKeyMode: 'auto',
    runnerKey: '',
    rememberRunnerKey: true,
  }
}

export function parseArgs(text: string): string[] {
  const trimmed = text.trim()
  if (!trimmed) return []
  if (trimmed.startsWith('[')) {
    try {
      const parsed = JSON.parse(trimmed) as unknown
      if (Array.isArray(parsed) && parsed.every((item) => typeof item === 'string')) {
        return parsed
      }
    } catch {
      // Fall back to newline-delimited arguments.
    }
  }
  return trimmed
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean)
}

export function buildNativeConfig(input: QuickAgentInput): Record<string, unknown> {
  return buildNativeConfigParts(input)
}

export interface NativeConfigParts {
  type: AgentType
  binary: string
  workdir: string
  model: string
  provider: string
  thinking: string
  permission: string
  approvalPolicy: QuickAgentInput['approvalPolicy']
  argsText: string
}

export function buildNativeConfigParts(input: NativeConfigParts): Record<string, unknown> {
  const preset = presetFor(input.type)
  const config: Record<string, unknown> = {}
  const binary = input.binary.trim() || preset.defaultBinary
  if (binary) config.binary = binary
  if (input.workdir.trim()) config.workdir = input.workdir.trim()
  if (input.model.trim()) config.model = input.model.trim()
  if (input.type === 'pi' || input.type === 'omp') {
    if (input.provider.trim()) config.provider = input.provider.trim()
  }
  if (supportsThinking(input.type) && input.thinking.trim()) config.thinking = input.thinking.trim()
  if (input.type === 'acp') config.permission = input.permission || 'allow'
  config.approvalPolicy = input.approvalPolicy
  const args = parseArgs(input.argsText)
  if (args.length) config.args = args
  return config
}

export function validateAgentName(name: string): string | null {
  const trimmed = name.trim()
  if (!trimmed) return '请填写 Agent 名称。'
  if ([...trimmed].length > 64) return 'Agent 名称不能超过 64 个字符。'
  return null
}

export function validateQuickAgent(input: QuickAgentInput): string | null {
  const nameError = validateAgentName(input.name)
  if (nameError) return nameError
  if (!input.workdir.trim()) return '请选择或填写工作目录。'
  if (input.type === 'acp' && !input.binary.trim()) return 'ACP Agent 必须填写 binary。'
  if (input.type === 'pi' && input.approvalPolicy !== 'never') {
    return 'Pi 当前没有可用的交互审批协议，请选择“不需要审批”。'
  }
  if (input.type === 'acp' && input.approvalPolicy === 'ai') {
    return 'ACP 当前没有统一的 AI 审批能力，请选择“请求批准”或“完全访问”。'
  }
  if (input.type === 'opencode' && input.approvalPolicy === 'ai') {
    return 'OpenCode 当前没有可用的原生 AI 审批能力，请选择“请求批准”或“完全访问”。'
  }
  if (input.type === 'omp' && input.approvalPolicy === 'ai') {
    return 'oh-my-pi 当前没有统一的 AI 审批能力，请选择“请求批准”或“完全访问”。'
  }
  if (input.runnerKeyMode === 'manual' && !input.runnerKey.trim()) {
    return '选择手工填写时，Runner Key 不能为空。'
  }
  return null
}
