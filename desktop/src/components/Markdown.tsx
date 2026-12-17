import { useEffect, useMemo, useRef } from 'react'
import DOMPurify from 'dompurify'
import { marked } from 'marked'
import hljs from 'highlight.js/lib/common'

marked.setOptions({ gfm: true, breaks: true })

export function Markdown({ content }: { content: string }) {
  const ref = useRef<HTMLDivElement>(null)
  const html = useMemo(() => {
    const rendered = marked.parse(content || '') as string
    return DOMPurify.sanitize(rendered, {
      USE_PROFILES: { html: true },
      ADD_ATTR: ['target'],
    })
  }, [content])

  useEffect(() => {
    ref.current?.querySelectorAll<HTMLElement>('pre code').forEach((block) => {
      try {
        hljs.highlightElement(block)
      } catch {
        // Highlighting is optional; keep the original escaped code block.
      }
    })
  }, [html])

  return <div ref={ref} className="markdown" dangerouslySetInnerHTML={{ __html: html }} />
}
