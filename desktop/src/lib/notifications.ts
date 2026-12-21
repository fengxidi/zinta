import { isPermissionGranted, requestPermission, sendNotification } from '@tauri-apps/plugin-notification'
import { isDesktopRuntime } from './tauri'

let permissionPrompted = false

export type SystemNotificationKind = 'success' | 'approval' | 'error' | 'info'

const LINUX_ICONS: Record<SystemNotificationKind, string> = {
  success: 'dialog-information',
  approval: 'dialog-warning',
  error: 'dialog-error',
  info: 'dialog-information',
}

function compactText(value: string, limit: number): string {
  const text = value.replace(/\s+/g, ' ').trim()
  if (text.length <= limit) return text
  return `${text.slice(0, limit - 1)}…`
}

function linuxRuntime(): boolean {
  return typeof navigator !== 'undefined' && /Linux/i.test(navigator.userAgent)
}

export function sendSystemNotification(title: string, body: string, kind: SystemNotificationKind = 'info'): void {
  if (!isDesktopRuntime()) return
  void (async () => {
    try {
      let granted = await isPermissionGranted()
      if (!granted && !permissionPrompted) {
        permissionPrompted = true
        try {
          granted = await requestPermission() === 'granted'
        } catch (error) {
          permissionPrompted = false
          throw error
        }
      }
      if (!granted) return
      sendNotification({
        title: compactText(title, 72),
        body: compactText(body, 160),
        ...(linuxRuntime() ? { icon: LINUX_ICONS[kind] } : {}),
      })
    } catch {
      // System notifications are best-effort and must not affect task execution.
    }
  })()
}
