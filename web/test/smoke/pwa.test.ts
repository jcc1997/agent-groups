import fs from 'node:fs'
import path from 'node:path'
import { flushPromises } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import {
  setupPwa,
  type PwaContainerLike,
  type PwaRegistrationLike,
  type PwaWorkerLike,
} from '../../src/lib/pwa'

const webRoot = process.cwd()

/* ----------------------------- registration ------------------------------ */

function fakeWorker(state = 'installed') {
  const listeners = new Map<string, () => void>()
  const worker = {
    state,
    postMessage: vi.fn(),
    addEventListener: vi.fn((type: string, listener: () => void) => {
      listeners.set(type, listener)
    }),
    setState(next: string) {
      worker.state = next
      listeners.get('statechange')?.()
    },
  }
  return worker
}

function fakeRegistration(options: { waiting?: PwaWorkerLike | null; installing?: PwaWorkerLike | null } = {}) {
  const listeners = new Map<string, () => void>()
  const registration = {
    waiting: options.waiting ?? null,
    installing: options.installing ?? null,
    addEventListener: vi.fn((type: string, listener: () => void) => {
      listeners.set(type, listener)
    }),
    emit(type: string) {
      listeners.get(type)?.()
    },
  }
  return registration as typeof registration & PwaRegistrationLike
}

function fakeContainer(registration: PwaRegistrationLike, controller: unknown = {}) {
  const listeners = new Map<string, () => void>()
  const container = {
    controller,
    register: vi.fn(async () => registration),
    addEventListener: vi.fn((type: string, listener: () => void) => {
      listeners.set(type, listener)
    }),
    removeEventListener: vi.fn((type: string, listener: () => void) => {
      if (listeners.get(type) === listener) listeners.delete(type)
    }),
    emit(type: string) {
      listeners.get(type)?.()
    },
  }
  return container as typeof container & PwaContainerLike
}

