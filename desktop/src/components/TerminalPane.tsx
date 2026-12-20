import { useEffect, useRef, useState } from 'react'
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

export function TerminalPane({ cwd, active = true, onClose }: TerminalPaneProps) {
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
  const [restartKey, setRestartKey] = useState(0)

  useEffect(() => {
    const host = hostRef.current
    if (!host) return
    let cancelled = false
    let sessionId: string | null = null
    let exited = false
    let inputQueue: Promise<void> = Promise.resolve()
    let resizeObserver: ResizeObserver | null = null
    let fitFrame: number | null = null
    let unlistenOutput: (() => void) | null = null
    let unlistenExit: (() => void) | null = null
    let lastSize = { cols: 0, rows: 0 }
    const pendingOutput: TerminalOutputEvent[] = []
    const pendingExit: TerminalExitEvent[] = []

    setStatus('starting')
    setError(null)
    setExitEvent(null)

    const terminal = new Terminal({
      allowProposedApi: false,
      convertEol: true,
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
      if (event.ctrlKey && event.shiftKey) {
        const key = event.key.toLowerCase()
        if (key === 'c') {
          event.preventDefault()
          copySelection()
          return false
        }
        if (key === 'v') {
          event.preventDefault()
          void navigator.clipboard.readText().then((text) => terminal.paste(text)).catch(reportError)
          return false
        }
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
      setExitEvent(event)
      if (event.error) {
        setError(event.error)
        setStatus('error')
      } else {
        setStatus('exited')
      }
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
        void resizeTerminal(sessionId, nextSize.cols, nextSize.rows).catch(() => undefined)
      }
    }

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
        const result = await startTerminal(cwd, outputListener, exitListener)
        if (cancelled) {
          void stopTerminal(result.id).catch(() => undefined)
          return
        }
        sessionId = result.id
        terminal.writeln(`\x1b[2m${result.shell} · ${result.cwd}\x1b[0m`)
        terminal.writeln('')
        if (terminal.cols > 0 && terminal.rows > 0) {
          void resizeTerminal(result.id, terminal.cols, terminal.rows).catch(() => undefined)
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
          fit()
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
    }
  }, [cwd, restartKey])

  useEffect(() => {
    if (terminalRef.current) terminalRef.current.options.theme = terminalTheme()
  }, [theme, activeCustomThemeRevision])

  useEffect(() => {
    activeRef.current = active
    const terminal = terminalRef.current
    if (!terminal) return
    if (!active) {
      terminal.blur()
      return
    }
    const frame = window.requestAnimationFrame(() => {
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

  return (
    <section className={`terminal-pane terminal-state-${status}`} aria-label="PTY 终端">
      <header className="terminal-head">
        <div className="terminal-heading">
          <span className="terminal-mark"><Icon name="terminal" size={15} /></span>
          <div className="terminal-identity">
            <div className="terminal-title-row">
              <strong>终端</strong>
              <span className="terminal-status" aria-live="polite" title={error || undefined}>
                <span className={`status-dot ${status === 'ready' ? 'online' : hasFailure ? 'error' : ''}`} />
                {statusLabel}
              </span>
            </div>
            <code title={cwd}>{cwd}</code>
          </div>
        </div>
        <div className="terminal-actions">
          {(status === 'exited' || status === 'error') && (
            <button className="terminal-action-button terminal-restart" type="button" onClick={() => setRestartKey((value) => value + 1)}>
              重启
            </button>
          )}
          <button className="terminal-action-button" type="button" onClick={() => {
            const selected = terminalRef.current?.getSelection()
            if (selected) void navigator.clipboard.writeText(selected).catch((value) => setError(errorText(value)))
          }} title="复制选中的终端文本">复制</button>
          <button className="terminal-action-button" type="button" onClick={() => terminalRef.current?.clear()} title="清空终端视图">清屏</button>
          <span className="terminal-action-divider" aria-hidden="true" />
          <button className="icon-button terminal-close" type="button" onClick={onClose} aria-label="关闭终端" title="关闭终端">
            <Icon name="close" size={14} />
          </button>
        </div>
      </header>
      {error && <div className="inline-error terminal-error">{error}</div>}
      <div className="terminal-body">
        <div className="terminal-host" ref={hostRef} />
      </div>
    </section>
  )
}
