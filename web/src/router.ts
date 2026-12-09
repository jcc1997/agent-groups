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
    component: () => import('./pages/PlaceholderPage.vue'),
    meta: {
      title: '会议房间',
      placeholder: '会议房间是 M5 里程碑。会议消息、白板讨论会在这里展开。',
      milestone: 'M5',
    },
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
    component: () => import('./pages/PlaceholderPage.vue'),
    meta: {
      title: '项目',
      placeholder: '项目 / 需求 / 任务在 M4 里程碑交付；当前版本先打通 leader 直聊与验收。',
      milestone: 'M4',
    },
  },
  {
    path: '/projects/:id',
    name: 'project',
    component: () => import('./pages/PlaceholderPage.vue'),
    meta: {
      title: '项目详情',
      placeholder: '需求树、任务列表与证据将在 M4 里程碑交付。',
      milestone: 'M4',
    },
  },
  {
    path: '/projects/:id/knowledge',
    name: 'project-knowledge',
    component: () => import('./pages/PlaceholderPage.vue'),
    meta: {
      title: '知识库',
      placeholder: '知识库文件树 / 阅读 / 检索将在 M4 里程碑交付。',
      milestone: 'M4',
    },
  },
  {
    path: '/projects/:id/board/:reqId',
    name: 'project-board',
    component: () => import('./pages/PlaceholderPage.vue'),
    meta: {
      title: '需求白板',
      placeholder: '需求白板（页 / 块编辑）将在 M4 里程碑交付。',
      milestone: 'M4',
    },
  },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

const router = createRouter({
  history: createWebHistory(),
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
