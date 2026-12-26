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

export { hashTargetId, scrollToHash } from './lib/hashScroll'

export type NavSection = 'leaders' | 'acceptances' | 'meetings' | 'projects' | 'settings'
export type RouteView = 'root' | 'detail'

/**
 * Navigation metadata for the desktop shell: global left nav and a
 * master/detail layout.
 */
export interface RouteMeta {
  section: NavSection
  view: RouteView
  depth: number
  title: string
  /** Plain vue-router path (NOT a hash path). */
  backPath?: string
  backLabel?: string
}

/** The real routes never render through RouterView (RouteContent dispatches); only /setup does. */
const EmptyRoute = { name: 'EmptyRoute', render: () => null }

const routes: RouteRecordRaw[] = [
  {
    path: '/setup',
    name: 'setup',
    component: () => import('./pages/SetupPage.vue'),
    meta: { title: '初始化' },
  },
  {
    path: '/',
    // Keep `?token=` and the `#hash` on the first load so auth can pick the token up and strip it.
    redirect: (to) => ({ path: '/rooms', query: to.query, hash: to.hash }),
  },
  { path: '/projects', name: 'projects', component: EmptyRoute, meta: { title: '项目' } },
  {
    path: '/projects/:id/issues',
    name: 'project',
    component: EmptyRoute,
    meta: { title: '项目' },
  },
  {
    path: '/projects/:id/issues/:issueId',
    name: 'project-issue',
    component: EmptyRoute,
    meta: { title: 'issue' },
  },
  {
    path: '/projects/:id/playbook',
    name: 'project-playbook',
    component: EmptyRoute,
    meta: { title: 'Playbook' },
  },
  {
    path: '/projects/:id/docs/:path*',
    name: 'project-knowledge',
    component: EmptyRoute,
    meta: { title: '知识库' },
  },
  {
    path: '/projects/:id/settings',
    name: 'project-settings',
    component: EmptyRoute,
    meta: { title: '项目设置' },
  },
  {
    path: '/agents/:agent',
    name: 'leader-config',
    component: EmptyRoute,
    meta: { title: 'Leader 配置' },
  },
  { path: '/rooms', name: 'leaders', component: EmptyRoute, meta: { title: '房间' } },
  {
    path: '/rooms/:room',
    name: 'leader',
    component: EmptyRoute,
    meta: { title: '房间' },
  },
  { path: '/settings/:section?', name: 'settings', component: EmptyRoute, meta: { title: '设置' } },
  // Unknown paths and removed old addresses render the not-found page inside the shell.
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: EmptyRoute,
    meta: { title: '没有这一页' },
  },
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
  return async (to) => {
    if (to.hash) {
      const found = await scrollToHash(to.hash, {
        timeoutMs,
        intervalMs: options.intervalMs,
      })
      if (found) return false
    }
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

export function routePath(route: Route): string {
  switch (route.name) {
    case 'leaders':
      return '/rooms'
    case 'leader': {
      const base = `/rooms/${encodeURIComponent(route.leaderId)}`
      return route.thread ? `${base}?thread=${encodeURIComponent(route.thread)}` : base
    }
    case 'leader-config':
      return `/agents/${encodeURIComponent(route.leaderId)}`
    // The legacy pages are no longer routed; their old links land on rooms.
    case 'acceptances':
    case 'cos':
    case 'meetings':
    case 'meeting':
      return '/rooms'
    case 'projects':
      return '/projects'
    case 'project':
      return `/projects/${encodeURIComponent(route.projectId)}/issues`
    case 'project-playbook':
      return `/projects/${encodeURIComponent(route.projectId)}/playbook`
    case 'project-settings':
      return `/projects/${encodeURIComponent(route.projectId)}/settings`
    case 'project-knowledge': {
      const base = `/projects/${encodeURIComponent(route.projectId)}/docs`
      if (!route.fileId) return base
      const filePath = route.fileId.split('/').map(encodeURIComponent).join('/')
      return `${base}/${filePath}`
    }
    case 'project-issue':
      return `/projects/${encodeURIComponent(route.projectId)}/issues/${encodeURIComponent(route.issueId)}`
    case 'settings':
      return `/settings${route.section ? '/' + route.section : ''}`
    // Any unmatched URL renders not-found; `/404` is the conventional address for it.
    case 'not-found':
      return '/404'
  }
}

export function routeMeta(route: Route): RouteMeta {
  switch (route.name) {
    case 'leaders':
      return { section: 'leaders', view: 'root', depth: 0, title: '房间' }
    case 'leader':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 1,
        title: '房间',
        backPath: '/rooms',
        backLabel: '房间',
      }
    case 'leader-config':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 2,
        title: 'Leader 配置',
        backPath: `/rooms/${encodeURIComponent(route.leaderId)}`,
        backLabel: '房间',
      }
    case 'acceptances':
      return { section: 'acceptances', view: 'root', depth: 0, title: '待验收' }
    case 'cos':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 1,
        title: 'CoS',
        backPath: '/rooms',
        backLabel: '房间',
      }
    case 'meetings':
      return { section: 'meetings', view: 'root', depth: 0, title: '会议' }
    case 'meeting':
      return {
        section: 'meetings',
        view: 'detail',
        depth: 1,
        title: '会议',
        backPath: '/rooms',
        backLabel: '房间',
      }
    case 'projects':
      return { section: 'projects', view: 'root', depth: 0, title: '项目' }
    case 'project':
      return {
        section: 'projects',
        view: 'detail',
        depth: 1,
        title: '项目',
        backPath: '/projects',
        backLabel: '项目列表',
      }
    case 'project-playbook':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: 'Playbook',
        backPath: `/projects/${encodeURIComponent(route.projectId)}/issues`,
        backLabel: '项目',
      }
    case 'project-settings':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: '项目设置',
        backPath: `/projects/${encodeURIComponent(route.projectId)}/issues`,
        backLabel: '项目',
      }
    case 'project-knowledge':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: '知识库',
        backPath: `/projects/${encodeURIComponent(route.projectId)}/issues`,
        backLabel: '项目',
      }
    case 'project-issue':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: 'issue',
        backPath: `/projects/${encodeURIComponent(route.projectId)}/issues`,
        backLabel: '项目',
      }
    case 'settings':
      return { section: 'settings', view: 'root', depth: 0, title: '设置' }
    case 'not-found':
      return { section: 'projects', view: 'root', depth: 0, title: '没有这一页' }
  }
}

