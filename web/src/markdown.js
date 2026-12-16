// Shared Markdown renderer for assistant output (chat page and shared
// transcript page).
import { marked } from 'marked'
import hljs from 'highlight.js'

marked.setOptions({
  breaks: true,
  gfm: true,
  highlight(code, lang) {
    if (lang && hljs.getLanguage(lang)) {
      try { return hljs.highlight(code, { language: lang }).value } catch { /* ignore */ }
    }
    return hljs.highlightAuto(code).value
  },
})

export function renderMarkdown(text) {
  if (!text) return ''
  return marked.parse(text)
}
