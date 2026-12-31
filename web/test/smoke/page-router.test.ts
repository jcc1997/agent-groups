import { computed, defineComponent, h, onMounted, ref, watch } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import {
  createMemoryHistory,
  createRouter,
  useRoute,
  type RouteRecordRaw,
  type Router,
} from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import RouteContent from '../../src/components/RouteContent.vue'
import {
  createPageRouter,
  validatePageRouterTarget,
  type PageNavigationRecord,
  type PageRouterDeps,
} from '../../src/lib/pageRouter'
import {
  pageSettledStatus,
  usePageSettled,
  clearPageSettled,
  waitForPageSettled,
} from '../../src/lib/pageSettled'
import { viewRouteFromRouter } from '../../src/router'
import { resetUnsavedRegistry, hasUnsaved } from '../../src/stores/unsaved'
import { useUnsavedChanges } from '../../src/composables/useUnsavedChanges'
import { useUiStore } from '../../src/stores/ui'
import type { Route } from '../../src/types'
import { createProjectHub, mountProjectPage, project } from './projectTestUtils'
import { postUiCommandResult } from '../../src/api/ui'
import { clearAuthToken, setAuthToken } from '../../src/api/auth'

const OkPage = defineComponent({
  name: 'OkPage',
  setup() {
    usePageSettled(() => 'ok')
    return () => h('div', { 'data-testid': 'ok-page' }, 'ok')
  },
})

const NotFoundSettledPage = defineComponent({
  name: 'NotFoundSettledPage',
  setup() {
    usePageSettled(() => 'not_found')
    return () => h('div', { 'data-testid': 'missing-page' }, 'missing')
  },
})

const AnchorPage = defineComponent({
  name: 'AnchorPage',
  setup() {
    usePageSettled(() => 'ok')
    const route = useRoute()
    const showAnchor = ref(route.query.delay === '1' ? false : true)
    if (route.query.delay === '1') {
      onMounted(() => {
        window.setTimeout(() => {
          showAnchor.value = true
        }, 12)
      })
    }
    return () =>
      h('div', { 'data-testid': 'anchor-page' }, [
        showAnchor.value ? h('div', { id: 'frame', 'data-testid': 'frame-anchor' }, 'Frame') : null,
      ])
  },
})

const UnknownRoutePage = defineComponent({
  name: 'UnknownRoutePage',
  setup() {
    return () => h('div', { 'data-testid': 'unknown-route-page' }, '没有这一页')
  },
})

const slowStatus = ref<'pending' | 'ok' | 'not_found'>('pending')

const SlowPage = defineComponent({
  name: 'SlowPage',
  setup() {
    usePageSettled(() => (slowStatus.value === 'pending' ? 'pending' : slowStatus.value))
    return () => h('div', { 'data-testid': 'slow-page' }, slowStatus.value)
  },
})

const persistentLoaded = ref(false)
const PersistentPage = defineComponent({
  name: 'PersistentPage',
  setup() {
    const route = useRoute()
    watch(
      () => route.params.id,
      () => {
        persistentLoaded.value = false
      },
      { immediate: true, flush: 'pre' },
    )
    usePageSettled(() => {
      if (route.params.id === 'missing') return 'not_found'
      return persistentLoaded.value ? 'ok' : 'pending'
    })
    return () => h('div', { 'data-testid': 'persistent-page' }, String(route.params.id))
  },
})

const coreRoutes: RouteRecordRaw[] = [
  { path: '/start', name: 'start', component: OkPage },
  { path: '/target', name: 'target', component: AnchorPage },
  { path: '/anchor', name: 'anchor', component: AnchorPage },
  { path: '/missing-anchor', name: 'missing-anchor', component: OkPage },
  { path: '/missing', name: 'missing', component: NotFoundSettledPage },
  { path: '/slow', name: 'slow', component: SlowPage },
  { path: '/persist/:id', name: 'persist', component: PersistentPage },
  { path: '/old', redirect: '/start' },
  { path: '/:pathMatch(.*)*', name: 'not-found', component: UnknownRoutePage },
]

let scrollCalls: Array<{ id: string; options: unknown }> = []
const originalScrollIntoView = HTMLElement.prototype.scrollIntoView

beforeEach(() => {
  clearPageSettled()
  resetUnsavedRegistry()
  slowStatus.value = 'pending'
  persistentLoaded.value = false
  scrollCalls = []
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
    configurable: true,
    writable: true,
    value: function scrollIntoViewStub(this: HTMLElement, options?: ScrollIntoViewOptions) {
      scrollCalls.push({ id: this.id, options })
    },
  })
})

