import { createRouter, createWebHistory, type RouteLocationNormalizedLoaded, type RouteRecordRaw } from 'vue-router'
import type { Route } from './types'
import { getRoom } from './api/rooms'
import { bootstrapTokenFromUrl } from './api/auth'

export type NavSection = 'leaders' | 'acceptances' | 'meetings' | 'projects' | 'settings'
export type RouteView = 'root' | 'detail'

/**
 * Navigation metadata for the two shells:
 * - desktop keeps the global left nav and a master/detail layout;
 * - mobile only gives the app tabbar to root pages, details are a page stack.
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
    // Keep `?token=` on the first load so auth can pick it up and strip it.
    redirect: (to) => ({ path: '/leaders', query: to.query }),
  },
  { path: '/leaders', name: 'leaders', component: EmptyRoute, meta: { title: 'Leader' } },
  {
    path: '/leaders/:leaderId/direct',
    name: 'leader',
    component: EmptyRoute,
    meta: { title: 'Leader 房间' },
  },
  {
    // Legacy acceptance-room links: acceptance rooms are no longer a UI
    // surface. The old route (and its `?room=` query) lands on the single
    // direct Leader room so bookmarks do not 404.
    path: '/leaders/:leaderId/acceptance',
    name: 'leader-acceptance',
    redirect: (to) => {
      const query = { ...to.query }
      delete query.room
      return { path: `/leaders/${encodeURIComponent(String(to.params.leaderId))}/direct`, query }
    },
  },
  {
    path: '/leaders/:leaderId/config',
    name: 'leader-config',
    component: EmptyRoute,
    meta: { title: 'Leader 配置' },
  },
  {
    path: '/acceptances',
    name: 'acceptances',
    component: EmptyRoute,
    meta: { title: '待验收' },
  },
  {
    path: '/leaders/:leaderId',
    redirect: (to) => {
      const query = { ...to.query }
      delete query.room
      return { path: `/leaders/${encodeURIComponent(String(to.params.leaderId))}/direct`, query }
    },
  },
  { path: '/cos', name: 'cos', component: EmptyRoute, meta: { title: 'CoS' } },
  { path: '/meetings', name: 'meetings', component: EmptyRoute, meta: { title: '会议' } },
  {
    path: '/meetings/:meetingId',
    name: 'meeting',
    component: EmptyRoute,
    meta: { title: '会议' },
  },
  {
    path: '/meetings/:meetingId/chat',
    name: 'meeting-chat',
    component: EmptyRoute,
    meta: { title: '会议讨论' },
  },
  { path: '/projects', name: 'projects', component: EmptyRoute, meta: { title: '项目' } },
  {
    path: '/projects/:id',
    name: 'project',
    component: EmptyRoute,
    meta: { title: '项目' },
  },
  {
    path: '/projects/:id/settings',
    name: 'project-settings',
    component: EmptyRoute,
    meta: { title: '项目设置' },
  },
  {
    path: '/projects/:id/knowledge/:fileId?',
    name: 'project-knowledge',
    component: EmptyRoute,
    meta: { title: '知识库' },
  },
  {
    // Link-card / PRD document URLs: `/projects/{project}/docs/{path}`.
    // Rendered by the same project knowledge reader as project-knowledge.
    path: '/projects/:id/docs/:fileId(.*)',
    name: 'project-docs',
    component: EmptyRoute,
    meta: { title: '文档' },
  },
  {
    path: '/projects/:id/issues/:issueId',
    name: 'project-issue',
    component: EmptyRoute,
    meta: { title: 'issue' },
  },
  { path: '/settings/:section?', name: 'settings', component: EmptyRoute, meta: { title: '设置' } },

  /* ---- legacy paths (old links redirect to the new IA) ---- */
  {
    path: '/rooms/meeting/:id',
    redirect: (to) => ({ path: `/meetings/${String(to.params.id)}`, query: to.query }),
  },
  {
    path: '/rooms/acceptance/:id',
    name: 'legacy-acceptance',
    component: EmptyRoute,
    beforeEnter: async (to) => {
      try {
        const room = await getRoom(String(to.params.id))
        const leaderId = room.agentId || room.members.find((member) => member !== 'boss' && member !== 'cos')
        if (leaderId) {
          // Keep the query (the one-time `?token=` may still be in it) like the
          // meeting redirect above; dropping it strands old links on login.
          return { path: `/leaders/${encodeURIComponent(leaderId)}/direct`, query: to.query }
        }
      } catch {
        // fall through to leaders
      }
      return { name: 'leaders', query: to.query }
    },
  },
  {
    path: '/projects/:id/board/:issueId',
    redirect: (to) => ({
      path: `/projects/${String(to.params.id)}/issues/${String(to.params.issueId)}`,
      query: { ...to.query, view: 'board' },
    }),
  },
  { path: '/:pathMatch(.*)*', redirect: '/leaders' },
]

const router = createRouter({
  history: createWebHistory(import.meta.env.BASE_URL),
  routes,
  scrollBehavior() {
    return { top: 0 }
  },
})

