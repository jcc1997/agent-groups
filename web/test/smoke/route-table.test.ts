import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it } from 'vitest'
import RouteContent from '../../src/components/RouteContent.vue'
import router, { routeMeta, routePath, viewRouteFromRouter } from '../../src/router'
import {
  isDashboardRoute,
  isLeaderConfigRoute,
  isLeaderDetailRoute,
  isNotFoundRoute,
  isNotFoundRouteName,
  isProjectDetailRoute,
  isProjectIssueRoute,
  isProjectKnowledgeRoute,
  isProjectOverviewRoute,
  isProjectPlaybookRoute,
  isProjectsRootRoute,
  isProjectSettingsRoute,
  isRoomRoute,
  isRoomsIndexRoute,
  isSettingsRoute,
  isSetupRouteName,
  routeDescriptors,
  routeShell,
  SETUP_ROUTE,
  viewRouteLabel,
  type PageLabelSources,
  type PageShell,
  type RouteMeta,
  type RouteName,
} from '../../src/lib/routeTable'
import { pageLabelForRoute, pageLabelForUrl, routeLikeFromViewUrl } from '../../src/lib/pageContext'
import { projectLocatorTitle } from '../../src/lib/projectView'
import { navItems } from '../../src/lib/nav'
import type { Route } from '../../src/types'

const ALL_ROUTE_NAMES: RouteName[] = [
  'dashboard',
  'leaders',
  'leader',
  'leader-config',
  'projects',
  'project',
  'project-settings',
  'project-playbook',
  'project-knowledge',
  'project-issue',
  'settings',
  'not-found',
]

const SAMPLES: Array<{ route: Route; path: string; meta: RouteMeta; shell: PageShell }> = [
  {
    route: { name: 'dashboard' },
    path: '/dashboard',
    meta: { section: 'dashboard', view: 'root', depth: 0, title: 'Dashboard' },
    shell: 'dashboard',
  },
  {
    route: { name: 'leaders' },
    path: '/rooms',
    meta: { section: 'leaders', view: 'root', depth: 0, title: '房间' },
    shell: 'leaders',
  },
  {
    route: { name: 'leader', leaderId: 'room-1', room: 'direct' },
    path: '/rooms/room-1',
    meta: {
      section: 'leaders',
      view: 'detail',
      depth: 1,
      title: '房间',
      backPath: '/rooms',
      backLabel: '房间',
    },
    shell: 'leaders',
  },
  {
    route: { name: 'leader-config', leaderId: 'leader-a' },
    path: '/agents/leader-a',
    meta: {
      section: 'leaders',
      view: 'detail',
      depth: 2,
      title: 'Leader 配置',
      backPath: '/rooms/leader-a',
      backLabel: '房间',
    },
    shell: 'leaders',
  },
  {
    route: { name: 'projects' },
    path: '/projects',
    meta: { section: 'projects', view: 'root', depth: 0, title: '项目' },
    shell: 'projects',
  },
  {
    route: { name: 'project', projectId: 'proj-1' },
    path: '/projects/proj-1/issues',
    meta: {
      section: 'projects',
      view: 'detail',
      depth: 1,
      title: '项目',
      backPath: '/projects',
      backLabel: '项目列表',
    },
    shell: 'projects',
  },
  {
    route: { name: 'project-settings', projectId: 'proj-1' },
    path: '/projects/proj-1/settings',
    meta: {
      section: 'projects',
      view: 'detail',
      depth: 2,
      title: '项目设置',
      backPath: '/projects/proj-1/issues',
      backLabel: '项目',
    },
    shell: 'projects',
  },
  {
    route: { name: 'project-playbook', projectId: 'proj-1' },
    path: '/projects/proj-1/playbook',
    meta: {
      section: 'projects',
      view: 'detail',
      depth: 2,
      title: 'Playbook',
      backPath: '/projects/proj-1/issues',
      backLabel: '项目',
    },
    shell: 'projects',
  },
  {
    route: { name: 'project-knowledge', projectId: 'proj-1', fileId: 'docs/guide.md' },
    path: '/projects/proj-1/docs/docs/guide.md',
    meta: {
      section: 'projects',
      view: 'detail',
      depth: 2,
      title: '知识库',
      backPath: '/projects/proj-1/issues',
      backLabel: '项目',
    },
    shell: 'projects',
  },
  {
    route: { name: 'project-issue', projectId: 'proj-1', issueId: 'iss-1' },
    path: '/projects/proj-1/issues/iss-1',
    meta: {
      section: 'projects',
      view: 'detail',
      depth: 2,
      title: 'issue',
      backPath: '/projects/proj-1/issues',
      backLabel: '项目',
    },
    shell: 'projects',
  },
  {
    route: { name: 'settings', section: 'cos' },
    path: '/settings/cos',
    meta: { section: 'settings', view: 'root', depth: 0, title: '设置' },
    shell: 'settings',
  },
  {
    route: { name: 'not-found' },
    path: '/404',
    meta: { section: 'projects', view: 'root', depth: 0, title: '没有这一页' },
    shell: 'not-found',
  },
]

