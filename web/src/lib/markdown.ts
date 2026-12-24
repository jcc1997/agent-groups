/**
 * Minimal, dependency-free Markdown renderer for skill bodies (contract §7).
 *
 * Safety: the source is HTML-escaped before any formatting is applied, and
 * links are restricted to http(s)/mailto/relative targets — so the rendered HTML
 * is safe to bind with `v-html` for local, boss-authored content.
 *
 * Supported: fenced code blocks, headings (#..######), blockquotes, ordered /
 * unordered lists, horizontal rules, paragraphs, inline code, bold, italic and
 * links. Everything else renders literally.
 */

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
  if (/^(https?:\/\/|mailto:)/i.test(href)) return escapeHtml(href)
  if (href.startsWith('#')) return escapeHtml(href)
  if (/^\/(?!\/)/.test(href)) return escapeHtml(href)
  return null
}

function renderInline(escaped: string): string {
  const codeSpans: string[] = []
  // Protect inline code first so emphasis/link syntax inside it stays literal.
  let text = escaped.replace(/`([^`\n]+)`/g, (_match, code: string) => {
    codeSpans.push(`<code>${code}</code>`)
    return `\u0000${codeSpans.length - 1}\u0000`
  })

  text = text.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (match, label: string, href: string) => {
    const safe = safeHref(href)
    if (!safe) return match
    return `<a href="${safe}" target="_blank" rel="noopener noreferrer">${label}</a>`
  })
  text = text.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
  text = text.replace(/(^|[^\w*])\*([^*\n]+)\*/g, '$1<em>$2</em>')
  text = text.replace(/\u0000(\d+)\u0000/g, (_match, index: string) => codeSpans[Number(index)] ?? '')
  return text
}

function splitLines(source: string): string[] {
  return source.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n')
}

/** Split one GFM table row into trimmed cells; `\|` is a literal pipe. */
function splitTableRow(line: string): string[] {
  let row = line.trim()
  if (row.startsWith('|')) row = row.slice(1)
  if (row.endsWith('|') && !row.endsWith('\\|')) row = row.slice(0, -1)
  // A pipe inside an inline code span belongs to the cell, not the row.
  const codeSpans: string[] = []
  row = row.replace(/`[^`]*`/g, (span) => {
    codeSpans.push(span)
    return `\u0000${codeSpans.length - 1}\u0000`
  })
  const cells: string[] = []
  let cell = ''
  for (let index = 0; index < row.length; index += 1) {
    const char = row[index]
    if (char === '\\' && row[index + 1] === '|') {
      cell += '|'
      index += 1
      continue
    }
    if (char === '|') {
      cells.push(cell.trim())
      cell = ''
      continue
    }
    cell += char
  }
  cells.push(cell.trim())
  return cells.map((item) =>
    item.replace(/\u0000(\d+)\u0000/g, (_match, index: string) => codeSpans[Number(index)] ?? ''),
  )
}

/** Delimiter row: every cell is `---`, `:--`, `--:` or `:-:`. */
function isTableDelimiter(line: string): boolean {
  if (!line.includes('-')) return false
  const cells = splitTableRow(line)
  return cells.length > 0 && cells.every((cell) => /^:?-{1,}:?$/.test(cell))
}

/** Optional GFM column alignment, expressed as a class (no inline styles). */
function tableAlignAttr(cell: string): string {
  const left = cell.startsWith(':')
  const right = cell.endsWith(':')
  if (left && right) return ' class="md-align-center"'
  if (right) return ' class="md-align-right"'
  if (left) return ' class="md-align-left"'
  return ''
}

/**
 * GFM pipe table. The `.md-table` wrapper is the horizontal scroll container,
 * so a wide report table never widens the chat column (see message-width.css).
 */
function renderTable(header: string[], delimiter: string[], rows: string[][]): string {
  const columns = header.length
  const align = delimiter.map(tableAlignAttr)
  const head = header
    .map((cell, index) => `<th${align[index] ?? ''}>${renderInline(escapeHtml(cell))}</th>`)
    .join('')
  const body = rows
    .map((row) => {
      const cells = Array.from({ length: columns }, (_unused, index) => row[index] ?? '')
      return `<tr>${cells
        .map((cell, index) => `<td${align[index] ?? ''}>${renderInline(escapeHtml(cell))}</td>`)
        .join('')}</tr>`
    })
    .join('')
  const tbody = body ? `<tbody>${body}</tbody>` : ''
  return `<div class="md-table"><table><thead><tr>${head}</tr></thead>${tbody}</table></div>`
}

