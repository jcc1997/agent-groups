import type { MessageContent, MessageContentObject } from '../api/types'
import { chatImageKey, parseChatImages, type ChatImage } from './chatImages'

/**
 * Turn a message content array into ordered render parts.
 *
 * - Adjacent text strings merge into one text part (rendered as Markdown).
 * - Consecutive image objects merge into one image row.
 * - Consecutive link objects merge into one link group.
 * - Request/decision objects keep a minimal placeholder until their cards land.
 * - Legacy `message.images` (data.images) are appended at the end unless the
 *   same image (same chatImageKey) already appears in the content array.
 */
export type MessagePart =
  | { kind: 'text'; text: string }
  | { kind: 'images'; images: ChatImage[] }
  | { kind: 'links'; links: string[] }
  | {
      kind: 'request'
      requestKind: string
      label: string
      url: string
      body: string
      requestIndex: number
      part: MessageContentObject
    }
  | {
      kind: 'decision'
      approve: boolean
      label: string
      request: string
      decisionIndex: number
      part: MessageContentObject
    }
  | { kind: 'unknown'; partType: string; label: string }

const REQUEST_LABELS: Record<string, string> = {
  handback: 'Handback',
  final_rollup: 'Final Rollup',
  proposal: 'Proposal',
}

function stringField(part: MessageContentObject, key: string): string {
  const value = part[key]
  return typeof value === 'string' ? value.trim() : ''
}

function requestLabel(kind: string): string {
  const label = REQUEST_LABELS[kind] ?? (kind || '请求')
  return `请求：${label}`
}

export function buildMessageParts(
  content: readonly MessageContent[] | null | undefined,
  text?: string,
  images?: readonly ChatImage[] | null,
): MessagePart[] {
  const source: MessageContent[] =
    Array.isArray(content) && content.length > 0 ? [...content] : text ? [text] : []

  const parts: MessagePart[] = []
  let textRun = ''
  let imageRun: ChatImage[] | null = null
  let linkRun: string[] | null = null
  let requestIndex = 0
  let decisionIndex = 0
  const contentImageKeys = new Set<string>()

  const flushText = (): void => {
    if (!textRun) return
    parts.push({ kind: 'text', text: textRun })
    textRun = ''
  }
  const flushImages = (): void => {
    if (!imageRun?.length) return
    parts.push({ kind: 'images', images: imageRun })
    imageRun = null
  }
  const flushLinks = (): void => {
    if (!linkRun?.length) return
    parts.push({ kind: 'links', links: linkRun })
    linkRun = null
  }
  const flushRuns = (): void => {
    flushText()
    flushImages()
    flushLinks()
  }

  for (const item of source) {
    if (typeof item === 'string') {
      if (!item) continue
      flushImages()
      flushLinks()
      textRun += item
      continue
    }
    if (!item || typeof item !== 'object') continue
    const type = stringField(item, 'type')
    if (type === 'image') {
      const [image] = parseChatImages(item)
      if (!image) continue
      flushText()
      flushLinks()
      if (!imageRun) imageRun = []
      imageRun.push(image)
      contentImageKeys.add(chatImageKey(image))
      continue
    }
    if (type === 'link') {
      const url = stringField(item, 'url')
      if (!url) continue
      flushText()
      flushImages()
      if (!linkRun) linkRun = []
      linkRun.push(url)
      continue
    }
    flushRuns()
    if (type === 'request') {
      const kind = stringField(item, 'kind')
      parts.push({
        kind: 'request',
        requestKind: kind,
        label: requestLabel(kind),
        url: stringField(item, 'url'),
        body: stringField(item, 'body'),
        requestIndex,
        part: item,
      })
      requestIndex += 1
      continue
    }
    if (type === 'decision') {
      const approve = item.approve === true
      parts.push({
        kind: 'decision',
        approve,
        label: approve ? '批准：通过' : '批准：不通过',
        request: stringField(item, 'request'),
        decisionIndex,
        part: item,
      })
      decisionIndex += 1
      continue
    }
    const partType = type || 'card'
    parts.push({ kind: 'unknown', partType, label: `未知内容：${partType}` })
  }
  flushRuns()

  if (images?.length) {
    const seen = new Set(contentImageKeys)
    const legacy: ChatImage[] = []
    for (const image of images) {
      const key = chatImageKey(image)
      if (!key || seen.has(key)) continue
      seen.add(key)
      legacy.push(image)
    }
    if (legacy.length) {
      const last = parts[parts.length - 1]
      if (last && last.kind === 'images') last.images = [...last.images, ...legacy]
      else parts.push({ kind: 'images', images: legacy })
    }
  }

  return parts
}