afterEach(() => {
  clearPageSettled()
  resetUnsavedRegistry()
  if (originalScrollIntoView) HTMLElement.prototype.scrollIntoView = originalScrollIntoView
  else delete (HTMLElement.prototype as { scrollIntoView?: unknown }).scrollIntoView
})

async function setupRouter(initial = '/start') {
  const router = createRouter({ history: createMemoryHistory(), routes: coreRoutes })
  await router.push(initial)
  await router.isReady()
  const wrapper = mount({ template: '<RouterView />' }, {
    global: { plugins: [router] },
    attachTo: document.body,
  })
  await flushPromises()
  return { router, wrapper }
}

function createExecutor(
  router: Router,
  overrides: Partial<PageRouterDeps> = {},
) {
  const results: Array<{ commandId: string; body: { viewId: string; status: string; url: string } }> = []
  const post = vi.fn(async (commandId: string, body: { viewId: string; status: string; url: string }) => {
    results.push({ commandId, body: { ...body } })
  })
  const executor = createPageRouter({
    router,
    getViewId: () => 'view-test',
    hasUnsaved: () => false,
    reportResult: post,
    settleTimeoutMs: 250,
    anchorTimeoutMs: 80,
    intervalMs: 5,
    log: vi.fn(),
    ...overrides,
  })
  return { executor, results, post }
}

