import { useState } from 'react'
import { useAppStore, type SettingsTab } from '../store/useAppStore'
import { stopService } from '../lib/tauri'
import { THEME_OPTIONS } from '../lib/themes'
import type { Profile } from '../types'
import { ConfirmDialog } from './ConfirmDialog'
import { CustomThemeManager } from './CustomThemeManager'
import { Icon, type IconName } from './Icon'
import { KeysView } from './KeysView'

interface SettingsViewProps {
  onConnectRemote: () => void
}

const settingsTabs = [
  { id: 'general', label: '常规与外观', icon: 'sun' },
  { id: 'service', label: '本地服务', icon: 'terminal' },
  { id: 'remote', label: '远程连接', icon: 'globe' },
  { id: 'keys', label: 'API Keys', icon: 'key' },
  { id: 'logs', label: '运行日志', icon: 'file' },
] as const satisfies ReadonlyArray<{ id: SettingsTab; label: string; icon: IconName }>

export function SettingsView({ onConnectRemote }: SettingsViewProps) {
  const {
    mode,
    serviceState,
    localService,
    runnerService,
    profiles,
    activeProfileId,
    logs,
    error,
    theme,
    historyStorage,
    setTheme,
    setHistoryStorage,
    activateLocal,
    activateRemote,
    removeProfile,
    settingsTab,
    setSettingsTab,
  } = useAppStore()
  const [busy, setBusy] = useState(false)
  const [deleting, setDeleting] = useState<Profile | null>(null)
  const darkThemes = THEME_OPTIONS.filter((item) => item.mode === 'dark')
  const lightThemes = THEME_OPTIONS.filter((item) => item.mode === 'light')

  const stop = async () => {
    setBusy(true)
    try {
      await stopService()
      if (mode === 'local') {
        useAppStore.setState({ localService: null, runnerService: null, serviceState: 'idle' })
      } else {
        useAppStore.setState({ runnerService: null, runnerSignature: null })
      }
    } finally {
      setBusy(false)
    }
  }

  const restartLocal = async () => {
    setBusy(true)
    try {
      await activateLocal()
    } finally {
      setBusy(false)
    }
  }

  const changeHistoryStorage = async (storage: 'sqlite' | 'memory') => {
    setBusy(true)
    try {
      await setHistoryStorage(storage)
    } catch {
      // The store already exposes the service error inline.
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="page-stack settings-page">
      <section className="settings-tabs panel" role="tablist" aria-label="设置分类">
        {settingsTabs.map((tab) => (
          <button
            key={tab.id}
            className={`settings-tab${settingsTab === tab.id ? ' active' : ''}`}
            type="button"
            role="tab"
            aria-selected={settingsTab === tab.id}
            onClick={() => setSettingsTab(tab.id)}
          >
            <Icon name={tab.icon} size={15} />
            {tab.label}
          </button>
        ))}
      </section>

      {settingsTab === 'general' && (
        <section className="panel">
          <div className="panel-heading">
            <div>
              <span className="eyebrow">APPEARANCE</span>
              <h2>界面主题</h2>
            </div>
            <span className="muted">自动保存到本机</span>
          </div>
          <div className="theme-groups">
            <CustomThemeManager />
            <ThemeGroup
              title="夜间配色"
              description="低亮度表面与高对比文字，适合长时间编码。"
              options={darkThemes}
              activeTheme={theme}
              onSelect={setTheme}
            />
            <ThemeGroup
              title="日间配色"
              description="明亮背景与柔和色块，适合白天和高亮环境。"
              options={lightThemes}
              activeTheme={theme}
              onSelect={setTheme}
            />
          </div>
        </section>
      )}

      {settingsTab === 'service' && (
        <section className="panel">
          <div className="panel-heading">
            <div>
              <span className="eyebrow">SERVICE</span>
              <h2>当前运行状态</h2>
            </div>
            <span className={`connection-badge ${serviceState}`}>{mode.toUpperCase()} · {serviceState}</span>
          </div>
          <div className="status-grid">
            <StatusItem label="当前模式" value={mode === 'local' ? '内置本地服务' : '远程 Hub'} />
            <StatusItem label="Hub 地址" value={mode === 'local' ? localService?.url || '—' : '见活动远程配置'} />
            <StatusItem label="Sidecar PID" value={String((mode === 'local' ? localService : runnerService)?.pid || '—')} />
            <StatusItem label="Runner 控制通道" value={(mode === 'local' ? localService : runnerService)?.controlSocket || '—'} />
            <StatusItem label="本地对话存储" value={historyStorage === 'memory' ? '仅内存 / Agent 原生历史' : 'SQLite'} />
          </div>
          <div className="storage-choice">
            <div>
              <strong>是否将本地对话写入 SQLite</strong>
              <p>关闭后 Agent 配置仍会保留，Registry 对话不写入 SQLite；重启后从 Agent 原生会话恢复（支持 Claude Code、Codex、OpenCode、Pi、OMP/ACP 等原生会话发现）。切换会重启本地服务。</p>
            </div>
            <select
              aria-label="本地对话存储方式"
              value={historyStorage}
              disabled={busy || mode !== 'local'}
              onChange={(event) => void changeHistoryStorage(event.target.value as 'sqlite' | 'memory')}
            >
              <option value="sqlite">写入 SQLite（推荐）</option>
              <option value="memory">不写 SQLite，仅本地会话</option>
            </select>
          </div>
          {error && <div className="inline-error">{error}</div>}
          <div className="button-row">
            {mode === 'local' && (
              <>
                <button className="primary-button" onClick={() => void restartLocal()} disabled={busy}>重启本地服务</button>
                <button className="secondary-button" onClick={() => void stop()} disabled={busy}>停止 Sidecar</button>
              </>
            )}
            {mode === 'remote' && (
              <button className="secondary-button" onClick={() => void stop()} disabled={busy || !runnerService}>
                停止远程 Runner
              </button>
            )}
          </div>
          <p className="muted">本地模式仅监听 127.0.0.1；凭证保存在应用数据目录的 0600 文件中。</p>
        </section>
      )}

      {settingsTab === 'remote' && (
        <section className="panel">
          <div className="panel-heading">
            <div>
              <span className="eyebrow">REMOTE PROFILES</span>
              <h2>远程连接</h2>
            </div>
            <div className="settings-actions">
              <button className="secondary-button" type="button" onClick={() => setSettingsTab('keys')}>
                <Icon name="key" size={14} />管理 API Keys
              </button>
              <button className="primary-button" type="button" onClick={onConnectRemote}>
                <Icon name="plus" size={15} />添加远程连接
              </button>
            </div>
          </div>
          <div className="profile-list">
            {profiles.map((profile) => (
              <div key={profile.id} className={`profile-row${activeProfileId === profile.id ? ' active' : ''}`}>
                <div>
                  <strong>{profile.name}</strong>
                  <span>{profile.hubUrl}</span>
                  <small>{profile.runnerKey ? '已保存 Runner Key' : '尚未保存 Runner Key'}</small>
                </div>
                <div className="row-actions">
                  <button
                    className="secondary-button"
                    onClick={() => void activateRemote(profile)}
                  >
                    {activeProfileId === profile.id ? '重新连接' : '连接'}
                  </button>
                  <button
                    className="text-button danger"
                    onClick={() => setDeleting(profile)}
                  >
                    <Icon name="trash" size={13} />删除
                  </button>
                </div>
              </div>
            ))}
            {profiles.length === 0 && <p className="muted">还没有远程连接配置。</p>}
          </div>
        </section>
      )}

      {settingsTab === 'keys' && <KeysView embedded />}

      {settingsTab === 'logs' && (
        <section className="panel">
          <div className="panel-heading">
            <h2>Sidecar 日志</h2>
            <span className="muted">最近 {logs.length} 行</span>
          </div>
          <pre className="log-view">{logs.length ? logs.slice(-80).join('\n') : '暂无日志'}</pre>
        </section>
      )}

      {deleting && (
        <ConfirmDialog
          title="删除远程连接"
          message={`确认删除连接 ${deleting.name}？`}
          detail="仅删除本机保存的连接配置，不会修改远程 Hub 或已创建的 Agent。"
          confirmLabel="删除连接"
          onConfirm={() => removeProfile(deleting.id)}
          onClose={() => setDeleting(null)}
        />
      )}
    </div>
  )
}

function StatusItem({ label, value }: { label: string; value: string }) {
  return (
    <div className="status-item">
      <span>{label}</span>
      <strong title={value}>{value}</strong>
    </div>
  )
}


function ThemeGroup({
  title,
  description,
  options,
  activeTheme,
  onSelect,
}: {
  title: string
  description: string
  options: typeof THEME_OPTIONS
  activeTheme: string
  onSelect: (theme: (typeof THEME_OPTIONS)[number]['id']) => void
}) {
  return (
    <section className="theme-group">
      <div className="theme-group-heading">
        <strong>{title}</strong>
        <span>{description}</span>
      </div>
      <div className="theme-picker" role="group" aria-label={title}>
        {options.map((option) => {
          const active = activeTheme === option.id
          return (
            <button
              key={option.id}
              type="button"
              className={`theme-card${active ? ' active' : ''}`}
              onClick={() => onSelect(option.id)}
              aria-pressed={active}
            >
              <span className="theme-swatch" style={{ background: option.preview.background }}>
                <i style={{ background: option.preview.sidebar }} />
                <i style={{ background: option.preview.accent }} />
                <i style={{ background: option.preview.surface }} />
              </span>
              <span className="theme-card-copy">
                <strong><Icon name={option.icon} size={15} />{option.name}</strong>
                <small>{option.description}</small>
                <span className="theme-palette" aria-hidden="true">
                  {option.palette.map((color, index) => <i key={`${option.id}-${index}`} style={{ background: color }} />)}
                </span>
              </span>
              {active && <span className="theme-card-check"><Icon name="check" size={12} /></span>}
            </button>
          )
        })}
      </div>
    </section>
  )
}
