import type { ChatEvent, EndFrame } from '../types'

export class NDJSONBuffer {
  private buffer = ''

  push(chunk: string): string[] {
    this.buffer += chunk
    const lines = this.buffer.split('\n')
    this.buffer = lines.pop() ?? ''
    return lines.map((line) => line.trim()).filter(Boolean)
  }

  finish(): string[] {
    const last = this.buffer.trim()
    this.buffer = ''
    return last ? [last] : []
  }
}

export interface NDJSONHandlers {
  onEvent?: (event: ChatEvent) => void
  onEnd?: (end: EndFrame) => void
}

const YIELD_EVERY_EVENTS = 500

export async function consumeNDJSON(
  body: ReadableStream<Uint8Array>,
  handlers: NDJSONHandlers = {},
  signal?: AbortSignal,
): Promise<EndFrame | null> {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  const lines = new NDJSONBuffer()
  let end: EndFrame | null = null
  const abort = () => { void reader.cancel().catch(() => undefined) }
  signal?.addEventListener('abort', abort)
  if (signal?.aborted) abort()

  const consume = (line: string) => {
    signal?.throwIfAborted()
    let value: unknown
    try {
      value = JSON.parse(line)
    } catch {
      return
    }
    if (!value || typeof value !== 'object') return
    if ((value as { type?: string }).type === 'end') {
      end = value as EndFrame
      handlers.onEnd?.(end)
      return
    }
    handlers.onEvent?.(value as ChatEvent)
  }

  let sinceYield = 0
  const consumeLines = async (batch: string[]) => {
    for (const line of batch) {
      consume(line)
      sinceYield += 1
      if (sinceYield >= YIELD_EVERY_EVENTS) {
        sinceYield = 0
        await new Promise<void>((resolve) => setTimeout(resolve, 0))
        signal?.throwIfAborted()
      }
    }
  }

  try {
    signal?.throwIfAborted()
    while (true) {
      const { done, value } = await reader.read()
      signal?.throwIfAborted()
      if (done) break
      await consumeLines(lines.push(decoder.decode(value, { stream: true })))
    }
    await consumeLines(lines.push(decoder.decode()))
    await consumeLines(lines.finish())
    return end
  } catch (error) {
    await reader.cancel().catch(() => undefined)
    throw error
  } finally {
    signal?.removeEventListener('abort', abort)
    reader.releaseLock()
  }
}