describe('page_router executor queue and receipts', () => {
  it('executes commands strictly FIFO, waiting for the result POST before starting the next', async () => {
    const { router } = await setupRouter('/start')
    let releaseFirst!: () => void
    const results: Array<{ commandId: string; body: { viewId: string; status: string; url: string } }> = []
    const post = vi.fn((commandId: string, body: { viewId: string; status: string; url: string }) => {
      results.push({ commandId, body: { ...body } })
      if (commandId === 'c1') {
        return new Promise<void>((resolve) => {
          releaseFirst = resolve
        })
      }
      return Promise.resolve()
    })
    const pushSpy = vi.spyOn(router, 'push')
    const replaceSpy = vi.spyOn(router, 'replace')
    const { executor } = createExecutor(router, { reportResult: post })
    expect(executor.enqueue({ commandId: 'c1', action: 'push', to: '/target' })).toBe(true)
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/target'))
    expect(post).toHaveBeenCalledTimes(1)
    expect(executor.enqueue({ commandId: 'c2', action: 'replace', to: '/missing' })).toBe(true)
    await flushPromises()
    await Promise.resolve()
    await Promise.resolve()
    // c1 still waits for its receipt; c2 must not navigate or POST yet.
    expect(router.currentRoute.value.path).toBe('/target')
    expect(post).toHaveBeenCalledTimes(1)
    expect(replaceSpy).not.toHaveBeenCalled()

    releaseFirst()
    await executor.waitForIdle()
    expect(post).toHaveBeenCalledTimes(2)
    expect(results[0]).toEqual({
      commandId: 'c1',
      body: { viewId: 'view-test', status: 'ok', url: '/target' },
    })
    expect(results[1]).toEqual({
      commandId: 'c2',
      body: { viewId: 'view-test', status: 'not_found', url: '/missing' },
    })
    expect(pushSpy).toHaveBeenCalledWith('/target')
    expect(replaceSpy).toHaveBeenCalledWith('/missing')
    expect(router.currentRoute.value.path).toBe('/missing')
  })

  it('notifies onNavigate with before/after/status only when push/replace changes the page', async () => {
    const { router } = await setupRouter('/start')
    const records: PageNavigationRecord[] = []
    const { executor } = createExecutor(router, {
      onNavigate: (record) => records.push(record),
    })
    executor.enqueue({ commandId: 'cur', action: 'current', to: '' })
    executor.enqueue({ commandId: 'c1', action: 'push', to: '/target' })
    executor.enqueue({ commandId: 'same', action: 'push', to: '/target' })
    executor.enqueue({ commandId: 'missing', action: 'replace', to: '/no-such-hub-page' })
    await executor.waitForIdle()
    expect(records).toEqual([
      {
        commandId: 'c1',
        action: 'push',
        beforeUrl: '/start',
        afterUrl: '/target',
        status: 'ok',
      },
      {
        commandId: 'missing',
        action: 'replace',
        beforeUrl: '/target',
        afterUrl: '/no-such-hub-page',
        status: 'not_found',
      },
    ])

    // A guarded unsaved page never navigates, so it produces no flip record.
    records.length = 0
    const dirtyExecutor = createExecutor(router, {
      hasUnsaved: () => true,
      onNavigate: (record) => records.push(record),
    })
    dirtyExecutor.executor.enqueue({ commandId: 'blocked', action: 'push', to: '/good' })
    await dirtyExecutor.executor.waitForIdle()
    expect(router.currentRoute.value.fullPath).toBe('/no-such-hub-page')
    expect(records).toEqual([])
  })

  it('reports current without navigating and deduplicates repeated command ids', async () => {
    const { router } = await setupRouter('/start?from=chat')
    const { executor, results, post } = createExecutor(router)
    expect(executor.enqueue({ commandId: 'cur', action: 'current', to: '/target' })).toBe(true)
    expect(executor.enqueue({ commandId: 'cur', action: 'push', to: '/target' })).toBe(false)
    expect(executor.enqueue({ commandId: 'cur', action: 'current', to: '' })).toBe(false)
    await executor.waitForIdle()
    expect(router.currentRoute.value.path).toBe('/start')
    expect(post).toHaveBeenCalledTimes(1)
    expect(results[0]).toEqual({
      commandId: 'cur',
      body: { viewId: 'view-test', status: 'ok', url: '/start?from=chat' },
    })
  })

  it('keeps the queue moving when a result POST fails', async () => {
    const { router } = await setupRouter('/start')
    const post = vi
      .fn()
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce(undefined)
    const { executor } = createExecutor(router, { reportResult: post })
    executor.enqueue({ commandId: 'a', action: 'push', to: '/target' })
    executor.enqueue({ commandId: 'b', action: 'push', to: '/missing' })
    await executor.waitForIdle()
    expect(post).toHaveBeenCalledTimes(2)
    expect(router.currentRoute.value.path).toBe('/missing')
  })

  it('reports unsaved without navigating or opening a confirm dialog', async () => {
    const dirty = ref(true)
    const host = defineComponent({
      setup() {
        useUnsavedChanges(dirty)
        return () => h('div')
      },
    })
    const { router } = await setupRouter('/start')
    mount(host, { global: { plugins: [router] } })
    await flushPromises()
    expect(hasUnsaved()).toBe(true)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm')
    const { executor, results } = createExecutor(router, { hasUnsaved })
    executor.enqueue({ commandId: 'blocked', action: 'push', to: '/target' })
    await executor.waitForIdle()
    expect(router.currentRoute.value.path).toBe('/start')
    expect(confirm).not.toHaveBeenCalled()
    expect(results[0]).toEqual({
      commandId: 'blocked',
      body: { viewId: 'view-test', status: 'unsaved', url: '/start' },
    })
  })

  it('rejects external/malformed targets without leaving the current page', async () => {
    const { router } = await setupRouter('/start')
    expect(validatePageRouterTarget('/projects/p1/playbook#frame')).toBe('/projects/p1/playbook#frame')
    for (const target of [
      'https://evil.example/x',
      '//evil.example/x',
      'relative/path',
      '/\\evil',
      '/has space',
      '/api/v1/agents',
      `/${'a'.repeat(2050)}`,
    ]) {
      expect(validatePageRouterTarget(target)).toBeNull()
    }
    const { executor, results } = createExecutor(router)
    let index = 0
    for (const to of ['https://evil.example/x', '//evil.example/x', '/api/v1/agents']) {
      index += 1
      executor.enqueue({ commandId: `bad-${index}`, action: 'push', to })
    }
    await executor.waitForIdle()
    expect(router.currentRoute.value.fullPath).toBe('/start')
    expect(results.map((item) => item.body)).toEqual([
      { viewId: 'view-test', status: 'not_found', url: '/start' },
      { viewId: 'view-test', status: 'not_found', url: '/start' },
      { viewId: 'view-test', status: 'not_found', url: '/start' },
    ])
  })

  it('navigates unknown internal routes to the not-found page and reports not_found', async () => {
    const { router, wrapper } = await setupRouter('/start')
    const { executor, results } = createExecutor(router)
    executor.enqueue({ commandId: 'unknown', action: 'push', to: '/no-such-hub-page' })
    await executor.waitForIdle()
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('not-found')
    expect(router.currentRoute.value.fullPath).toBe('/no-such-hub-page')
    expect(wrapper.find('[data-testid="unknown-route-page"]').exists()).toBe(true)
    expect(results[0]).toEqual({
      commandId: 'unknown',
      body: { viewId: 'view-test', status: 'not_found', url: '/no-such-hub-page' },
    })
  })

  it('follows an internal route redirect and settles on the final route', async () => {
    const { router } = await setupRouter('/target')
    const { executor, results } = createExecutor(router)
    executor.enqueue({ commandId: 'old', action: 'push', to: '/old' })
    await executor.waitForIdle()
    expect(router.currentRoute.value.path).toBe('/start')
    expect(results[0]).toEqual({
      commandId: 'old',
      body: { viewId: 'view-test', status: 'ok', url: '/start' },
    })
  })

  it('preserves the route query and replace action while reporting the final URL', async () => {
    const { router } = await setupRouter('/start')
    const { executor, results } = createExecutor(router)
    executor.enqueue({
      commandId: 'filtered',
      action: 'replace',
      to: '/target?status=blocked&track=front',
    })
    await executor.waitForIdle()
    expect(router.currentRoute.value.path).toBe('/target')
    expect(router.currentRoute.value.query).toEqual({ status: 'blocked', track: 'front' })
    expect(results[0]).toEqual({
      commandId: 'filtered',
      body: {
        viewId: 'view-test',
        status: 'ok',
        url: '/target?status=blocked&track=front',
      },
    })
  })

  it('waits for a delayed hash target and reports anchor_missing on timeout', async () => {
    const { router } = await setupRouter('/start')
    // A 3s default window is too tight on a loaded CI box: the delayed target
    // resolves after the page's own delay timer, so give the positive case a
    // generous anchor window (the negative case below keeps a short one).
    const { executor, results } = createExecutor(router, { anchorTimeoutMs: 10_000, intervalMs: 10 })
    executor.enqueue({ commandId: 'anchor', action: 'push', to: '/target?delay=1#frame' })
    await executor.waitForIdle()
    await flushPromises()
    expect(results[0]?.body).toEqual({
      viewId: 'view-test',
      status: 'ok',
      url: '/target?delay=1#frame',
    })
    expect(scrollCalls.some((call) => call.id === 'frame')).toBe(true)

    scrollCalls = []
    const { executor: missingExecutor, results: missingResults } = createExecutor(router, {
      anchorTimeoutMs: 30,
    })
    missingExecutor.enqueue({
      commandId: 'missing-anchor',
      action: 'push',
      to: '/anchor#not-there',
    })
    await missingExecutor.waitForIdle()
    expect(missingResults[0]?.body).toEqual({
      viewId: 'view-test',
      status: 'anchor_missing',
      url: '/anchor#not-there',
    })
    expect(scrollCalls).toHaveLength(0)
  })
})

