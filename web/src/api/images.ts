/**
 * Hub image pool client (req_20261219T062723_1c623565).
 *
 * Contract v1 (frank-ella, 2026-12-21):
 * - `POST /api/v1/images` raw image bytes (`Content-Type: image/png|jpeg|gif|webp`,
 *   one image, max 5 MiB) → `{id, url, sha256, size, contentType}`;
 * - a message stores only references: `data.images = [{id, url, ...}]` (the hub
 *   validates and overwrites url; new messages reject base64 strings);
 * - `GET /api/v1/images/{id}` returns the bytes with the bearer token.
 *
 * Everything the UI assumes about the wire shape lives in this file so a
 * contract change is a one-file edit.
 */

import { ApiError, errorMessage, request } from './client'
import type { ChatImage } from '../lib/chatImages'

export const IMAGE_LIMITS = {
  /** Max images attached to one message (UI choice; the pool is per-file). */
  maxPerMessage: 4,
  /** Max raw file size per image: contract v1 says 5 MiB. */
  maxFileBytes: 5 * 1024 * 1024,
} as const

export const IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'] as const

export function formatBytes(bytes: number): string {
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  if (bytes >= 1024) return `${Math.round(bytes / 1024)} KB`
  return `${bytes} B`
}

/** Validate type/size before reading or uploading. Returns an error text or null. */
export function validateImageFile(file: Pick<File, 'type' | 'size' | 'name'>): string | null {
  const name = file.name || '未命名'
  if (!(IMAGE_TYPES as readonly string[]).includes(file.type)) {
    return `不支持的图片格式（${file.type || name}），请使用 PNG、JPEG、WebP 或 GIF。`
  }
  if (file.size > IMAGE_LIMITS.maxFileBytes) {
    return `图片「${name}」太大（${formatBytes(file.size)}），单张上限 ${formatBytes(IMAGE_LIMITS.maxFileBytes)}。`
  }
  if (file.size <= 0) return `图片「${name}」是空文件。`
  return null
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

/** Normalize the upload response (`{...}` or `{image:{...}}`) into a ChatImage. */
export function normalizeImageRef(payload: unknown): ChatImage | null {
  const outer = asRecord(payload)
  const record = Object.keys(asRecord(outer.image)).length ? asRecord(outer.image) : outer
  const id = pickString(record, 'id', 'imageId', 'image_id', 'fileId', 'file_id')
  let url = pickString(record, 'url', 'href', 'src')
  if (!url && id) url = `/api/v1/images/${encodeURIComponent(id)}`
  if (!id && !url) return null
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

/** Upload one image to the Hub pool (raw bytes, contract v1). */
export async function uploadImage(file: File): Promise<ChatImage> {
  const invalid = validateImageFile(file)
  if (invalid) throw new ApiError('BAD_ARG', invalid)
  const data = await request<unknown>('POST', '/images', { body: file, timeoutMs: 60_000 })
  const image = normalizeImageRef(data)
  if (!image) throw new ApiError('BAD_RESPONSE', '图片上传响应缺少 id/url，hub 版本可能不匹配。')
  return image
}

export interface UploadImagesResult {
  images: ChatImage[]
  error?: string
}

/**
 * Upload attachments in order, stopping at the first failure. Already uploaded
 * images are returned with the error so the caller can decide to retry only
 * the rest (the UI currently keeps the whole attachment list on failure).
 */
export async function uploadImages(files: File[]): Promise<UploadImagesResult> {
  const images: ChatImage[] = []
  for (const file of files) {
    const invalid = validateImageFile(file)
    if (invalid) return { images, error: invalid }
    try {
      images.push(await uploadImage(file))
    } catch (cause) {
      return { images, error: `图片上传失败：${errorMessage(cause)}` }
    }
  }
  return { images }
}
