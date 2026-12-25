import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react'
import { Terminal } from '@xterm/xterm'
import type { ITheme } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {
  clearTerminalDecoder,
  onTerminalExit,
  onTerminalOutput,
  resizeTerminal,
  startTerminal,
  stopTerminal,
  writeTerminal,
} from '../lib/tauri'
import type { TerminalExitEvent, TerminalOutputEvent } from '../types'
import { terminalKeySequence } from '../lib/terminalKeys'
import { useAppStore } from '../store/useAppStore'
import { customThemeKey } from '../lib/themes'
import { Icon } from './Icon'

interface TerminalPaneProps {
  cwd: string
  active?: boolean
  onClose: () => void
}

interface TerminalSessionState {
  status: TerminalStatus
  error: string | null
  exitEvent: TerminalExitEvent | null
  shell: string
}

interface TerminalSessionProps {
  cwd: string
  active: boolean
  onStatus: (state: TerminalSessionState) => void
}

interface TerminalSessionHandle {
  clear: () => void
  focus: () => void
  sendInput: (data: string) => void
  copySelection: () => void
  restart: () => void
}

interface TerminalTab {
  id: string
  label: string
}

type TerminalStatus = 'starting' | 'ready' | 'exited' | 'error'

function cssVar(name: string, fallback: string): string {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  return value || fallback
}

const TERMINAL_FONT_CANDIDATES = [
  '"JetBrains Mono"',
  '"Cascadia Code"',
  '"Noto Sans Mono"',
  '"DejaVu Sans Mono"',
  '"Liberation Mono"',
  '"SFMono-Regular"',
  'Menlo',
  'Monaco',
  'Consolas',
]

let cachedTerminalFontFamily: string | null = null

function terminalFontFamily(): string {
  if (cachedTerminalFontFamily) return cachedTerminalFontFamily
  const context = document.createElement('canvas').getContext('2d')
  if (!context) {
    cachedTerminalFontFamily = 'monospace'
    return cachedTerminalFontFamily
  }
  for (const family of TERMINAL_FONT_CANDIDATES) {
    context.font = `13px ${family}`
    const narrow = context.measureText('iiiiiiiiii').width
    const wide = context.measureText('WWWWWWWWWW').width
    if (narrow > 0 && Math.abs(narrow - wide) < 0.5) {
      cachedTerminalFontFamily = `${family}, monospace`
      return cachedTerminalFontFamily
    }
  }
  cachedTerminalFontFamily = 'monospace'
  return cachedTerminalFontFamily
}

function terminalTheme(): ITheme {
  return {
    background: cssVar('--code-background', '#171c23'),
    foreground: cssVar('--code-text', '#dce3eb'),
    cursor: cssVar('--accent-bright', '#ffd18b'),
    cursorAccent: cssVar('--code-background', '#171c23'),
    selectionBackground: 'rgba(126, 172, 210, 0.28)',
    black: '#20242b',
    red: '#e06c75',
    green: '#98c379',
    yellow: '#e5c07b',
    blue: '#61afef',
    magenta: '#c678dd',
    cyan: '#56b6c2',
    white: '#dce3eb',
    brightBlack: '#6b7280',
    brightRed: '#ff7b86',
    brightGreen: '#b4e391',
    brightYellow: '#ffd68a',
    brightBlue: '#83c8ff',
    brightMagenta: '#df8de9',
    brightCyan: '#77d6df',
    brightWhite: '#f6f3ed',
  }
}

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

