import { useEffect, useRef, useState } from 'react'
import { Terminal } from '@xterm/xterm'
import type { ITheme } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {
  clearTerminalDecoder,
  onTerminalOutput,
  resizeTerminal,
  startTerminal,
  stopTerminal,
  writeTerminal,
} from '../lib/tauri'
import { useAppStore } from '../store/useAppStore'
import { Icon } from './Icon'

interface TerminalPaneProps {
  cwd: string
  onClose: () => void
}

function cssVar(name: string, fallback: string): string {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  return value || fallback
}

function terminalTheme(): ITheme {
  return {
    background: cssVar('--code-background', '#171c23'),
    foreground: cssVar('--code-text', '#dce3eb'),
    cursor: cssVar('--accent', '#e8ae5a'),
    cursorAccent: cssVar('--code-background', '#171c23'),
    selectionBackground: cssVar('--accent-soft', 'rgba(232,174,90,.2)'),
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

export function TerminalPane({ cwd, onClose }: TerminalPaneProps) {
  const theme = useAppStore((state) => state.theme)
  const hostRef = useRef<HTMLDivElement>(null)
  const terminalRef = useRef<Terminal | null>(null)
  const sessionIdRef = useRef<string | null>(null)
  const unlistenRef = useRef<(() => void) | null>(null)
  const [status, setStatus] = useState<'starting' | 'ready' | 'error'>('starting')
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    const host = hostRef.current
    if (!host) return
    let cancelled = false
    let resizeObserver: ResizeObserver | null = null
    const pending: Array<{ id: string; data: string }> = []
    const terminal = new Terminal({
      allowProposedApi: false,
      convertEol: true,
      cursorBlink: true,
      cursorStyle: 'bar',
      fontFamily: '"JetBrains Mono", "Cascadia Code", "Noto Sans Mono", "DejaVu Sans Mono", monospace',
      fontSize: 13,
      lineHeight: 1.25,
      scrollback: 5000,
      theme: terminalTheme(),
    })
    const fitAddon = new FitAddon()
    terminal.loadAddon(fitAddon)
    terminal.open(host)
    terminalRef.current = terminal

    const fit = () => {
      try {
        fitAddon.fit()
      } catch {
        return
      }
      const id = sessionIdRef.current
      if (id) void resizeTerminal(id, terminal.cols, terminal.rows).catch(() => undefined)
    }

    const inputDisposable = terminal.onData((data) => {
      const id = sessionIdRef.current
      if (id) void writeTerminal(id, data).catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : String(err))
      })
    })

    resizeObserver = new ResizeObserver(() => window.requestAnimationFrame(fit))
    resizeObserver.observe(host)

    void (async () => {
      const unlisten = await onTerminalOutput((event) => {
        if (cancelled) return
        if (event.id === sessionIdRef.current) {
          terminal.write(event.data)
        } else if (!sessionIdRef.current) {
          pending.push(event)
        }
      })
      if (cancelled) {
        unlisten()
        return
      }
      unlistenRef.current = unlisten
      try {
        const result = await startTerminal(cwd)
        if (cancelled) {
          void stopTerminal(result.id).catch(() => undefined)
          return
        }
        sessionIdRef.current = result.id
        setStatus('ready')
        setError(null)
        terminal.writeln(`\x1b[2mAgent Registry PTY · ${result.shell} · ${result.cwd}\x1b[0m`)
        terminal.writeln('')
        for (const item of pending) {
          if (item.id === result.id) terminal.write(item.data)
        }
        pending.length = 0
        window.requestAnimationFrame(fit)
      } catch (err) {
        if (cancelled) return
        setStatus('error')
        setError(err instanceof Error ? err.message : String(err))
      }
    })()

    return () => {
      cancelled = true
      resizeObserver?.disconnect()
      inputDisposable.dispose()
      unlistenRef.current?.()
      unlistenRef.current = null
      const id = sessionIdRef.current
      sessionIdRef.current = null
      if (id) {
        clearTerminalDecoder(id)
        void stopTerminal(id).catch(() => undefined)
      }
      terminal.dispose()
      terminalRef.current = null
    }
  }, [cwd])

  useEffect(() => {
    if (terminalRef.current) terminalRef.current.options.theme = terminalTheme()
  }, [theme])

  return (
    <section className="terminal-pane" aria-label="PTY 终端">
      <header className="terminal-head">
        <div>
          <span className={`status-dot ${status === 'ready' ? 'online' : status === 'error' ? 'error' : ''}`} />
          <strong>PTY 终端</strong>
          <code>{cwd}</code>
        </div>
        <div className="terminal-actions">
          {status === 'starting' && <span className="terminal-hint">正在启动 shell…</span>}
          <button className="text-button terminal-text-action" type="button" onClick={() => {
            const selected = terminalRef.current?.getSelection()
            if (selected) void navigator.clipboard.writeText(selected).catch(() => undefined)
          }} title="复制选中的终端文本">复制</button>
          <button className="text-button terminal-text-action" type="button" onClick={() => terminalRef.current?.clear()} title="清空终端视图">清屏</button>
          <button className="icon-button" type="button" onClick={onClose} aria-label="关闭终端" title="关闭终端">
            <Icon name="close" size={15} />
          </button>
        </div>
      </header>
      {error && <div className="inline-error terminal-error">{error}</div>}
      <div className="terminal-host" ref={hostRef} />
    </section>
  )
}
