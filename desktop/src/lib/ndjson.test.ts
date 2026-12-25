import { describe, expect, it } from 'vitest'
import { consumeNDJSON, NDJSONBuffer } from './ndjson'

describe('NDJSONBuffer', () => {
  it('keeps split UTF-8 text and incomplete lines across chunks', () => {
    const buffer = new NDJSONBuffer()
    expect(buffer.push('{"type":"text","text":"你')).toEqual([])
    expect(buffer.push('好"}\n{"type":"status"')).toEqual(['{"type":"text","text":"你好"}'])
    expect(buffer.push(',"text":"queued"}\n')).toEqual(['{"type":"status","text":"queued"}'])
    expect(buffer.finish()).toEqual([])
  })
})

describe('consumeNDJSON', () => {
  it('returns the terminal end frame and emits events in order', async () => {
    const enc = new TextEncoder()
    const chunks = [
      enc.encode('{"type":"text","text":"hel'),
      enc.encode('lo"}\n{"type":"end","turnId":"tn-1","sessionId":"cs-1","status":"done"}\n'),
    ]
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        chunks.forEach((chunk) => controller.enqueue(chunk))
        controller.close()
      },
    })
    const events: string[] = []
    const end = await consumeNDJSON(stream, { onEvent: (ev) => events.push(ev.text) })
    expect(events).toEqual(['hello'])
    expect(end).toMatchObject({ turnId: 'tn-1', sessionId: 'cs-1', status: 'done' })
  })

  it('yields to the event loop between large event batches', async () => {
    const enc = new TextEncoder()
    const lines = Array.from({ length: 501 }, (_, index) => JSON.stringify({
      type: 'text',
      text: String(index + 1),
      seq: index + 1,
    }))
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(enc.encode(`${lines.join('\n')}\n`))
        controller.close()
      },
    })
    let timerRan = false
    setTimeout(() => { timerRan = true }, 0)
    let yieldedBeforeLastEvent = false
    await consumeNDJSON(stream, {
      onEvent: (event) => {
        if (event.seq === 501) yieldedBeforeLastEvent = timerRan
      },
    })
    expect(yieldedBeforeLastEvent).toBe(true)
  })
})
