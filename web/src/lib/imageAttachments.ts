/**
 * Chat image attachments.
 *
 * The Hub has no dedicated file/upload storage: an image travels inside the
 * message `data` JSON as a data URL and is rendered back from there (so it
 * survives a reload). Keep the encoded payload comfortably below the Hub's
 * 1 MiB HTTP body limit.
 */

export const IMAGE_LIMITS = {
  /** Max images per message. */
  maxImages: 4,
  /** Max raw file size accepted from the picker/paste. */
  maxFileBytes: 8 * 1024 * 1024,
  /** Max encoded (base64 data URL) size of one image. */
  maxEncodedBytes: 280 * 1024,
  /** Max encoded size of all images in one message. */
  maxTotalEncodedBytes: 800 * 1024,
  /** Longest edge kept when downscaling an oversized image. */
  maxDimension: 1600,
} as const

export const IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/webp'] as const

export function formatBytes(bytes: number): string {
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  if (bytes >= 1024) return `${Math.round(bytes / 1024)} KB`
  return `${bytes} B`
}

/** Encoded byte size of a data URL (ASCII, so string length == bytes). */
export function imageBytes(dataUrl: string): number {
  return dataUrl.length
}

export function totalImageBytes(images: string[]): number {
  return images.reduce((total, image) => total + imageBytes(image), 0)
}

/** Validate type and raw size before reading the file. Returns an error text or null. */
export function validateImageFile(file: Pick<File, 'type' | 'size' | 'name'>): string | null {
  if (!(IMAGE_TYPES as readonly string[]).includes(file.type)) {
    return `不支持的图片格式（${file.type || file.name || '未知'}），请使用 PNG、JPEG 或 WebP。`
  }
  if (file.size > IMAGE_LIMITS.maxFileBytes) {
    return `图片「${file.name || '未命名'}」太大（${formatBytes(file.size)}），单张上限 ${formatBytes(IMAGE_LIMITS.maxFileBytes)}。`
  }
  return null
}

export function readFileAsDataUrl(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = () => reject(reader.error ?? new Error('读取图片失败'))
    reader.readAsDataURL(file)
  })
}

function loadImage(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image()
    image.onload = () => resolve(image)
    image.onerror = () => reject(new Error('图片解码失败'))
    image.src = src
  })
}

/**
 * Re-encode an oversized image as a smaller JPEG. Returns null when the
 * environment cannot decode/draw images (e.g. jsdom in unit tests) or the
 * result is still too large; the caller then reports a clear error.
 */
async function downscaleDataUrl(dataUrl: string): Promise<string | null> {
  if (typeof document === 'undefined') return null
  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext?.('2d')
  if (!ctx) return null
  let image: HTMLImageElement
  try {
    image = await loadImage(dataUrl)
  } catch {
    return null
  }
  const longest = Math.max(image.width, image.height)
  if (!longest) return null
  const scale = Math.min(1, IMAGE_LIMITS.maxDimension / longest)
  canvas.width = Math.max(1, Math.round(image.width * scale))
  canvas.height = Math.max(1, Math.round(image.height * scale))
  // JPEG has no alpha channel: paint transparent PNG areas white, not black.
  ctx.fillStyle = '#fff'
  ctx.fillRect(0, 0, canvas.width, canvas.height)
  ctx.drawImage(image, 0, 0, canvas.width, canvas.height)
  for (const quality of [0.82, 0.7, 0.55]) {
    const encoded = canvas.toDataURL('image/jpeg', quality)
    if (imageBytes(encoded) <= IMAGE_LIMITS.maxEncodedBytes) return encoded
  }
  return canvas.toDataURL('image/jpeg', 0.45)
}

export interface PreparedImage {
  dataUrl?: string
  error?: string
}

/** Read one file into a bounded data URL, downscaling when it is too large. */
export async function prepareImage(file: File): Promise<PreparedImage> {
  const invalid = validateImageFile(file)
  if (invalid) return { error: invalid }
  let dataUrl: string
  try {
    dataUrl = await readFileAsDataUrl(file)
  } catch {
    return { error: `读取图片「${file.name || '未命名'}」失败，请重试。` }
  }
  if (!dataUrl.startsWith('data:image/')) {
    return { error: `图片「${file.name || '未命名'}」内容不是有效的图片。` }
  }
  if (imageBytes(dataUrl) > IMAGE_LIMITS.maxEncodedBytes) {
    dataUrl = (await downscaleDataUrl(dataUrl)) ?? dataUrl
  }
  if (imageBytes(dataUrl) > IMAGE_LIMITS.maxEncodedBytes) {
    return { error: `图片「${file.name || '未命名'}」压缩后仍超过 ${formatBytes(IMAGE_LIMITS.maxEncodedBytes)}，请换一张更小的图片。` }
  }
  return { dataUrl }
}
