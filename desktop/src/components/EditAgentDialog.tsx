import { useMemo, useState } from 'react'
import { useAppStore } from '../store/useAppStore'
import { buildNativeConfigParts, parseArgs } from '../lib/agentPresets'
import { useAgentModels, withCurrentModel } from '../lib/agentModels'
import { supportsThinking, withCurrentThinking } from '../lib/thinkingModes'
import { pickDirectory } from '../lib/tauri'
import type { Agent, AgentType, ApprovalPolicy } from '../types'
import { Modal } from './Modal'

interface EditAgentDialogProps {
  agent: Agent
  onClose: () => void
}

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function argsValue(value: unknown): string {
  return Array.isArray(value) ? JSON.stringify(value, null, 2) : ''
}

function initialPolicy(agent: Agent): ApprovalPolicy {
  const raw = agent.conn.native?.approvalPolicy
  if (raw === 'ask' || raw === 'ai' || raw === 'never') return raw
  if (agent.type === 'pi') return 'never'
  return 'ask'
}

export function EditAgentDialog({ agent, onClose }: EditAgentDialogProps) {
  const updateAgent = useAppStore((state) => state.updateAgent)
  const mode = useAppStore((state) => state.mode)
  const runnerService = useAppStore((state) => state.runnerService)
  const native = agent.conn.native ?? {}
  const ws = agent.conn.mode === 'ws-connector'
  const [name, setName] = useState(agent.name)
  const [description, setDescription] = useState(agent.description)
  const [visibility, setVisibility] = useState<'private' | 'public'>(agent.visibility)
  const [workdir, setWorkdir] = useState(textValue(native.workdir))
  const [binary, setBinary] = useState(textValue(native.binary))
  const [model, setModel] = useState(textValue(native.model))
  const [provider, setProvider] = useState(textValue(native.provider))
  const [thinking, setThinking] = useState(textValue(native.thinking))
  const [approvalPolicy, setApprovalPolicy] = useState<ApprovalPolicy>(() => initialPolicy(agent))
  const [argsText, setArgsText] = useState(argsValue(native.args))
  const [maxTurns, setMaxTurns] = useState(String(agent.policy.maxTurnsPerSession ?? 0))
  const [maxDuration, setMaxDuration] = useState(String(agent.policy.maxDurationSeconds ?? 0))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const supportsAi = agent.type === 'codex' || agent.type === 'claudecode'
  const supportsAsk = agent.type !== 'pi'
  const discoveryConfig = useMemo(() => buildNativeConfigParts({
    type: agent.type as AgentType,
    binary,
    workdir,
    model: '',
    provider,
    thinking,
    permission: 'allow',
    approvalPolicy,
    argsText,
  }), [agent.type, binary, workdir, provider, thinking, approvalPolicy, argsText])
  const runnerAvailable = mode === 'local' || Boolean(runnerService)
  const { models, loading: modelsLoading, error: modelsError, refresh: refreshModels } = useAgentModels(
    agent.type,
    discoveryConfig,
    ws && runnerAvailable,
  )
  const modelChoices = withCurrentModel(models, model)
  const thinkingChoices = withCurrentThinking(agent.type, thinking)

  const browse = async () => {
    try {
      const picked = await pickDirectory()
      if (picked) setWorkdir(picked)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  const submit = async () => {
    const nextName = name.trim()
    if (!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(nextName)) {
      setError('Agent 名称只能包含小写字母、数字和短横线，且必须以字母或数字开头结尾。')
      return
    }
    if (ws && agent.type === 'acp' && !binary.trim()) {
      setError('ACP Agent 必须填写 binary。')
      return
    }
    if (ws && agent.type === 'pi' && approvalPolicy !== 'never') {
      setError('Pi 当前没有可用的交互审批协议，请选择“不需要审批”。')
      return
    }
    if (ws && (agent.type === 'acp' || agent.type === 'opencode' || agent.type === 'omp') && approvalPolicy === 'ai') {
      setError('该 Agent 类型当前没有原生 AI 审批能力，请选择请求批准或完全访问。')
      return
    }
    const turns = Number(maxTurns)
    const duration = Number(maxDuration)
    if (!Number.isInteger(turns) || turns < 0 || !Number.isInteger(duration) || duration < 0) {
      setError('策略上限必须是非负整数。')
      return
    }

    const nextNative = { ...native }
    const setString = (key: string, value: string) => {
      const trimmed = value.trim()
      if (trimmed) nextNative[key] = trimmed
      else delete nextNative[key]
    }
    if (ws) {
      setString('workdir', workdir)
      setString('binary', binary)
      setString('model', model)
      if (agent.type === 'pi' || agent.type === 'omp') {
        setString('provider', provider)
      }
      if (supportsThinking(agent.type)) setString('thinking', thinking)
      nextNative.approvalPolicy = approvalPolicy
      const args = parseArgs(argsText)
      if (args.length) nextNative.args = args
      else delete nextNative.args
    }

    setBusy(true)
    setError(null)
    try {
      await updateAgent(agent.id, {
        name: nextName,
        description: description.trim(),
        visibility,
        ...(ws ? { conn: { mode: agent.conn.mode, native: nextNative } } : {}),
        policy: { maxTurnsPerSession: turns, maxDurationSeconds: duration },
      })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      title="编辑 Agent"
      subtitle={`${agent.owner ? `${agent.owner}/` : ''}${agent.name} · ${agent.type}（类型创建后不可修改）`}
      onClose={onClose}
      wide
    >
      <div className="form-stack">
        <div className="form-grid cols-2">
          <label className="field">
            <span>Agent 名称</span>
            <input value={name} onChange={(event) => setName(event.target.value)} />
          </label>
          <label className="field">
            <span>可见性</span>
            <select value={visibility} onChange={(event) => setVisibility(event.target.value as 'private' | 'public')}>
              <option value="private">私有</option>
              <option value="public">公开</option>
            </select>
          </label>
        </div>

        <label className="field">
          <span>描述</span>
          <input value={description} onChange={(event) => setDescription(event.target.value)} placeholder="这个 Agent 负责什么？" />
        </label>

        {ws && (
          <>
            <div className="field">
              <span>工作目录</span>
              <div className="input-with-button">
                <input value={workdir} onChange={(event) => setWorkdir(event.target.value)} placeholder="/home/user/workspace/project" />
                <button className="secondary-button" type="button" onClick={() => void browse()}>选择目录</button>
              </div>
            </div>

            <div className="form-grid cols-2">
              <label className="field">
                <span>Binary</span>
                <input value={binary} onChange={(event) => setBinary(event.target.value)} placeholder="使用适配器默认值" />
              </label>
              <div className="field">
                <div className="field-head">
                  <span>Model</span>
                  <button className="text-button" type="button" onClick={refreshModels} disabled={modelsLoading || !runnerAvailable}>
                    {modelsLoading ? '读取中…' : '刷新'}
                  </button>
                </div>
                {(modelsLoading || modelChoices.length > 0) ? (
                  <select value={model} disabled={modelsLoading} onChange={(event) => setModel(event.target.value)}>
                    <option value="">使用 Agent 默认模型</option>
                    {modelChoices.map((item) => <option key={item.value} value={item.value}>{item.label || item.value}</option>)}
                  </select>
                ) : (
                  <input value={model} onChange={(event) => setModel(event.target.value)} placeholder="默认模型" />
                )}
                <small>
                  {!runnerAvailable
                    ? 'Runner 启动后会自动读取当前 Agent 配置中的可选模型。'
                    : modelsError
                      ? `模型列表读取失败：${modelsError}。可刷新，或暂时手工填写。`
                      : models.length
                        ? `已从 ${agent.type} 当前配置读取 ${models.length} 个模型。`
                        : '当前 Agent 未提供模型列表，提交时会按配置校验。'}
                </small>
              </div>
            </div>

            {supportsThinking(agent.type) && (
              <div className={agent.type === 'pi' || agent.type === 'omp' ? 'form-grid cols-2' : ''}>
                {(agent.type === 'pi' || agent.type === 'omp') && (
                  <label className="field">
                    <span>Provider</span>
                    <input value={provider} onChange={(event) => setProvider(event.target.value)} />
                  </label>
                )}
                <label className="field">
                  <span>思考模式</span>
                  <select value={thinking} onChange={(event) => setThinking(event.target.value)}>
                    {thinkingChoices.map((option) => (
                      <option key={option.value} value={option.value}>{option.label}</option>
                    ))}
                  </select>
                </label>
              </div>
            )}

            <label className="field">
              <span>工具审批策略</span>
              <select value={approvalPolicy} onChange={(event) => setApprovalPolicy(event.target.value as ApprovalPolicy)}>
                <option value="ask" disabled={!supportsAsk}>请求批准（推荐）</option>
                <option value="ai" disabled={!supportsAi}>AI 协助批准（Codex / Claude）</option>
                <option value="never">完全访问（不需要审批）</option>
              </select>
            </label>

            <label className="field">
              <span>额外参数</span>
              <textarea
                value={argsText}
                onChange={(event) => setArgsText(event.target.value)}
                rows={3}
                placeholder={'每行一个参数，或 JSON 数组\n例如：["acp"]'}
              />
            </label>
          </>
        )}

        <div className="form-grid cols-2">
          <label className="field">
            <span>每会话最大轮数</span>
            <input type="number" min={0} value={maxTurns} onChange={(event) => setMaxTurns(event.target.value)} />
            <small>0 表示不限制。</small>
          </label>
          <label className="field">
            <span>单轮最大执行秒数</span>
            <input type="number" min={0} value={maxDuration} onChange={(event) => setMaxDuration(event.target.value)} />
            <small>0 表示使用适配器默认超时。</small>
          </label>
        </div>

        {error && <p className="form-error">{error}</p>}
        <div className="modal-actions">
          <button className="secondary-button" type="button" onClick={onClose} disabled={busy}>取消</button>
          <button className="primary-button" type="button" onClick={() => void submit()} disabled={busy}>
            {busy ? '保存中…' : '保存修改'}
          </button>
        </div>
      </div>
    </Modal>
  )
}
