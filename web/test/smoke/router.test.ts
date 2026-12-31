import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, type RouteLocationNormalized, type RouteLocationNormalizedLoaded } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import RouteContent from '../../src/components/RouteContent.vue'
import router, { createScrollBehavior, routeMeta, routePath, scrollBehavior, viewRouteFromRouter } from '../../src/router'
import { useProjectsStore } from '../../src/stores/projects'

function currentView() {
  return viewRouteFromRouter(router.currentRoute.value)
}

describe('page frame routes', () => {
  beforeEach(async () => {
    await router.replace('/rooms')
  })

  it('resolves /projects to the projects page', async () => {
    await router.push('/projects')
    expect(router.currentRoute.value.name).toBe('projects')
    expect(currentView()).toEqual({ name: 'projects' })
  })

  it('resolves /projects/:id/issues to the existing project page', async () => {
    await router.push('/projects/proj-1/issues')
    expect(router.currentRoute.value.name).toBe('project')
    expect(currentView()).toEqual({ name: 'project', projectId: 'proj-1' })
  })

  it('resolves /projects/:id/issues/:issueId and keeps its hash across a refresh', async () => {
    await router.push('/projects/proj-1/issues/iss-1#task-31')
    expect(router.currentRoute.value.name).toBe('project-issue')
    expect(router.currentRoute.value.hash).toBe('#task-31')
    expect(currentView()).toEqual({
      name: 'project-issue',
      projectId: 'proj-1',
      issueId: 'iss-1',
    })

    await router.replace(router.currentRoute.value.fullPath)
    expect(router.currentRoute.value.hash).toBe('#task-31')
    expect(currentView()).toEqual({
      name: 'project-issue',
      projectId: 'proj-1',
      issueId: 'iss-1',
    })
  })

  it('resolves /projects/:id/playbook to the placeholder route', async () => {
    await router.push('/projects/proj-1/playbook#frame')
    expect(router.currentRoute.value.name).toBe('project-playbook')
    expect(router.currentRoute.value.hash).toBe('#frame')
    expect(currentView()).toEqual({ name: 'project-playbook', projectId: 'proj-1' })
  })

  it('dispatches project-playbook to the project page with the Playbook panel (no placeholder stub)', async () => {
    const projects = useProjectsStore()
    projects.projects = [{ id: 'proj-1', name: '项目一', status: 'active' }]
    projects.loaded = true
    projects.details = {
      'proj-1': { project: projects.projects[0]!, issues: [] },
    }
    projects.playbooks = {
      'proj-1': { projectId: 'proj-1', content: '## Frame\n\n目标说明', updatedAt: '2026-12-26T00:00:00Z' },
    }
    const memory = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/projects/:id/playbook', name: 'project-playbook', component: { template: '<div />' } }],
    })
    await memory.push('/projects/proj-1/playbook')
    await memory.isReady()
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ ok: true, data: { files: [], agents: [] } }),
      }) as unknown as Response),
    )
    const wrapper = mount(RouteContent, {
      props: {
        route: { name: 'project-playbook', projectId: 'proj-1' },
        onNavigate: vi.fn(),
      },
      global: { plugins: [memory] },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="page-stub"]').exists()).toBe(false)
    const page = wrapper.get('[data-testid="project-page"]')
    expect(page.attributes('data-route')).toBe('project-playbook')
    expect(wrapper.find('[data-testid="playbook-page"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="playbook-body"]').text()).toContain('目标说明')
    expect(wrapper.get('[data-testid="project-locator"]').text()).toBe('项目一 - Playbook')
    expect(wrapper.findAll('[data-testid="project-back"], [data-testid="project-back-to-list"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="project-back"]').exists()).toBe(true)
  })

  it('resolves /projects/:id/docs/... and joins the path segments into fileId', async () => {
    await router.push('/projects/proj-1/docs/docs/guide.md#intro')
    expect(router.currentRoute.value.name).toBe('project-knowledge')
    expect(router.currentRoute.value.hash).toBe('#intro')
    expect(currentView()).toEqual({
      name: 'project-knowledge',
      projectId: 'proj-1',
      fileId: 'docs/guide.md',
    })

    await router.push('/projects/proj-1/docs')
    expect(currentView()).toEqual({
      name: 'project-knowledge',
      projectId: 'proj-1',
      fileId: '',
    })
  })

  it('resolves /agents/:agent to LeaderConfig with the temporary leaderId mapping', async () => {
    await router.push('/agents/leader-a#model')
    expect(router.currentRoute.value.name).toBe('leader-config')
    expect(router.currentRoute.value.hash).toBe('#model')
    expect(currentView()).toEqual({ name: 'leader-config', leaderId: 'leader-a' })
  })

  it('resolves /rooms and /rooms/:room to the existing Leader pages', async () => {
    await router.push('/rooms')
    expect(router.currentRoute.value.name).toBe('leaders')
    expect(currentView()).toEqual({ name: 'leaders' })

    await router.push('/rooms/room-1#msg-abc')
    expect(router.currentRoute.value.name).toBe('leader')
    expect(router.currentRoute.value.hash).toBe('#msg-abc')
    expect(currentView()).toEqual({ name: 'leader', leaderId: 'room-1', room: 'direct', hash: '#msg-abc' })
  })

  it('resolves /settings and /settings/:section', async () => {
    await router.push('/settings')
    expect(router.currentRoute.value.name).toBe('settings')
    expect(currentView()).toEqual({ name: 'settings', section: undefined })

    await router.push('/settings/cos')
    expect(currentView()).toEqual({ name: 'settings', section: 'cos' })
  })

  it('keeps /setup and the temporary /projects/:id/settings route', async () => {
    await router.push('/setup')
    expect(router.currentRoute.value.name).toBe('setup')

    await router.push('/projects/proj-1/settings')
    expect(router.currentRoute.value.name).toBe('project-settings')
    expect(currentView()).toEqual({ name: 'project-settings', projectId: 'proj-1' })
  })

  it('redirects / to the default home (/dashboard) keeping the query and hash', async () => {
    await router.push('/?token=abc123&from=bookmark#frame')
    expect(router.currentRoute.value.path).toBe('/dashboard')
    expect(router.currentRoute.value.query).toEqual({ token: 'abc123', from: 'bookmark' })
    expect(router.currentRoute.value.hash).toBe('#frame')
  })

  it('renders not-found for unknown and removed old addresses', async () => {
    for (const path of [
      '/nope',
      '/leaders',
      '/leaders/leader-a/direct',
      '/leaders/leader-a/acceptance',
      '/leaders/leader-a/config',
      '/acceptances',
      '/cos',
      '/meetings',
      '/meetings/m-1',
      '/meetings/m-1/chat',
      '/rooms/acceptance/room-a',
      '/rooms/meeting/m-1',
      '/projects/proj-1',
      '/projects/proj-1/knowledge/docs%2Fguide.md',
      '/projects/proj-1/board/iss-1',
    ]) {
      await router.push(path)
      expect(router.currentRoute.value.name, path).toBe('not-found')
      expect(currentView(), path).toEqual({ name: 'not-found' })
    }
  })

  it('keeps the address and query on an unknown path and sets the not-found title', async () => {
    await router.push('/rooms/acceptance/room-a?token=def456&from=bookmark')
    expect(router.currentRoute.value.name).toBe('not-found')
    expect(router.currentRoute.value.path).toBe('/rooms/acceptance/room-a')
    expect(router.currentRoute.value.query).toEqual({ token: 'def456', from: 'bookmark' })
    expect(document.title).toContain('没有这一页')
  })

  it('dispatches not-found through RouteContent with its two navigation entries', async () => {
    const onNavigate = vi.fn()
    const wrapper = mount(RouteContent, {
      props: { route: { name: 'not-found' }, onNavigate },
    })
    expect(wrapper.get('[data-testid="not-found-page"]').text()).toContain('没有这一页')
    await wrapper.get('[data-testid="not-found-projects"]').trigger('click')
    await wrapper.get('[data-testid="not-found-rooms"]').trigger('click')
    expect(onNavigate).toHaveBeenNthCalledWith(1, '/projects')
    expect(onNavigate).toHaveBeenNthCalledWith(2, '/rooms')
  })
})

