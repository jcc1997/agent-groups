import { createRouter, createWebHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'

/**
 * Routes are fixed by D6 §7.4. Meeting/projects/knowledge/board are explicit
 * placeholders for M4/M5 so deep links never 404 into a blank screen.
 */
const routes: RouteRecordRaw[] = [
  {
    path: '/setup',
    name: 'setup',
    component: () => import('./pages/SetupPage.vue'),
    meta: { title: '初始化' },
  },
  {
    path: '/',
    name: 'leaders',
    component: () => import('./pages/LeaderPage.vue'),
    meta: { title: 'Leader' },
  },
  {
    path: '/rooms/acceptance/:id',
    name: 'acceptance',
    component: () => import('./pages/AcceptanceRoomPage.vue'),
    props: true,
    meta: { title: '验收房间' },
  },
  {
    path: '/rooms/meeting/:id',
    name: 'meeting',
    component: () => import('./pages/MeetingRoomPage.vue'),
    props: true,
    meta: { title: '会议房间' },
  },
  {
    path: '/settings',
    name: 'settings',
    component: () => import('./pages/SettingsPage.vue'),
    meta: { title: '设置' },
  },
  {
    path: '/projects',
    name: 'projects',
    component: () => import('./pages/ProjectsPage.vue'),
    meta: { title: '项目' },
  },
  {
    path: '/projects/:id',
    name: 'project',
    component: () => import('./pages/ProjectPage.vue'),
    props: true,
    meta: { title: '项目详情' },
  },
  {
    path: '/projects/:id/knowledge',
    name: 'project-knowledge',
    component: () => import('./pages/KnowledgePage.vue'),
    props: true,
    meta: { title: '知识库' },
  },
  {
    path: '/projects/:id/board/:reqId',
    name: 'project-board',
    component: () => import('./pages/BoardPage.vue'),
    props: true,
    meta: { title: '需求白板' },
  },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

const router = createRouter({
  // BASE_URL is `/` for the embedded SPA served by the hub; using it keeps the
  // router embedded-SPA-safe if the app is ever mounted under a sub-path.
  history: createWebHistory(import.meta.env.BASE_URL),
  routes,
  scrollBehavior() {
    return { top: 0 }
  },
})

router.afterEach((to) => {
  const title = (to.meta.title as string | undefined) ?? 'Agent Groups'
  document.title = `${title} · Agent Groups`
})

export default router