export function renderMarkdown(source: string): string {
  const lines = splitLines(source ?? '')
  const html: string[] = []
  let paragraph: string[] = []
  let listItems: string[] = []
  let listKind: 'ul' | 'ol' | null = null
  let inFence = false
  let fenceLines: string[] = []

  const flushParagraph = (): void => {
    if (!paragraph.length) return
    html.push(`<p>${renderInline(paragraph.map((line) => escapeHtml(line)).join('<br>'))}</p>`)
    paragraph = []
  }
  const flushList = (): void => {
    if (!listKind || !listItems.length) {
      listItems = []
      listKind = null
      return
    }
    html.push(`<${listKind}>${listItems.map((item) => `<li>${renderInline(escapeHtml(item))}</li>`).join('')}</${listKind}>`)
    listItems = []
    listKind = null
  }

  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index] ?? ''
    const fence = line.match(/^\s*```/)
    if (inFence) {
      if (fence) {
        html.push(`<pre><code>${escapeHtml(fenceLines.join('\n'))}</code></pre>`)
        inFence = false
        fenceLines = []
      } else {
        fenceLines.push(line)
      }
      continue
    }
    if (fence) {
      flushParagraph()
      flushList()
      inFence = true
      continue
    }
    if (!line.trim()) {
      flushParagraph()
      flushList()
      continue
    }
    const heading = line.match(/^(#{1,6})\s+(.*)$/)
    if (heading) {
      flushParagraph()
      flushList()
      const level = heading[1].length
      html.push(`<h${level}>${renderInline(escapeHtml(heading[2].trim()))}</h${level}>`)
      continue
    }
    if (/^\s*(-{3,}|\*{3,}|_{3,})\s*$/.test(line)) {
      flushParagraph()
      flushList()
      html.push('<hr />')
      continue
    }
    if (/^\s*>\s?/.test(line)) {
      flushParagraph()
      flushList()
      const quote = line.replace(/^\s*>\s?/, '')
      html.push(`<blockquote>${renderInline(escapeHtml(quote))}</blockquote>`)
      continue
    }
    const unordered = line.match(/^\s*[-*+]\s+(.*)$/)
    const ordered = line.match(/^\s*\d+\.\s+(.*)$/)
    if (unordered || ordered) {
      flushParagraph()
      const kind: 'ul' | 'ol' = unordered ? 'ul' : 'ol'
      if (listKind && listKind !== kind) flushList()
      listKind = kind
      listItems.push((unordered?.[1] ?? ordered?.[1] ?? '').trim())
      continue
    }
    if (line.includes('|') && isTableDelimiter(lines[index + 1] ?? '')) {
      flushParagraph()
      flushList()
      const header = splitTableRow(line)
      const delimiter = splitTableRow(lines[index + 1] ?? '')
      index += 2
      const rows: string[][] = []
      while (index < lines.length) {
        const row = lines[index] ?? ''
        if (!row.trim() || !row.includes('|')) break
        rows.push(splitTableRow(row))
        index += 1
      }
      // Step back so the loop increment lands on the first line after the table.
      index -= 1
      html.push(renderTable(header, delimiter, rows))
      continue
    }
    flushList()
    paragraph.push(line)
  }

  if (inFence) html.push(`<pre><code>${escapeHtml(fenceLines.join('\n'))}</code></pre>`)
  flushParagraph()
  flushList()
  return html.join('\n')
}

/**
 * Inline-only Markdown for compact surfaces such as message card titles.
 *
 * Shares the same escaping-first inline renderer and link whitelist as chat
 * bodies, but never emits block wrappers (no <p>, headings, lists, tables,
 * code fences or blockquotes), so a title stays one compact element.
 */
export function renderInlineMarkdown(source: string | null | undefined): string {
  return renderInline(escapeHtml(source ?? ''))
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