const TerminalSession = forwardRef<TerminalSessionHandle, TerminalSessionProps>(function TerminalSession({ cwd, active = true, onStatus }, ref) {
  const theme = useAppStore((state) => state.theme)
  const activeCustomThemeRevision = useAppStore((state) => (
    state.customThemes?.find((item) => customThemeKey(item.id) === state.theme)?.updatedAt ?? ''
  ))
  const hostRef = useRef<HTMLDivElement>(null)
  const terminalRef = useRef<Terminal | null>(null)
  const activeRef = useRef(active)
  const [status, setStatus] = useState<TerminalStatus>('starting')
  const [error, setError] = useState<string | null>(null)
  const [exitEvent, setExitEvent] = useState<TerminalExitEvent | null>(null)
  const [shell, setShell] = useState('')
  const [restartKey, setRestartKey] = useState(0)
  const [activationEpoch, setActivationEpoch] = useState(0)
  const sessionIdRef = useRef<string | null>(null)
  const exitedRef = useRef(false)
  const fitRef = useRef<() => void>(() => {})

  useEffect(() => {
    onStatus({ status, error, exitEvent, shell })
  }, [error, exitEvent, shell, status])

  useImperativeHandle(ref, () => ({
    clear: () => terminalRef.current?.clear(),
    focus: () => {
      fitRef.current()
      terminalRef.current?.focus()
    },
    sendInput: (data) => {
      const id = sessionIdRef.current
      if (!id || exitedRef.current) return
      void writeTerminal(id, data).catch((value) => setError(errorText(value)))
    },
    copySelection: () => {
      const selected = terminalRef.current?.getSelection()
      if (selected) void navigator.clipboard.writeText(selected).catch((value) => setError(errorText(value)))
    },
    restart: () => setRestartKey((value) => value + 1),
  }), [])

  useEffect(() => {
    const host = hostRef.current
    if (!host) return
    let cancelled = false
    let sessionId: string | null = null
    let exited = false
    let inputQueue: Promise<void> = Promise.resolve()
    let resizeObserver: ResizeObserver | null = null
    let fitFrame: number | null = null
    let resizeInFlight = false
    let pendingSize: { cols: number; rows: number } | null = null
    let unlistenOutput: (() => void) | null = null
    let unlistenExit: (() => void) | null = null
    let lastSize = { cols: 0, rows: 0 }
    const pendingOutput: TerminalOutputEvent[] = []
    const pendingExit: TerminalExitEvent[] = []

    setStatus('starting')
    setError(null)
    setExitEvent(null)
    setShell('')
    exitedRef.current = false
    sessionIdRef.current = null

    const terminal = new Terminal({
      allowProposedApi: false,
      cursorBlink: true,
      cursorStyle: 'bar',
      fontFamily: terminalFontFamily(),
      fontSize: 13,
      lineHeight: 1.3,
      minimumContrastRatio: 4.5,
      rightClickSelectsWord: true,
      scrollOnUserInput: true,
      scrollback: 10000,
      theme: terminalTheme(),
    })
    const fitAddon = new FitAddon()
    terminal.loadAddon(fitAddon)
    terminal.open(host)
    terminalRef.current = terminal

    const reportError = (value: unknown) => {
      if (!cancelled) setError(errorText(value))
    }

    const sendInput = (data: string) => {
      const id = sessionId
      if (!id || exited) return
      inputQueue = inputQueue
        .then(() => writeTerminal(id, data))
        .catch((value) => {
          if (!cancelled) {
            setStatus('error')
            reportError(value)
          }
        })
    }

    const copySelection = () => {
      const selected = terminal.getSelection()
      if (!selected) return
      void navigator.clipboard.writeText(selected).catch(reportError)
    }

    terminal.attachCustomKeyEventHandler((event) => {
      if (event.type !== 'keydown') return true
      const key = event.key.toLowerCase()
      const clipboardShortcut = (event.ctrlKey && event.shiftKey)
        || (event.metaKey && !event.ctrlKey && !event.altKey)
      if (clipboardShortcut && key === 'c') {
        event.preventDefault()
        copySelection()
        return false
      }
      if (clipboardShortcut && key === 'v') {
        event.preventDefault()
        void navigator.clipboard.readText().then((text) => terminal.paste(text)).catch(reportError)
        return false
      }
      if (event.shiftKey && event.key === 'Insert') {
        event.preventDefault()
        void navigator.clipboard.readText().then((text) => terminal.paste(text)).catch(reportError)
        return false
      }
      if (event.shiftKey && (event.key === 'PageUp' || event.key === 'PageDown')) {
        event.preventDefault()
        terminal.scrollPages(event.key === 'PageUp' ? -1 : 1)
        return false
      }
      const sequence = terminalKeySequence(event, terminal.modes.applicationCursorKeysMode)
      if (sequence !== null) {
        event.preventDefault()
        sendInput(sequence)
        return false
      }
      return true
    })

    const inputDisposable = terminal.onData(sendInput)

    const handleExit = (event: TerminalExitEvent) => {
      exited = true
      exitedRef.current = true
      setExitEvent(event)
      if (event.error) {
        setError(event.error)
        setStatus('error')
      } else {
        setStatus('exited')
      }
    }

    function flushResize() {
      const id = sessionId
      if (!id || exited || resizeInFlight || !pendingSize) return
      const nextSize = pendingSize
      pendingSize = null
      resizeInFlight = true
      void resizeTerminal(id, nextSize.cols, nextSize.rows)
        .catch(() => undefined)
        .finally(() => {
          resizeInFlight = false
          if (sessionId === id && !exited) flushResize()
        })
    }

    const fit = () => {
      try {
        fitAddon.fit()
      } catch {
        return
      }
      const nextSize = { cols: terminal.cols, rows: terminal.rows }
      if (nextSize.cols === lastSize.cols && nextSize.rows === lastSize.rows) return
      lastSize = nextSize
      if (sessionId && !exited) {
        pendingSize = nextSize
        flushResize()
      }
    }

    fitRef.current = fit

    resizeObserver = new ResizeObserver(() => {
      if (fitFrame !== null) return
      fitFrame = window.requestAnimationFrame(() => {
        fitFrame = null
        fit()
      })
    })
    resizeObserver.observe(host)

    try {
      fitAddon.fit()
    } catch {
      // The host may not have final dimensions until the first animation frame.
    }

    const outputListener = (event: TerminalOutputEvent) => {
      if (cancelled) return
      if (event.id === sessionId) terminal.write(event.data)
      else if (!sessionId) pendingOutput.push(event)
    }

    const exitListener = (event: TerminalExitEvent) => {
      if (cancelled) return
      if (event.id === sessionId) handleExit(event)
      else if (!sessionId) pendingExit.push(event)
    }

    void (async () => {
      try {
        const [outputUnlisten, exitUnlisten] = await Promise.all([
          onTerminalOutput(outputListener),
          onTerminalExit(exitListener),
        ])
        if (cancelled) {
          outputUnlisten()
          exitUnlisten()
          return
        }
        unlistenOutput = outputUnlisten
        unlistenExit = exitUnlisten
        const result = await startTerminal(cwd, outputListener, exitListener, {
          cols: terminal.cols,
          rows: terminal.rows,
        })
        if (cancelled) {
          void stopTerminal(result.id).catch(() => undefined)
          return
        }
        sessionId = result.id
        sessionIdRef.current = result.id
        setShell(result.shell)
        if (terminal.cols > 0 && terminal.rows > 0) {
          pendingSize = { cols: terminal.cols, rows: terminal.rows }
          flushResize()
        }
        for (const item of pendingOutput) {
          if (item.id === result.id) terminal.write(item.data)
        }
        pendingOutput.length = 0
        const earlyExit = pendingExit.find((item) => item.id === result.id)
        pendingExit.length = 0
        if (earlyExit) {
          handleExit(earlyExit)
        } else {
          setStatus('ready')
          setError(null)
        }
        window.requestAnimationFrame(() => {
          fitRef.current()
          if (!cancelled && !exited && activeRef.current) terminal.focus()
        })
      } catch (value) {
        if (cancelled) return
        setStatus('error')
        reportError(value)
      }
    })()

    return () => {
      cancelled = true
      if (fitFrame !== null) window.cancelAnimationFrame(fitFrame)
      resizeObserver?.disconnect()
      inputDisposable.dispose()
      unlistenOutput?.()
      unlistenExit?.()
      if (sessionId) {
        clearTerminalDecoder(sessionId)
        if (!exited) void stopTerminal(sessionId).catch(() => undefined)
      }
      terminal.dispose()
      terminalRef.current = null
      fitRef.current = () => {}
      sessionIdRef.current = null
    }
  }, [cwd, restartKey, activationEpoch])

  useEffect(() => {
    if (terminalRef.current) terminalRef.current.options.theme = terminalTheme()
  }, [theme, activeCustomThemeRevision])

  useEffect(() => {
    const wasActive = activeRef.current
    activeRef.current = active
    if (active && !wasActive && !terminalRef.current) {
      setActivationEpoch((value) => value + 1)
    }
    const terminal = terminalRef.current
    if (!terminal) return
    if (!active) {
      terminal.blur()
      return
    }
    const frame = window.requestAnimationFrame(() => {
      fitRef.current()
      terminal.refresh(0, terminal.rows - 1)
      terminal.focus()
    })
    return () => window.cancelAnimationFrame(frame)
  }, [active])

  const statusLabel = status === 'starting'
    ? '启动中'
    : status === 'ready'
      ? '已连接'
      : status === 'error'
        ? '启动失败'
        : exitEvent?.signal
          ? `信号 ${exitEvent.signal}`
          : exitEvent?.exitCode && exitEvent.exitCode !== 0
            ? `退出码 ${exitEvent.exitCode}`
            : '已退出'
  const hasFailure = status === 'error' || (status === 'exited' && Boolean(exitEvent?.signal || (exitEvent?.exitCode && exitEvent.exitCode !== 0)))
  const terminalContext = shell ? `${shell} · ${cwd}` : cwd

  return (
    <div className="terminal-body">
      <div className="terminal-host" ref={hostRef} />
    </div>
  )
})

