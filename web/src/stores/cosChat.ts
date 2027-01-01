import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

/**
 * CoS Chat window states (feedback #003 supersedes 039–041 / 137 / 174):
 * - `hidden`: the whole window is gone. Only the header 「-」 button enters
 *   this state, and it is persisted (localStorage) so a fully closed window
 *   stays closed across reloads until the Boss reopens it (topbar toggle /
 *   ⌘K / collapsed bar). Other interactions never hide the window.
 * - `collapsed`: the persistent input-only bar (常驻). It is the default on
 *   page entry and what clicking outside the window falls back to — even with
 *   an empty composer. Focusing/clicking it or a shortcut expands it.
 * - `open`: the full floating dialog.
 *
 * Page entry never auto-opens the full dialog (feedback 174); it only paints
 * the collapsed input bar unless the Boss closed the window with 「-」.
 *
 * Feedback 133: opening waits for the boss-room data (`setReady`). Requests
 * made while the data is still loading are remembered and applied once it is
 * ready, so the dialog never opens as an empty frame. `ready` defaults to true
 * so standalone store/topbar usage keeps its immediate behaviour.
 */
export type CosChatState = 'hidden' | 'collapsed' | 'open'

/** Persisted 「-」 close flag (feedback #003): '1' = fully closed. */
export const COS_CHAT_CLOSED_KEY = 'ag.cosChat.closed.v1'

function readClosed(): boolean {
  try {
    return typeof localStorage !== 'undefined' && localStorage.getItem(COS_CHAT_CLOSED_KEY) === '1'
  } catch {
    return false
  }
}

function writeClosed(closed: boolean): void {
  try {
    if (typeof localStorage === 'undefined') return
    if (closed) localStorage.setItem(COS_CHAT_CLOSED_KEY, '1')
    else localStorage.removeItem(COS_CHAT_CLOSED_KEY)
  } catch {
    // Private mode / storage disabled: the state still works in memory.
  }
}

export const useCosChatStore = defineStore('cosChat', () => {
  /** Persistent input bar by default; fully closed only when 「-」 was used. */
  const state = ref<CosChatState>(readClosed() ? 'hidden' : 'collapsed')
  const unreadCount = ref(0)
  /** Bumped whenever the window should expand and focus its input. */
  const focusNonce = ref(0)
  /** Data-readiness gate for opening (feedback 133). */
  const ready = ref(true)
  /** An open was requested while the data was not ready yet. */
  const pendingOpen = ref(false)
  let pendingFocus = false
  const pending = computed(() => pendingOpen.value)

  const open = computed(() => state.value === 'open')
  const collapsed = computed(() => state.value === 'collapsed')
  const visible = computed(() => state.value !== 'hidden')
  const hasUnread = computed(() => unreadCount.value > 0)
  const isOpen = computed(() => open.value)
  const unread = computed(() => unreadCount.value)

  function setState(next: CosChatState): void {
    state.value = next
    if (next === 'open') {
      unreadCount.value = 0
      writeClosed(false)
    } else if (next === 'hidden') {
      pendingOpen.value = false
      pendingFocus = false
    }
  }

  function applyPendingOpen(): void {
    if (!ready.value || !pendingOpen.value) return
    pendingOpen.value = false
    const focus = pendingFocus
    pendingFocus = false
    setState('open')
    if (focus) focusNonce.value += 1
  }

  /** Open now when the data is ready, otherwise remember the request. */
  function openWhenReady(focus: boolean): void {
    // Any explicit open cancels the persisted 「-」 closed state.
    writeClosed(false)
    if (!ready.value) {
      pendingOpen.value = true
      pendingFocus = pendingFocus || focus
      return
    }
    setState('open')
    if (focus) focusNonce.value += 1
  }

  /**
   * CoSChat reports whether the boss-room data (messages/draft/context) is
   * ready; a pending open is applied as soon as it becomes ready.
   */
  function setReady(value: boolean): void {
    ready.value = value
    if (value) applyPendingOpen()
  }

  function setOpen(value: boolean): void {
    if (value) openWhenReady(false)
    else hide()
  }

  /** Expand to the full dialog and focus the composer. */
  function expand(): void {
    openWhenReady(true)
  }

  /**
   * Click outside while open (feedback #003): always fall back to the compact
   * input bar, even when the composer is empty. Draft/unread stay untouched.
   */
  function collapse(): void {
    if (state.value !== 'open') return
    pendingOpen.value = false
    pendingFocus = false
    state.value = 'collapsed'
  }

  /**
   * Close the window entirely (header 「-」 button, feedback #003) and persist
   * the closed state. The only interaction that hides the window.
   */
  function close(): void {
    pendingOpen.value = false
    pendingFocus = false
    state.value = 'hidden'
    writeClosed(true)
  }

  /** Backwards-compatible alias: hiding the window is the 「-」 close action. */
  function hide(): void {
    close()
  }

  /**
   * Topbar toggle / ⌘J: open ↔ persistent input bar. Never fully closes the
   * window (only 「-」 does, feedback #003); a closed window reopens expanded.
   */
  function toggle(): void {
    if (state.value === 'open') collapse()
    else expand()
  }

  /** Shortcut (⌘K / Ctrl+K): always expand and focus, never close. */
  function openAndFocus(): void {
    expand()
  }

  function addUnread(count = 1): void {
    if (state.value === 'open') return
    unreadCount.value = Math.max(0, unreadCount.value + Math.max(1, count))
  }

  function clearUnread(): void {
    unreadCount.value = 0
  }

  return {
    state,
    ready,
    pending,
    open,
    collapsed,
    visible,
    unreadCount,
    focusNonce,
    hasUnread,
    isOpen,
    unread,
    setState,
    setReady,
    setOpen,
    expand,
    collapse,
    close,
    hide,
    toggle,
    openAndFocus,
    addUnread,
    clearUnread,
  }
})
