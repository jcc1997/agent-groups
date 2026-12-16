import { parseBoardRefs } from '../api/boards'
import type { Board, BoardBlock, BoardPage, BoardWarning } from '../api/types'
import type { ComposerTokenSource } from './composerTokens'

/**
 * Read-only whiteboard view helpers (Stage 4 D slice).
 *
 * Real `GET /api/v1/boards/{requirementId}` blocks only carry `{id, text,
 * index}` — markdown text with `((pageId#blockId))` cross-page references.
 * These helpers keep that real data model and render it safely (HTML-escaped)
 * with the prototype block typography: plain paragraphs, bullet/numbered
 * lists and pipe tables are recognised from the text itself; nothing is
 * invented and there is no edit/drag/copy-reference affordance.
 */

export type BoardRefExists = (pageId: string, blockId: string) => boolean

export type BoardBlockKind = 'paragraph' | 'list' | 'table'

export interface RenderedBoardBlock {
  kind: BoardBlockKind
  html: string
}

export function escapeBoardHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function nonEmptyLines(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
}

/** Render a plain text chunk with `((page#block))` references as accessible buttons. */
export function renderBoardText(text: string, exists: BoardRefExists, lineBreakHtml = true): string {
  const parts = parseBoardRefs(text)
  return parts
    .map((part) => {
      if ('ref' in part) {
        const { pageId, blockId } = part.ref
        const valid = exists(pageId, blockId)
        const safePage = escapeBoardHtml(pageId)
        const safeBlock = escapeBoardHtml(blockId)
        const title = valid ? '跳到引用块' : '引用目标不存在'
        return (
          `<button type="button" class="board-ref${valid ? '' : ' missing'}"` +
          ` data-board-ref="true" data-ref-page="${safePage}" data-ref-block="${safeBlock}"` +
          ` title="${title}">${safePage}#${safeBlock}</button>`
        )
      }
      const escaped = escapeBoardHtml(part.text)
      return lineBreakHtml ? escaped.replace(/\r?\n/g, '<br>') : escaped
    })
    .join('')
}

const LIST_MARKER = /^\s*(?:[-*•]|\d+[.)])\s+/

function listItemsOf(text: string): string[] | null {
  const lines = text.split(/\r?\n/)
  const meaningful = lines.filter((line) => line.trim())
  if (!meaningful.length) return null
  if (!meaningful.some((line) => LIST_MARKER.test(line))) return null
  if (!meaningful.every((line) => LIST_MARKER.test(line))) return null
  return meaningful.map((line) => line.replace(LIST_MARKER, ''))
}

function tableRowsOf(text: string): string[][] | null {
  const lines = nonEmptyLines(text)
  if (lines.length < 2) return null
  if (!lines.every((line) => line.includes('|'))) return null
  const rows = lines.map((line) =>
    line
      .replace(/^\s*\|/, '')
      .replace(/\|\s*$/, '')
      .split('|')
      .map((cell) => cell.trim()),
  )
  const isDivider = (cells: string[]) =>
    cells.length > 0 && cells.every((cell) => /^:?-{2,}:?$/.test(cell))
  const [head, ...rest] = rows
  if (!head || isDivider(head) || !rest.some(isDivider)) return null
  const body = rest.filter((cells) => !isDivider(cells))
  if (!body.length) return null
  return [head, ...body]
}

/** Render one real board block. Pure function of its text + ref existence. */
export function renderBoardBlock(block: BoardBlock, exists: BoardRefExists): RenderedBoardBlock {
  const text = block.text ?? ''
  const table = tableRowsOf(text)
  if (table) {
    const [head, ...body] = table
    const thead = `<thead><tr>${head.map((cell) => `<th scope="col">${renderBoardText(cell, exists, false)}</th>`).join('')}</tr></thead>`
    const tbody = `<tbody>${body
      .map((row) => `<tr>${row.map((cell) => `<td>${renderBoardText(cell, exists, false)}</td>`).join('')}</tr>`)
      .join('')}</tbody>`
    return { kind: 'table', html: `<div class="board-table-wrap"><table class="board-table">${thead}${tbody}</table></div>` }
  }
  const items = listItemsOf(text)
  if (items) {
    return {
      kind: 'list',
      html: `<ul class="board-ul">${items.map((item) => `<li class="board-li">${renderBoardText(item, exists, false)}</li>`).join('')}</ul>`,
    }
  }
  return { kind: 'paragraph', html: `<p class="board-p">${renderBoardText(text, exists)}</p>` }
}

/** Short single-line label for a block (used by the page-node composer tokens). */
export function boardBlockLabel(block: BoardBlock): string {
  const first = nonEmptyLines(block.text ?? '')[0] ?? ''
  const label = first
    .replace(/^#{1,6}\s+/, '')
    .replace(LIST_MARKER, '')
    .replace(/\|/g, ' ')
    .replace(/\(\(([A-Za-z0-9_-]+)#([A-Za-z0-9_-]+)\)\)/g, '$1#$2')
    .replace(/\s+/g, ' ')
    .trim()
  return label || block.id
}

/** Human-readable warning line with a fallback built from real ids. */
export function boardWarningText(warning: BoardWarning): string {
  const message = warning.message?.trim()
  if (message) return message
  const target = [warning.targetPageId, warning.targetBlockId].filter(Boolean).join('#')
  if (warning.kind === 'missingPage') return target ? `引用的白板页 ${warning.targetPageId || target} 不存在` : '引用的白板页不存在'
  if (warning.kind === 'missingBlock') return target ? `引用的白板块 ${target} 不存在` : '引用的白板块不存在'
  return `白板引用提示${target ? `：${target}` : ''}`
}

/** Warnings attached to the block that contains the dangling reference. */
export function blockWarningsFor(
  warnings: BoardWarning[],
  pageId: string | undefined,
  blockId: string,
): BoardWarning[] {
  return warnings.filter((warning) => {
    if (warning.blockId !== blockId) return false
    return !warning.pageId || !pageId || warning.pageId === pageId
  })
}

export function resolveBoardPage(pages: BoardPage[], pageId?: string): BoardPage | undefined {
  if (!pages.length) return undefined
  return pages.find((page) => page.pageId === pageId) || pages[0]
}

export function boardReferenceExists(board: Board | null | undefined, pageId: string, blockId: string): boolean {
  if (!board) return false
  return board.pages.some(
    (page) => page.pageId === pageId && page.blocks.some((block) => block.id === blockId),
  )
}

/**
 * Composer token source for the active board page's blocks
 * (`[[白板#pageId#^blockId]]` references). Empty when no board is loaded.
 */
export function buildBoardTokenSources(board: Board | null | undefined, pageId?: string): ComposerTokenSource[] {
  if (!board) return []
  const page = resolveBoardPage(board.pages, pageId)
  if (!page || !page.blocks.length) return []
  const items = page.blocks.map((block) => ({
    type: 'page',
    id: `${page.pageId}#^${block.id}`,
    label: `${page.title || page.pageId} · ${boardBlockLabel(block).slice(0, 26)}`,
    description: `白板#${page.pageId}#^${block.id}`,
  }))
  return [{ type: 'page', label: '白板节点', items }]
}
