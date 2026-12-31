import {
  createRouter,
  createWebHistory,
  type RouteLocationNormalizedLoaded,
  type RouteRecordRaw,
  type RouterScrollBehavior,
} from 'vue-router'
import type { Route } from './types'
import { bootstrapTokenFromUrl } from './api/auth'
import {
  HASH_TARGET_TIMEOUT_MS,
  scrollMainToTop,
  scrollToHash,
} from './lib/hashScroll'
import { defaultHomePath } from './lib/dashboardAccess'

export { hashTargetId, scrollToHash } from './lib/hashScroll'

import {
  routeDescriptors,
  SETUP_ROUTE,
  viewRouteFromLocation,
} from './lib/routeTable'
import type { RouteLocationInput } from './lib/routeTable'

export type { NavSection, RouteMeta, RouteView } from './lib/routeTable'
export { routeMeta, routePath } from './lib/routeTable'

/** The real routes never render through RouterView (RouteContent dispatches); only /setup does. */
const EmptyRoute = { name: 'EmptyRoute', render: () => null }

const routes: RouteRecordRaw[] = [
  {
    path: SETUP_ROUTE.path,
    name: SETUP_ROUTE.name,
    component: () => import('./pages/SetupPage.vue'),
    meta: { title: SETUP_ROUTE.title },
  },
  {
    path: '/',
    // Keep `?token=` and the `#hash` on the first load so auth can pick the token up and strip it.
    redirect: (to) => ({ path: defaultHomePath(), query: to.query, hash: to.hash }),
  },
  // Every view route record is derived from the single route descriptor table.
  ...routeDescriptors().map(
    (descriptor): RouteRecordRaw => ({
      path: descriptor.pattern,
      name: descriptor.name,
      component: EmptyRoute,
      meta: { title: descriptor.title },
    }),
  ),
]

export interface ScrollBehaviorOptions {
  /** Anchor wait budget (default 3000ms); injectable for fast tests. */
  timeoutMs?: number
  intervalMs?: number
}

/**
 * Shared route scroll behavior: with `#hash`, wait up to 3s for the target to
 * appear (data-loaded anchors), scroll once, and return false so Vue Router
 * does not scroll a second time. Without a hash (or when the anchor never
 * appears) reset to the top.
 */
export function createScrollBehavior(options: ScrollBehaviorOptions = {}): RouterScrollBehavior {
  const timeoutMs = options.timeoutMs ?? HASH_TARGET_TIMEOUT_MS
  return async (to, from) => {
    // Only a new page (path / resolved params) resets the scroll position.
    // Query-only or hash-only updates (issue filters, ?thread= deep links)
    // leave the current scroll alone; same-page hash targets still scroll.
    const samePage = typeof from?.path === 'string' && from.path === to.path
    if (to.hash) {
      const found = await scrollToHash(to.hash, {
        timeoutMs,
        intervalMs: options.intervalMs,
      })
      if (found) return false
    }
    if (samePage) return false
    if (typeof document === 'undefined') return false
    scrollMainToTop()
    return { top: 0 }
  }
}

export const scrollBehavior: RouterScrollBehavior = createScrollBehavior()

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes,
  scrollBehavior,
})

router.afterEach((to) => {
  const title = (to.meta.title as string | undefined) ?? 'Agent Groups'
  document.title = `${title} · Agent Groups`
  // The router redirect may move `?token=` from `/` (or an old link) to `/rooms`; strip it
  // once navigation settles so the URL never keeps the boss token.
  if (to.query.token) bootstrapTokenFromUrl()
})

export default router

/* -------------------------------------------------------------------------- */
/* View-route helpers (prototype contract, plain paths instead of hash)        */
/* -------------------------------------------------------------------------- */

/** Map a resolved vue-router location to the prototype-shaped `Route`. */
export function viewRouteFromRouter(
  route: Pick<RouteLocationNormalizedLoaded, 'name' | 'params'> & {
    query?: Record<string, unknown>
    hash?: string
  },
): Route {
  return viewRouteFromLocation(route as RouteLocationInput)
}
