import type { BoardBlock } from '../types'

/** Readable one-line label for a whiteboard node reference. */
export function boardBlockLabel(block: BoardBlock): string {
  const firstLine = block.text.split('\n').map((line) => line.trim()).find(Boolean) || ''
  if (block.type === 'list') return firstLine.replace(/^\s*(?:[-*•]|\d+[.)])\s*/, '')
  if (block.type === 'table') {
    return firstLine.replace(/^\||\|$/g, '').split('|').map((cell) => cell.trim()).filter(Boolean).join(' / ')
  }
  if (block.type === 'diagram') return block.text.split(/\s*(?:→|->)\s*/).map((node) => node.trim()).filter(Boolean).join(' → ')
  return firstLine
}
