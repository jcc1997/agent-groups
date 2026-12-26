import { computed, ref } from 'vue'
import { defineStore } from 'pinia'

/** PRD default width reserved on the right when CoS Chat is docked. */
export const COS_CHAT_DOCK_WIDTH = 380

/**
 * Shared layout state between the project document page and issue 7's CoS
 * Chat dock.
 *
 * Issue 7 only needs to call `setCosChatDocked(true/false)` (and optionally
 * `setCosChatDockWidth(px)`); when the document route is active the project
 * rail collapses and the document area reserves `docInset` px on the right.
 * Outside the document route the derived dock layout is inactive, so existing
 * project pages keep their rail and full width.
 */
export const useCosChatLayoutStore = defineStore('cosChatLayout', () => {
  /** Whether the CoS Chat surface is docked to the right edge. */
  const docked = ref(false)
  /** Set by the project workspace while a `/projects/:id/docs...` route is active. */
  const documentActive = ref(false)
  const dockWidth = ref(COS_CHAT_DOCK_WIDTH)

  const docDocked = computed(() => docked.value && documentActive.value)
  /** Project list rail collapses only when both doc page and dock are active. */
  const railCollapsed = computed(() => docDocked.value)
  /** Right-side inset (px) the document page must leave for the dock. */
  const docInset = computed(() => (docDocked.value ? dockWidth.value : 0))
  /** CSS custom properties consumed by DesktopProjectPage. */
  const layoutStyle = computed<Record<string, string>>(() => ({
    '--cos-chat-dock-width': `${dockWidth.value}px`,
    '--cos-chat-dock-inset': `${docInset.value}px`,
  }))

  function setCosChatDocked(value: boolean): void {
    docked.value = Boolean(value)
  }

  function setCosChatDockWidth(value: number): void {
    if (Number.isFinite(value) && value > 0) dockWidth.value = value
  }

  function setDocumentActive(value: boolean): void {
    documentActive.value = Boolean(value)
  }

  /** Cleanup used when the document page unmounts/leaves its docs route. */
  function clearDocumentLayout(): void {
    documentActive.value = false
  }

  return {
    docked,
    documentActive,
    dockWidth,
    docDocked,
    railCollapsed,
    docInset,
    layoutStyle,
    setCosChatDocked,
    setCosChatDockWidth,
    setDocumentActive,
    clearDocumentLayout,
  }
})
