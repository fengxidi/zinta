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

export async function consumeNDJSON(
  body: ReadableStream<Uint8Array>,
  handlers: NDJSONHandlers = {},
): Promise<EndFrame | null> {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  const lines = new NDJSONBuffer()
  let end: EndFrame | null = null

  const consume = (line: string) => {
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

  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    for (const line of lines.push(decoder.decode(value, { stream: true }))) consume(line)
  }
  for (const line of lines.push(decoder.decode())) consume(line)
  for (const line of lines.finish()) consume(line)
  return end
}
