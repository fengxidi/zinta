import { useState } from 'react'
import { useAppStore } from '../store/useAppStore'
import { stopService } from '../lib/tauri'
import type { Profile } from '../types'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'

interface SettingsViewProps {
  onConnectRemote: () => void
}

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
    setTheme,
    activateLocal,
    activateRemote,
    removeProfile,
  } = useAppStore()
  const [busy, setBusy] = useState(false)
  const [deleting, setDeleting] = useState<Profile | null>(null)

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

  return (
    <div className="page-stack">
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

      <section className="panel">
        <div className="panel-heading">
          <div>
            <span className="eyebrow">APPEARANCE</span>
            <h2>界面主题</h2>
          </div>
          <span className="muted">自动保存到本机</span>
        </div>
        <div className="theme-picker" role="group" aria-label="界面主题">
          <button
            type="button"
            className={`theme-card dark${theme === 'dark' ? ' active' : ''}`}
            onClick={() => setTheme('dark')}
            aria-pressed={theme === 'dark'}
          >
            <span className="theme-swatch dark"><i /><i /><i /></span>
            <span>
              <strong><Icon name="moon" size={15} />夜间模式</strong>
              <small>低亮度石墨工作台，适合长时间编码与终端监控。</small>
            </span>
          </button>
          <button
            type="button"
            className={`theme-card light${theme === 'light' ? ' active' : ''}`}
            onClick={() => setTheme('light')}
            aria-pressed={theme === 'light'}
          >
            <span className="theme-swatch light"><i /><i /><i /></span>
            <span>
              <strong><Icon name="sun" size={15} />日间模式</strong>
              <small>暖纸白背景与深色文字，适合明亮环境。</small>
            </span>
          </button>
        </div>
      </section>

      <section className="panel">
        <div className="panel-heading">
          <div>
            <span className="eyebrow">REMOTE PROFILES</span>
            <h2>远程连接</h2>
          </div>
          <button className="primary-button" onClick={onConnectRemote}><Icon name="plus" size={15} />添加远程连接</button>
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

      <section className="panel">
        <div className="panel-heading">
          <h2>Sidecar 日志</h2>
          <span className="muted">最近 {logs.length} 行</span>
        </div>
        <pre className="log-view">{logs.length ? logs.slice(-80).join('\n') : '暂无日志'}</pre>
      </section>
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
