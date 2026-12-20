export interface ExtractedDataImage {
  token: string
  src: string
  alt: string
}

const DATA_IMAGE = /!\[([^\]]*)\]\((?:<)?(data:image\/[a-z0-9.+-]+;[^)\s>]+)(?:>)?\)/gi
const SAFE_DATA_IMAGE = /^data:image\/[a-z0-9.+-]+;/i

export function escapeHtmlAttribute(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
}

/** Keep large base64 images away from the Markdown parser and sanitizer. */
export function extractDataImages(content: string): { content: string; images: ExtractedDataImage[] } {
  const images: ExtractedDataImage[] = []
  const nonce = Math.random().toString(36).slice(2)
  const next = content.replace(DATA_IMAGE, (match, alt: string, src: string) => {
    if (!SAFE_DATA_IMAGE.test(src)) return match
    const token = `ARINLINEIMAGE${nonce}${images.length}END`
    images.push({ token, src, alt: alt || 'image' })
    return token
  })
  return { content: next, images }
}

export function restoreDataImages(html: string, images: ExtractedDataImage[]): string {
  let result = html
  for (const image of images) {
    const tag = `<img src="${escapeHtmlAttribute(image.src)}" alt="${escapeHtmlAttribute(image.alt)}" loading="lazy" decoding="async">`
    result = result.split(image.token).join(tag)
  }
  return result
}
