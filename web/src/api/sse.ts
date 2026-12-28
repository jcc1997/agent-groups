import { ApiError, notifyUnauthorized } from './client'
import { authToken } from './auth'
import { asRecord, pick, pickString } from './normalize'
import type { SseEvent } from './types'

/**
 * SSE over `fetch` + ReadableStream (D3 §3.3 / D6 §7.3).
 *
 * Why not EventSource: it cannot set an Authorization header, and the hub only
 * authenticates bearer tokens. The connection therefore owns:
 * - resume with `Last-Event-ID` header + `?after=` query parameter;
 * - exponential backoff with jitter on EOF/network errors;
 * - heartbeat comment frames (`: ping`) are ignored.
 */

export type SseState = 'idle' | 'connecting' | 'live' | 'reconnecting' | 'offline' | 'unauthorized'

export interface SseConnectionOptions {
  path?: string
  /** Per-page-instance memory id sent as ?viewId on initial and every reconnect. */
  viewId?: string
  onEvent: (event: SseEvent) => void
  onState: (state: SseState, attempt: number) => void
}

const MAX_BACKOFF_MS = 15_000
const BASE_BACKOFF_MS = 500
/**
 * A connection counts as healthy only after it delivered an event or stayed
 * open this long. Resetting the backoff merely because the HTTP handshake
 * succeeded would let a flapping stream retry at the base delay forever.
 */
const STABLE_CONNECTION_MS = 10_000

export class SseConnection {
  private readonly path: string
  private readonly viewId?: string
  private readonly onEvent: SseConnectionOptions['onEvent']
  private readonly onState: SseConnectionOptions['onState']

  private controller: AbortController | null = null
  private retryTimer: number | null = null
  private stopped = true
  private attempt = 0
  private lastEventId?: string
  private baseBackoff = BASE_BACKOFF_MS
  private buffer = ''
  private openedAt = 0
  private deliveredEvent = false

  constructor(options: SseConnectionOptions) {
    this.path = options.path ?? '/api/v1/events'
    this.viewId = options.viewId
    this.onEvent = options.onEvent
    this.onState = options.onState
  }

  start(): void {
    if (!this.stopped) return
    this.stopped = false
    this.connect()
  }

  stop(): void {
    this.stopped = true
    this.clearRetryTimer()
    this.controller?.abort()
    this.controller = null
    this.openedAt = 0
    this.deliveredEvent = false
    this.onState('idle', 0)
  }

  /** Manual "retry now" from the connection banner. */
  restart(): void {
    this.stop()
    this.attempt = 0
    this.startedReset()
  }

  private startedReset(): void {
    this.stopped = false
    this.connect()
  }

  getLastEventId(): string | undefined {
    return this.lastEventId
  }

  private clearRetryTimer(): void {
    if (this.retryTimer !== null) {
      window.clearTimeout(this.retryTimer)
      this.retryTimer = null
    }
  }

  /** The current connection proved itself: an event arrived or it stayed up. */
  private connectionStable(): boolean {
    if (this.deliveredEvent) return true
    return this.openedAt > 0 && Date.now() - this.openedAt >= STABLE_CONNECTION_MS
  }

  private scheduleReconnect(): void {
    if (this.stopped) return
    this.attempt += 1
    const backoff = Math.min(this.baseBackoff * 2 ** (this.attempt - 1), MAX_BACKOFF_MS)
    const jitter = Math.random() * 250
    this.onState('reconnecting', this.attempt)
    this.retryTimer = window.setTimeout(() => {
      this.retryTimer = null
      if (this.stopped) return
      this.connect()
    }, backoff + jitter)
  }

