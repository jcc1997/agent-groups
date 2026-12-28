/**
 * Shared `#hash` anchor waiting and scrolling (T5).
 *
 * A hash target may appear only after first-screen data loads (task rows,
 * playbook headings, board nodes, room messages, leader config). Wait up to
 * `timeoutMs` (default 3s) for it to enter the DOM, then scroll once. Repeated
 * calls for the same element in quick succession are deduped so the router
 * scrollBehavior, page-level watchers and the page_router executor never fight
 * or scroll twice.
 */

export const HASH_TARGET_TIMEOUT_MS = 3000
export const HASH_TARGET_POLL_MS = 25
const SCROLL_DEDUPE_MS = 200

export interface WaitForHashTargetOptions {
  timeoutMs?: number
  intervalMs?: number
  root?: ParentNode | null
  signal?: AbortSignal
}

export interface ScrollElementOptions {
  behavior?: ScrollBehavior
  block?: ScrollLogicalPosition
  inline?: ScrollLogicalPosition
  dedupeMs?: number
}

export interface ScrollToHashOptions extends WaitForHashTargetOptions, ScrollElementOptions {}

/** Decode a `#hash` (accepts with or without the leading `#`). */
export function hashTargetId(hash: string): string {
  const raw = (hash ?? '').trim()
  const withoutHash = raw.startsWith('#') ? raw.slice(1) : raw
  if (!withoutHash) return ''
  try {
    return decodeURIComponent(withoutHash)
  } catch {
    return withoutHash
  }
}

/** Find an anchor by exact id, optionally constrained to a subtree. */
export function findHashTarget(
  id: string,
  root?: ParentNode | null,
): HTMLElement | null {
  if (!id || typeof document === 'undefined') return null
  const direct = document.getElementById(id)
  if (direct && (!root || root === document || root.contains(direct))) return direct
  if (root && 'querySelectorAll' in root) {
    try {
      const candidates = Array.from(root.querySelectorAll<HTMLElement>('[id]'))
      const match = candidates.find((element) => element.id === id)
      if (match) return match
    } catch {
      // Detached / non-queryable root: fall through.
    }
  }
  return null
}

/** Wait until the hash target exists in the DOM (or the timeout elapses). */
export async function waitForHashTarget(
  hash: string,
  options: WaitForHashTargetOptions = {},
): Promise<HTMLElement | null> {
  const id = hashTargetId(hash)
  if (!id) return null
  const immediate = findHashTarget(id, options.root)
  if (immediate) return immediate
  const timeoutMs = Math.max(0, options.timeoutMs ?? HASH_TARGET_TIMEOUT_MS)
  if (timeoutMs === 0) return null
  if (typeof window === 'undefined') return null
  if (options.signal?.aborted) return null
  const intervalMs = Math.max(1, options.intervalMs ?? HASH_TARGET_POLL_MS)

  return new Promise<HTMLElement | null>((resolve) => {
    let settled = false
    let timer: number | null = null
    const deadline = Date.now() + timeoutMs

    const finish = (element: HTMLElement | null): void => {
      if (settled) return
      settled = true
      if (timer !== null && typeof window !== 'undefined') window.clearTimeout(timer)
      options.signal?.removeEventListener('abort', onAbort)
      resolve(element)
    }
    const onAbort = (): void => finish(null)
    const tick = (): void => {
      if (settled) return
      if (typeof window === 'undefined' || typeof document === 'undefined') {
        // The DOM was torn down while waiting (test teardown / navigation away).
        finish(null)
        return
      }
      if (options.signal?.aborted) {
        finish(null)
        return
      }
      const found = findHashTarget(id, options.root)
      if (found) {
        finish(found)
        return
      }
      const remaining = deadline - Date.now()
      if (remaining <= 0) {
        finish(null)
        return
      }
      timer = window.setTimeout(tick, Math.min(intervalMs, remaining))
    }
    options.signal?.addEventListener('abort', onAbort)
    timer = window.setTimeout(tick, Math.min(intervalMs, timeoutMs))
  })
}

const lastScrolledAt = new WeakMap<Element, number>()

/**
 * Scroll an element into view once. Returns `true` when this call performed
 * the scroll, `false` when the same element was already scrolled recently.
 */
export function scrollElementIntoView(
  target: Element,
  options: ScrollElementOptions = {},
): boolean {
  const dedupeMs = options.dedupeMs ?? SCROLL_DEDUPE_MS
  const now = Date.now()
  const last = lastScrolledAt.get(target)
  if (last !== undefined && now - last < dedupeMs) return false
  lastScrolledAt.set(target, now)
  const element = target as HTMLElement
  if (typeof element.scrollIntoView === 'function') {
    try {
      const scrollOptions: ScrollIntoViewOptions = {
        behavior: options.behavior ?? 'auto',
        block: options.block ?? 'start',
      }
      if (options.inline) scrollOptions.inline = options.inline
      element.scrollIntoView(scrollOptions)
    } catch {
      // Some test/jsdom environments accept but cannot perform scrolling.
    }
  }
  return true
}

/**
 * Wait for `#hash` to appear (up to timeout) and scroll to it once.
 * Returns true when the anchor exists, false on timeout/missing hash.
 */
export async function scrollToHash(
  hash: string,
  options: ScrollToHashOptions = {},
): Promise<boolean> {
  const target = await waitForHashTarget(hash, options)
  if (!target) return false
  scrollElementIntoView(target, options)
  return true
}

/** Scroll the app's main scroll container (or window) back to top. */
export function scrollMainToTop(): void {
  if (typeof document === 'undefined') return
  const main = document.querySelector<HTMLElement>('.main')
  if (main) main.scrollTop = 0
}
