/**
 * Shared Markdown renderer for chat message bodies, knowledge files and skill
 * previews.
 *
 * Built on markdown-it with raw HTML disabled: HTML in the source is escaped
 * as text, never parsed as elements. Link targets keep the existing whitelist
 * (http(s), mailto, `#` anchors and root-relative `/...`; protocol-relative
 * `//host`, `javascript:`, `data:` and the like are dropped), and every anchor
 * opens in a new tab with `rel="noopener noreferrer"`.
 *
 * Presentation additions on top of the default preset:
 * - GFM task lists (`- [x]` / `- [ ]`) render as read-only checkboxes;
 * - `~~x~~` renders as `<del>` rather than `<s>`;
 * - pipe tables are wrapped in `.md-table` (horizontal scroll container) and
 *   column alignment becomes `.md-align-{left,center,right}` classes;
 * - fenced code blocks carry a normalized `data-lang` (and matching
 *   `language-*` class) when the info string names a language; fences without
 *   one stay plain `<pre><code>`;
 * - fenced `mermaid` blocks carry stable `.md-mermaid` / `data-lang="mermaid"`
 *   markers so `enhanceMarkdown` can render them (plain code without JS).
 *
 * `enhanceMarkdown` (web/src/lib/enhanceMarkdown.ts) adds the copy button and
 * language label, and renders mermaid diagrams after the HTML is mounted.
 */
import MarkdownIt from 'markdown-it'
import type { MarkdownIt as MarkdownItInstance, RendererRule, StateCore, Token } from 'markdown-it'
import { isPoolImageUrl } from './chatImages'
import type { IssueRefTarget } from './issueRefs'
import { splitMentionText, type MentionTarget } from './mentionChips'

export interface MarkdownEnv {
  /** Resolved agent mention targets (longest name first is not required). */
  mentions?: readonly MentionTarget[]
  /**
   * Resolved project issues keyed by `#number`. Only when this map is supplied
   * (i.e. the surface has an explicit project context) are `#11` references
   * turned into links; unresolved numbers stay plain text.
   */
  issueRefs?: ReadonlyMap<number, IssueRefTarget> | null
  /**
   * Document surfaces opt in to image handling: Hub image-pool references are
   * deferred to an authenticated fetch (`MarkdownView`), external images stay
   * untouched, and local filesystem paths render as plain text.
   */
  poolImages?: boolean
  [key: string]: unknown
}

