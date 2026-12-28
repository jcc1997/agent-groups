/**
 * Safe restoration of the composer's contenteditable HTML.
 *
 * Room drafts persist the editor's `innerHTML` in localStorage. That string is
 * untrusted input on reload (storage can be edited by another script, an
 * extension or an older buggy build), so the editor never assigns it to
 * `innerHTML`. Instead this module parses it inertly with DOMParser and rebuilds
 * a small whitelist of nodes from scratch:
 *
 * - text nodes and `<br>`;
 * - plain containers (`div`, `p`, `span`) with sanitized class/data attributes
 *   for the CoS quoted-reference card;
 * - composer token spans rebuilt through `createTokenElement` from their
 *   data attributes (never their markup);
 * - safe anchors (http(s), mailto, `#` anchor or root-relative path).
 *
 * Dangerous elements (`script`, `iframe`, `svg`, `img`, event-handler tags,
 * form controls, ...) are dropped entirely; unknown elements are unwrapped so
 * their sanitized children keep the user's text.
 */
import { createTokenElement } from './composerTokens'

const MAX_DEPTH = 64
const SAFE_CLASS = /^[A-Za-z_][A-Za-z0-9_-]{0,63}$/
const SAFE_TOKEN_TYPE = /^[a-z][a-z0-9_-]{0,31}$/
const SAFE_DATA_ATTR = /^data-(quote-id|node-id|quote-link)$/

const DROPPED_TAGS = new Set([
  'script',
  'style',
  'template',
  'noscript',
  'iframe',
  'frame',
  'frameset',
  'object',
  'embed',
  'applet',
  'svg',
  'math',
  'img',
  'image',
  'picture',
  'video',
  'audio',
  'source',
  'track',
  'canvas',
  'link',
  'meta',
  'base',
  'form',
  'input',
  'textarea',
  'select',
  'option',
  'button',
])

function safeHref(raw: string): string | null {
  const href = raw.trim()
  if (!href) return null
  if (/^(https?:\/\/|mailto:)/i.test(href)) return href
  if (href.startsWith('#')) return href
  if (/^\/(?!\/)/.test(href)) return href
  return null
}

function sanitizeClass(value: string): string {
  return value
    .split(/\s+/)
    .filter((token) => SAFE_CLASS.test(token))
    .join(' ')
}

function sanitizeTokenSpan(source: Element, doc: Document): HTMLElement | null {
  const id = (source.getAttribute('data-token-id') ?? '').trim()
  if (!id) return null
  const rawType = (source.getAttribute('data-token-type') ?? '').trim()
  const type = SAFE_TOKEN_TYPE.test(rawType) ? rawType : 'mention'
  const label = (source.getAttribute('data-token-label') ?? '').trim() || id
  // createTokenElement writes only className/data attributes and textContent.
  const element = createTokenElement({ type, id, label })
  if (element.ownerDocument !== doc) {
    return doc.importNode(element, true) as HTMLElement
  }
  return element
}

function appendChildren(
  source: Node,
  target: Node,
  doc: Document,
  depth: number,
): void {
  for (const child of Array.from(source.childNodes)) {
    const safe = sanitizeNode(child, doc, depth)
    if (safe) target.appendChild(safe)
  }
}

function sanitizeChildren(
  source: Element,
  target: Node,
  doc: Document,
  depth: number,
): void {
  appendChildren(source, target, doc, depth + 1)
}

function sanitizeNode(node: Node, doc: Document, depth: number): Node | null {
  if (depth > MAX_DEPTH) return null
  if (node.nodeType === 3 /* Text */) return doc.createTextNode(node.nodeValue ?? '')
  if (node.nodeType !== 1 /* Element */) return null

  const source = node as Element
  const tag = source.tagName.toLowerCase()
  if (DROPPED_TAGS.has(tag)) return null

  if (tag === 'br') return doc.createElement('br')

  if (tag === 'a') {
    const href = safeHref(source.getAttribute('href') ?? '')
    if (!href) {
      // Unsafe link: keep only its sanitized text, never the anchor/attributes.
      const fragment = doc.createDocumentFragment()
      sanitizeChildren(source, fragment, doc, depth)
      return fragment.childNodes.length ? fragment : null
    }
    const anchor = doc.createElement('a')
    anchor.setAttribute('href', href)
    const quoteLink = source.getAttribute('data-quote-link')
    if (quoteLink === 'true') anchor.setAttribute('data-quote-link', 'true')
    sanitizeChildren(source, anchor, doc, depth)
    return anchor
  }

  if (tag === 'div' || tag === 'p' || tag === 'span') {
    if (tag === 'span' && source.classList.contains('composer-token')) {
      const token = sanitizeTokenSpan(source, doc)
      if (token) return token
    }
    const element = doc.createElement(tag)
    const cls = sanitizeClass(source.getAttribute('class') ?? '')
    if (cls) element.setAttribute('class', cls)
    for (const attr of Array.from(source.attributes)) {
      const name = attr.name.toLowerCase()
      if (SAFE_DATA_ATTR.test(name)) element.setAttribute(name, attr.value)
    }
    sanitizeChildren(source, element, doc, depth)
    return element
  }

  // Unknown/formatting elements are unwrapped: keep sanitized children only.
  const fragment = doc.createDocumentFragment()
  sanitizeChildren(source, fragment, doc, depth)
  return fragment.childNodes.length ? fragment : null
}

/** Parse draft HTML inertly and rebuild it into a safe fragment. */
export function sanitizeComposerHtml(html: string, doc: Document = document): DocumentFragment {
  const fragment = doc.createDocumentFragment()
  if (!html) return fragment
  let parsed: Document
  try {
    parsed = new DOMParser().parseFromString(html, 'text/html')
  } catch {
    return fragment
  }
  appendChildren(parsed.body, fragment, doc, 0)
  return fragment
}
