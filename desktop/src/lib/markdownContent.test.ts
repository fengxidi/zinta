import { describe, expect, it } from 'vitest'
import { extractDataImages, restoreDataImages } from './markdownContent'

describe('large data image extraction', () => {
  it('keeps base64 image payloads out of the Markdown parser and restores them as lazy images', () => {
    const data = 'data:image/png;base64,AAAA%BBBB'
    const extracted = extractDataImages(`before ![截图](<${data}>) after`)
    expect(extracted.content).not.toContain('data:image')
    expect(extracted.images).toHaveLength(1)
    const html = restoreDataImages(`<p>${extracted.content}</p>`, extracted.images)
    expect(html).toContain('<img src="data:image/png;base64,AAAA%BBBB" alt="截图" loading="lazy" decoding="async">')
  })
})