function terminalStatusText(state: TerminalSessionState | undefined): string {
  if (!state || state.status === 'starting') return '正在启动终端…'
  if (state.status === 'ready') return '已连接'
  if (state.status === 'error') return state.error || '启动失败'
  if (state.exitEvent?.signal) return `已退出 · 信号 ${state.exitEvent.signal}`
  if (state.exitEvent?.exitCode) return `已退出 · 退出码 ${state.exitEvent.exitCode}`
  return '已退出'
}

export function TerminalPane({ cwd, active = true, onClose }: TerminalPaneProps) {
  const nextTab = useRef(2)
  const [tabs, setTabs] = useState<TerminalTab[]>([{ id: 'terminal-1', label: '终端 1' }])
  const [activeId, setActiveId] = useState('terminal-1')
  const [states, setStates] = useState<Record<string, TerminalSessionState>>({})
  const handles = useRef<Record<string, TerminalSessionHandle | null>>({})
  const activeState = states[activeId]
  const activeStatus = activeState?.status ?? 'starting'
  const hasError = Boolean(activeState?.error)

  const updateStatus = (id: string, next: TerminalSessionState) => {
    setStates((current) => ({ ...current, [id]: next }))
  }

  const addTerminal = () => {
    const index = nextTab.current++
    const tab = { id: `terminal-${index}`, label: `终端 ${index}` }
    setTabs((current) => [...current, tab])
    setActiveId(tab.id)
  }

  const closeTerminal = (id: string) => {
    if (tabs.length <= 1) {
      onClose()
      return
    }
    const index = tabs.findIndex((tab) => tab.id === id)
    const remaining = tabs.filter((tab) => tab.id !== id)
    if (activeId === id) setActiveId(remaining[Math.min(index, remaining.length - 1)].id)
    setTabs(remaining)
    setStates((current) => {
      const next = { ...current }
      delete next[id]
      return next
    })
    delete handles.current[id]
  }

  return (
    <section className={`terminal-pane terminal-state-${activeStatus}`} aria-label="PTY 终端">
      <header className="terminal-bar">
        <div className="terminal-tabs" role="tablist" aria-label="终端会话">
          {tabs.map((tab) => (
            <div key={tab.id} className={`terminal-tab${tab.id === activeId ? ' on' : ''}`}>
              <button
                type="button"
                role="tab"
                aria-selected={tab.id === activeId}
                title={cwd}
                onClick={() => setActiveId(tab.id)}
              >
                <Icon name="terminal" size={12} />
                <span>{tab.label}</span>
              </button>
              {tabs.length > 1 && (
                <button
                  type="button"
                  className="terminal-tab-close"
                  onClick={() => closeTerminal(tab.id)}
                  aria-label={`关闭${tab.label}`}
                  title={`关闭${tab.label}`}
                >
                  <Icon name="close" size={10} />
                </button>
              )}
            </div>
          ))}
        </div>
        <span className="terminal-bar-spacer" />
        <button type="button" className="terminal-bar-icon" onClick={addTerminal} title="新建终端" aria-label="新建终端">
          <Icon name="plus" size={14} />
        </button>
        <button
          type="button"
          className="terminal-bar-action"
          onClick={() => handles.current[activeId]?.sendInput('\u0003')}
          disabled={activeStatus !== 'ready'}
          title="发送 Ctrl-C"
          aria-label="发送 Ctrl-C"
        >
          ^C
        </button>
        <button
          type="button"
          className="terminal-bar-action"
          onClick={() => handles.current[activeId]?.clear()}
          title="清屏"
        >
          清屏
        </button>
        {(activeStatus === 'exited' || activeStatus === 'error') && (
          <button
            type="button"
            className="terminal-bar-action terminal-restart"
            onClick={() => handles.current[activeId]?.restart()}
          >
            重启
          </button>
        )}
        <button type="button" className="terminal-bar-icon" onClick={onClose} title="隐藏终端" aria-label="隐藏终端">
          <Icon name="chevron-down" size={14} />
        </button>
      </header>
      <div className="terminal-sessions">
        {tabs.map((tab) => (
          <div className="terminal-session-slot" hidden={tab.id !== activeId} key={tab.id}>
            <TerminalSession
              ref={(handle) => { handles.current[tab.id] = handle }}
              cwd={cwd}
              active={active && tab.id === activeId}
              onStatus={(next) => updateStatus(tab.id, next)}
            />
          </div>
        ))}
      </div>
      {(activeStatus !== 'ready' || hasError) && (
        <div className={`terminal-statusbar${hasError ? ' error' : ''}`} role={hasError ? 'alert' : 'status'} aria-live="polite">
          {terminalStatusText(activeState)}
        </div>
      )}
    </section>
  )
}
