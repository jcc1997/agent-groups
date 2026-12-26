import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

/**
 * CoS Chat window states (feedback 039–041):
 * - `hidden`: the whole window is gone; only the topbar toggle remains.
 * - `collapsed`: a compact bottom input bar (chat history hidden) that only
 *   stays when the composer holds a draft; focusing/clicking it or a shortcut
 *   expands it (feedback 137: no close button).
 * - `open`: the full floating dialog.
 *
 * Every page load starts hidden (feedback 076: refreshing must not pop the
 * window open). Only the first entry of a browser session auto-expands so the
 * first-run onboarding flow (P0 F1) still lands in the open chat.
 *
 * Feedback 133: opening waits for the boss-room data (`setReady`). Requests
 * made while the data is still loading are remembered and applied once it is
 * ready, so the dialog never opens as an empty frame. `ready` defaults to true
 * so standalone store/topbar usage keeps its immediate behaviour.
 */
export type CosChatState = 'hidden' | 'collapsed' | 'open'

const FIRST_ENTRY_KEY = 'ag.cosChat.firstEntry.v1'

export const useCosChatStore = defineStore('cosChat', () => {
  const state = ref<CosChatState>('hidden')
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
   * Click outside while open (feedback 137): keep the compact input bar when
   * the composer holds content (text/images/reference); hide the whole window
   * when it is empty. Default `hasContent = true` preserves the old collapse-
   * only API.
   */
  function collapse(hasContent = true): void {
    if (state.value !== 'open') return
    pendingOpen.value = false
    pendingFocus = false
    state.value = hasContent ? 'collapsed' : 'hidden'
  }

  /** Close the window entirely. */
  function hide(): void {
    pendingOpen.value = false
    pendingFocus = false
    state.value = 'hidden'
  }

  /** Topbar toggle: hidden/collapsed → expand; open → hide. */
  function toggle(): void {
    if (state.value === 'open') hide()
    else expand()
  }

  /** Shortcut (⌘K / Ctrl+K): always expand and focus, never close. */
  function openAndFocus(): void {
    expand()
  }

  /**
   * First entry of a browser session expands the chat (P0 F1 after setup);
   * refreshes and later visits in the same session stay hidden.
   */
  function autoOpenOnFirstEntry(): boolean {
    try {
      if (typeof sessionStorage !== 'undefined') {
        if (sessionStorage.getItem(FIRST_ENTRY_KEY)) return false
        sessionStorage.setItem(FIRST_ENTRY_KEY, '1')
      }
    } catch {
      return false
    }
    openWhenReady(false)
    return true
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
    hide,
    toggle,
    openAndFocus,
    autoOpenOnFirstEntry,
    addUnread,
    clearUnread,
  }
})