router.afterEach((to) => {
  const title = (to.meta.title as string | undefined) ?? 'Agent Groups'
  document.title = `${title} · Agent Groups`
  // The router redirect may move `?token=` from `/` to `/leaders`; strip it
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
      return '/leaders'
    case 'leader':
      // Acceptance rooms are legacy-only: one Leader room view per leader.
      return `/leaders/${encodeURIComponent(route.leaderId)}/direct`
    case 'leader-config':
      return `/leaders/${encodeURIComponent(route.leaderId)}/config`
    case 'acceptances':
      return '/acceptances'
    case 'cos':
      return '/cos'
    case 'meetings':
      return '/meetings'
    case 'meeting':
      return route.boardView === 'chat'
        ? `/meetings/${encodeURIComponent(route.meetingId)}/chat`
        : `/meetings/${encodeURIComponent(route.meetingId)}`
    case 'projects':
      return '/projects'
    case 'project':
      return `/projects/${encodeURIComponent(route.projectId)}`
    case 'project-settings':
      return `/projects/${encodeURIComponent(route.projectId)}/settings`
    case 'project-knowledge':
      return route.fileId
        ? `/projects/${encodeURIComponent(route.projectId)}/knowledge/${encodeURIComponent(route.fileId)}`
        : `/projects/${encodeURIComponent(route.projectId)}/knowledge`
    case 'project-issue':
      return `/projects/${encodeURIComponent(route.projectId)}/issues/${encodeURIComponent(route.issueId)}`
    case 'settings':
      return `/settings${route.section ? '/' + route.section : ''}`
  }
}

export function routeMeta(route: Route): RouteMeta {
  switch (route.name) {
    case 'leaders':
      return { section: 'leaders', view: 'root', depth: 0, title: 'Leader' }
    case 'leader':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 1,
        title: 'Leader',
        backPath: '/leaders',
        backLabel: 'Leader 列表',
      }
    case 'leader-config':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 2,
        title: 'Leader 配置',
        backPath: `/leaders/${route.leaderId}/direct`,
        backLabel: 'Leader 房间',
      }
    case 'acceptances':
      return { section: 'acceptances', view: 'root', depth: 0, title: '待验收' }
    case 'cos':
      return {
        section: 'leaders',
        view: 'detail',
        depth: 1,
        title: 'CoS',
        backPath: '/leaders',
        backLabel: 'Leader 列表',
      }
    case 'meetings':
      return { section: 'meetings', view: 'root', depth: 0, title: '会议' }
    case 'meeting':
      return {
        section: 'meetings',
        view: 'detail',
        depth: 1,
        title: '会议',
        backPath: '/meetings',
        backLabel: '会议列表',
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
    case 'project-settings':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: '项目设置',
        backPath: `/projects/${route.projectId}`,
        backLabel: '项目',
      }
    case 'project-knowledge':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: '知识库',
        backPath: `/projects/${route.projectId}`,
        backLabel: '项目',
      }
    case 'project-issue':
      return {
        section: 'projects',
        view: 'detail',
        depth: 2,
        title: 'issue',
        backPath: `/projects/${route.projectId}`,
        backLabel: '项目',
      }
    case 'settings':
      return { section: 'settings', view: 'root', depth: 0, title: '设置' }
  }
}

/** Map a resolved vue-router location to the prototype-shaped `Route`. */
export function viewRouteFromRouter(
  route: Pick<RouteLocationNormalizedLoaded, 'name' | 'params'> & { query?: Record<string, unknown> },
): Route {
  const params = route.params
  switch (route.name) {
    case 'leaders':
      return { name: 'leaders' }
    case 'leader':
      return { name: 'leader', leaderId: String(params.leaderId), room: 'direct' }
    case 'leader-acceptance':
      // Old acceptance-room URLs are redirected to the direct Leader room; if
      // this helper is called directly it resolves to that same single view.
      return { name: 'leader', leaderId: String(params.leaderId), room: 'direct' }
    case 'leader-config':
      return { name: 'leader-config', leaderId: String(params.leaderId) }
    case 'acceptances':
      return { name: 'acceptances' }
    case 'cos':
      return { name: 'cos' }
    case 'meetings':
      return { name: 'meetings' }
    case 'meeting':
      return { name: 'meeting', meetingId: String(params.meetingId), boardView: 'board' }
    case 'meeting-chat':
      return { name: 'meeting', meetingId: String(params.meetingId), boardView: 'chat' }
    case 'projects':
      return { name: 'projects' }
    case 'project':
      return { name: 'project', projectId: String(params.id) }
    case 'project-settings':
      return { name: 'project-settings', projectId: String(params.id) }
    case 'project-knowledge':
      return {
        name: 'project-knowledge',
        projectId: String(params.id),
        fileId: typeof params.fileId === 'string' ? params.fileId : '',
      }
    case 'project-docs':
      return {
        name: 'project-knowledge',
        projectId: String(params.id),
        fileId: typeof params.fileId === 'string' ? params.fileId : '',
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
    default:
      return { name: 'leaders' }
  }
}
