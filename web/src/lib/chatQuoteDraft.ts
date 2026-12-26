import type { ChatQuote } from './chatQuotes'
import type { ReferenceCard, KnowledgeReference } from './referenceCards'

function escapeHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function quoteExcerpt(text: string): string {
  const clean = text.replace(/\s+/g, ' ').trim()
  if (clean.length <= 40) return clean
  return `${clean.slice(0, 39)}…`
}

function formatDocPath(path: string): string {
  const name = path.split('/').filter(Boolean).pop() || path
  return name.replace(/\.(md|markdown)$/i, '').replace(/\.board\.jsonl$/i, '') || name
}

/**
 * The reference card attached alongside a quoted board node. The canonical
 * node link lives in `path` + `nodeId` (project root), while the label keeps
 * the quoted original text visible in the composer's reference area.
 */
export function quoteReferenceCard(quote: ChatQuote): KnowledgeReference {
  const file = formatDocPath(quote.path)
  const excerpt = quoteExcerpt(quote.text)
  const label = excerpt ? (file ? `${file} · ${excerpt}` : excerpt) : file || quote.nodeId
  return {
    kind: 'knowledge',
    root: 'project',
    projectId: quote.projectId,
    path: quote.path,
    nodeId: quote.nodeId,
    label,
  }
}

/** One plain-text + canonical-link block stored inside the composer draft. */
export function quoteHtmlBlock(quote: ChatQuote): string {
  const url = escapeHtml(quote.url)
  return (
    `<div class="cos-chat-quote-block" data-quote-id="${escapeHtml(quote.id)}"` +
    ` data-node-id="${escapeHtml(quote.nodeId)}">` +
    `<span class="cos-chat-quote-text">${escapeHtml(quote.text)}</span><br>` +
    `<a href="${url}" data-quote-link="true">${url}</a></div>`
  )
}

/** Append one quote at the end of the existing draft HTML (FIFO order). */
export function appendQuoteHtml(html: string, quote: ChatQuote): string {
  const block = quoteHtmlBlock(quote)
  const current = (html ?? '').trim()
  return current ? `${current}<br>${block}` : block
}

/** First non-empty knowledge reference among quotes (used only if none exists). */
export function firstQuoteReference(quotes: ChatQuote[]): ReferenceCard | null {
  return quotes.length ? quoteReferenceCard(quotes[0]!) : null
}
