import { describe, expect, it, vi } from 'vitest'

describe('terminal channel bridge', () => {
  it('decodes channel output before resolving the session', async () => {
    const callbacks = new Map<number, (message: unknown) => void>()
    let callbackId = 0
    const windowMock = {
      atob: globalThis.atob,
      __TAURI_INTERNALS__: {
        transformCallback(callback: (message: unknown) => void) {
          const id = ++callbackId
          callbacks.set(id, callback)
          return id
        },
        unregisterCallback(id: number) { callbacks.delete(id) },
        invoke: async (command: string, args: Record<string, any>) => {
          if (command === 'terminal_start') {
            const output = args.onOutput
            callbacks.get(output.id)?.({ index: 0, message: { id: 'term-1', data: btoa('hello') } })
            return { id: 'term-1', shell: '/bin/bash', cwd: '/tmp' }
          }
          return null
        },
      },
    }
    vi.stubGlobal('window', windowMock)
    const { startTerminal } = await import('./tauri')
    const outputs: Array<{ id: string; data: string }> = []
    const exits: unknown[] = []
    const result = await startTerminal('/tmp', (event) => outputs.push(event), (event) => exits.push(event))
    expect(result.id).toBe('term-1')
    expect(outputs).toEqual([{ id: 'term-1', data: 'hello' }])
    expect(exits).toEqual([])
    vi.unstubAllGlobals()
  })
})