  private async connect(): Promise<void> {
    const controller = new AbortController()
    this.controller = controller
    this.buffer = ''
    if (this.attempt > 0) this.onState('reconnecting', this.attempt)
    else this.onState('connecting', 0)

    const headers: Record<string, string> = {
      Accept: 'text/event-stream',
      'Cache-Control': 'no-cache',
    }
    if (authToken.value) headers.Authorization = `Bearer ${authToken.value}`
    if (this.lastEventId) headers['Last-Event-ID'] = this.lastEventId

    // The hub accepts ?after= as the Last-Event-ID fallback. The bearer token
    // travels only in the Authorization header above: never put it in the URL
    // query string (it would leak into proxy/access logs and browser history).
    const params = new URLSearchParams()
    params.set('after', this.lastEventId ?? '0')
    if (this.viewId) params.set('viewId', this.viewId)
    const query = `?${params.toString()}`

    try {
      const response = await fetch(`${this.path}${query}`, {
        method: 'GET',
        headers,
        signal: controller.signal,
        cache: 'no-store',
      })

      // Auth failures are terminal: retrying with the same rejected token
      // would only loop. The connection banner offers a manual retry after
      // the boss updates the token / access link.
      if (response.status === 401 || response.status === 403) {
        const unauthorized = response.status === 401
        const error = new ApiError(
          unauthorized ? 'UNAUTHORIZED' : 'FORBIDDEN',
          'SSE 连接鉴权失败',
          { status: response.status },
        )
        if (unauthorized) notifyUnauthorized(error)
        if (response.body) void response.body.cancel().catch(() => {})
        this.stopped = true
        this.onState('unauthorized', 0)
        return
      }
      if (!response.ok || !response.body) {
        throw new Error(`events stream unavailable (HTTP ${response.status})`)
      }

      // Do not reset the backoff here: a handshake that immediately ends
      // (flapping) must keep backing off. The attempt is reset only once the
      // connection delivered an event or lived past STABLE_CONNECTION_MS.
      this.openedAt = Date.now()
      this.deliveredEvent = false
      this.onState('live', 0)

      const reader = response.body.getReader()
      const decoder = new TextDecoder()
      for (;;) {
        const { done, value } = await reader.read()
        if (done) break
        this.consume(decoder.decode(value, { stream: true }))
      }
      throw new Error('events stream ended')
    } catch (cause) {
      // stop() already published idle. A late abort must not overwrite
      // the offline state or a newer connection's status.
      if (this.stopped || controller.signal.aborted) return
      const detail = cause instanceof Error ? cause.message : String(cause)
      if (detail.includes('401')) {
        this.stopped = true
        this.onState('unauthorized', 0)
        return
      }
      if (this.connectionStable()) this.attempt = 0
      this.scheduleReconnect()
    } finally {
      if (this.controller === controller) this.controller = null
    }
  }

  private consume(chunk: string): void {
    this.buffer += chunk.replace(/\r\n/g, '\n').replace(/\r/g, '\n')
    let boundary = this.buffer.indexOf('\n\n')
    while (boundary !== -1) {
      const block = this.buffer.slice(0, boundary)
      this.buffer = this.buffer.slice(boundary + 2)
      this.handleBlock(block)
      boundary = this.buffer.indexOf('\n\n')
    }
    // Defensive: never let a malformed stream grow without bound.
    if (this.buffer.length > 2_000_000) this.buffer = ''
  }

  private handleBlock(block: string): void {
    let data = ''
    let eventName = ''
    let id: string | undefined

    for (const line of block.split('\n')) {
      if (!line || line.startsWith(':')) continue
      const colon = line.indexOf(':')
      const field = colon === -1 ? line : line.slice(0, colon)
      let value = colon === -1 ? '' : line.slice(colon + 1)
      if (value.startsWith(' ')) value = value.slice(1)

      if (field === 'data') data += (data ? '\n' : '') + value
      else if (field === 'event') eventName = value
      else if (field === 'id') {
        if (value) id = value
      } else if (field === 'retry') {
        const parsed = Number(value)
        if (Number.isFinite(parsed) && parsed >= 200) this.baseBackoff = parsed
      }
    }

    if (!data && !eventName) {
      // An id-only block is still a cursor update (SSE spec), but emits nothing.
      if (id !== undefined) this.lastEventId = id
      return
    }
    let payload: Record<string, unknown> = {}
    if (data) {
      try {
        payload = asRecord(JSON.parse(data))
      } catch {
        // Drop the malformed frame WITHOUT advancing the cursor: a reconnect
        // would otherwise resume past the message this frame carried.
        return
      }
    }
    if (id !== undefined) this.lastEventId = id

    const nested = asRecord(pick(payload, 'data'))
    const type = pickString(payload, 'type') ?? eventName ?? 'message'
    this.deliveredEvent = true
    this.onEvent({
      // No-id directed frames (ui.navigate) must not borrow/advance the cursor:
      // keep their event id undefined so Last-Event-ID stays untouched.
      id,
      type,
      ts: pickString(payload, 'ts', 'time', 'createdAt', 'created_at'),
      data: Object.keys(nested).length ? nested : payload,
    })
  }
}
