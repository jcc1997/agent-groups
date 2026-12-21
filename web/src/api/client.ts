import { authToken } from './auth'

/**
 * Boss API client (D3 §3.1).
 *
 * - `Authorization: Bearer <token>` on every call;
 * - envelope `{ok:true,data}` / `{ok:false,error}` mapped to `ApiError`;
 * - write calls accept `clientRequestId` for idempotent retries;
 * - per-request timeout via AbortController.
 */

export type ApiErrorCode =
  | 'BAD_ARG'
  | 'UNAUTHORIZED'
  | 'TOKEN_REVOKED'
  | 'FORBIDDEN'
  | 'NOT_FOUND'
  | 'CONFLICT'
  | 'ROOM_CLOSED'
  | 'NOT_CAUGHT_UP'
  | 'ASYNC_BUSY'
  | 'RATE_LIMITED'
  | 'TOOL_FAILED'
  | 'RUNTIME_UNAVAILABLE'
  | 'RUNTIME_VERSION_UNSUPPORTED'
  | 'PROTOCOL_MISMATCH'
  | 'SECRETARY_NOT_CREATED'
  | 'SECRETARY_EXISTS'
  | 'SECRETARY_REQUIRED'
  | 'SECRETARY_UNDELETABLE'
  | 'MEETING_STATE_CONFLICT'
  | 'MEETING_PARTICIPANT_INVALID'
  | 'NODE_OFFLINE'
  | 'NODE_IMMUTABLE'
  | 'AGENT_NOT_RUNNING'
  | 'INTERNAL'
  | 'NETWORK'
  | 'TIMEOUT'
  | 'BAD_RESPONSE'
  | string

export interface ApiErrorPayload {
  code?: string
  message?: string
  hint?: string
  retryable?: boolean
  details?: unknown
}

export class ApiError extends Error {
  readonly code: ApiErrorCode
  readonly status: number
  readonly hint?: string
  readonly retryable: boolean
  readonly details?: unknown

  constructor(code: ApiErrorCode, message: string, init: { status?: number; hint?: string; retryable?: boolean; details?: unknown } = {}) {
    super(message)
    this.name = 'ApiError'
    this.code = code
    this.status = init.status ?? 0
    this.hint = init.hint
    this.retryable = init.retryable ?? false
    this.details = init.details
  }
}

const DEFAULT_TIMEOUT_MS = 20_000

type QueryValue = string | number | boolean | null | undefined
export type Query = Record<string, QueryValue>

export interface RequestOptions {
  query?: Query
  body?: unknown
  timeoutMs?: number
  signal?: AbortSignal
}

interface Envelope {
  ok?: boolean
  data?: unknown
  error?: ApiErrorPayload
}

type UnauthorizedListener = (error: ApiError) => void
const unauthorizedListeners = new Set<UnauthorizedListener>()

/** Subscribed by the session store; fired on 401/TOKEN_REVOKED. */
export function onUnauthorized(listener: UnauthorizedListener): () => void {
  unauthorizedListeners.add(listener)
  return () => unauthorizedListeners.delete(listener)
}

export function notifyUnauthorized(error: ApiError): void {
  for (const listener of unauthorizedListeners) listener(error)
}

function buildQuery(query?: Query): string {
  if (!query) return ''
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(query)) {
    if (value === undefined || value === null || value === '') continue
    params.set(key, String(value))
  }
  const encoded = params.toString()
  return encoded ? `?${encoded}` : ''
}

function retryableByStatus(status: number): boolean {
  return status === 408 || status === 429 || status >= 500
}

function toApiError(status: number, payload: Envelope): ApiError {
  const error = payload.error ?? {}
  const code = error.code ?? (status === 401 ? 'UNAUTHORIZED' : status >= 500 ? 'INTERNAL' : 'BAD_RESPONSE')
  return new ApiError(code, error.message ?? `请求失败（HTTP ${status}）`, {
    status,
    hint: error.hint,
    retryable: error.retryable ?? retryableByStatus(status),
    details: error.details,
  })
}

function networkError(cause: unknown): ApiError {
  const message = cause instanceof Error ? cause.message : String(cause)
  return new ApiError('NETWORK', '无法连接到本地 hub。请确认 agent-groups hub 正在运行。', {
    hint: message,
    retryable: true,
  })
}

function timeoutError(): ApiError {
  return new ApiError('TIMEOUT', '请求超时，hub 暂时没有响应。', { retryable: true })
}

