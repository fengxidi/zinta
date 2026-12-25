import { memo, useEffect, useMemo, useRef, useState } from 'react'
import DOMPurify, { type UponSanitizeAttributeHook } from 'dompurify'
import { marked } from 'marked'
import hljs from 'highlight.js/lib/common'
import { extractDataImages, restoreDataImages } from '../lib/markdownContent'
import { resolveImageSource } from '../lib/markdownImages'
import { localFileUrl } from '../lib/tauri'

marked.setOptions({ gfm: true, breaks: true })

const ALLOWED_URI_REGEXP = /^(?:(?:https?|ftp|file|asset|data|blob):|[^a-z]|[a-z+.\-]+(?:[^a-z+.\-:]|$))/i
const STREAM_RENDER_INTERVAL_MS = 100

function useThrottledContent(content: string, streaming: boolean): string {
  const [rendered, setRendered] = useState(content)
  const latest = useRef(content)
  const lastFlush = useRef(0)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  latest.current = content

  useEffect(() => {
    if (!streaming) {
      if (timer.current) {
        clearTimeout(timer.current)
        timer.current = null
      }
      lastFlush.current = Date.now()
      setRendered((current) => current === content ? current : content)
      return
    }
    const flush = () => {
      timer.current = null
      lastFlush.current = Date.now()
      setRendered(latest.current)
    }
    const elapsed = Date.now() - lastFlush.current
    if (elapsed >= STREAM_RENDER_INTERVAL_MS) {
      flush()
      return
    }
    if (!timer.current) {
      timer.current = setTimeout(flush, STREAM_RENDER_INTERVAL_MS - elapsed)
    }
  }, [content, streaming])

  useEffect(() => () => {
    if (timer.current) clearTimeout(timer.current)
  }, [])

  return streaming ? rendered : content
}

export const Markdown = memo(function Markdown({
  content,
  baseDir = '',
  streaming = false,
}: {
  content: string
  baseDir?: string
  streaming?: boolean
}) {
  const ref = useRef<HTMLDivElement>(null)
  const renderedContent = useThrottledContent(content || '', streaming)
  const html = useMemo(() => {
    const extracted = extractDataImages(renderedContent)
    const rendered = marked.parse(extracted.content) as string
    // Resolve local paths before DOMPurify returns HTML to React. Waiting for
    // an effect would let the WebView request raw paths from the Vite server,
    // where non-ASCII paths or literal "%" characters trigger decodeURI errors.
    const rewriteImageSrc: UponSanitizeAttributeHook = (node, event) => {
      if (node.tagName === 'IMG' && event.attrName === 'src') {
        event.attrValue = resolveImageSource(event.attrValue, baseDir, localFileUrl)
      }
    }
    DOMPurify.addHook('uponSanitizeAttribute', rewriteImageSrc)
    try {
      const sanitized = DOMPurify.sanitize(rendered, {
        USE_PROFILES: { html: true },
        ADD_ATTR: ['target'],
        ALLOWED_URI_REGEXP,
      })
      return restoreDataImages(sanitized, extracted.images)
    } finally {
      DOMPurify.removeHook('uponSanitizeAttribute', rewriteImageSrc)
    }
  }, [renderedContent, baseDir])

  useEffect(() => {
    const root = ref.current
    if (!root) return
    root.querySelectorAll<HTMLImageElement>('img').forEach((image) => {
      const source = image.getAttribute('src') || ''
      const resolved = resolveImageSource(source, baseDir, localFileUrl)
      if (resolved !== source) image.setAttribute('src', resolved)
      image.loading = 'lazy'
      image.decoding = 'async'
    })
    if (streaming) return
    root.querySelectorAll<HTMLElement>('pre code').forEach((block) => {
      try {
        hljs.highlightElement(block)
      } catch {
        // Highlighting is optional; keep the original escaped code block.
      }
    })
  }, [html, baseDir, streaming])

  return <div ref={ref} className="markdown" dangerouslySetInnerHTML={{ __html: html }} />
})
