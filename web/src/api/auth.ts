import { ref } from 'vue'

/**
 * Boss access token plumbing (D3 §3.1).
 *
 * Flow: the hub prints an access URL once (`https://.../?token=...`).
 * We move the token into localStorage and immediately strip it from the
 * address bar with history.replaceState, so refresh/back never re-exposes it.
 * localStorage keeps the login across tabs and browser restarts (a hub restart
 * or deploy must not look like a lost/rotated token); sessionStorage remains a
 * mirror/fallback for environments where localStorage is unavailable and for
 * tabs that still hold a pre-upgrade session token.
 */

const TOKEN_KEY = 'ag.boss.token'

function readStorage(): string {
  try {
    const fromLocal = localStorage.getItem(TOKEN_KEY)
    if (fromLocal) return fromLocal
  } catch {
    // localStorage disabled: fall back to the session mirror below.
  }
  try {
    const fromSession = sessionStorage.getItem(TOKEN_KEY)
    if (fromSession) {
      // Migrate a tab holding a pre-upgrade session-only token.
      try {
        localStorage.setItem(TOKEN_KEY, fromSession)
      } catch {
        // keep using sessionStorage when localStorage is unavailable.
      }
      return fromSession
    }
  } catch {
    // sessionStorage unavailable.
  }
  return ''
}

function writeStorage(value: string): void {
  try {
    if (value) localStorage.setItem(TOKEN_KEY, value)
    else localStorage.removeItem(TOKEN_KEY)
  } catch {
    // Private mode with localStorage disabled: sessionStorage mirror below.
  }
  try {
    if (value) sessionStorage.setItem(TOKEN_KEY, value)
    else sessionStorage.removeItem(TOKEN_KEY)
  } catch {
    // Storage disabled: keep the in-memory token only.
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
  const rejected = authToken.value
  authToken.value = ''
  // Only drop a stored token that is the one that failed: another tab may have
  // rotated to a newer token in the meantime, and that must survive.
  try {
    const stored = localStorage.getItem(TOKEN_KEY)
    if (stored !== null && (!rejected || stored === rejected)) localStorage.removeItem(TOKEN_KEY)
  } catch {
    // ignore
  }
  try {
    const stored = sessionStorage.getItem(TOKEN_KEY)
    if (stored !== null && (!rejected || stored === rejected)) sessionStorage.removeItem(TOKEN_KEY)
  } catch {
    // ignore
  }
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
