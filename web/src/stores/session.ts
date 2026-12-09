import { ref } from 'vue'
import { defineStore } from 'pinia'
import { bootstrapTokenFromUrl, clearAuthToken, authToken, setAuthToken } from '../api/auth'
import { errorMessage, ApiError } from '../api/client'
import { useMetaStore } from './meta'

export type SessionPhase = 'boot' | 'gate' | 'verifying' | 'ready'

/**
 * Access-token session (D3 §3.1, Stage 1 access.md):
 * - `?token=` → sessionStorage → history.replaceState;
 * - gate shown when there is no token or the token was rejected;
 * - a verified token unlocks the app shell.
 */
export const useSessionStore = defineStore('session', () => {
  const phase = ref<SessionPhase>('boot')
  const token = ref(authToken.value)
  const gateError = ref('')
  const metaStore = useMetaStore()

  function syncToken(): void {
    token.value = authToken.value
  }

  async function verify(): Promise<boolean> {
    if (!token.value) {
      phase.value = 'gate'
      return false
    }
    phase.value = 'verifying'
    gateError.value = ''
    const meta = await metaStore.load(true)
    if (meta) {
      phase.value = 'ready'
      return true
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
    return verify()
  }

  /** Gate submit or "re-enter token". */
  async function submitToken(raw: string): Promise<boolean> {
    const value = raw.trim()
    if (!value) return false
    setAuthToken(value)
    syncToken()
    return verify()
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