describe('route descriptor table contract', () => {
  beforeEach(async () => {
    await router.replace('/rooms')
  })

  it('is keyed by every Route variant and stays in sync with router records', () => {
    const descriptors = routeDescriptors()
    expect(descriptors.map((descriptor) => descriptor.name).sort()).toEqual([...ALL_ROUTE_NAMES].sort())
    expect(new Set(descriptors.map((descriptor) => descriptor.pattern)).size).toBe(descriptors.length)
    expect(descriptors.at(-1)?.name).toBe('not-found')

    for (const sample of SAMPLES) {
      const resolved = router.resolve(sample.path)
      expect(resolved.name, sample.path).toBe(sample.route.name)
      expect(resolved.meta.title, sample.path).toBe(sample.meta.title)
    }
    expect(router.resolve('/setup').name).toBe(SETUP_ROUTE.name)
    expect(router.resolve('/setup').meta.title).toBe(SETUP_ROUTE.title)
    expect(isSetupRouteName(SETUP_ROUTE.name)).toBe(true)
    expect(isSetupRouteName('leaders')).toBe(false)
  })

  it('round-trips every Route variant through routePath and viewRouteFromRouter', async () => {
    for (const sample of SAMPLES) {
      expect(routePath(sample.route), sample.route.name).toBe(sample.path)
      await router.push(sample.path)
      expect(viewRouteFromRouter(router.currentRoute.value), sample.route.name).toEqual(sample.route)
    }
  })

  it('encodes and decodes path parameters with special characters', async () => {
    const special: Array<{ route: Route; path: string }> = [
      {
        route: { name: 'leader', leaderId: 'room/一 2?x#y', room: 'direct' },
        path: '/rooms/room%2F%E4%B8%80%202%3Fx%23y',
      },
      {
        route: { name: 'leader-config', leaderId: 'leader/一 2' },
        path: '/agents/leader%2F%E4%B8%80%202',
      },
      {
        route: { name: 'project', projectId: 'proj/一 2?x' },
        path: '/projects/proj%2F%E4%B8%80%202%3Fx/issues',
      },
      {
        route: { name: 'project-settings', projectId: 'proj/一 2' },
        path: '/projects/proj%2F%E4%B8%80%202/settings',
      },
      {
        route: { name: 'project-playbook', projectId: 'proj/一 2' },
        path: '/projects/proj%2F%E4%B8%80%202/playbook',
      },
      {
        route: { name: 'project-knowledge', projectId: 'proj/一 2', fileId: 'docs/指南 1/readme?.md' },
        path: '/projects/proj%2F%E4%B8%80%202/docs/docs/%E6%8C%87%E5%8D%97%201/readme%3F.md',
      },
      {
        route: { name: 'project-issue', projectId: 'proj-1', issueId: 'iss/一 2#x' },
        path: '/projects/proj-1/issues/iss%2F%E4%B8%80%202%23x',
      },
    ]
    for (const item of special) {
      expect(routePath(item.route), item.route.name).toBe(item.path)
      await router.push(item.path)
      expect(viewRouteFromRouter(router.currentRoute.value), item.route.name).toEqual(item.route)
    }

    await router.push('/projects/proj%2F%E4%B8%80%202/docs')
    expect(viewRouteFromRouter(router.currentRoute.value)).toEqual({
      name: 'project-knowledge',
      projectId: 'proj/一 2',
      fileId: '',
    })
  })

  it('encodes the leader thread query and reads back thread/hash from the location', async () => {
    const route: Route = {
      name: 'leader',
      leaderId: 'room-1',
      room: 'direct',
      thread: 'reply/1 2&x=y',
    }
    const path = routePath(route)
    expect(path).toBe('/rooms/room-1?thread=reply%2F1%202%26x%3Dy')
    await router.push(`${path}#msg-abc`)
    expect(viewRouteFromRouter(router.currentRoute.value)).toEqual({
      ...route,
      hash: '#msg-abc',
    })

    // routePath never serializes the parsed hash; the browser location keeps it.
    expect(routePath(viewRouteFromRouter(router.currentRoute.value))).toBe(path)

    const queryParsed = viewRouteFromRouter({
      name: 'leader',
      params: { room: 'room-1' },
      query: { thread: ['reply-a', 'reply-b'] },
      hash: '#msg-1',
    })
    expect(queryParsed).toEqual({
      name: 'leader',
      leaderId: 'room-1',
      room: 'direct',
      thread: 'reply-a',
      hash: '#msg-1',
    })

    const emptyQuery = viewRouteFromRouter({
      name: 'leader',
      params: { room: 'room-1' },
      query: { thread: '' },
      hash: '',
    })
    expect(emptyQuery).toEqual({ name: 'leader', leaderId: 'room-1', room: 'direct' })

    await router.push('/settings')
    expect(viewRouteFromRouter(router.currentRoute.value)).toEqual({
      name: 'settings',
      section: undefined,
    })
  })

  it('ignores thread query and hash on routes that do not model them', () => {
    for (const descriptor of routeDescriptors()) {
      if (descriptor.name === 'leader') continue
      const parsed = viewRouteFromRouter({
        name: descriptor.name,
        params: {
          room: 'r1',
          agent: 'a1',
          id: 'p1',
          issueId: 'i1',
          path: ['docs', 'a.md'],
          section: 'cos',
        },
        query: { thread: 'reply-a' },
        hash: '#msg-1',
      })
      expect(parsed.name).toBe(descriptor.name)
      expect('thread' in parsed).toBe(false)
      expect('hash' in parsed).toBe(false)
    }
  })

  it('keeps every route meta (section/view/depth/title/back) unchanged', () => {
    for (const sample of SAMPLES) {
      expect(routeMeta(sample.route), sample.route.name).toEqual(sample.meta)
    }
    expect(
      routeMeta({ name: 'leader-config', leaderId: 'a/一 2' }).backPath,
    ).toBe('/rooms/a%2F%E4%B8%80%202')
    expect(
      routeMeta({ name: 'project-issue', projectId: 'p/一 2', issueId: 'i1' }).backPath,
    ).toBe('/projects/p%2F%E4%B8%80%202/issues')
  })

  it('derives shell dispatch and category predicates from the same table', () => {
    const mountShell = (route: Route) =>
      mount(RouteContent, {
        props: { route, onNavigate: () => {} },
        global: {
          stubs: {
            DashboardPage: { template: '<div data-shell="dashboard" />' },
            DesktopLeaderPage: { template: '<div data-shell="leaders" />' },
            DesktopProjectPage: { template: '<div data-shell="projects" />' },
            NotFoundPage: { template: '<div data-shell="not-found" />' },
            SettingsPage: { template: '<div data-shell="settings" />' },
          },
        },
      })

    for (const sample of SAMPLES) {
      const { route, shell } = sample
      const name = route.name
      expect(routeShell(route), name).toBe(shell)
      expect(isDashboardRoute(route), `${name}.isDashboardRoute`).toBe(name === 'dashboard')

      const projectDetail = [
        'project',
        'project-settings',
        'project-playbook',
        'project-knowledge',
        'project-issue',
      ].includes(name)
      expect(isProjectsRootRoute(route), `${name}.isProjectsRootRoute`).toBe(name === 'projects')
      expect(isProjectOverviewRoute(route), `${name}.isProjectOverviewRoute`).toBe(name === 'project')
      expect(isProjectDetailRoute(route), `${name}.isProjectDetailRoute`).toBe(projectDetail)
      expect(isProjectIssueRoute(route), `${name}.isProjectIssueRoute`).toBe(name === 'project-issue')
      expect(isProjectPlaybookRoute(route), `${name}.isProjectPlaybookRoute`).toBe(
        name === 'project-playbook',
      )
      expect(isProjectKnowledgeRoute(route), `${name}.isProjectKnowledgeRoute`).toBe(
        name === 'project-knowledge',
      )
      expect(isProjectSettingsRoute(route), `${name}.isProjectSettingsRoute`).toBe(
        name === 'project-settings',
      )
      expect(isRoomsIndexRoute(route), `${name}.isRoomsIndexRoute`).toBe(name === 'leaders')
      expect(isRoomRoute(route), `${name}.isRoomRoute`).toBe(name === 'leader')
      expect(isLeaderConfigRoute(route), `${name}.isLeaderConfigRoute`).toBe(
        name === 'leader-config',
      )
      expect(isLeaderDetailRoute(route), `${name}.isLeaderDetailRoute`).toBe(
        name === 'leader' || name === 'leader-config',
      )
      expect(isSettingsRoute(route), `${name}.isSettingsRoute`).toBe(name === 'settings')
      expect(isNotFoundRoute(route), `${name}.isNotFoundRoute`).toBe(name === 'not-found')

      // Shell boundaries agree with the semantic predicates.
      expect(shell === 'dashboard').toBe(isDashboardRoute(route))
      expect(shell === 'leaders').toBe(isRoomsIndexRoute(route) || isLeaderDetailRoute(route))
      expect(shell === 'projects').toBe(isProjectsRootRoute(route) || isProjectDetailRoute(route))
      expect(shell === 'settings').toBe(isSettingsRoute(route))
      expect(shell === 'not-found').toBe(isNotFoundRoute(route))

      const wrapper = mountShell(route)
      expect(wrapper.find('[data-shell]').attributes('data-shell'), name).toBe(shell)
      wrapper.unmount()
    }
  })

  it('resolves unknown and removed addresses to not-found', async () => {
    for (const path of [
      '/nope',
      '/leaders',
      '/cos',
      '/acceptances',
      '/rooms/acceptance/room-a',
      '/projects/proj-1',
      '/projects/proj-1/knowledge/docs%2Fguide.md',
      '/projects/proj-1/board/iss-1',
    ]) {
      await router.push(path)
      expect(router.currentRoute.value.name, path).toBe('not-found')
      expect(viewRouteFromRouter(router.currentRoute.value), path).toEqual({ name: 'not-found' })
      expect(routeShell({ name: 'not-found' }), path).toBe('not-found')
    }
    expect(viewRouteFromRouter({ name: 'unknown-route', params: {} } as never)).toEqual({
      name: 'not-found',
    })
    expect(viewRouteFromRouter({ name: undefined, params: {} } as never)).toEqual({
      name: 'not-found',
    })
    expect(isNotFoundRouteName('not-found')).toBe(true)
    expect(isNotFoundRouteName('leaders')).toBe(false)
    expect(isNotFoundRouteName(undefined)).toBe(false)
  })

  it('derives navigation paths and not-found target paths from the table', () => {
    expect(navItems.map((item) => item.path)).toEqual([
      '/dashboard',
      '/projects',
      '/rooms',
      '/settings',
    ])
    expect(navItems.map((item) => item.path)).toEqual([
      routePath({ name: 'dashboard' }),
      routePath({ name: 'projects' }),
      routePath({ name: 'leaders' }),
      routePath({ name: 'settings' }),
    ])
  })

  it('derives page-context labels from descriptor labels and legacy path fallback', () => {
    const sources: PageLabelSources = {
      issueTitle: (projectId, issueId) =>
        projectId === 'p1' && issueId === 'issue-11' ? '断网记账' : undefined,
      projectName: (projectId) => (projectId === 'p1' ? '记账本' : undefined),
      roomTitle: (roomId) => (roomId === 'room-9' ? '小周' : undefined),
      agentName: (agentId) => (agentId === 'xiaozhou' ? '小周' : undefined),
    }

    expect(viewRouteLabel({ name: 'setup' }, sources)).toBe('初始化')
    expect(viewRouteLabel({ name: 'dashboard' }, sources)).toBe('Dashboard')
    expect(viewRouteLabel({ name: 'projects' }, sources)).toBe('项目')
    expect(
      viewRouteLabel({ name: 'project', params: { id: 'p1', projectId: 'p1' } }, sources),
    ).toBe('记账本')
    expect(
      viewRouteLabel({ name: 'project-issue', params: { id: 'p1', issueId: 'issue-11' } }, sources),
    ).toBe('#11 断网记账')
    expect(
      viewRouteLabel({ name: 'project-issue', params: { id: 'p2', issueId: 'issue-22' } }, sources),
    ).toBe('#22')
    expect(viewRouteLabel({ name: 'project-playbook', params: { id: 'p1' } }, sources)).toBe(
      'Playbook',
    )
    expect(viewRouteLabel({ name: 'project-knowledge', params: { id: 'p1' } }, sources)).toBe('文档')
    expect(viewRouteLabel({ name: 'project-settings', params: { id: 'p1' } }, sources)).toBe(
      '项目设置',
    )
    expect(viewRouteLabel({ name: 'leader-config', params: { agent: 'xiaozhou' } }, sources)).toBe(
      '小周',
    )
    expect(viewRouteLabel({ name: 'leader-config', params: { agent: 'other' } }, sources)).toBe(
      'Leader 配置',
    )
    expect(viewRouteLabel({ name: 'leaders' }, sources)).toBe('房间')
    expect(viewRouteLabel({ name: 'leader', params: { room: 'room-9' } }, sources)).toBe('小周')
    expect(viewRouteLabel({ name: 'leader', params: { room: 'other' } }, sources)).toBe('房间')
    expect(viewRouteLabel({ name: 'settings' }, sources)).toBe('设置')
    expect(viewRouteLabel({ name: 'not-found', path: '/404' }, sources)).toBe('没有这一页')
    expect(viewRouteLabel({ name: 'not-found', path: '/nope' }, sources)).toBe('nope')

    // Legacy unnamed-path labels (kept identical to the old path fallback).
    expect(pageLabelForRoute({ path: '/projects/p1/docs/prd.md', params: {} }, sources)).toBe('文档')
    expect(pageLabelForRoute({ path: '/projects/p1/playbook', params: {} }, sources)).toBe('Playbook')
    expect(pageLabelForRoute({ path: '/projects/p1/issues/issue-11', params: {} }, sources)).toBe(
      '#11 断网记账',
    )
    expect(pageLabelForRoute({ path: '/projects/p1/issues', params: {} }, sources)).toBe('记账本')
    expect(pageLabelForRoute({ path: '/settings/cos', params: {} }, sources)).toBe('设置')
    expect(pageLabelForRoute({ path: '/rooms/room-9', params: {} }, sources)).toBe('小周')
    expect(pageLabelForRoute({ path: '/rooms', params: {} }, sources)).toBe('房间')
    expect(pageLabelForRoute({ path: '/agents/xiaozhou', params: {} }, sources)).toBe('小周')
    expect(pageLabelForRoute({ path: '/projects', params: {} }, sources)).toBe('项目')
    // Quirks of the old unnamed fallback are preserved.
    expect(pageLabelForRoute({ path: '/projects/p1/settings', params: {} }, sources)).toBe('settings')
    expect(pageLabelForRoute({ path: '/projects/p1', params: {} }, sources)).toBe('p1')
    expect(pageLabelForRoute({ path: '/rooms/x/y', params: {} }, sources)).toBe('y')
    expect(
      pageLabelForRoute(
        { name: 'unknown-route', path: '/some/where/%E9%A1%B5%E9%9D%A2-seg', params: {} },
        sources,
      ),
    ).toBe('页面-seg')
    expect(pageLabelForRoute(null, sources)).toBe('页面')
  })

  it('classifies stored view URLs through the table path matcher', () => {
    expect(routeLikeFromViewUrl('/projects/p1/issues/issue-11?filter=high#task-1')).toEqual({
      name: 'project-issue',
      path: '/projects/p1/issues/issue-11',
      fullPath: '/projects/p1/issues/issue-11?filter=high#task-1',
      params: { id: 'p1', issueId: 'issue-11' },
    })
    expect(routeLikeFromViewUrl('/projects/p1/issues')).toMatchObject({
      name: 'project',
      params: { id: 'p1' },
    })
    expect(routeLikeFromViewUrl('/projects/p1/playbook')).toMatchObject({
      name: 'project-playbook',
      params: { id: 'p1' },
    })
    expect(routeLikeFromViewUrl('/projects/p1/docs/prd.md')).toMatchObject({
      name: 'project-knowledge',
      params: { id: 'p1', path: ['prd.md'] },
    })
    expect(routeLikeFromViewUrl('/projects/p1/settings')).toMatchObject({
      name: 'project-settings',
      params: { id: 'p1' },
    })
    expect(routeLikeFromViewUrl('/projects/p1/unknown')).toMatchObject({
      name: 'project',
      params: { id: 'p1' },
    })
    expect(routeLikeFromViewUrl('/projects/p1')).toMatchObject({
      name: 'project',
      params: { id: 'p1' },
    })
    expect(routeLikeFromViewUrl('/projects')).toMatchObject({ name: 'projects', params: {} })
    expect(routeLikeFromViewUrl('/rooms/r1')).toMatchObject({
      name: 'leader',
      params: { room: 'r1' },
    })
    expect(routeLikeFromViewUrl('/rooms')).toMatchObject({ name: 'leaders', params: {} })
    expect(routeLikeFromViewUrl('/agents/a1')).toMatchObject({
      name: 'leader-config',
      params: { agent: 'a1' },
    })
    expect(routeLikeFromViewUrl('/settings/cos')).toMatchObject({
      name: 'settings',
      params: { section: 'cos' },
    })
    expect(routeLikeFromViewUrl('/settings')).toMatchObject({ name: 'settings', params: {} })
    expect(routeLikeFromViewUrl('/setup')).toEqual({
      path: '/setup',
      fullPath: '/setup',
      params: {},
    })

    expect(pageLabelForUrl('/projects/p1/issues/issue-11?filter=high#task-1', {
      issueTitle: () => '断网记账',
    })).toBe('#11 断网记账')
    expect(pageLabelForUrl('/agents/xiaozhou#model', { agentName: () => '小周' })).toBe('小周')
  })

  it('derives project top-locator titles from the table', () => {
    expect(projectLocatorTitle({ routeName: 'projects' })).toBe('项目')
    expect(projectLocatorTitle({ routeName: 'project', projectName: '记账本' })).toBe('记账本')
    expect(projectLocatorTitle({ routeName: 'project-playbook', projectName: '记账本' })).toBe(
      '记账本 - Playbook',
    )
    expect(projectLocatorTitle({ routeName: 'project-knowledge', projectName: '记账本' })).toBe(
      '记账本 - 文档',
    )
    expect(
      projectLocatorTitle({
        routeName: 'project-issue',
        projectName: '记账本',
        issueTitle: '同步不重复',
      }),
    ).toBe('记账本 - 同步不重复')
    expect(
      projectLocatorTitle({ routeName: 'project-issue', projectName: '记账本', issueNotFound: true }),
    ).toBe('记账本 - issue 不存在')
    expect(projectLocatorTitle({ routeName: 'project-settings', projectName: '记账本' })).toBe(
      '记账本 - 项目设置',
    )
    expect(projectLocatorTitle({ routeName: 'leaders', projectName: '记账本' })).toBe('记账本')
    expect(projectLocatorTitle({ routeName: 'unknown', projectName: ' ' })).toBe('项目')
  })
})
