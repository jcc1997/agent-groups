import { watch } from 'vue'
import type { RouteLocationNormalizedLoaded } from 'vue-router'

type PageRoute = Pick<RouteLocationNormalizedLoaded, 'path' | 'hash'>

/**
 * Reset the shell's `.main` scroll container when the navigated-to page
 * changes (path or resolved params). Query-only and hash-only updates — issue
 * list filters, thread deep links — keep the current scroll position.
 */
export function useMainScrollReset(route: PageRoute): void {
  watch(
    () => route.path,
    () => {
      // A hash target owns its own scroll (router scrollBehavior / page helper).
      if (route.hash) return
      if (typeof document === 'undefined') return
      const main = document.querySelector<HTMLElement>('.main')
      if (main) main.scrollTop = 0
    },
  )
}
