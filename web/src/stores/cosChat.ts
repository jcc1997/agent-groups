import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

/**
 * Shared CoS Chat floating window state: default expanded; collapsing leaves
 * only the topbar toggle. New CoS replies while collapsed accumulate unread
 * and clear when the window opens. Collapse state itself is not persisted, so
 * every page load starts expanded.
 */
export const useCosChatStore = defineStore('cosChat', () => {
  const open = ref(true)
  const unreadCount = ref(0)

  const hasUnread = computed(() => unreadCount.value > 0)
  const isOpen = computed(() => open.value)
  const unread = computed(() => unreadCount.value)

  function setOpen(value: boolean): void {
    open.value = Boolean(value)
    if (open.value) unreadCount.value = 0
  }

  function toggle(): void {
    setOpen(!open.value)
  }

  function addUnread(count = 1): void {
    if (open.value) return
    unreadCount.value = Math.max(0, unreadCount.value + Math.max(1, count))
  }

  function clearUnread(): void {
    unreadCount.value = 0
  }

  return {
    open,
    unreadCount,
    hasUnread,
    isOpen,
    unread,
    setOpen,
    toggle,
    addUnread,
    clearUnread,
  }
})
