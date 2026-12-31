import { marked } from 'marked'
import DOMPurify from 'dompurify'

marked.setOptions({ gfm: true, breaks: true })

// renderMarkdown converts markdown to sanitized HTML. Sanitizing is
// essential: document originals and LLM output are untrusted input and
// must not inject scripts via v-html.
export function renderMarkdown(text: string): string {
  const html = marked.parse(text, { async: false }) as string
  return DOMPurify.sanitize(html)
}