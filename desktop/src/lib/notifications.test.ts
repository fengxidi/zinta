import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  isPermissionGranted: vi.fn(),
  requestPermission: vi.fn(),
  sendNotification: vi.fn(),
  isDesktopRuntime: vi.fn(),
}))

vi.mock('@tauri-apps/plugin-notification', () => ({
  isPermissionGranted: mocks.isPermissionGranted,
  requestPermission: mocks.requestPermission,
  sendNotification: mocks.sendNotification,
}))

vi.mock('./tauri', () => ({ isDesktopRuntime: mocks.isDesktopRuntime }))

import { sendSystemNotification } from './notifications'

beforeEach(() => {
  vi.unstubAllGlobals()
  mocks.isPermissionGranted.mockReset()
  mocks.requestPermission.mockReset()
  mocks.sendNotification.mockReset()
  mocks.isDesktopRuntime.mockReset()
})

describe('system notifications', () => {
  it('sends a system notification when permission is already granted', async () => {
    mocks.isDesktopRuntime.mockReturnValue(true)
    mocks.isPermissionGranted.mockResolvedValue(true)
    sendSystemNotification('回复已完成', 'alpha 已完成本次回复。')
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(mocks.sendNotification).toHaveBeenCalledWith({
      title: '回复已完成',
      body: 'alpha 已完成本次回复。',
    })
  })

  it('requests permission before sending when it has not been granted yet', async () => {
    mocks.isDesktopRuntime.mockReturnValue(true)
    mocks.isPermissionGranted.mockResolvedValue(false)
    mocks.requestPermission.mockResolvedValue('granted')
    sendSystemNotification('需要审批', 'alpha 请求执行命令。')
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(mocks.requestPermission).toHaveBeenCalledOnce()
    expect(mocks.sendNotification).toHaveBeenCalledWith({
      title: '需要审批',
      body: 'alpha 请求执行命令。',
    })
  })

  it('stays disabled outside the desktop runtime', async () => {
    mocks.isDesktopRuntime.mockReturnValue(false)
    sendSystemNotification('title', 'body')
    expect(mocks.isPermissionGranted).not.toHaveBeenCalled()
    expect(mocks.sendNotification).not.toHaveBeenCalled()
  })

  it('uses a standard status icon on Linux', async () => {
    vi.stubGlobal('navigator', { userAgent: 'Mozilla/5.0 (X11; Linux x86_64)' })
    mocks.isDesktopRuntime.mockReturnValue(true)
    mocks.isPermissionGranted.mockResolvedValue(true)
    sendSystemNotification('alpha · 回复完成', '执行 sleep 20 然后执行 ls', 'success')
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(mocks.sendNotification).toHaveBeenCalledWith({
      title: 'alpha · 回复完成',
      body: '执行 sleep 20 然后执行 ls',
      icon: 'dialog-information',
    })
  })
})