/** `:path*` repeats arrive as segments; join them back into the knowledge file id. */
function docsPath(path: unknown): string {
  if (Array.isArray(path)) return path.map(String).join('/')
  return typeof path === 'string' ? path : ''
}

/** Map a resolved vue-router location to the prototype-shaped `Route`. */
function threadQueryValue(query?: Record<string, unknown>): string | undefined {
  const raw = query?.thread
  const value = Array.isArray(raw) ? raw[0] : raw
  return typeof value === 'string' && value ? value : undefined
}

export function viewRouteFromRouter(
  route: Pick<RouteLocationNormalizedLoaded, 'name' | 'params'> & {
    query?: Record<string, unknown>
    hash?: string
  },
): Route {
  const params = route.params
  switch (route.name) {
    case 'leaders':
      return { name: 'leaders' }
    // 临时：3/4 会换真正的房间页/Agent 页；先把 URL 参数暂当 leaderId 交给旧页面。
    case 'leader': {
      const thread = threadQueryValue(route.query)
      const hash = typeof route.hash === 'string' && route.hash ? route.hash : undefined
      return {
        name: 'leader',
        leaderId: String(params.room),
        room: 'direct',
        ...(thread ? { thread } : {}),
        ...(hash ? { hash } : {}),
      }
    }
    case 'leader-config':
      return { name: 'leader-config', leaderId: String(params.agent) }
    case 'projects':
      return { name: 'projects' }
    case 'project':
      return { name: 'project', projectId: String(params.id) }
    case 'project-playbook':
      return { name: 'project-playbook', projectId: String(params.id) }
    case 'project-settings':
      return { name: 'project-settings', projectId: String(params.id) }
    case 'project-knowledge':
      return {
        name: 'project-knowledge',
        projectId: String(params.id),
        fileId: docsPath(params.path),
      }
    case 'project-issue':
      return {
        name: 'project-issue',
        projectId: String(params.id),
        issueId: String(params.issueId),
      }
    case 'settings': {
      const section = typeof params.section === 'string' && params.section ? params.section : undefined
      return { name: 'settings', section }
    }
    case 'not-found':
    default:
      return { name: 'not-found' }
  }
}
