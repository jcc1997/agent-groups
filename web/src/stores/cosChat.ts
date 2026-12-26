import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

/**
 * CoS Chat window states (feedback 039–041):
 * - `hidden`: the whole window is gone; only the topbar toggle remains.
 * - `collapsed`: a compact bottom input bar (chat history hidden), with a close
 *   button on its right; focusing/clicking it or a shortcut expands it.
 * - `open`: the full floating dialog.
 *
 * Every page load starts hidden (feedback 076: refreshing must not pop the
 * window open). Only the first entry of a browser session auto-expands so the
 * first-run onboarding flow (P0 F1) still lands in the open chat.
 */
export type CosChatState = 'hidden' | 'collapsed' | 'open'

const FIRST_ENTRY_KEY = 'ag.cosChat.firstEntry.v1'

export const useCosChatStore = defineStore('cosChat', () => {
  const state = ref<CosChatState>('hidden')
  const unreadCount = ref(0)
  /** Bumped whenever the window should expand and focus its input. */
  const focusNonce = ref(0)

  const open = computed(() => state.value === 'open')
  const collapsed = computed(() => state.value === 'collapsed')
  const visible = computed(() => state.value !== 'hidden')
  const hasUnread = computed(() => unreadCount.value > 0)
  const isOpen = computed(() => open.value)
  const unread = computed(() => unreadCount.value)

  function setState(next: CosChatState): void {
    state.value = next
    if (next === 'open') unreadCount.value = 0
  }

  function setOpen(value: boolean): void {
    setState(value ? 'open' : 'hidden')
  }

  /** Expand to the full dialog and focus the composer. */
  function expand(): void {
    setState('open')
    focusNonce.value += 1
  }

  /** Click outside while open: shrink to the compact input bar. */
  function collapse(): void {
    if (state.value === 'open') state.value = 'collapsed'
  }

  /** Close from the compact bar: the whole window disappears. */
  function hide(): void {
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
    setState('open')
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
    open,
    collapsed,
    visible,
    unreadCount,
    focusNonce,
    hasUnread,
    isOpen,
    unread,
    setState,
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
