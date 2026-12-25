import type { MessageContent } from '../api/types'

/** Join the text elements of a content array in order; card objects are ignored here. */
export function contentText(content: readonly MessageContent[] | undefined | null): string {
  if (!Array.isArray(content)) return ''
  let out = ''
  for (const part of content) {
    if (typeof part === 'string') out += part
  }
  return out
}

/**
 * Plain text of a message's content array. Card objects (image/link/request/
 * decision) are ignored until their renderers land; existing text-only
 * messages keep displaying exactly as before.
 */
export function messageText(message: { content?: readonly MessageContent[] } | null | undefined): string {
  return contentText(message?.content)
}
