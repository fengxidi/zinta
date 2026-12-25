import { Channel, convertFileSrc, invoke } from '@tauri-apps/api/core'
import { fetch as tauriFetch } from '@tauri-apps/plugin-http'
import { listen, type UnlistenFn } from '@tauri-apps/api/event'
import type { ChatAttachment, Profile, ReadyInfo, TerminalExitEvent, TerminalOutputEvent } from '../types'

export function isDesktopRuntime(): boolean {
  return typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window
}

export function localFileUrl(path: string): string {
  if (!isDesktopRuntime()) return path
  try {
    return convertFileSrc(path)
  } catch {
    return ''
  }
}

function requireDesktop(): void {
  if (!isDesktopRuntime()) {
    throw new Error('此功能需要在 Tauri 桌面应用中运行，请使用 npm run tauri dev。')
  }
}

export async function startLocalService(historyStorage: 'sqlite' | 'memory' = 'sqlite'): Promise<ReadyInfo> {
  requireDesktop()
  return invoke<ReadyInfo>('start_local_service', { historyStorage })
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

export async function pickAttachments(): Promise<ChatAttachment[]> {
  requireDesktop()
  return invoke<ChatAttachment[]>('pick_attachments')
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

export async function loadGitCombinedDiff(path: string) {
  requireDesktop()
  return invoke<import('../types').GitFileDiff>('git_combined_diff', { path })
}

export async function loadGitFileDiff(path: string, filePath: string, untracked: boolean) {
  requireDesktop()
  return invoke<import('../types').GitFileDiff>('git_file_diff', { path, filePath, untracked })
}

export async function listProjectDirectory(worktreePath: string, relativePath: string) {
  requireDesktop()
  return invoke<import('../types').ProjectDirectory>('project_list_directory', { worktreePath, relativePath })
}

export async function readProjectFile(worktreePath: string, relativePath: string) {
  requireDesktop()
  return invoke<import('../types').ProjectFile>('project_read_file', { worktreePath, relativePath })
}

export async function mergeGitWorktree(sourcePath: string, targetPath: string) {
  requireDesktop()
  return invoke<import('../types').GitMergeResult>('git_merge_into', { sourcePath, targetPath })
}

export async function abortGitMerge(targetPath: string) {
  requireDesktop()
  await invoke('git_merge_abort', { targetPath })
}

export async function captureGitCheckpoint(worktreePath: string, checkpointId: string) {
  requireDesktop()
  return invoke<{ checkpointId: string; fileCount: number }>('git_checkpoint_capture', {
    worktreePath,
    checkpointId,
  })
}

export async function restoreGitCheckpoint(checkpointId: string, paths: string[]) {
  requireDesktop()
  return invoke<{ restored: string[] }>('git_checkpoint_restore', { checkpointId, paths })
}

export async function startTerminal(
  cwd: string,
  onOutput: (event: TerminalOutputEvent) => void,
  onExit: (event: TerminalExitEvent) => void,
  size?: { cols: number; rows: number },
) {
  requireDesktop()
  const outputChannel = new Channel<{ id: string; data: string }>()
  outputChannel.onmessage = (event) => {
    onOutput({
      id: event.id,
      data: decodeTerminalBase64(event.id, event.data),
    })
  }
  const exitChannel = new Channel<TerminalExitEvent>()
  exitChannel.onmessage = onExit
  const args: Record<string, unknown> = {
    cwd,
    onOutput: outputChannel,
    onExit: exitChannel,
  }
  if (size) {
    args.cols = Math.max(1, Math.min(1000, Math.round(size.cols)))
    args.rows = Math.max(1, Math.min(1000, Math.round(size.rows)))
  }
  try {
    return await invoke<import('../types').TerminalStartResult>('terminal_start', args)
  } catch (error) {
    // Older dev binaries accept only cwd and emit terminal-output events.
    // Retrying keeps the frontend usable while the Rust side is being rebuilt.
    const message = error instanceof Error ? error.message : String(error)
    if (!/invalid args|missing|onOutput|onExit|terminal_start/i.test(message)) throw error
    return invoke<import('../types').TerminalStartResult>('terminal_start', { cwd })
  }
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

export async function onTerminalExit(
  callback: (event: TerminalExitEvent) => void,
): Promise<UnlistenFn> {
  return listen<TerminalExitEvent>('terminal-exit', (event) => callback(event.payload))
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

export function clearTerminalDecoder(id: string): void {
  terminalDecoders.get(id)?.decode()
  terminalDecoders.delete(id)
}