describe('route helpers use the new URLs', () => {
  it('builds every new URL from a Route', () => {
    expect(routePath({ name: 'leaders' })).toBe('/rooms')
    expect(routePath({ name: 'leader', leaderId: 'room-1', room: 'direct' })).toBe('/rooms/room-1')
    expect(routePath({ name: 'leader-config', leaderId: 'leader-a' })).toBe('/agents/leader-a')
    expect(routePath({ name: 'projects' })).toBe('/projects')
    expect(routePath({ name: 'project', projectId: 'proj-1' })).toBe('/projects/proj-1/issues')
    expect(routePath({ name: 'project-playbook', projectId: 'proj-1' })).toBe(
      '/projects/proj-1/playbook',
    )
    expect(routePath({ name: 'project-settings', projectId: 'proj-1' })).toBe(
      '/projects/proj-1/settings',
    )
    expect(
      routePath({ name: 'project-knowledge', projectId: 'proj-1', fileId: 'docs/guide.md' }),
    ).toBe('/projects/proj-1/docs/docs/guide.md')
    expect(routePath({ name: 'project-knowledge', projectId: 'proj-1', fileId: '' })).toBe(
      '/projects/proj-1/docs',
    )
    expect(
      routePath({ name: 'project-issue', projectId: 'proj-1', issueId: 'iss-1' }),
    ).toBe('/projects/proj-1/issues/iss-1')
    expect(routePath({ name: 'settings', section: 'cos' })).toBe('/settings/cos')
  })

  it('maps not-found metadata to a valid section and title', () => {
    const meta = routeMeta({ name: 'not-found' })
    expect(meta.title).toBe('没有这一页')
    expect(['leaders', 'projects', 'settings']).toContain(meta.section)
    expect(meta.view).toBe('root')
  })

  it('points every backPath at the new addresses', () => {
    expect(routeMeta({ name: 'leader', leaderId: 'room-1', room: 'direct' }).backPath).toBe('/rooms')
    expect(routeMeta({ name: 'leader-config', leaderId: 'leader-a' }).backPath).toBe('/rooms/leader-a')
    expect(routeMeta({ name: 'project', projectId: 'proj-1' }).backPath).toBe('/projects')
    for (const route of [
      { name: 'project-settings' as const, projectId: 'proj-1' },
      { name: 'project-knowledge' as const, projectId: 'proj-1', fileId: 'docs/guide.md' },
      { name: 'project-issue' as const, projectId: 'proj-1', issueId: 'iss-1' },
      { name: 'project-playbook' as const, projectId: 'proj-1' },
    ]) {
      expect(routeMeta(route).backPath).toBe('/projects/proj-1/issues')
    }
  })

  it('waits for hash targets, scrolls once and falls back to the top otherwise', async () => {
    const to = (hash: string) => ({ hash }) as unknown as RouteLocationNormalized
    const from = {} as unknown as RouteLocationNormalizedLoaded
    const fast = createScrollBehavior({ timeoutMs: 20, intervalMs: 4 })
    const scrolled: string[] = []
    const original = HTMLElement.prototype.scrollIntoView
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: function scrollIntoViewStub(this: HTMLElement) {
        if (this.id) scrolled.push(this.id)
      },
    })
    try {
      expect(await scrollBehavior(to(''), from, null)).toEqual({ top: 0 })
      expect(await fast(to('#frame'), from, null)).toEqual({ top: 0 })

      const target = document.createElement('div')
      target.id = 'frame'
      document.body.appendChild(target)
      expect(await fast(to('#frame'), from, null)).toBe(false)
      expect(scrolled).toContain('frame')
      expect(await fast(to('#task-31'), from, null)).toEqual({ top: 0 })
    } finally {
      if (original) HTMLElement.prototype.scrollIntoView = original
      else delete (HTMLElement.prototype as { scrollIntoView?: unknown }).scrollIntoView
    }
  })

  it('resets the main scroll only on path/params changes, not query-only or hash-only navigations', async () => {
    const main = document.createElement('main')
    main.className = 'main'
    document.body.appendChild(main)
    main.scrollTop = 140
    const target = document.createElement('div')
    target.id = 'section-1'
    document.body.appendChild(target)
    const scrolled: string[] = []
    const original = HTMLElement.prototype.scrollIntoView
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: function scrollIntoViewStub(this: HTMLElement) {
        if (this.id) scrolled.push(this.id)
      },
    })
    const from = (path: string) =>
      ({ path, hash: '' }) as unknown as RouteLocationNormalizedLoaded
    const to = (path: string, hash = '') =>
      ({ path, hash }) as unknown as RouteLocationNormalized
    const fast = createScrollBehavior({ timeoutMs: 0, intervalMs: 1 })
    try {
      // Issue filter / thread query changes keep both path and scroll position.
      expect(await fast(to('/projects/proj-1/issues'), from('/projects/proj-1/issues'), null)).toBe(false)
      expect(main.scrollTop).toBe(140)
      expect(await fast(to('/rooms/room-1'), from('/rooms/room-1'), null)).toBe(false)
      expect(main.scrollTop).toBe(140)

      // Hash-only navigation scrolls to the anchor without resetting `.main`.
      expect(await fast(to('/rooms/room-1', '#section-1'), from('/rooms/room-1'), null)).toBe(false)
      expect(scrolled).toEqual(['section-1'])
      expect(main.scrollTop).toBe(140)
      expect(await fast(to('/rooms/room-1', '#missing'), from('/rooms/room-1'), null)).toBe(false)
      expect(main.scrollTop).toBe(140)

      // A real page switch (path or resolved params) still resets `.main`.
      expect(await fast(to('/projects/proj-2/issues'), from('/projects/proj-1/issues'), null)).toEqual({ top: 0 })
      expect(main.scrollTop).toBe(0)
      main.scrollTop = 90
      expect(await fast(to('/rooms/room-2'), from('/rooms/room-1'), null)).toEqual({ top: 0 })
      expect(main.scrollTop).toBe(0)
    } finally {
      if (original) HTMLElement.prototype.scrollIntoView = original
      else delete (HTMLElement.prototype as { scrollIntoView?: unknown }).scrollIntoView
    }
  })

  it('waits for a dynamically rendered anchor before scrolling and times out missing ones', async () => {
    vi.useFakeTimers()
    const to = (hash: string) => ({ hash }) as unknown as RouteLocationNormalized
    const from = {} as unknown as RouteLocationNormalizedLoaded
    const fast = createScrollBehavior({ timeoutMs: 50, intervalMs: 5 })
    const scrolled: string[] = []
    const original = HTMLElement.prototype.scrollIntoView
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: function scrollIntoViewStub(this: HTMLElement) {
        if (this.id) scrolled.push(this.id)
      },
    })
    try {
      const pending = fast(to('#task-31'), from, null)
      await Promise.resolve()
      const target = document.createElement('div')
      target.id = 'task-31'
      document.body.appendChild(target)
      await vi.advanceTimersByTimeAsync(5)
      await expect(pending).resolves.toBe(false)
      expect(scrolled).toEqual(['task-31'])

      const missing = fast(to('#never-there'), from, null)
      await vi.advanceTimersByTimeAsync(50)
      await expect(missing).resolves.toEqual({ top: 0 })
    } finally {
      if (original) HTMLElement.prototype.scrollIntoView = original
      else delete (HTMLElement.prototype as { scrollIntoView?: unknown }).scrollIntoView
    }
  })
})