describe('PWA service-worker update flow', () => {
  it('prompts for a waiting worker, posts SKIP_WAITING and reloads once', async () => {
    const waiting = fakeWorker()
    const container = fakeContainer(fakeRegistration({ waiting }))
    const reload = vi.fn()
    let confirmUpdate: (() => void) | undefined
    setupPwa({
      container,
      reload,
      onUpdateReady: (apply) => {
        confirmUpdate = apply
      },
    })
    await flushPromises()
    expect(confirmUpdate).toBeTypeOf('function')
    // Nothing happens until the boss confirms: no reload, drafts untouched.
    expect(reload).not.toHaveBeenCalled()
    localStorage.setItem('ag.draft.leader:1:direct', 'half-written draft')

    confirmUpdate?.()
    expect(waiting.postMessage).toHaveBeenCalledWith({ type: 'SKIP_WAITING' })
    expect(localStorage.getItem('ag.draft.leader:1:direct')).toBe('half-written draft')

    container.emit('controllerchange')
    expect(reload).toHaveBeenCalledTimes(1)
    // A second controllerchange must not reload again.
    container.emit('controllerchange')
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('does not prompt on the first install (no controller yet)', async () => {
    const waiting = fakeWorker()
    const container = fakeContainer(fakeRegistration({ waiting }), null)
    const onUpdateReady = vi.fn()
    setupPwa({ container, onUpdateReady, reload: vi.fn() })
    await flushPromises()
    expect(onUpdateReady).not.toHaveBeenCalled()
  })

  it('detects an update installed after updatefound', async () => {
    const installing = fakeWorker('installing')
    const registration = fakeRegistration({ installing })
    const container = fakeContainer(registration)
    const onUpdateReady = vi.fn()
    setupPwa({ container, onUpdateReady, reload: vi.fn() })
    await flushPromises()

    registration.emit('updatefound')
    expect(onUpdateReady).not.toHaveBeenCalled()
    installing.setState('installed')
    registration.waiting = installing
    expect(onUpdateReady).toHaveBeenCalledTimes(1)
  })

  it('reports registration errors instead of throwing', async () => {
    const container = fakeContainer(fakeRegistration())
    container.register.mockRejectedValueOnce(new Error('no sw scope'))
    const onError = vi.fn()
    expect(() => setupPwa({ container, onError })).not.toThrow()
    await flushPromises()
    expect(onError).toHaveBeenCalledTimes(1)
  })

  it('returns null without service-worker support and stops listening after dispose', async () => {
    expect(setupPwa({ container: null })).toBeNull()

    const container = fakeContainer(fakeRegistration())
    const reload = vi.fn()
    const handle = setupPwa({ container, reload })
    await flushPromises()
    handle?.dispose()
    container.emit('controllerchange')
    expect(reload).not.toHaveBeenCalled()
  })
})

/* ------------------------------- manifest -------------------------------- */

describe('PWA install assets', () => {
  const manifest = JSON.parse(fs.readFileSync(path.join(webRoot, 'public/manifest.webmanifest'), 'utf8'))

  it('has the installable manifest fields', () => {
    expect(manifest.name).toBe('Agent Groups')
    expect(manifest.short_name).toBe('Agent Groups')
    expect(manifest.start_url).toBe('/')
    expect(manifest.scope).toBe('/')
    expect(manifest.display).toBe('standalone')
    expect(manifest.theme_color).toMatch(/^#[0-9a-f]{6}$/i)
    expect(manifest.background_color).toMatch(/^#[0-9a-f]{6}$/i)
  })

  it('ships 192/512 icons that exist on disk', () => {
    const sizes = manifest.icons.map((icon: { sizes: string }) => icon.sizes)
    expect(sizes).toEqual(expect.arrayContaining(['192x192', '512x512']))
    for (const icon of manifest.icons as Array<{ src: string; type: string }>) {
      expect(icon.type).toBe('image/png')
      expect(fs.existsSync(path.join(webRoot, 'public', icon.src.replace(/^\//, '')))).toBe(true)
    }
  })

  it('links the manifest from index.html with a theme color', () => {
    const html = fs.readFileSync(path.join(webRoot, 'index.html'), 'utf8')
    expect(html).toContain('rel="manifest" href="/manifest.webmanifest"')
    expect(html).toContain('name="theme-color"')
    expect(html).toContain('apple-touch-icon')
  })
})

/* --------------------------- service worker ------------------------------ */

class FakeResponse {
  body: string
  status: number
  ok: boolean
  headers: Record<string, string>
  constructor(body = '', init: { status?: number; headers?: Record<string, string> } = {}) {
    this.body = body
    this.status = init.status ?? 200
    this.ok = this.status >= 200 && this.status < 300
    this.headers = init.headers ?? {}
  }
  clone() {
    return new FakeResponse(this.body, { status: this.status, headers: this.headers })
  }
  async text() {
    return this.body
  }
}

class FakeRequest {
  url: string
  method: string
  mode: string
  headers: { get: (name: string) => string | null }
  constructor(url: string, init: { method?: string; mode?: string; headers?: Record<string, string> } = {}) {
    this.url = String(url)
    this.method = init.method ?? 'GET'
    this.mode = init.mode ?? 'cors'
    this.headers = { get: (name: string) => init.headers?.[name.toLowerCase()] ?? null }
  }
}

interface SwHarness {
  listeners: Record<string, Array<(event: Record<string, unknown>) => void>>
  self: { skipWaiting: ReturnType<typeof vi.fn>; clients: { claim: ReturnType<typeof vi.fn> } }
  fetch: ReturnType<typeof vi.fn>
  caches: Map<string, Map<string, FakeResponse>>
  run: (type: string, event?: Record<string, unknown>) => Promise<{ response?: FakeResponse; respondWith: ReturnType<typeof vi.fn>; fetchCalls: number }>
}

function createSwHarness(): SwHarness {
  const listeners: SwHarness['listeners'] = {}
  const cacheStore = new Map<string, Map<string, FakeResponse>>()
  const self = {
    addEventListener: (type: string, listener: (event: Record<string, unknown>) => void) => {
      ;(listeners[type] ??= []).push(listener)
    },
    location: new URL('http://localhost/'),
    clients: { claim: vi.fn(async () => undefined) },
    skipWaiting: vi.fn(async () => undefined),
  }
  const fetch = vi.fn(async (input: FakeRequest | string) => {
    const url = typeof input === 'string' ? input : input.url
    if (url.endsWith('/offline.html')) return new FakeResponse('<html>offline page</html>')
    return new FakeResponse(`cached:${url}`)
  })
  const caches = {
    open: async (name: string) => {
      let entries = cacheStore.get(name)
      if (!entries) {
        entries = new Map()
        cacheStore.set(name, entries)
      }
      const cache = entries
      return {
        add: async (request: FakeRequest) => {
          cache.set(request.url, (await fetch(request)) as FakeResponse)
        },
        match: async (request: FakeRequest | string) => cache.get(typeof request === 'string' ? request : request.url),
        put: async (request: FakeRequest, response: FakeResponse) => {
          cache.set(request.url, response)
        },
      }
    },
    keys: async () => [...cacheStore.keys()],
    delete: async (name: string) => cacheStore.delete(name),
  }

  const source = fs.readFileSync(path.join(webRoot, 'public/sw.js'), 'utf8')
  new Function('self', 'caches', 'fetch', 'Request', 'Response', 'URL', source)(
    self,
    caches,
    fetch,
    FakeRequest,
    FakeResponse,
    URL,
  )

  async function run(type: string, event: Record<string, unknown> = {}) {
    const waits: Promise<unknown>[] = []
    const responses: Promise<unknown>[] = []
    const respondWith = vi.fn((promise: Promise<unknown>) => responses.push(promise))
    const full = {
      ...event,
      waitUntil: (promise: Promise<unknown>) => waits.push(promise),
      respondWith,
    }
    for (const listener of listeners[type] ?? []) listener(full)
    await Promise.allSettled(waits)
    const response = responses.length ? ((await responses[0]) as FakeResponse) : undefined
    return { response, respondWith, fetchCalls: fetch.mock.calls.length }
  }

  return { listeners, self, fetch, caches: cacheStore, run }
}

function request(url: string, init: { method?: string; mode?: string; headers?: Record<string, string> } = {}) {
  return new FakeRequest(url, init)
}

describe('service worker caching policy', () => {
  it('precaches the offline page and only static shell files', async () => {
    const sw = createSwHarness()
    await sw.run('install')
    const cache = sw.caches.get('ag-static-v1')
    expect(cache).toBeTruthy()
    expect([...cache!.keys()].some((key) => key.endsWith('/offline.html'))).toBe(true)
    expect([...cache!.keys()].some((key) => key.includes('/api/'))).toBe(false)
  })

  it('never intercepts or caches API, SSE, MCP, authenticated or non-GET requests', async () => {
    const sw = createSwHarness()
    for (const [url, init] of [
      ['http://localhost/api/v1/meta', {}],
      ['http://localhost/events', {}],
      ['http://localhost/private/download', {}],
      ['http://localhost/assets/app.js?token=example', {}],
      ['http://localhost/mcp', {}],
      ['http://localhost/assets/app.js', { headers: { authorization: 'Bearer secret' } }],
      ['http://localhost/assets/app.js', { method: 'POST' }],
      ['https://cdn.example.com/lib.js', {}],
    ] as const) {
      const { respondWith } = await sw.run('fetch', { request: request(url, init) })
      expect(respondWith).not.toHaveBeenCalled()
    }
    expect(sw.fetch).not.toHaveBeenCalled()
  })

  it('caches same-origin static assets at runtime', async () => {
    const sw = createSwHarness()
    const { response, respondWith } = await sw.run('fetch', { request: request('http://localhost/assets/app-1.js') })
    expect(respondWith).toHaveBeenCalledTimes(1)
    expect(response?.body).toBe('cached:http://localhost/assets/app-1.js')
    expect(sw.caches.get('ag-static-v1')?.has('http://localhost/assets/app-1.js')).toBe(true)
  })

  it('serves the cached offline page when a navigation cannot reach the hub', async () => {
    const sw = createSwHarness()
    await sw.run('install')
    sw.fetch.mockRejectedValueOnce(new Error('offline'))
    const { response, respondWith } = await sw.run('fetch', {
      request: request('http://localhost/leaders', { mode: 'navigate' }),
    })
    expect(respondWith).toHaveBeenCalledTimes(1)
    expect(response?.body).toContain('offline page')
  })

  it('deletes older versioned caches on activate and claims clients', async () => {
    const sw = createSwHarness()
    sw.caches.set('ag-static-v0', new Map())
    sw.caches.set('unrelated-cache', new Map())
    await sw.run('activate')
    expect(sw.caches.has('ag-static-v0')).toBe(false)
    expect(sw.caches.has('unrelated-cache')).toBe(true)
    expect(sw.self.clients.claim).toHaveBeenCalledTimes(1)
  })

  it('only skips waiting when the page asks for it', async () => {
    const sw = createSwHarness()
    await sw.run('install')
    expect(sw.self.skipWaiting).not.toHaveBeenCalled()
    await sw.run('message', { data: { type: 'SKIP_WAITING' } })
    expect(sw.self.skipWaiting).toHaveBeenCalledTimes(1)
  })
})
