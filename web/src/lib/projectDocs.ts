import type { BoardBadLine, BoardNode, BoardReadResult } from '../api/types'
import { knowledgeFileName } from './projectView'

/** Document-page pure helpers: path kinds, board entry merge, TOC, copy. */

export type ProjectDocKind = 'board' | 'markdown' | 'other'

/** Display name for a document: boards drop the `.board.jsonl` suffix (e.g. `prd`), other files keep their name. */
export function projectDocDisplayName(path: string): string {
  const base = knowledgeFileName(path) || path || ''
  if (/\.board\.jsonl$/i.test((path ?? '').trim())) {
    const stripped = base.replace(/\.board\.jsonl$/i, '')
    return stripped || base
  }
  return base
}

export function isBoardDocPath(path: string): boolean {
  return /\.board\.jsonl$/i.test((path ?? '').trim())
}

export function isMarkdownDocPath(path: string): boolean {
  return /\.(md|markdown)$/i.test((path ?? '').trim())
}

export function projectDocKind(path: string): ProjectDocKind {
  if (isBoardDocPath(path)) return 'board'
  if (isMarkdownDocPath(path)) return 'markdown'
  return 'other'
}

export type BoardEntry =
  | { kind: 'node'; key: string; node: BoardNode }
  | { kind: 'bad'; key: string; bad: BoardBadLine }

/**
 * Merge `nodes` and `badLines` into source order using `badLines[].index`
 * (0-based combined position). Out-of-range / duplicate indexes fall back to
 * a line-derived slot or append, so malformed API data never drops nodes.
 */
export function boardEntries(board: Pick<BoardReadResult, 'nodes' | 'badLines'> | null | undefined): BoardEntry[] {
  const nodes = board?.nodes ?? []
  const badLines = board?.badLines ?? []
  const baseTotal = nodes.length + badLines.length
  if (!baseTotal) return []

  type Slot = BoardEntry | null
  const slots: Slot[] = Array.from({ length: baseTotal }, () => null)
  const overflow: BoardEntry[] = []
  const used = new Set<number>()

  const placeBad = (bad: BoardBadLine, key: string): void => {
    const entry: BoardEntry = { kind: 'bad', key, bad }
    const declared = Number.isFinite(bad.index) ? Math.trunc(bad.index) : -1
    let slot = declared
    if (slot < 0 || slot >= baseTotal || used.has(slot)) {
      const lineSlot = Number.isFinite(bad.line) && bad.line > 0 ? Math.trunc(bad.line) - 1 : -1
      slot = lineSlot >= 0 && lineSlot < baseTotal && !used.has(lineSlot) ? lineSlot : -1
    }
    if (slot >= 0 && slot < baseTotal) {
      used.add(slot)
      slots[slot] = entry
    } else {
      overflow.push(entry)
    }
  }

  badLines.forEach((bad, i) => placeBad(bad, `bad:${bad.line}:${bad.index}:${i}`))
  let nodeCursor = 0
  for (let i = 0; i < baseTotal; i += 1) {
    if (slots[i]) continue
    const node = nodes[nodeCursor]
    if (!node) continue
    slots[i] = { kind: 'node', key: `node:${node.id}`, node }
    nodeCursor += 1
  }
  while (nodeCursor < nodes.length) {
    const node = nodes[nodeCursor]
    nodeCursor += 1
    if (node) slots.push({ kind: 'node', key: `node:${node.id}`, node })
  }
  return [...slots.filter((entry): entry is BoardEntry => Boolean(entry)), ...overflow]
}

export interface BoardTocItem {
  key: string
  nodeId: string
  label: string
  level: number
  kind: 'heading' | 'summary'
}

export function boardExcerpt(text: string, max = 32): string {
  const line = (text ?? '')
    .split(/\r?\n/)
    .map((item) => item.trim())
    .find((item) => Boolean(item) && !/^```/.test(item))
  const cleaned = (line ?? '')
    .replace(/^#{1,6}\s+/, '')
    .replace(/^[-*+]\s+/, '')
    .replace(/^\d+[.)]\s+/, '')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/[`*_~]/g, '')
    .trim()
  if (!cleaned) return ''
  return cleaned.length > max ? `${cleaned.slice(0, max - 1)}…` : cleaned
}

