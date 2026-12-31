import { requestBlob } from '../api/client'

/**
 * Chat image references.
 *
 * New messages store only a reference to the Hub image pool
 * (`data.images: [{id, url, size?, contentType?}]`). Messages written before
 * the pool existed carry the whole image as a data URL string
 * (`data.images: ["data:image/png;base64,..."]`); both shapes must keep
 * rendering after a reload.
 */

export interface ChatImage {
  /** Hub image-pool id (absent on legacy inline images). */
  id?: string
  /** Display/download URL; a data: URL for legacy inline images. */
  url: string
  sha256?: string
  size?: number
  contentType?: string
}

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : {}
}

function pickString(record: Record<string, unknown>, ...keys: string[]): string {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value.trim()) return value
  }
  return ''
}

function pickNumber(record: Record<string, unknown>, ...keys: string[]): number | undefined {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'number' && Number.isFinite(value)) return value
  }
  return undefined
}

function normalizeOne(value: unknown): ChatImage | null {
  if (typeof value === 'string') {
    const url = value.trim()
    return url ? { url } : null
  }
  const record = asRecord(value)
  if (!Object.keys(record).length) return null
  const id = pickString(record, 'id', 'imageId', 'image_id', 'fileId', 'file_id') || undefined
  const url = pickString(record, 'url', 'href', 'src', 'path') || (id ? `/api/v1/images/${encodeURIComponent(id)}` : '')
  if (!url) return null
  const image: ChatImage = { url }
  if (id) image.id = id
  const sha256 = pickString(record, 'sha256', 'hash')
  if (sha256) image.sha256 = sha256
  const size = pickNumber(record, 'size', 'bytes')
  if (size !== undefined) image.size = size
  const contentType = pickString(record, 'contentType', 'content_type', 'mime', 'mimeType', 'mime_type')
  if (contentType) image.contentType = contentType
  return image
}

/**
 * Parse the `images` value of a message `data` payload. Accepts the current
 * reference objects, legacy data-URL strings, a single object/string, and the
 * same shapes serialized as JSON text (older hubs stored data as a string).
 */
export function parseChatImages(value: unknown): ChatImage[] {
  if (value === undefined || value === null) return []
  let input = value
  if (typeof input === 'string') {
    const text = input.trim()
    if (!text) return []
    // A bare data URL is a legacy inline image, not JSON.
    if (text.startsWith('[') || text.startsWith('{')) {
      try {
        input = JSON.parse(text)
      } catch {
        input = value
      }
    }
  }
  const list = Array.isArray(input) ? input : [input]
  const out: ChatImage[] = []
  const seen = new Set<string>()
  for (const item of list) {
    const image = normalizeOne(item)
    if (!image) continue
    const key = chatImageKey(image)
    if (!key || seen.has(key)) continue
    seen.add(key)
    out.push(image)
  }
  return out
}

/** Stable key for caching/rendering one image reference. */
export function chatImageKey(image: ChatImage): string {
  return image.id ? `id:${image.id}` : image.url
}

export function isInlineImageUrl(url: string): boolean {
  return /^(data|blob):/i.test(url)
}

function isAbsoluteHttpUrl(url: string): boolean {
  return /^https?:\/\//i.test(url)
}

function sameOriginPath(url: string): string | null {
  if (typeof window === 'undefined') return null
  try {
    const parsed = new URL(url, window.location.href)
    if (parsed.origin !== window.location.origin) return null
    return `${parsed.pathname}${parsed.search}`
  } catch {
    return null
  }
}

function apiPathOf(image: ChatImage): string | null {
  const url = image.url || ''
  if (!url) return image.id ? `/images/${encodeURIComponent(image.id)}` : null
  if (isAbsoluteHttpUrl(url)) {
    const path = sameOriginPath(url)
    if (!path) return null
    return path.startsWith('/api/v1/') ? path.slice('/api/v1'.length) : path
  }
  if (url.startsWith('/api/v1/')) return url.slice('/api/v1'.length)
  if (url.startsWith('/')) return url
  if (image.id) return `/images/${encodeURIComponent(image.id)}`
  return null
}

const objectUrlCache = new Map<string, Promise<string>>()

const POOL_IMAGE_PATH = /^\/api\/v1\/images\/([^/?#]+)(?:[?#].*)?$/

/**
 * Extract the image-pool id from a Hub image URL.
 *
 * Only root-relative `/api/v1/images/<id>` and same-origin absolute forms
 * qualify; cross-origin URLs belong to someone else and must not receive the
 * Hub bearer token.
 */
export function poolImageIdFromUrl(url: string): string | null {
  const raw = (url ?? '').trim()
  if (!raw) return null
  let path: string | null = raw
  if (isAbsoluteHttpUrl(raw)) {
    path = sameOriginPath(raw)
  } else if (!raw.startsWith('/') || raw.startsWith('//')) {
    path = null
  }
  if (!path) return null
  const match = POOL_IMAGE_PATH.exec(path)
  return match?.[1] ? match[1] : null
}

export function isPoolImageUrl(url: string): boolean {
  return poolImageIdFromUrl(url) !== null
}

async function resolveUncached(image: ChatImage): Promise<string> {
  if (image.url && isInlineImageUrl(image.url)) return image.url
  // A cross-origin URL is served by someone else (signed link, CDN); the Hub
  // bearer token must not be attached to it.
  if (image.url && isAbsoluteHttpUrl(image.url) && !sameOriginPath(image.url)) return image.url
  const path = apiPathOf(image)
  if (!path) return image.url
  const blob = await requestBlob(path)
  if (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
    return URL.createObjectURL(blob)
  }
  return path.startsWith('/') ? `/api/v1${path}` : image.url
}

/**
 * Resolve one chat image to a browser-displayable src.
 *
 * Inline legacy data URLs render as-is. Pool references are fetched with the
 * Hub bearer token (an `<img src>` cannot send that header) and turned into an
 * object URL; results are cached per image id so a re-render or a second
 * thumbnail does not download the bytes again.
 */
export function resolveChatImageSrc(image: ChatImage): Promise<string> {
  const key = chatImageKey(image)
  if (!key) return Promise.reject(new Error('empty chat image'))
  const cached = objectUrlCache.get(key)
  if (cached) return cached
  const pending = resolveUncached(image)
  objectUrlCache.set(key, pending)
  pending.catch(() => objectUrlCache.delete(key))
  return pending
}

/**
 * Resolve a Hub image-pool URL (for example one written in Markdown) to a
 * displayable object URL, sharing the chat image cache.
 */
export function resolvePoolImageSrc(url: string): Promise<string> {
  const id = poolImageIdFromUrl(url)
  if (!id) return Promise.reject(new Error('not a Hub image pool URL'))
  return resolveChatImageSrc({ id, url: `/api/v1/images/${id}` })
}

/** Test hook: forget resolved object URLs (keeps the module cache isolated per test). */
export function clearChatImageCache(): void {
  objectUrlCache.clear()
}