/** One API round-trip; returns the unwrapped `data` payload. */
export async function request<T>(method: string, path: string, options: RequestOptions = {}): Promise<T> {
  const controller = new AbortController()
  const timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS
  const timer = window.setTimeout(() => controller.abort(), timeoutMs)
  const onOutsideAbort = () => controller.abort()
  options.signal?.addEventListener('abort', onOutsideAbort)

  const headers: Record<string, string> = { Accept: 'application/json' }
  if (authToken.value) headers.Authorization = `Bearer ${authToken.value}`

  let body: BodyInit | undefined
  if (options.body !== undefined) {
    if (typeof Blob !== 'undefined' && options.body instanceof Blob) {
      // Raw bytes (image upload): the blob carries its own content type.
      body = options.body
      headers['Content-Type'] = options.body.type || 'application/octet-stream'
    } else {
      headers['Content-Type'] = 'application/json'
      body = JSON.stringify(options.body)
    }
  }

  let response: Response
  try {
    response = await fetch(`/api/v1${path}${buildQuery(options.query)}`, {
      method,
      headers,
      body,
      signal: controller.signal,
      cache: 'no-store',
    })
  } catch (cause) {
    if (controller.signal.aborted && !options.signal?.aborted) throw timeoutError()
    throw networkError(cause)
  } finally {
    window.clearTimeout(timer)
    options.signal?.removeEventListener('abort', onOutsideAbort)
  }

  const raw = await response.text().catch(() => '')
  let payload: Envelope = {}
  if (raw) {
    try {
      payload = JSON.parse(raw) as Envelope
    } catch {
      if (response.ok) {
        throw new ApiError('BAD_RESPONSE', 'hub 返回了无法解析的响应。', { status: response.status })
      }
    }
  }

  if (!response.ok || payload.ok === false) {
    const error = toApiError(response.status, payload)
    if (error.code === 'UNAUTHORIZED' || error.code === 'TOKEN_REVOKED' || response.status === 401) {
      notifyUnauthorized(error)
    }
    throw error
  }
  return payload.data as T
}

/**
 * Authenticated binary download (chat images). An `<img src>` cannot attach
 * the bearer header, so callers fetch the bytes here and render an object URL.
 */
export async function requestBlob(
  path: string,
  options: { signal?: AbortSignal; timeoutMs?: number } = {},
): Promise<Blob> {
  const controller = new AbortController()
  const timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS
  const timer = window.setTimeout(() => controller.abort(), timeoutMs)
  const onOutsideAbort = () => controller.abort()
  options.signal?.addEventListener('abort', onOutsideAbort)

  const headers: Record<string, string> = { Accept: 'image/*,application/octet-stream' }
  if (authToken.value) headers.Authorization = `Bearer ${authToken.value}`

  let response: Response
  try {
    // Image bytes are immutable per id (ETag + long Cache-Control from the
    // hub), so let the browser HTTP cache serve a reload instead of re-downloading.
    response = await fetch(`/api/v1${path}`, {
      method: 'GET',
      headers,
      signal: controller.signal,
    })
  } catch (cause) {
    if (controller.signal.aborted && !options.signal?.aborted) throw timeoutError()
    throw networkError(cause)
  } finally {
    window.clearTimeout(timer)
    options.signal?.removeEventListener('abort', onOutsideAbort)
  }

  if (!response.ok) {
    const raw = await response.text().catch(() => '')
    let payload: Envelope = {}
    if (raw) {
      try {
        payload = JSON.parse(raw) as Envelope
      } catch {
        // A binary error body is not an envelope; keep the HTTP status.
      }
    }
    const error = toApiError(response.status, payload)
    if (error.code === 'UNAUTHORIZED' || error.code === 'TOKEN_REVOKED' || response.status === 401) {
      notifyUnauthorized(error)
    }
    throw error
  }
  return response.blob()
}

export const api = {
  request,
  get: <T>(path: string, options?: RequestOptions) => request<T>('GET', path, options),
  post: <T>(path: string, options?: RequestOptions) => request<T>('POST', path, options),
  patch: <T>(path: string, options?: RequestOptions) => request<T>('PATCH', path, options),
  delete: <T>(path: string, options?: RequestOptions) => request<T>('DELETE', path, options),
}

/** Stable idempotency key for one logical write (D3 §1.5). */
export function newClientRequestId(): string {
  try {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  } catch {
    // fall through
  }
  return `cr_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 10)}`
}

/** Human-readable one-liner; UI never shows stack traces or raw codes alone. */
export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === 'UNAUTHORIZED' || error.code === 'TOKEN_REVOKED') return '访问已失效，请使用新的访问链接。'
    return error.message || '请求失败，请重试。'
  }
  if (error instanceof Error) return error.message
  return '请求失败，请重试。'
}

export function isRetryable(error: unknown): boolean {
  return error instanceof ApiError ? error.retryable : true
}
