import { useMemo, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { useAppStore } from '../store/useAppStore'
import { pickDirectory } from '../lib/tauri'
import {
  AGENT_PRESETS,
  buildNativeConfig,
  defaultQuickAgent,
  presetFor,
  validateQuickAgent,
} from '../lib/agentPresets'
import { useAgentModels, withCurrentModel } from '../lib/agentModels'
import { supportsThinking, withCurrentThinking } from '../lib/thinkingModes'
import type { AgentType, QuickAgentInput } from '../types'
import { Modal } from './Modal'
import { Icon } from './Icon'

interface QuickStartDialogProps {
  onClose: () => void
  initialWorkdir?: string
  keepPage?: boolean
}

export function QuickStartDialog({ onClose, initialWorkdir, keepPage = false }: QuickStartDialogProps) {
  const { mode, profiles, activeProfileId, quickStart, runnerService, setPage, setSettingsTab } = useAppStore(useShallow((state) => ({
    mode: state.mode,
    profiles: state.profiles,
    activeProfileId: state.activeProfileId,
    quickStart: state.quickStart,
    runnerService: state.runnerService,
    setPage: state.setPage,
    setSettingsTab: state.setSettingsTab,
  })))
  const [input, setInput] = useState<QuickAgentInput>(() => ({
    ...defaultQuickAgent(),
    ...(initialWorkdir ? { workdir: initialWorkdir } : {}),
  }))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const profile = useMemo(
    () => profiles.find((item) => item.id === activeProfileId),
    [profiles, activeProfileId],
  )

  const update = <K extends keyof QuickAgentInput>(key: K, value: QuickAgentInput[K]) => {
    setInput((current) => ({ ...current, [key]: value }))
  }

  const changeType = (type: AgentType) => {
    setInput((current) => ({
      ...current,
      type,
      binary: presetFor(type).defaultBinary,
      name: current.name.startsWith('local-') ? `local-${type}` : current.name,
      model: '',
      provider: '',
      thinking: '',
      approvalPolicy: type === 'pi' ? 'never' : 'ask',
    }))
  }

  const browse = async () => {
    try {
      const picked = await pickDirectory()
      if (picked) update('workdir', picked)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  const submit = async () => {
    const invalid = validateQuickAgent(input)
    if (invalid) {
      setError(invalid)
      return
    }
    setBusy(true)
    setError(null)
    try {
      await quickStart(input, { keepPage })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  const preset = presetFor(input.type)
  const supportsAiApproval = input.type === 'codex' || input.type === 'claudecode'
  const discoveryConfig = useMemo(
    () => buildNativeConfig({ ...input, model: '' }),
    [input.type, input.binary, input.workdir, input.provider, input.thinking, input.permission, input.approvalPolicy, input.argsText],
  )
  const runnerAvailable = mode === 'local' || Boolean(runnerService)
  const { models, loading: modelsLoading, error: modelsError, refresh: refreshModels } = useAgentModels(
    input.type,
    discoveryConfig,
    runnerAvailable,
  )
  const modelChoices = withCurrentModel(models, input.model)
  const thinkingChoices = withCurrentThinking(input.type, input.thinking)

  return (
    <Modal
      title="快捷启动本地 Agent"
      subtitle={mode === 'local'
        ? '本地服务会自动注册 Agent、触发 Runner reconcile，并在上线后打开对话。'
        : '创建 Agent 时会自动启动本地 Runner Sidecar，并把 Agent 挂到远程 Hub。'}
      onClose={onClose}
      wide
    >
      <div className="quick-grid">
        <section className="quick-section">
          <h3>Agent 类型</h3>
          <div className="type-picker">
            {AGENT_PRESETS.map((item) => (
              <button
                key={item.type}
                className={input.type === item.type ? 'active' : ''}
                onClick={() => changeType(item.type)}
                type="button"
              >
                <strong>{item.label}</strong>
                <span>{item.description}</span>
              </button>
            ))}
          </div>

          <div className="form-grid cols-2">
            <label className="field">
              <span>Agent 名称</span>
              <input
                value={input.name}
                onChange={(event) => update('name', event.target.value)}
                placeholder="例如：Luca 财务分析"
              />
              <small>支持中文和任意字符，最多 64 个字符。</small>
            </label>
            <label className="field">
              <span>可见性</span>
              <select
                value={input.visibility}
                onChange={(event) => update('visibility', event.target.value as 'private' | 'public')}
              >
                <option value="private">私有</option>
                <option value="public">公开</option>
              </select>
            </label>
          </div>

          <label className="field">
            <span>描述</span>
            <input
              value={input.description}
              onChange={(event) => update('description', event.target.value)}
              placeholder="这个 Agent 负责什么？"
            />
          </label>

          <div className="field">
            <span>工作目录</span>
            <div className="input-with-button">
              <input
                value={input.workdir}
                onChange={(event) => update('workdir', event.target.value)}
                placeholder="/home/user/workspace/project"
              />
              <button className="secondary-button" type="button" onClick={() => void browse()}><Icon name="agents" size={14} />选择目录</button>
            </div>
          </div>
        </section>

        <section className="quick-section">
          <h3>运行配置</h3>
          <div className="form-grid cols-2">
            <label className="field">
              <span>Binary</span>
              <input
                value={input.binary}
                onChange={(event) => update('binary', event.target.value)}
                placeholder={preset.defaultBinary || '/path/to/acp-agent'}
              />
            </label>
            <div className="field">
              <div className="field-head">
                <span>Model</span>
                <button className="text-button" type="button" onClick={refreshModels} disabled={modelsLoading || !runnerAvailable}>
                  {modelsLoading ? '读取中…' : '刷新'}
                </button>
              </div>
              {(modelsLoading || modelChoices.length > 0) ? (
                <select
                  value={input.model}
                  disabled={modelsLoading}
                  onChange={(event) => update('model', event.target.value)}
                >
                  <option value="">使用 Agent 默认模型</option>
                  {modelChoices.map((model) => <option key={model.value} value={model.value}>{model.label || model.value}</option>)}
                </select>
              ) : (
                <input
                  value={input.model}
                  onChange={(event) => update('model', event.target.value)}
                  placeholder={input.type === 'opencode' || input.type === 'omp' ? 'provider/model 或模型名' : '默认模型'}
                />
              )}
              <small>
                {!runnerAvailable
                  ? 'Runner 启动后会自动读取当前 Agent 配置中的可选模型。'
                  : modelsError
                    ? `模型列表读取失败：${modelsError}。可刷新，或暂时手工填写。`
                    : models.length
                      ? `已从 ${input.type} 当前配置读取 ${models.length} 个模型。`
                      : '当前 Agent 未提供模型列表，提交时会按配置校验。'}
              </small>
            </div>
          </div>

          {supportsThinking(input.type) && (
            <div className={input.type === 'pi' || input.type === 'omp' ? 'form-grid cols-2' : ''}>
              {(input.type === 'pi' || input.type === 'omp') && (
                <label className="field">
                  <span>Provider</span>
                  <input value={input.provider} onChange={(event) => update('provider', event.target.value)} />
                </label>
              )}
              <label className="field">
                <span>思考模式</span>
                <select value={input.thinking} onChange={(event) => update('thinking', event.target.value)}>
                  {thinkingChoices.map((option) => (
                    <option key={option.value} value={option.value}>{option.label}</option>
                  ))}
                </select>
              </label>
            </div>
          )}

          {input.type === 'acp' && (
            <p className="field-note">ACP 将使用下方审批策略处理原生 session/request_permission。</p>
          )}

          <label className="field">
            <span>工具审批策略</span>
            <select
              value={input.approvalPolicy}
              onChange={(event) => update('approvalPolicy', event.target.value as QuickAgentInput['approvalPolicy'])}
            >
              <option value="ask" disabled={input.type === 'pi'}>请求批准（推荐）</option>
              <option value="ai" disabled={!supportsAiApproval}>AI 协助批准（Codex / Claude）</option>
              <option value="never">完全访问（不需要审批）</option>
            </select>
            <small>
              {input.type === 'pi'
                ? 'Pi 当前不支持交互权限请求，只能使用完全访问模式。'
                : input.approvalPolicy === 'ask'
                  ? 'Agent 执行敏感命令或修改文件前，会暂停并等待桌面端中的审批决定。'
                  : input.approvalPolicy === 'ai'
                    ? '使用 Agent 原生 AI 审查：Codex 使用 auto review，Claude Code 使用 auto。'
                    : '跳过工具审批，Agent 可直接执行命令和修改文件。'}
            </small>
          </label>

          <label className="field">
            <span>额外参数</span>
            <textarea
              value={input.argsText}
              onChange={(event) => update('argsText', event.target.value)}
              rows={3}
              placeholder={'每行一个参数，或 JSON 数组\n例如：["acp"]'}
            />
          </label>

          <div className="runner-key-box">
            <div className="runner-key-head">
              <h3>Runner Key</h3>
              <div className="runner-key-actions">
                <button
                  className="text-button"
                  type="button"
                  onClick={() => {
                    onClose()
                    setSettingsTab('keys')
                    setPage('settings')
                  }}
                >
                  <Icon name="key" size={13} />管理 Key
                </button>
                <span className="tag">{mode === 'local' ? '自动管理' : '远程模式'}</span>
              </div>
            </div>
            {mode === 'local' ? (
              <p>本地 Sidecar 已自动生成并保存 Runner Key，无需填写。</p>
            ) : (
              <>
                <div className="radio-row">
                  <label>
                    <input
                      type="radio"
                      checked={input.runnerKeyMode === 'auto'}
                      onChange={() => update('runnerKeyMode', 'auto')}
                    />
                    自动生成 / 复用
                  </label>
                  <label>
                    <input
                      type="radio"
                      checked={input.runnerKeyMode === 'manual'}
                      onChange={() => update('runnerKeyMode', 'manual')}
                    />
                    手工填写
                  </label>
                </div>
                {input.runnerKeyMode === 'auto' ? (
                  <p>
                    {profile?.runnerKey
                      ? '将复用当前远程连接中保存的 Runner Key。'
                      : '当前连接没有 Runner Key；创建 Agent 时会通过 POST /api/v1/api-keys 自动签发并保存。'}
                  </p>
                ) : (
                  <>
                    <label className="field">
                      <span>Runner Key</span>
                      <input
                        type="password"
                        value={input.runnerKey}
                        onChange={(event) => update('runnerKey', event.target.value)}
                        placeholder="agt_..."
                        autoComplete="off"
                      />
                    </label>
                    <label className="checkbox-row">
                      <input
                        type="checkbox"
                        checked={input.rememberRunnerKey}
                        onChange={(event) => update('rememberRunnerKey', event.target.checked)}
                      />
                      保存到当前远程连接
                    </label>
                  </>
                )}
              </>
            )}
          </div>
        </section>
      </div>

      {error && <div className="inline-error">{error}</div>}
      <div className="modal-actions">
        <button className="secondary-button" onClick={onClose}>取消</button>
        <button className="primary-button" onClick={() => void submit()} disabled={busy}>
          <Icon name="terminal" size={15} />{busy ? '检测并启动中…' : '检测并启动 Agent'}
        </button>
      </div>
    </Modal>
  )
}
