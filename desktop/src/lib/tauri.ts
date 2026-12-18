import { invoke } from '@tauri-apps/api/core'
import { fetch as tauriFetch } from '@tauri-apps/plugin-http'
import { listen, type UnlistenFn } from '@tauri-apps/api/event'
import type { Profile, ReadyInfo, TerminalOutputEvent } from '../types'

export function isDesktopRuntime(): boolean {
  return typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window
}

function requireDesktop(): void {
  if (!isDesktopRuntime()) {
    throw new Error('此功能需要在 Tauri 桌面应用中运行，请使用 npm run tauri dev。')
  }
}

export async function startLocalService(): Promise<ReadyInfo> {
  requireDesktop()
  return invoke<ReadyInfo>('start_local_service')
}

export async function startRemoteRunner(request: {
  hubUrl: string
  runnerKey: string
  claimFilter?: string
}): Promise<ReadyInfo> {
  requireDesktop()
  return invoke<ReadyInfo>('start_remote_runner', { request })
}

export async function stopService(): Promise<void> {
  requireDesktop()
  await invoke('stop_service')
}

export async function serviceStatus(): Promise<ReadyInfo | null> {
  requireDesktop()
  return invoke<ReadyInfo | null>('service_status')
}

export async function runnerControl(request: Record<string, unknown>): Promise<Record<string, unknown>> {
  requireDesktop()
  return invoke<Record<string, unknown>>('runner_control', { request })
}

export async function loadProfiles(): Promise<Profile[]> {
  requireDesktop()
  return invoke<Profile[]>('load_profiles')
}

export async function saveProfiles(profiles: Profile[]): Promise<void> {
  requireDesktop()
  await invoke('save_profiles', { profiles })
}

export async function pickDirectory(): Promise<string | null> {
  requireDesktop()
  return invoke<string | null>('pick_directory')
}

export async function onServiceEvent(
  callback: (payload: unknown) => void,
): Promise<UnlistenFn> {
  return listen<unknown>('service-event', (event) => callback(event.payload))
}

export async function onServiceLog(callback: (line: string) => void): Promise<UnlistenFn> {
  return listen<string>('service-log', (event) => callback(event.payload))
}

export async function onServiceExit(
  callback: (payload: { generation?: number }) => void,
): Promise<UnlistenFn> {
  return listen<{ generation?: number }>('service-exit', (event) => callback(event.payload))
}

/** Perform Hub HTTP requests from Rust to avoid WebView CORS restrictions while preserving streaming bodies. */
export async function httpFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  if (isDesktopRuntime()) return tauriFetch(input, init)
  return fetch(input, init)
}


export async function openGitWorkspace(repoPath: string) {
  requireDesktop()
  return invoke<import('../types').GitWorkspace>('git_workspace_open', { repoPath })
}

export async function createGitWorktree(repoPath: string, branch: string, base?: string) {
  requireDesktop()
  return invoke<import('../types').GitWorktree>('git_worktree_create', { repoPath, branch, base: base || null })
}

export async function removeGitWorktree(path: string, force = false) {
  requireDesktop()
  await invoke('git_worktree_remove', { path, force })
}

export async function loadGitDiff(path: string) {
  requireDesktop()
  return invoke<import('../types').GitDiffSnapshot>('git_diff_snapshot', { path })
}

export async function mergeGitWorktree(sourcePath: string, targetPath: string) {
  requireDesktop()
  return invoke<import('../types').GitMergeResult>('git_merge_into', { sourcePath, targetPath })
}

export async function abortGitMerge(targetPath: string) {
  requireDesktop()
  await invoke('git_merge_abort', { targetPath })
}

export async function startTerminal(cwd: string) {
  requireDesktop()
  return invoke<import('../types').TerminalStartResult>('terminal_start', { cwd })
}

export async function writeTerminal(id: string, data: string) {
  requireDesktop()
  await invoke('terminal_write', { id, data })
}

export async function resizeTerminal(id: string, cols: number, rows: number) {
  requireDesktop()
  await invoke('terminal_resize', { id, cols, rows })
}

export async function stopTerminal(id: string) {
  requireDesktop()
  await invoke('terminal_stop', { id })
}

const terminalDecoders = new Map<string, TextDecoder>()

function decodeTerminalBase64(id: string, encoded: string): string {
  let decoder = terminalDecoders.get(id)
  if (!decoder) {
    decoder = new TextDecoder()
    terminalDecoders.set(id, decoder)
  }
  const binary = window.atob(encoded)
  const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0))
  return decoder.decode(bytes, { stream: true })
}

export async function onTerminalOutput(
  callback: (event: TerminalOutputEvent) => void,
): Promise<UnlistenFn> {
  return listen<{ id: string; data: string }>('terminal-output', (event) => {
    callback({
      id: event.payload.id,
      data: decodeTerminalBase64(event.payload.id, event.payload.data),
    })
  })
}

export function clearTerminalDecoder(id: string): void {
  terminalDecoders.delete(id)
}
