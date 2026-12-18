import { ref } from 'vue'
import { defineStore } from 'pinia'
import { bootstrapTokenFromUrl, clearAuthToken, authToken, setAuthToken } from '../api/auth'
import { errorMessage, ApiError } from '../api/client'
import { useMetaStore } from './meta'

export type SessionPhase = 'boot' | 'gate' | 'verifying' | 'ready'
export type VerifySource = 'boot' | 'gate'

/**
 * Boot verification retries on transient failures (hub restarting/deploying
 * returns network errors or 5xx). A hub restart takes ~10s (systemd stop
 * timeout), so keep trying long enough for it to come back before falling
 * back to the token gate. Auth failures (401) clear the token via
 * onUnauthorized and never retry.
 */
const VERIFY_RETRY_DELAYS_MS = [400, 800, 1200, 2000, 3000, 4000, 5000]

/**
 * Access-token session (D3 §3.1, Stage 1 access.md):
 * - `?token=` → localStorage (sessionStorage mirror) → history.replaceState;
 * - gate shown when there is no token or the token was rejected;
 * - a verified token unlocks the app shell.
 */
export const useSessionStore = defineStore('session', () => {
  const phase = ref<SessionPhase>('boot')
  const verifySource = ref<VerifySource>('boot')
  const token = ref(authToken.value)
  const gateError = ref('')
  const metaStore = useMetaStore()

  function syncToken(): void {
    token.value = authToken.value
  }

  async function verify(source: VerifySource = 'boot'): Promise<boolean> {
    verifySource.value = source
    if (!token.value) {
      phase.value = 'gate'
      return false
    }
    phase.value = 'verifying'
    gateError.value = ''
    for (let attempt = 0; ; attempt++) {
      const meta = await metaStore.load(true)
      if (meta) {
        phase.value = 'ready'
        return true
      }
      // A 401/TOKEN_REVOKED clears the stored token via onUnauthorized before
      // load() rejects: that is a real auth failure, show the gate.
      if (!authToken.value) {
        phase.value = 'gate'
        return false
      }
      // Gate submits report failures immediately; boot retries transient
      // failures (hub restarting) while keeping the verified session.
      if (source === 'gate' || attempt >= VERIFY_RETRY_DELAYS_MS.length) break
      await new Promise((resolve) => window.setTimeout(resolve, VERIFY_RETRY_DELAYS_MS[attempt]))
      if (!authToken.value) {
        phase.value = 'gate'
        return false
      }
    }
    phase.value = 'gate'
    gateError.value = metaStore.error || '无法验证访问 token，请确认 hub 正在运行。'
    return false
  }

  /** App boot: pick up the URL token, then verify it against /meta. */
  async function bootstrap(): Promise<boolean> {
    bootstrapTokenFromUrl()
    syncToken()
    if (!token.value) {
      phase.value = 'gate'
      return false
    }
    return verify('boot')
  }

  /** Gate submit or "re-enter token". */
  async function submitToken(raw: string): Promise<boolean> {
    const value = raw.trim()
    if (!value) return false
    setAuthToken(value)
    syncToken()
    return verify('gate')
  }

  /** 401 / TOKEN_REVOKED handling from the API client or SSE stream. */
  function handleUnauthorized(error: unknown): void {
    clearAuthToken()
    syncToken()
    metaStore.reset()
    phase.value = 'gate'
    gateError.value =
      error instanceof ApiError && error.code === 'TOKEN_REVOKED'
        ? '访问已失效，请使用新的访问链接。'
        : '访问已失效，请使用新的访问链接。'
  }

  /** Called after POST /token/rotate succeeds: old token is already invalid. */
  function replaceToken(next: string): void {
    setAuthToken(next)
    syncToken()
  }

  function errorText(error: unknown): string {
    return errorMessage(error)
  }

  return {
    phase,
    verifySource,
    token,
    gateError,
    bootstrap,
    submitToken,
    verify,
    handleUnauthorized,
    replaceToken,
    errorText,
    syncToken,
  }
})
