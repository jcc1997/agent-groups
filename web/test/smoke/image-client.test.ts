import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../src/api/client'
import { clearAuthToken, setAuthToken } from '../../src/api/auth'
import {
  IMAGE_LIMITS,
  normalizeImageRef,
  uploadImage,
  uploadImages,
  validateImageFile,
} from '../../src/api/images'
import {
  chatImageKey,
  clearChatImageCache,
  parseChatImages,
  resolveChatImageSrc,
} from '../../src/lib/chatImages'

function response(body: unknown, status = 200, blob?: Blob): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
    blob: async () => blob ?? new Blob(['png-bytes'], { type: 'image/png' }),
  } as unknown as Response
}

function ok(data: unknown): Response {
  return response({ ok: true, data })
}

function imageFile(name = 'shot.png', type = 'image/png', size = 3): File {
  return new File([new Uint8Array(size)], name, { type })
}

describe('chat image parsing (pool refs + legacy inline)', () => {
  it('keeps pool reference metadata', () => {
    const images = parseChatImages([
      { id: 'img-1', url: '/api/v1/images/img-1', size: 120, contentType: 'image/png', sha256: 'abc' },
    ])
    expect(images).toEqual([
      { id: 'img-1', url: '/api/v1/images/img-1', size: 120, contentType: 'image/png', sha256: 'abc' },
    ])
    expect(chatImageKey(images[0]!)).toBe('id:img-1')
  })

  it('accepts legacy data-URL strings so old messages keep rendering', () => {
    const legacy = 'data:image/png;base64,AAAA'
    expect(parseChatImages([legacy])).toEqual([{ url: legacy }])
    expect(chatImageKey({ url: legacy })).toBe(legacy)
  })

  it('reads JSON text, a single object, and fills a URL from the id', () => {
    expect(parseChatImages('[{"id":"a","url":"/u/a"}]')).toEqual([{ id: 'a', url: '/u/a' }])
    expect(parseChatImages({ id: 'b' })).toEqual([{ id: 'b', url: '/api/v1/images/b' }])
  })

  it('drops junk and deduplicates the same reference', () => {
    expect(parseChatImages([null, 42, {}, '', '  '])).toEqual([])
    expect(
      parseChatImages([
        { id: 'dup', url: '/api/v1/images/dup' },
        { id: 'dup', url: '/api/v1/images/dup' },
      ]),
    ).toHaveLength(1)
  })

  it('normalizes an upload response with or without an image wrapper', () => {
    expect(normalizeImageRef({ id: 'x', url: '/api/v1/images/x' })).toMatchObject({ id: 'x' })
    expect(normalizeImageRef({ image: { id: 'y' } })).toEqual({ id: 'y', url: '/api/v1/images/y' })
    expect(normalizeImageRef({})).toBeNull()
  })
})

describe('image file validation', () => {
  it('accepts a supported type within the size limit', () => {
    expect(validateImageFile(imageFile())).toBeNull()
  })

  it('rejects unsupported types with a clear message', () => {
    expect(validateImageFile(imageFile('notes.txt', 'text/plain'))).toContain('不支持的图片格式')
  })

  it('rejects oversized and empty files', () => {
    const big = { name: 'big.png', type: 'image/png', size: IMAGE_LIMITS.maxFileBytes + 1 }
    expect(validateImageFile(big)).toContain('太大')
    expect(validateImageFile({ name: 'zero.png', type: 'image/png', size: 0 })).toContain('空文件')
  })
})

describe('image upload (fetch boundary)', () => {
  beforeEach(() => {
    setAuthToken('test-token')
  })
  afterEach(() => {
    clearAuthToken()
  })

  it('posts the raw image bytes with the file content type', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(ok({ id: 'img-1', url: '/api/v1/images/img-1', size: 3, contentType: 'image/png' }))
    vi.stubGlobal('fetch', fetchMock)

    const file = imageFile()
    const image = await uploadImage(file)

    expect(image).toMatchObject({ id: 'img-1', url: '/api/v1/images/img-1' })
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/images')
    expect(init.method).toBe('POST')
    const headers = init.headers as Record<string, string>
    expect(headers.Authorization).toBe('Bearer test-token')
    expect(headers['Content-Type']).toBe('image/png')
    expect(init.body).toBe(file)
  })

  it('rejects an unsupported file before touching the network', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    await expect(uploadImage(imageFile('notes.txt', 'text/plain'))).rejects.toMatchObject({ code: 'BAD_ARG' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('surfaces the hub error envelope', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(response({ ok: false, error: { code: 'BAD_ARG', message: '图片太大' } }, 400)),
    )
    await expect(uploadImage(imageFile())).rejects.toMatchObject({ code: 'BAD_ARG', message: '图片太大' })
  })

  it('stops a batch at the first invalid file', async () => {
    const fetchMock = vi.fn().mockResolvedValue(ok({ id: 'ok-1', url: '/api/v1/images/ok-1' }))
    vi.stubGlobal('fetch', fetchMock)

    const result = await uploadImages([imageFile(), imageFile('bad.txt', 'text/plain')])

    expect(result.images).toHaveLength(1)
    expect(result.error).toContain('不支持的图片格式')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})

describe('chat image src resolution', () => {
  beforeEach(() => {
    clearChatImageCache()
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: vi.fn(() => 'blob:resolved-1'),
    })
  })
  afterEach(() => {
    clearChatImageCache()
    // jsdom does not implement createObjectURL; remove the test stub again.
    delete (URL as unknown as Record<string, unknown>).createObjectURL
  })

  it('renders legacy inline data URLs without a request', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const legacy = 'data:image/png;base64,AAAA'
    await expect(resolveChatImageSrc({ url: legacy })).resolves.toBe(legacy)
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('fetches pool references with auth, then caches the object URL', async () => {
    const fetchMock = vi.fn().mockResolvedValue(response({}, 200))
    vi.stubGlobal('fetch', fetchMock)
    setAuthToken('tok')

    const ref = { id: 'img-1', url: '/api/v1/images/img-1' }
    await expect(resolveChatImageSrc(ref)).resolves.toBe('blob:resolved-1')
    await expect(resolveChatImageSrc(ref)).resolves.toBe('blob:resolved-1')

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/images/img-1')
    expect((init.headers as Record<string, string>).Authorization).toBe('Bearer tok')
    clearAuthToken()
  })

  it('leaves cross-origin URLs to their own host (no bearer leak)', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const url = 'https://cdn.example.com/a.png'
    await expect(resolveChatImageSrc({ url })).resolves.toBe(url)
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('does not cache failures, so a retry can succeed', async () => {
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(response({}, 200))
    vi.stubGlobal('fetch', fetchMock)

    await expect(resolveChatImageSrc({ id: 'img-2', url: '/api/v1/images/img-2' })).rejects.toBeInstanceOf(ApiError)
    await expect(resolveChatImageSrc({ id: 'img-2', url: '/api/v1/images/img-2' })).resolves.toBe('blob:resolved-1')
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })
})