export function escapeHtml(source: string): string {
  return source
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function safeHref(raw: string): string | null {
  const href = raw.trim()
  if (!href) return null
  // Absolute web/mail links, same-page anchors and root-relative paths only.
  // Protocol-relative `//host` is rejected: it would silently leave the hub.
  if (/^(https?:\/\/|mailto:)/i.test(href)) return href
  if (href.startsWith('#')) return href
  if (/^\/(?!\/)/.test(href)) return href
  return null
}

/**
 * Local filesystem paths must never be rendered as images or requested.
 * `file:` and Windows drives are also rejected by `safeHref`; this additionally
 * catches root-relative paths that look like a machine path (`/Users/...`).
 */
export function isLocalImagePath(raw: string): boolean {
  const url = (raw ?? '').trim()
  if (!url) return false
  if (/^file:/i.test(url)) return true
  if (/^[a-z]:[\\/]/i.test(url)) return true
  if (/^\\\\/.test(url)) return true
  return /^\/(?:Users|home|var|tmp|private|mnt|opt|etc|root|srv|usr|Volumes|System|Library|Applications)(?:\/|$)/i.test(
    url,
  )
}

/** GFM task list markers `- [x] text` / `- [ ] text` become read-only checkboxes. */
function taskListRule(state: StateCore): void {
  const tokens = state.tokens
  for (let index = 2; index < tokens.length; index += 1) {
    const inline = tokens[index]
    if (inline.type !== 'inline') continue
    // Only the first paragraph of a list item can carry the task marker.
    if (tokens[index - 1]?.type !== 'paragraph_open' || tokens[index - 2]?.type !== 'list_item_open') continue
    const match = /^\[([ xX])\](?:\s+|$)/.exec(inline.content)
    if (!match) continue
    const prefixLength = match[0].length
    const children = inline.children ?? []
    const first = children[0]
    if (first && first.type === 'text') {
      first.content = first.content.slice(prefixLength)
      if (!first.content) children.splice(0, 1)
    }
    inline.content = inline.content.slice(prefixLength)
    inline.children = children
    const checkbox = new state.Token('task_checkbox', '', 0)
    checkbox.meta = { checked: match[1]?.toLowerCase() === 'x' }
    tokens.splice(index, 0, checkbox)
    index += 1
  }
}

function alignCellRule(): RendererRule {
  return (tokens, idx, options, _env, self) => {
    const token: Token = tokens[idx]
    const style = token.attrGet('style')
    if (typeof style === 'string') {
      const align = /text-align:\s*(left|center|right)/.exec(style)?.[1]
      if (align) {
        token.attrs = (token.attrs ?? []).filter(([name]) => name !== 'style')
        token.attrJoin('class', `md-align-${align}`)
      }
    }
    return self.renderToken(tokens, idx, options)
  }
}

/** Delimiter row of a GFM pipe table (`| --- | :---: | ---: |`). */
function isTableDelimiterLine(line: string): boolean {
  const trimmed = line.trim()
  if (!trimmed.includes('|')) return false
  const first = trimmed[0]
  if (first !== '|' && first !== '-' && first !== ':') return false
  const second = trimmed[1]
  if (second === undefined) return false
  if (first === '-' && /\s/.test(second)) return false
  for (const char of trimmed) {
    if (char !== '|' && char !== '-' && char !== ':' && !/\s/.test(char)) return false
  }
  const cells = trimmed
    .replace(/^\|/, '')
    .replace(/\|$/, '')
    .split('|')
  return cells.length > 0 && cells.every((cell) => /^:?-+:?$/.test(cell.trim()))
}

/** Escape `|` inside inline code spans so a table cell is not split on it. */
function escapeCodeSpanPipes(line: string): string {
  let out = ''
  let index = 0
  while (index < line.length) {
    if (line[index] !== '`') {
      out += line[index]
      index += 1
      continue
    }
    let ticks = 1
    while (line[index + ticks] === '`') ticks += 1
    let cursor = index + ticks
    let close = -1
    while (cursor < line.length) {
      if (line[cursor] === '`') {
        let run = 1
        while (line[cursor + run] === '`') run += 1
        if (run === ticks) {
          close = cursor
          break
        }
        cursor += run
      } else {
        cursor += 1
      }
    }
    if (close === -1) {
      out += line.slice(index)
      break
    }
    const body = line.slice(index + ticks, close)
    out += line.slice(index, index + ticks) + body.replace(/\|/g, '\\|') + line.slice(close, close + ticks)
    index = close + ticks
  }
  return out
}

/**
 * markdown-it's table block splits rows before parsing inline spans, so a `|`
 * inside `` `code` `` would be treated as a column separator. Escape those
 * pipes only on table lines (outside tables `\|` would show a backslash).
 */
function protectTableCodePipes(state: StateCore): void {
  const lines = state.src.split('\n')
  let changed = false
  let index = 0
  while (index < lines.length) {
    const header = lines[index] ?? ''
    const delimiter = lines[index + 1] ?? ''
    if (header.includes('|') && isTableDelimiterLine(delimiter)) {
      const escapedHeader = escapeCodeSpanPipes(header)
      if (escapedHeader !== header) {
        lines[index] = escapedHeader
        changed = true
      }
      index += 2
      while (index < lines.length) {
        const row = lines[index] ?? ''
        if (!row.trim() || !row.includes('|')) break
        const escapedRow = escapeCodeSpanPipes(row)
        if (escapedRow !== row) {
          lines[index] = escapedRow
          changed = true
        }
        index += 1
      }
      continue
    }
    index += 1
  }
  if (changed) state.src = lines.join('\n')
}

/** Replace `@name` inside plain inline text tokens with clickable agent chips. */
function mentionChipsRule(state: StateCore): void {
  const env = (state.env ?? {}) as MarkdownEnv
  const targets = env.mentions ?? []
  if (!targets.length) return
  for (const block of state.tokens) {
    if (block.type !== 'inline' || !block.children?.length) continue
    const children: Token[] = []
    let linkDepth = 0
    let changed = false
    for (const child of block.children) {
      if (child.type === 'link_open') {
        linkDepth += 1
        children.push(child)
        continue
      }
      if (child.type === 'link_close') {
        linkDepth = Math.max(0, linkDepth - 1)
        children.push(child)
        continue
      }
      if (child.type !== 'text' || linkDepth > 0 || !child.content) {
        children.push(child)
        continue
      }
      const pieces = splitMentionText(child.content, targets)
      if (pieces.length === 1 && typeof pieces[0] === 'string') {
        children.push(child)
        continue
      }
      changed = true
      for (const piece of pieces) {
        if (typeof piece === 'string') {
          if (!piece) continue
          const token = new state.Token('text', '', 0)
          token.content = piece
          children.push(token)
          continue
        }
        const token = new state.Token('mention_chip', '', 0)
        token.content = piece.label
        token.meta = { agentId: piece.agentId, navigable: piece.navigable !== false }
        children.push(token)
      }
    }
    if (changed) block.children = children
  }
}

/** `#11` reference: digit run 1..9 digits, not glued to ASCII words/URLs. */
const ISSUE_REF_SOURCE = '(^|[^A-Za-z0-9_#/&])#([1-9]\\d{0,8})(?![A-Za-z0-9_#])'

type IssueRefPiece = string | { label: string; ref: IssueRefTarget }

/** Split plain inline text into text and resolved `#N` issue references. */
function splitIssueRefText(
  text: string,
  refs: ReadonlyMap<number, IssueRefTarget>,
): IssueRefPiece[] {
  if (!text || !text.includes('#') || !refs.size) return [text]
  const pattern = new RegExp(ISSUE_REF_SOURCE, 'g')
  const pieces: IssueRefPiece[] = []
  let cursor = 0
  let match: RegExpExecArray | null
  while ((match = pattern.exec(text))) {
    const prefix = match[1] ?? ''
    const digits = match[2] ?? ''
    const ref = refs.get(Number(digits))
    if (!ref) continue
    const start = match.index + prefix.length
    if (start > cursor) pieces.push(text.slice(cursor, start))
    pieces.push({ label: `#${digits}`, ref })
    cursor = start + 1 + digits.length
  }
  if (!pieces.length) return [text]
  if (cursor < text.length) pieces.push(text.slice(cursor))
  return pieces
}

/**
 * Replace resolved `#<number>` references inside plain inline text tokens with
 * issue link tokens. Code spans/blocks (`code_inline`/`fence`), existing links
 * (`link_open` depth) and images are untouched.
 */
function issueRefsRule(state: StateCore): void {
  const env = (state.env ?? {}) as MarkdownEnv
  const refs = env.issueRefs
  if (!refs || !refs.size) return
  for (const block of state.tokens) {
    if (block.type !== 'inline' || !block.children?.length) continue
    const children: Token[] = []
    let linkDepth = 0
    let changed = false
    for (const child of block.children) {
      if (child.type === 'link_open') {
        linkDepth += 1
        children.push(child)
        continue
      }
      if (child.type === 'link_close') {
        linkDepth = Math.max(0, linkDepth - 1)
        children.push(child)
        continue
      }
      if (child.type !== 'text' || linkDepth > 0 || !child.content) {
        children.push(child)
        continue
      }
      const pieces = splitIssueRefText(child.content, refs)
      if (pieces.length === 1 && typeof pieces[0] === 'string') {
        children.push(child)
        continue
      }
      changed = true
      for (const piece of pieces) {
        if (typeof piece === 'string') {
          if (!piece) continue
          const token = new state.Token('text', '', 0)
          token.content = piece
          children.push(token)
          continue
        }
        const token = new state.Token('issue_ref', '', 0)
        token.content = piece.label
        token.meta = { ref: piece.ref }
        children.push(token)
      }
    }
    if (changed) block.children = children
  }
}

/**
 * Common fence language aliases mapped to the canonical highlight.js-style
 * name used for `data-lang` / `language-*` and the toolbar label.
 */
const FENCE_LANGUAGE_ALIASES: Readonly<Record<string, string>> = {
  js: 'javascript',
  jsx: 'javascript',
  mjs: 'javascript',
  cjs: 'javascript',
  ts: 'typescript',
  tsx: 'typescript',
  mts: 'typescript',
  cts: 'typescript',
  py: 'python',
  python3: 'python',
  sh: 'bash',
  shell: 'bash',
  zsh: 'bash',
  yml: 'yaml',
  md: 'markdown',
  rb: 'ruby',
  rs: 'rust',
  cs: 'csharp',
  'c++': 'cpp',
  cc: 'cpp',
  htm: 'html',
  txt: 'text',
  plain: 'text',
  plaintext: 'text',
  golang: 'go',
  kt: 'kotlin',
  gql: 'graphql',
}

const MAX_FENCE_LANGUAGE_LENGTH = 32

/**
 * Normalize the first word of a fence info string. Returns '' for a missing,
 * overlong or unsafe token so it is never emitted into a class or label.
 */
function normalizeFenceLanguage(info: string): string {
  const raw = (info.trim().split(/\s+/)[0] ?? '').toLowerCase()
  if (!raw || raw.length > MAX_FENCE_LANGUAGE_LENGTH) return ''
  if (!/^[a-z0-9][a-z0-9+#._-]*$/.test(raw)) return ''
  return FENCE_LANGUAGE_ALIASES[raw] ?? raw
}

function createMarkdown(breaks: boolean): MarkdownItInstance {
  const md = new MarkdownIt({
    html: false,
    xhtmlOut: false,
    breaks,
    linkify: true,
    typographer: false,
    langPrefix: 'language-',
  })

  // Keep the escaping-first renderer's link whitelist (also applies to
  // linkified bare URLs and markdown images).
  md.validateLink = (url: string): boolean => safeHref(url) !== null

  md.core.ruler.before('block', 'table_code_pipes', protectTableCodePipes)
  md.core.ruler.after('inline', 'task_list', taskListRule)
  md.core.ruler.after('inline', 'mention_chips', mentionChipsRule)
  md.core.ruler.after('inline', 'issue_refs', issueRefsRule)

  const defaultLinkOpen = md.renderer.rules.link_open
  md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
    const token = tokens[idx]
    token.attrSet('target', '_blank')
    token.attrSet('rel', 'noopener noreferrer')
    return defaultLinkOpen ? defaultLinkOpen(tokens, idx, options, env, self) : self.renderToken(tokens, idx, options)
  }

  md.renderer.rules.image = (tokens, idx, options, env, self) => {
    const token = tokens[idx]
    const srcAttr = token.attrGet('src')
    const src = typeof srcAttr === 'string' ? srcAttr : ''
    const alt = self.renderInlineAsText(token.children ?? [], options, env)
    const markdownEnv = (env ?? {}) as MarkdownEnv
    if (markdownEnv.poolImages !== true) {
      // Chat markdown keeps the default image rendering untouched.
      token.attrSet('alt', alt)
      return self.renderToken(tokens, idx, options)
    }
    if (!src || isLocalImagePath(src)) {
      // Keep the alt text visible as plain text; never emit an <img> for a
      // local path, so the browser makes no request.
      const literal = `![${alt}](${src})`
      return `<span class="md-image-blocked" data-testid="md-image-blocked">${escapeHtml(literal)}</span>`
    }
    token.attrSet('alt', alt)
    token.attrSet('decoding', 'async')
    if (isPoolImageUrl(src)) {
      // The bytes need the Hub bearer token, so MarkdownView fetches them and
      // sets the object URL; no src attribute means no unauthenticated request.
      token.attrSet('class', 'md-image md-image-pool')
      token.attrSet('data-md-pool-src', src)
      token.attrSet('data-md-image-state', 'loading')
      token.attrs = (token.attrs ?? []).filter(([name]) => name !== 'src')
      return self.renderToken(tokens, idx, options)
    }
    token.attrSet('class', 'md-image')
    token.attrSet('loading', 'lazy')
    return self.renderToken(tokens, idx, options)
  }

  md.renderer.rules.s_open = () => '<del>'
  md.renderer.rules.s_close = () => '</del>'

  md.renderer.rules.table_open = (tokens, idx, options, _env, self) =>
    `<div class="md-table">${self.renderToken(tokens, idx, options)}`
  md.renderer.rules.table_close = (tokens, idx, options, _env, self) =>
    `${self.renderToken(tokens, idx, options)}</div>`
  md.renderer.rules.th_open = alignCellRule()
  md.renderer.rules.td_open = alignCellRule()

  md.renderer.rules.fence = (tokens, idx) => {
    const token = tokens[idx]
    const info = token.info ? md.utils.unescapeAll(token.info).trim() : ''
    const lang = normalizeFenceLanguage(info)
    if (lang === 'mermaid') {
      // Stays plain code until enhanceMarkdown mounts and renders the diagram.
      return `<pre class="md-code md-mermaid" data-lang="mermaid"><code class="language-mermaid">${escapeHtml(token.content)}</code></pre>\n`
    }
    if (!lang) {
      return `<pre><code>${escapeHtml(token.content)}</code></pre>\n`
    }
    const safeLang = escapeHtml(lang)
    return `<pre data-lang="${safeLang}"><code class="language-${safeLang}">${escapeHtml(token.content)}</code></pre>\n`
  }

  md.renderer.rules.task_checkbox = (tokens, idx) => {
    const checked = tokens[idx]?.meta?.checked === true
    return `<input class="md-task-checkbox" type="checkbox" disabled${checked ? ' checked' : ''} aria-label="${checked ? '已完成' : '未完成'}"> `
  }

  md.renderer.rules.mention_chip = (tokens, idx) => {
    const token = tokens[idx]
    const agentId = typeof token.meta?.agentId === 'string' ? token.meta.agentId : ''
    const navigable = token.meta?.navigable !== false
    const state = navigable ? 'true' : 'false'
    const extra = navigable ? '' : ' aria-disabled="true"'
    const label = token.content ?? ''
    return `<button type="button" class="mention-chip" data-testid="mention-chip" data-agent-id="${escapeHtml(agentId)}" data-navigable="${state}"${extra}>${escapeHtml(label)}</button>`
  }

  md.renderer.rules.issue_ref = (tokens, idx) => {
    const token = tokens[idx]
    const ref = token.meta?.ref as IssueRefTarget | undefined
    const label = token.content ?? (ref ? `#${ref.number}` : '')
    if (!ref) return escapeHtml(label)
    const tooltip = escapeHtml(ref.tooltip || ref.title)
    const aria = escapeHtml(`${label}${ref.tooltip ? ` ${ref.tooltip}` : ''}`)
    return `<a class="issue-ref" data-testid="issue-ref" data-issue-ref="${ref.number}" data-project-id="${escapeHtml(ref.projectId)}" data-issue-id="${escapeHtml(ref.issueId)}" data-issue-status="${escapeHtml(ref.status)}" href="${escapeHtml(ref.href)}" title="${tooltip}" aria-label="${aria}">${escapeHtml(label)}</a>`
  }

  return md
}

const blockMarkdown = createMarkdown(true)
const inlineMarkdown = createMarkdown(false)

/** Render Markdown to safe HTML for `v-html` (paragraphs keep single line breaks). */
export function renderMarkdown(source: string, env?: MarkdownEnv): string {
  return blockMarkdown.render(source ?? '', (env ?? {}) as Parameters<typeof blockMarkdown.render>[1])
}

/**
 * Inline-only Markdown for compact surfaces such as message card titles.
 *
 * Shares the same escaping, link whitelist and inline rules as chat bodies,
 * but never emits block wrappers (no `<p>`, headings, lists, tables, code
 * fences or blockquotes), so a title stays one compact element.
 */
export function renderInlineMarkdown(source: string | null | undefined): string {
  return inlineMarkdown.renderInline(source ?? '')
}

/** One-line plain-text excerpt for list rows. */
export function markdownExcerpt(source: string, max = 90): string {
  const flat = (source ?? '')
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/[#>*_`[\]]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
  return flat.length > max ? `${flat.slice(0, max)}…` : flat
}
