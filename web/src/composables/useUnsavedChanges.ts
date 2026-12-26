import { getCurrentInstance, onBeforeUnmount, onMounted, ref, toValue, type MaybeRefOrGetter } from 'vue'
import type { RouteLocationNormalized, Router } from 'vue-router'
import { useUiStore, type ConfirmOptions } from '../stores/ui'
import { registerUnsavedChanges } from '../stores/unsaved'

export interface UnsavedChangesOptions {
  /**
   * Optional navigation filter. Return false for in-page navigation that does
   * not actually leave the editable view (e.g. settings section anchors).
   */
  shouldConfirm?: (to: RouteLocationNormalized, from: RouteLocationNormalized) => boolean
}

/**
 * Shared "unsaved changes" guard for editable pages.
 *
 * - registers a global `router.beforeEach` guard while mounted and asks via
 *   `ui.confirm` when leaving dirty;
 * - blocks refresh/close via `beforeunload` while dirty;
 * - removes both hooks on unmount;
 * - `confirmLeave()` reuses the same confirmation for in-page leave buttons
 *   or callbacks that do not navigate via the router directly.
 */
export function useUnsavedChanges(
  dirty: MaybeRefOrGetter<boolean>,
  options: UnsavedChangesOptions = {},
) {
  // Read the installed router from globalProperties so the guard also works
  // in standalone component mounts / tests without a router plugin (where
  // route navigation is impossible and only beforeunload remains).
  const instance = getCurrentInstance()
  const router = instance?.appContext.config.globalProperties.$router as Router | undefined
  const ui = useUiStore()
  const allowLeave = ref(false)
  let removeRouteGuard: (() => void) | null = null
  let removeRegistry: (() => void) | null = null

  async function confirmLeave(overrides: Partial<ConfirmOptions> = {}): Promise<boolean> {
    if (!toValue(dirty) || allowLeave.value) return true
    const result = await ui.confirm({
      title: '有未保存的修改，离开将丢失。',
      confirmLabel: '离开',
      cancelLabel: '留下',
      danger: true,
      ...overrides,
    })
    if (!result.ok) return false
    allowLeave.value = true
    return true
  }

  function onBeforeUnload(event: BeforeUnloadEvent): void {
    if (!toValue(dirty) || allowLeave.value) return
    event.preventDefault()
    event.returnValue = ''
  }

  onMounted(() => {
    removeRegistry = registerUnsavedChanges(() => toValue(dirty) && !allowLeave.value)
    // RouteContent dispatches pages outside RouterView; register the guard on
    // the global router while this editable page is mounted.
    if (router?.beforeEach) {
      removeRouteGuard = router.beforeEach((to, from) => {
        if (options.shouldConfirm && !options.shouldConfirm(to, from)) return true
        return confirmLeave()
      })
    }
    window.addEventListener('beforeunload', onBeforeUnload)
  })

  onBeforeUnmount(() => {
    removeRegistry?.()
    removeRegistry = null
    removeRouteGuard?.()
    removeRouteGuard = null
    window.removeEventListener('beforeunload', onBeforeUnload)
  })

  return { confirmLeave, allowLeave }
}
