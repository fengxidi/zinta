import { invoke } from '@tauri-apps/api/core'
import { fetch as tauriFetch } from '@tauri-apps/plugin-http'
import { listen, type UnlistenFn } from '@tauri-apps/api/event'
import type { Profile, ReadyInfo } from '../types'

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
