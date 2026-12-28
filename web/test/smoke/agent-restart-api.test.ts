import { afterEach, describe, expect, it, vi } from 'vitest'
import { normalizeAgent, restartAgent } from '../../src/api/agents'

function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

function okAgentEnvelope(extra: Record<string, unknown> = {}) {
  return {
    ok: true,
    data: {
      agent: {
        id: 'leader-1',
        name: 'Brave Alice',
        role: 'leader',
        status: 'running',
        runtime: 'opencode',
        ...extra,
      },
      config: {},
    },
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('normalizeAgent restartPending', () => {
  it('keeps restartPending=true and drops false/absent values', () => {
    expect(normalizeAgent({ id: 'a', restartPending: true }).restartPending).toBe(true)
    expect(normalizeAgent({ id: 'a', restart_pending: true }).restartPending).toBe(true)
    expect(normalizeAgent({ id: 'a', restartPending: false }).restartPending).toBeUndefined()
    expect(normalizeAgent({ id: 'a' }).restartPending).toBeUndefined()
  })
})

describe('restartAgent when option (PRD-03)', () => {
  it('keeps the immediate restart body-less for existing callers', async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, okAgentEnvelope()))
    vi.stubGlobal('fetch', fetchMock)

    const agent = await restartAgent('leader-1')
    expect(agent?.id).toBe('leader-1')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('/api/v1/agents/leader-1/restart')
    expect(init.method).toBe('POST')
    expect(init.body).toBeUndefined()
  })

  it('sends {"when":"idle"} for the deferred restart choice and reads restartPending', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, okAgentEnvelope({ status: 'running', restartPending: true })),
    )
    vi.stubGlobal('fetch', fetchMock)

    const agent = await restartAgent('leader-1', { when: 'idle' })
    expect(agent?.restartPending).toBe(true)
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('/api/v1/agents/leader-1/restart')
    expect(init.method).toBe('POST')
    expect(init.body).toBe(JSON.stringify({ when: 'idle' }))
    expect((init.headers as Record<string, string>)['Content-Type']).toBe('application/json')
  })

  it('treats when=now like the immediate restart (no body)', async () => {
    const fetchMock = vi.fn(async () => jsonResponse(200, okAgentEnvelope({ status: 'idle' })))
    vi.stubGlobal('fetch', fetchMock)

    await restartAgent('leader-1', { when: 'now' })
    const [, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(init.method).toBe('POST')
    expect(init.body).toBeUndefined()
  })
})
