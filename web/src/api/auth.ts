import { ref } from 'vue'

/**
 * Boss access token plumbing (D3 §3.1).
 *
 * Flow: the hub prints an access URL once (`http://127.0.0.1:4517/?token=...`).
 * We move the token into sessionStorage and immediately strip it from the
 * address bar with history.replaceState, so refresh/back never re-exposes it.
 */

const TOKEN_KEY = 'ag.boss.token'

function readStorage(): string {
  try {
    return sessionStorage.getItem(TOKEN_KEY) ?? ''
  } catch {
    return ''
  }
}

function writeStorage(value: string): void {
  try {
    if (value) sessionStorage.setItem(TOKEN_KEY, value)
    else sessionStorage.removeItem(TOKEN_KEY)
  } catch {
    // Private mode with sessionStorage disabled: keep the in-memory token only.
  }
}

export const authToken = ref(readStorage())

/**
 * Handles the first-load `?token=` URL parameter. Returns true when a token was
 * picked up from the URL.
 */
export function bootstrapTokenFromUrl(): boolean {
  try {
    const url = new URL(window.location.href)
    const raw = url.searchParams.get('token')
    if (!raw) return false
    const token = raw.trim()
    url.searchParams.delete('token')
    const cleaned = `${url.pathname}${url.search}${url.hash}`
    window.history.replaceState(window.history.state, '', cleaned || '/')
    if (token) {
      setAuthToken(token)
      return true
    }
  } catch {
    return false
  }
  return false
}

export function setAuthToken(token: string): void {
  authToken.value = token.trim()
  writeStorage(authToken.value)
}

export function clearAuthToken(): void {
  authToken.value = ''
  writeStorage('')
}

/** Access URL to show/copy on the settings page. */
export function accessUrl(token: string = authToken.value): string {
  try {
    const url = new URL(window.location.origin + '/')
    if (token) url.searchParams.set('token', token)
    return url.toString()
  } catch {
    return token
  }
}

/** Masked token for read-only display; never render the whole secret. */
export function maskedToken(token: string = authToken.value): string {
  if (!token) return '未设置'
  if (token.length <= 8) return `${token.slice(0, 2)}⋯`
  return `${token.slice(0, 4)}⋯${token.slice(-4)}`
}