describe('page settled route ownership regression', () => {
  it('does not let a leaving ok page report ok for the next slow route', async () => {
    const { router } = await setupRouter('/start')
    expect(await waitForPageSettled('/start', { timeoutMs: 500, intervalMs: 5 })).toBe('ok')
    await router.push('/slow')
    const pending = waitForPageSettled('/slow', { timeoutMs: 400, intervalMs: 5 })
    let resolved = false
    void pending.then(() => {
      resolved = true
    })
    await flushPromises()
    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(router.currentRoute.value.path).toBe('/slow')
    expect(resolved).toBe(false)
    expect(pageSettledStatus('/slow')).toBeUndefined()
    slowStatus.value = 'ok'
    await expect(pending).resolves.toBe('ok')
  })

  it('does not let a leaving not_found page report not_found for the next slow route', async () => {
    const { router } = await setupRouter('/missing')
    expect(await waitForPageSettled('/missing', { timeoutMs: 500, intervalMs: 5 })).toBe('not_found')
    await router.push('/slow')
    const pending = waitForPageSettled('/slow', { timeoutMs: 400, intervalMs: 5 })
    let resolved = false
    void pending.then(() => {
      resolved = true
    })
    await flushPromises()
    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(resolved).toBe(false)
    expect(pageSettledStatus('/slow')).toBeUndefined()
    slowStatus.value = 'ok'
    await expect(pending).resolves.toBe('ok')
  })

  it('does not let the page_router executor resolve with the old page status before the slow page settles', async () => {
    const { router } = await setupRouter('/start')
    const { executor, results, post } = createExecutor(router, {
      settleTimeoutMs: 500,
      anchorTimeoutMs: 100,
    })
    executor.enqueue({ commandId: 'slow', action: 'push', to: '/slow' })
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/slow'))
    await flushPromises()
    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(post).not.toHaveBeenCalled()
    slowStatus.value = 'ok'
    await executor.waitForIdle()
    expect(post).toHaveBeenCalledTimes(1)
    expect(results[0]).toEqual({
      commandId: 'slow',
      body: { viewId: 'view-test', status: 'ok', url: '/slow' },
    })
  })

  it('reports the executor slow-page result after a leaving not_found page on the previous route', async () => {
    const { router } = await setupRouter('/missing')
    expect(await waitForPageSettled('/missing', { timeoutMs: 500, intervalMs: 5 })).toBe('not_found')
    const { executor, results, post } = createExecutor(router, {
      settleTimeoutMs: 500,
      anchorTimeoutMs: 100,
    })
    executor.enqueue({ commandId: 'slow-after-missing', action: 'push', to: '/slow' })
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/slow'))
    await flushPromises()
    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(post).not.toHaveBeenCalled()
    slowStatus.value = 'ok'
    await executor.waitForIdle()
    expect(results[0]).toEqual({
      commandId: 'slow-after-missing',
      body: { viewId: 'view-test', status: 'ok', url: '/slow' },
    })
  })

  it('reports pending then ok/not_found for the same persistent component across route params', async () => {
    const { router } = await setupRouter('/persist/a')
    await flushPromises()
    persistentLoaded.value = true
    await flushPromises()
    expect(await waitForPageSettled('/persist/a', { timeoutMs: 300, intervalMs: 5 })).toBe('ok')

    await router.push('/persist/b')
    const pending = waitForPageSettled('/persist/b', { timeoutMs: 300, intervalMs: 5 })
    let resolved = false
    void pending.then(() => {
      resolved = true
    })
    await flushPromises()
    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(resolved).toBe(false)
    expect(pageSettledStatus('/persist/b')).toBeUndefined()
    persistentLoaded.value = true
    await expect(pending).resolves.toBe('ok')

    await router.push('/persist/missing')
    expect(await waitForPageSettled('/persist/missing', { timeoutMs: 300, intervalMs: 5 })).toBe('not_found')
  })
})

