import { describe, expect, it } from 'vitest'
import { resolveImageSource } from './markdownImages'

const toAsset = (path: string) => `asset://localhost/${encodeURIComponent(path)}`

describe('resolveImageSource', () => {
  it('keeps remote and inline image sources unchanged', () => {
    expect(resolveImageSource('https://example.com/a.png', '', toAsset)).toBe('https://example.com/a.png')
    expect(resolveImageSource('data:image/png;base64,abc', '', toAsset)).toBe('data:image/png;base64,abc')
    expect(resolveImageSource('asset://localhost/a.png', '', toAsset)).toBe('asset://localhost/a.png')
  })

  it('converts absolute, file URL and relative local paths', () => {
    expect(resolveImageSource('/tmp/a.png', '', toAsset)).toBe(toAsset('/tmp/a.png'))
    expect(resolveImageSource('file:///home/alice/a.png', '', toAsset)).toBe(toAsset('/home/alice/a.png'))
    expect(resolveImageSource('images/a.png', '/work/repo', toAsset)).toBe(toAsset('/work/repo/images/a.png'))
    expect(resolveImageSource('C:\\work\\a.png', '', toAsset)).toBe(toAsset('C:\\work\\a.png'))
    expect(resolveImageSource('/tmp/截图%1.png', '', toAsset)).toBe(toAsset('/tmp/截图%1.png'))
  })
})