/** Extract markdown headings (ignoring fenced code blocks). */
export function markdownHeadings(text: string): Array<{ label: string; level: number }> {
  const out: Array<{ label: string; level: number }> = []
  let fence: string | null = null
  for (const rawLine of (text ?? '').split(/\r?\n/)) {
    const trimmed = rawLine.trim()
    const fenceMatch = /^(```+|~~~+)/.exec(trimmed)
    if (fenceMatch) {
      if (!fence) fence = fenceMatch[1]![0]!
      else if (fenceMatch[1]![0] === fence) fence = null
      continue
    }
    if (fence) continue
    const match = /^(#{1,6})\s+(.+?)\s*#*\s*$/.exec(rawLine)
    if (!match) continue
    const label = match[2]!.replace(/[*_`~]/g, '').trim()
    if (label) out.push({ label, level: match[1]!.length })
  }
  return out
}

function imageSummary(url: string): string {
  if (/^data:image\//i.test(url.trim())) return '图片'
  const clean = url.split(/[?#]/)[0] ?? url
  const name = clean.split('/').filter(Boolean).pop() || url
  return `图片：${name}`
}

/** Auto TOC: markdown headings first, readable summaries otherwise. */
export function boardTocItems(board: Pick<BoardReadResult, 'nodes' | 'badLines'> | null | undefined): BoardTocItem[] {
  const items: BoardTocItem[] = []
  for (const entry of boardEntries(board)) {
    if (entry.kind !== 'node') continue
    const node = entry.node
    if (node.type === 'markdown') {
      const headings = markdownHeadings(node.text ?? '')
      if (headings.length) {
        headings.forEach((heading, index) => {
          items.push({
            key: `${node.id}:h:${index}`,
            nodeId: node.id,
            label: heading.label,
            level: heading.level,
            kind: 'heading',
          })
        })
        continue
      }
    }
    let label = ''
    if (node.type === 'markdown') label = boardExcerpt(node.text ?? '') || 'Markdown'
    else if (node.type === 'mermaid') label = `流程图${boardExcerpt(node.text ?? '', 20) ? `：${boardExcerpt(node.text ?? '', 20)}` : ''}`
    else if (node.type === 'image') label = imageSummary(node.url ?? '')
    else if (node.type === 'link') label = (node.url ?? '').trim() || '链接'
    else label = boardExcerpt(node.text ?? '', 32) || node.url || node.type || node.id
    items.push({
      key: `${node.id}:summary`,
      nodeId: node.id,
      label: label.length > 40 ? `${label.slice(0, 39)}…` : label,
      level: 1,
      kind: 'summary',
    })
  }
  return items
}

/** Convert board nodes to portable Markdown (bad lines ignored). */
export function boardToMarkdown(board: Pick<BoardReadResult, 'nodes' | 'badLines'> | null | undefined): string {
  const blocks: string[] = []
  for (const entry of boardEntries(board)) {
    if (entry.kind !== 'node') continue
    const node = entry.node
    const text = (node.text ?? '').replace(/\n+$/, '')
    const url = (node.url ?? '').trim()
    if (node.type === 'markdown') {
      if (text) blocks.push(text)
    } else if (node.type === 'mermaid') {
      if (text) blocks.push(`\`\`\`mermaid\n${text}\n\`\`\``)
    } else if (node.type === 'image') {
      if (url) blocks.push(`![](${url})`)
    } else if (node.type === 'link') {
      if (url) blocks.push(`[${url}](${url})`)
    } else if (node.type) {
      if (text) blocks.push(text)
      else if (url) blocks.push(url)
    }
  }
  return blocks.join('\n\n')
}

/** Safe image URL allow-list: http(s), site-relative /path, data:image/. */
export function isSafeBoardImageUrl(url: string): boolean {
  const value = (url ?? '').trim()
  if (!value) return false
  if (/^data:image\/[a-z0-9.+-]+(;[a-z0-9=.+-]+)*,/i.test(value)) return true
  if (/^https?:\/\//i.test(value)) {
    try {
      const parsed = new URL(value)
      return parsed.protocol === 'http:' || parsed.protocol === 'https:'
    } catch {
      return false
    }
  }
  if (value.startsWith('/') && !value.startsWith('//')) return true
  return false
}

/** Clipboard copy with execCommand fallback; resolves false on failure. */
export async function copyPlainText(text: string): Promise<boolean> {
  try {
    const clipboard = (globalThis.navigator as Navigator & { clipboard?: { writeText?: (value: string) => Promise<void> } } | undefined)?.clipboard
    if (clipboard?.writeText) {
      await clipboard.writeText(text)
      return true
    }
  } catch {
    // fall through to execCommand
  }
  try {
    if (typeof document.execCommand !== 'function') return false
    const area = document.createElement('textarea')
    area.value = text
    area.setAttribute('readonly', '')
    area.style.position = 'fixed'
    area.style.top = '-1000px'
    area.style.opacity = '0'
    document.body.appendChild(area)
    area.select()
    const ok = document.execCommand('copy')
    area.remove()
    return ok
  } catch {
    return false
  }
}