describe('page settled direct mount compatibility', () => {
  it('reports the current route on direct mount and clearPageSettled resets it', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: coreRoutes })
    await router.push('/start')
    await router.isReady()
    clearPageSettled('/start')
    expect(pageSettledStatus('/start')).toBeUndefined()
    const wrapper = mount(OkPage, { global: { plugins: [router] } })
    expect(pageSettledStatus('/start')).toBe('ok')
    expect(await waitForPageSettled('/start', { timeoutMs: 100, intervalMs: 5 })).toBe('ok')
    clearPageSettled('/start')
    expect(pageSettledStatus('/start')).toBeUndefined()
    await clearPageSettled()
    wrapper.unmount()
  })
})

describe('page settled reporting on real pages', () => {
  it('reports not_found for a missing project, issue and knowledge file', async () => {
    const hub = createProjectHub({
      projects: [project()],
      issues: { 'proj-1': [] },
      knowledge: { 'proj-1': [{ path: 'docs/guide.md', content: '# guide' }] },
    })
    // Missing project.
    let mounted = await mountProjectPage('/projects/missing/issues', hub)
    expect(await waitForPageSettled('/projects/missing/issues', { timeoutMs: 1000 })).toBe('not_found')
    expect(mounted.wrapper.find('[data-testid="project-not-found"]').exists()).toBe(true)
    mounted.wrapper.unmount()

    // Missing issue in an existing project.
    clearPageSettled()
    mounted = await mountProjectPage('/projects/proj-1/issues/iss-missing', hub)
    expect(await waitForPageSettled('/projects/proj-1/issues/iss-missing', { timeoutMs: 1000 })).toBe(
      'not_found',
    )
    await flushPromises()
    expect(mounted.wrapper.find('[data-testid="issue-not-found"]').exists()).toBe(true)
    mounted.wrapper.unmount()

    // Missing knowledge file in an existing project.
    clearPageSettled()
    mounted = await mountProjectPage('/projects/proj-1/docs/missing.md', hub)
    expect(await waitForPageSettled('/projects/proj-1/docs/missing.md', { timeoutMs: 1000 })).toBe(
      'not_found',
    )
    await flushPromises()
    expect(mounted.wrapper.find('[data-testid="knowledge-file-missing"]').exists()).toBe(true)
    mounted.wrapper.unmount()
  })

  it('reports ok once a project document/playbook with hash anchors has settled', async () => {
    const hub = createProjectHub({
      projects: [project()],
      playbooks: {
        'proj-1': {
          content: '## Track\n\n- A：负责一\n\n## Frame\n\n目标\n\n## Brief\n\n说明\n\n## Handback\n\n交付\n\n## Rollup\n\n汇总\n\n## Proposal\n\n提议\n',
        },
      },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/playbook#frame', hub)
    expect(await waitForPageSettled('/projects/proj-1/playbook#frame', { timeoutMs: 1000 })).toBe('ok')
    await flushPromises()
    expect(wrapper.find('#track').exists()).toBe(true)
    expect(wrapper.find('#frame').exists()).toBe(true)
    expect(wrapper.find('#brief').exists()).toBe(true)
    expect(wrapper.find('#handback').exists()).toBe(true)
    expect(wrapper.find('#rollup').exists()).toBe(true)
    expect(wrapper.find('#proposal').exists()).toBe(true)
    expect(router.currentRoute.value.hash).toBe('#frame')
    wrapper.unmount()
  })

  it('reports not_found for a missing room and ok for an existing room', async () => {
    const okData = (data: unknown) =>
      ({ ok: true, status: 200, text: async () => JSON.stringify({ ok: true, data }) }) as unknown as Response
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'http://localhost')
      if (url.pathname === '/api/v1/agents') return okData({ agents: [] })
      if (url.pathname === '/api/v1/rooms') return okData({ rooms: [] })
      if (url.pathname === '/api/v1/meta') return okData({ runtimes: [] })
      if (url.pathname === '/api/v1/nodes') return okData({ nodes: [] })
      return okData({})
    })
    vi.stubGlobal('fetch', fetchMock)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/rooms', name: 'leaders', component: () => import('../../src/components/RouteContent.vue') },
        { path: '/rooms/:room', name: 'leader', component: { template: '<div />' } },
      ],
    })
    await router.push('/rooms/missing-room')
    await router.isReady()
    const { default: DesktopLeaderPage } = await import('../../src/components/leader/DesktopLeaderPage.vue')
    const wrapper = mount(DesktopLeaderPage, {
      props: { route: { name: 'leader', leaderId: 'missing-room', room: 'direct' }, onNavigate: vi.fn() },
      global: { plugins: [router] },
      attachTo: document.body,
    })
    expect(await waitForPageSettled('/rooms/missing-room', { timeoutMs: 1500 })).toBe('not_found')
    await flushPromises()
    expect(wrapper.find('.leader-room-missing').exists()).toBe(true)
    wrapper.unmount()
  })
})

