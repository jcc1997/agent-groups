import { describe, expect, it, vi } from 'vitest'
import { useMetaStore } from '../../src/stores/meta'

// Real store + real API normalizer; only the HTTP boundary (`fetch`) is
// stubbed. No Hub process, real network or token is involved.
const META_PAYLOAD = {
  version: '1.2.3',
  dataDir: '/tmp/ag-unit-test-data',
  onboardingCompleted: true,
  needsSecretary: true,
  runtimes: [
    { id: 'dsh', state: 'ready', version: '0.9.0', models: ['deepseek-v4'] },
    { id: 'codex', state: 'missing' },
    { id: 'claude', state: 'ready' },
  ],
}

function envelope(payload: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

function okResponse(data: unknown): Response {
  return envelope({ ok: true, data }, 200)
}

function errorResponse(status: number, code: string, message: string): Response {
  return envelope({ ok: false, error: { code, message } }, status)
}

describe('meta store (real Pinia store, fetch stub)', () => {
  it('loads /api/v1/meta, derives computed state, and caches until forced', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    fetchMock.mockResolvedValueOnce(okResponse(META_PAYLOAD))

    const meta = useMetaStore()
    expect(meta.loaded).toBe(false)

    const loaded = await meta.load()

    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/v1/meta')
    expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ method: 'GET', cache: 'no-store' })
    expect(loaded?.version).toBe('1.2.3')
    expect(meta.loaded).toBe(true)
    expect(meta.loading).toBe(false)
    expect(meta.error).toBe('')
    expect(meta.version).toBe('1.2.3')
    expect(meta.dataDir).toBe('/tmp/ag-unit-test-data')
    expect(meta.needsSecretary).toBe(true)
    expect(meta.runtimes.map((runtime) => `${runtime.id}:${runtime.state}`)).toEqual([
      'dsh:ready',
      'codex:missing',
      'claude:ready',
    ])
    expect(meta.readyRuntimeCount).toBe(2)

    // A cached load does not touch the API again.
    await meta.load()
    expect(fetchMock).toHaveBeenCalledTimes(1)

    fetchMock.mockResolvedValueOnce(okResponse({ ...META_PAYLOAD, version: '1.2.4' }))
    await meta.load(true)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(meta.version).toBe('1.2.4')
  })

  it('exposes the API error without marking the store as loaded', async () => {
    const fetchMock = vi.fn().mockResolvedValue(errorResponse(500, 'INTERNAL', 'hub 暂时不可用'))
    vi.stubGlobal('fetch', fetchMock)

    const meta = useMetaStore()
    const loaded = await meta.load()

    expect(loaded).toBeNull()
    expect(meta.meta).toBeNull()
    expect(meta.loaded).toBe(false)
    expect(meta.loading).toBe(false)
    expect(meta.error).toBe('hub 暂时不可用')
    expect(meta.runtimes).toEqual([])
    expect(meta.readyRuntimeCount).toBe(0)
  })

  it('turns a rejected fetch into a readable error and succeeds on retry', async () => {
    const fetchMock = vi
      .fn()
      .mockRejectedValueOnce(new TypeError('fetch failed'))
      .mockResolvedValueOnce(okResponse(META_PAYLOAD))
    vi.stubGlobal('fetch', fetchMock)

    const meta = useMetaStore()
    await meta.load()

    expect(meta.error).toBe('无法连接到本地 hub。请确认 agent-groups hub 正在运行。')
    expect(meta.loaded).toBe(false)

    await meta.load()

    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(meta.error).toBe('')
    expect(meta.loaded).toBe(true)
    expect(meta.version).toBe('1.2.3')
  })

  it('reset clears cached meta so the next load hits the API again', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse(META_PAYLOAD))
    vi.stubGlobal('fetch', fetchMock)

    const meta = useMetaStore()
    await meta.load()
    expect(fetchMock).toHaveBeenCalledTimes(1)

    meta.reset()

    expect(meta.meta).toBeNull()
    expect(meta.loaded).toBe(false)
    expect(meta.error).toBe('')
    await meta.load()
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })
})