describe('RouterHost not-found page', () => {
  it('not-found route renders existing NotFoundPage', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/rooms', name: 'leaders', component: OkPage },
        { path: '/:pathMatch(.*)*', name: 'not-found', component: OkPage },
      ],
    })
    await router.push('/nope')
    await router.isReady()
    const Host = defineComponent({
      setup() {
        const route = useRoute()
        const viewRoute = computed<Route>(() => viewRouteFromRouter(route))
        return () => h(RouteContent, { route: viewRoute.value, onNavigate: () => {} })
      },
    })
    const wrapper = mount(Host, { global: { plugins: [router] } })
    await flushPromises()
    expect(wrapper.find('[data-testid="not-found-page"]').exists()).toBe(true)
  })
})


describe('page command result API', () => {
  it('POSTs {viewId,status,url} to the command endpoint with the Boss bearer token', async () => {
    setAuthToken('boss-token-1')
    const fetchMock = vi.fn(async () =>
      ({
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ ok: true, data: { accepted: true } }),
      }) as unknown as Response,
    )
    vi.stubGlobal('fetch', fetchMock)
    try {
      await postUiCommandResult('cmd/1 2', {
        viewId: 'view-1',
        status: 'ok',
        url: '/agents/x#model',
      })
      expect(fetchMock).toHaveBeenCalledTimes(1)
      const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
      expect(url).toBe('/api/v1/ui/commands/cmd%2F1%202/result')
      expect(init.method).toBe('POST')
      expect(init.headers).toMatchObject({
        Authorization: 'Bearer boss-token-1',
        'Content-Type': 'application/json',
      })
      expect(JSON.parse(String(init.body))).toEqual({
        viewId: 'view-1',
        status: 'ok',
        url: '/agents/x#model',
      })
    } finally {
      clearAuthToken()
    }
  })
})
