import fs from 'node:fs'
import path from 'node:path'
import { nextTick } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import {
  createProject,
  getProjectPlaybook,
  normalizeProject,
  normalizeProjectPlaybook,
  updateProject,
  updateProjectPlaybook,
} from '../../src/api/projects'
import {
  initialProjectForm,
  projectCreateInput,
  projectEditPatch,
  projectLocationMode,
  validateProjectForm,
} from '../../src/lib/projectForm'
import {
  LAST_PROJECT_STORAGE_KEY,
  projectCountsLabel,
  projectIssueCounts,
  projectLocationSummary,
  selectInitialProjectId,
} from '../../src/lib/projectShell'
import { projectLocatorTitle } from '../../src/lib/projectView'
import { useEventsStore } from '../../src/stores/events'
import { useNodesStore } from '../../src/stores/nodes'
import { useProjectsStore } from '../../src/stores/projects'
import { useUiStore } from '../../src/stores/ui'
import {
  createProjectHub,
  flushSse,
  issue,
  jsonResponse,
  mountProjectPage,
  node,
  project,
} from './projectTestUtils'

describe('project and playbook API contracts', () => {
  it('normalizes project location, playbook and archivedAt fields (camel + snake aliases)', () => {
    const normalized = normalizeProject({
      id: 'proj-1',
      name: '仓库项目',
      status: 'ARCHIVED',
      repo_url: 'https://github.com/acme/app',
      default_branch: 'main',
      node_id: 'node-1',
      dir: '/srv/app',
      playbookContent: '## Track',
      archived_at: '2026-12-26T00:00:00Z',
    })
    expect(normalized).toMatchObject({
      id: 'proj-1',
      name: '仓库项目',
      status: 'archived',
      repoUrl: 'https://github.com/acme/app',
      defaultBranch: 'main',
      nodeId: 'node-1',
      directory: '/srv/app',
      playbook: '## Track',
      archivedAt: '2026-12-26T00:00:00Z',
    })

    const playbook = normalizeProjectPlaybook(
      { projectId: 'proj-1', content: '  ## Frame\n\n正文  \n', updatedAt: '2026-12-26T01:00:00Z' },
      'fallback',
    )
    expect(playbook).toEqual({
      projectId: 'proj-1',
      content: '  ## Frame\n\n正文  \n',
      updatedAt: '2026-12-26T01:00:00Z',
    })
    expect(normalizeProjectPlaybook({ content: 3 }, 'proj-fallback')).toEqual({
      projectId: 'proj-fallback',
      content: '3',
      updatedAt: undefined,
    })
  })

  it('createProject POSTs trimmed optional fields for repo and node locations', async () => {
    const requests: { url: string; init?: RequestInit }[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
        requests.push({ url: String(url), init })
        const body = JSON.parse(String(init?.body ?? '{}'))
        return jsonResponse(200, {
          ok: true,
          data: {
            project: {
              id: 'proj-new',
              name: body.name,
              description: body.description ?? '',
              status: 'active',
              repoUrl: body.repoUrl,
              defaultBranch: body.defaultBranch,
              nodeId: body.nodeId,
              directory: body.directory,
            },
          },
        })
      }),
    )

    const repoProject = await createProject({
      name: '  新仓库项目  ',
      description: '  一句话说明  ',
      repoUrl: '  https://github.com/acme/new  ',
      defaultBranch: '  main  ',
    })
    expect(requests[0]!.url).toBe('/api/v1/projects')
    expect(requests[0]!.init?.method).toBe('POST')
    expect(JSON.parse(String(requests[0]!.init?.body))).toEqual({
      name: '新仓库项目',
      description: '一句话说明',
      repoUrl: 'https://github.com/acme/new',
      defaultBranch: 'main',
    })
    expect(repoProject).toMatchObject({
      id: 'proj-new',
      name: '新仓库项目',
      repoUrl: 'https://github.com/acme/new',
      defaultBranch: 'main',
      status: 'active',
    })

    await createProject({ name: '节点项目', nodeId: ' node-1 ', directory: ' /srv/app ' })
    expect(JSON.parse(String(requests[1]!.init?.body))).toEqual({
      name: '节点项目',
      nodeId: 'node-1',
      directory: '/srv/app',
    })
  })

  it('updateProject PATCHes only defined fields, keeps empty strings to clear, and supports archive', async () => {
    const requests: { url: string; init?: RequestInit }[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
        requests.push({ url: String(url), init })
        const body = JSON.parse(String(init?.body ?? '{}'))
        return jsonResponse(200, {
          ok: true,
          data: {
            project: {
              id: 'proj-1',
              name: body.name ?? '旧名',
              description: body.description ?? '',
              status: body.status ?? 'active',
              ...(body.repoUrl ? { repoUrl: body.repoUrl } : {}),
              ...(body.defaultBranch ? { defaultBranch: body.defaultBranch } : {}),
              ...(body.nodeId ? { nodeId: body.nodeId } : {}),
              ...(body.directory ? { directory: body.directory } : {}),
              ...(body.status === 'archived' ? { archivedAt: '2026-12-26T00:00:00Z' } : {}),
            },
          },
        })
      }),
    )

    const cleared = await updateProject('proj-1', {
      repoUrl: '',
      defaultBranch: '',
      nodeId: '',
      directory: '',
      status: 'archived',
    })
    expect(requests[0]!.url).toBe('/api/v1/projects/proj-1')
    expect(requests[0]!.init?.method).toBe('PATCH')
    expect(JSON.parse(String(requests[0]!.init?.body))).toEqual({
      repoUrl: '',
      defaultBranch: '',
      nodeId: '',
      directory: '',
      status: 'archived',
    })
    expect(cleared).toMatchObject({ id: 'proj-1', status: 'archived', archivedAt: '2026-12-26T00:00:00Z' })
    expect(cleared.repoUrl).toBeUndefined()

    await updateProject('proj-1', { name: '改名' })
    expect(JSON.parse(String(requests[1]!.init?.body))).toEqual({ name: '改名' })
  })

  it('get/put playbook use the dedicated endpoints, body and envelope errors', async () => {
    const requests: { url: string; init?: RequestInit }[] = []
    let mode: 'get' | 'put' | 'error' = 'get'
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
        requests.push({ url: String(url), init })
        if (mode === 'error') {
          return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'Playbook 不存在' } })
        }
        if (mode === 'get') {
          return jsonResponse(200, {
            ok: true,
            data: { projectId: 'proj-1', content: '## Frame\n\n原内容', updatedAt: '2026-12-26T00:00:00Z' },
          })
        }
        const body = JSON.parse(String(init?.body ?? '{}'))
        return jsonResponse(200, {
          ok: true,
          data: { projectId: 'proj-1', content: body.content, updatedAt: '2026-12-26T02:00:00Z' },
        })
      }),
    )

    const loaded = await getProjectPlaybook('proj-1')
    expect(requests[0]!.url).toBe('/api/v1/projects/proj-1/playbook')
    expect(requests[0]!.init?.method ?? 'GET').toBe('GET')
    expect(loaded).toEqual({
      projectId: 'proj-1',
      content: '## Frame\n\n原内容',
      updatedAt: '2026-12-26T00:00:00Z',
    })

    mode = 'put'
    const content = '## Frame\n\n覆盖内容\n'
    const saved = await updateProjectPlaybook('proj-1', content)
    expect(requests[1]!.url).toBe('/api/v1/projects/proj-1/playbook')
    expect(requests[1]!.init?.method).toBe('PUT')
    expect(JSON.parse(String(requests[1]!.init?.body))).toEqual({ content })
    expect(saved).toEqual({
      projectId: 'proj-1',
      content,
      updatedAt: '2026-12-26T02:00:00Z',
    })

    mode = 'error'
    await expect(getProjectPlaybook('missing')).rejects.toThrow('Playbook 不存在')
  })
})

describe('project form and shell pure helpers', () => {
  it('validates location modes, clears other mode fields, and builds create/edit payloads', () => {
    const base = {
      name: '项目',
      description: '说明',
      mode: 'none' as const,
      repoUrl: '',
      defaultBranch: '',
      nodeId: '',
      directory: '',
    }
    expect(validateProjectForm(base)).toBeUndefined()
    expect(validateProjectForm({ ...base, name: '   ' })).toBe('请填写项目名')
    expect(validateProjectForm({ ...base, mode: 'repo' })).toBe('请填写 Git 仓库地址')
    expect(validateProjectForm({ ...base, mode: 'node' })).toBe('请选择机器')
    expect(validateProjectForm({ ...base, mode: 'node', nodeId: 'node-1' })).toBe('请填写机器上的目录')

    expect(projectLocationMode(project({ repoUrl: 'https://repo', defaultBranch: 'main' }))).toBe('repo')
    expect(projectLocationMode(project({ nodeId: 'node-1', directory: '/srv' }))).toBe('node')
    expect(projectLocationMode(project())).toBe('none')
    expect(initialProjectForm(project({ name: '旧', repoUrl: 'https://repo' }))).toMatchObject({
      name: '旧',
      mode: 'repo',
      repoUrl: 'https://repo',
    })

    expect(
      projectCreateInput({
        ...base,
        name: ' 新 ',
        mode: 'repo',
        repoUrl: ' https://repo ',
        defaultBranch: 'dev',
        nodeId: 'ignored-node',
        directory: '/ignored',
      }),
    ).toEqual({ name: '新', description: '说明', repoUrl: 'https://repo', defaultBranch: 'dev' })
    expect(
      projectCreateInput({ ...base, description: '', mode: 'node', nodeId: 'node-1', directory: '/srv' }),
    ).toEqual({ name: '项目', nodeId: 'node-1', directory: '/srv' })
    expect(projectCreateInput({ ...base, mode: 'none', repoUrl: 'ignored' })).toEqual({
      name: '项目',
      description: '说明',
    })

    expect(
      projectEditPatch({
        ...base,
        name: ' 改名 ',
        mode: 'node',
        repoUrl: 'old-repo',
        defaultBranch: 'old-branch',
        nodeId: ' node-1 ',
        directory: ' /srv ',
      }),
    ).toEqual({
      name: '改名',
      description: '说明',
      repoUrl: '',
      defaultBranch: '',
      nodeId: 'node-1',
      directory: '/srv',
    })
    expect(
      projectEditPatch({ ...base, mode: 'none', repoUrl: 'x', defaultBranch: 'y', nodeId: 'n', directory: '/d' }),
    ).toEqual({
      name: '项目',
      description: '说明',
      repoUrl: '',
      defaultBranch: '',
      nodeId: '',
      directory: '',
    })
  })

  it('selects last-viewed or first active project, counts pending requests, and summarizes location', () => {
    const projects = [
      project({ id: 'archived', status: 'archived' }),
      project({ id: 'active-1' }),
      project({ id: 'active-2' }),
    ]
    expect(selectInitialProjectId([], 'active-1')).toBe('')
    expect(selectInitialProjectId(projects, 'active-2')).toBe('active-2')
    expect(selectInitialProjectId(projects, 'missing')).toBe('active-1')
    expect(selectInitialProjectId(projects, 'archived')).toBe('active-1')
    expect(selectInitialProjectId([projects[0]!], 'missing')).toBe('archived')

    const counts = projectIssueCounts([
      issue('a', 'open', 'A', { pendingRequest: { id: 'req-1' } }),
      issue('b', 'accepting', 'B'),
      issue('c', 'accepted', 'C', { pendingRequest: { id: 'req-2' } }),
      issue('d', 'cancelled', 'D'),
    ])
    expect(counts).toEqual({ total: 4, active: 2, unhandled: 0, pendingApproval: 2, leaders: 0 })
    expect(projectCountsLabel(undefined)).toBe('0 个 issue · 0 进行中 · 0 未处理 · 0 位 Leader')

    // Feedback 153: total / in-progress / unhandled / participating Leaders.
    const mixed = [
      issue('e', 'draft', 'E', { ownerAgentId: 'leader-a' }),
      issue('f', 'open', 'F', { ownerAgentId: 'leader-a' }),
      issue('g', 'open', 'G', { ownerAgentId: 'leader-b', pendingRequest: { id: 'req-3' } }),
      issue('h', 'open', 'H', { ownerAgentId: 'leader-c', archivedAt: '2026-12-25T00:00:00Z' }),
    ]
    expect(projectIssueCounts(mixed)).toEqual({
      total: 3,
      active: 2,
      unhandled: 1,
      pendingApproval: 1,
      leaders: 2,
    })
    expect(projectCountsLabel(mixed)).toBe(
      '3 个 issue · 2 进行中 · 1 未处理 · 2 位 Leader · 1 等批准',
    )

    expect(projectLocationSummary(project())).toBe('还没有')
    expect(
      projectLocationSummary(project({ repoUrl: 'https://github.com/acme/app', defaultBranch: 'main' })),
    ).toBe('Git 仓库：https://github.com/acme/app · 默认分支 main')
    expect(
      projectLocationSummary(project({ nodeId: 'node-1', directory: '/srv/app' }), [
        node({ id: 'node-1', name: '构建机' }),
      ]),
    ).toBe('机器目录：构建机 · /srv/app')
    expect(projectLocationSummary(project({ nodeId: 'node-missing' }))).toBe('机器目录：node-missing')
  })
})

describe('desktop project shell', () => {
  it('lists projects at /projects, opens a project without the middle rail, and returns to the list', async () => {
    const longName = '这是一个非常非常长的项目名称用来验证左栏省略和悬浮时能看到完整名称'
    const hub = createProjectHub({
      projects: [
        project({
          id: 'proj-a',
          name: longName,
          description: '项目说明',
          repoUrl: 'https://github.com/acme/app',
          defaultBranch: 'main',
        }),
        project({ id: 'proj-b', name: '已归档项目', status: 'archived' }),
        project({ id: 'proj-c', name: '第二活跃项目', nodeId: 'node-1', directory: '/srv/app' }),
      ],
      issues: {
        'proj-a': [
          issue('iss-1', 'open', '一', { projectId: 'proj-a', pendingRequest: { id: 'req-1' } }),
          issue('iss-2', 'accepting', '二', { projectId: 'proj-a' }),
          issue('iss-3', 'accepted', '三', { projectId: 'proj-a' }),
        ],
        'proj-c': [issue('iss-4', 'open', '四', { projectId: 'proj-c' })],
      },
      nodes: [node({ id: 'node-1', name: '构建机' })],
    })
    await useNodesStore().load()
    const { wrapper, router } = await mountProjectPage('/projects', hub)

    // `/projects` is the project list; no project pane is opened beside it.
    expect(wrapper.get('[data-testid="projects-page"]').attributes('data-project-id')).toBeUndefined()
    expect(wrapper.find('[data-testid="project-title"]').exists()).toBe(false)

    // Rail lists projects only: no expanded issue tree, no issue rows, no filter.
    const rail = wrapper.get('[data-testid="project-rail"]')
    expect(rail.findAll('[data-testid="project-row"]').map((row) => row.attributes('data-project-id'))).toEqual([
      'proj-a',
      'proj-c',
    ])
    expect(rail.find('[data-testid="issue-row"]').exists()).toBe(false)
    expect(rail.find('[data-testid="issue-tree-row"]').exists()).toBe(false)
    expect(rail.find('[data-testid="project-expand-proj-a"]').exists()).toBe(false)
    expect(rail.find('[data-testid="issue-filter"]').exists()).toBe(false)

    const rowA = rail.get('[data-testid="project-row"][data-project-id="proj-a"]')
    expect(rowA.attributes('title')).toBe(longName)
    expect(rowA.get('.project-row-name').attributes('title')).toBe(longName)
    expect(rowA.get('[data-testid="project-row-counts"]').text()).toBe(
      '3 个 issue · 2 进行中 · 0 未处理 · 0 位 Leader · 1 等批准',
    )
    const rowC = rail.get('[data-testid="project-row"][data-project-id="proj-c"]')
    expect(rowC.get('[data-testid="project-row-counts"]').text()).toBe(
      '1 个 issue · 1 进行中 · 0 未处理 · 0 位 Leader',
    )
    expect(rail.find('[data-testid="project-row"][data-project-id="proj-b"]').exists()).toBe(false)

    // The filter is the same label + Select control as the issue filter bar (149).
    const archivedSelect = wrapper.get('[data-testid="project-show-archived"]')
    expect(archivedSelect.element.tagName).toBe('SELECT')
    expect(
      Array.from((archivedSelect.element as HTMLSelectElement).options).map((option) => [
        option.value,
        option.text,
      ]),
    ).toEqual([
      ['active', '未归档'],
      ['all', '全部（含已归档）'],
    ])
    expect((archivedSelect.element as HTMLSelectElement).value).toBe('active')
    expect(wrapper.get('.ui-list-filter__label').text()).toBe('状态')
    expect(wrapper.find('.project-archived-toggle').exists()).toBe(false)

    // Show archived: archived row appears with its tag and remains enterable.
    await archivedSelect.setValue('all')
    await nextTick()
    const rowsShown = wrapper.findAll('[data-testid="project-rail"] [data-testid="project-row"]')
    expect(rowsShown.map((row) => row.attributes('data-project-id'))).toEqual(['proj-a', 'proj-b', 'proj-c'])
    const archivedRow = wrapper.get('[data-testid="project-row"][data-project-id="proj-b"]')
    expect(archivedRow.attributes('data-archived')).toBe('true')
    expect(archivedRow.get('[data-testid="project-row-archived-tag"]').text()).toBe('已归档')

    await archivedRow.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/projects/proj-b/issues')
    // Inside a project: pane only (no middle project column) + a clear back link.
    expect(wrapper.find('[data-testid="project-rail"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('已归档项目')
    expect(wrapper.get('[data-testid="project-archived-tag"]').text()).toBe('已归档')
    expect(wrapper.get('[data-testid="project-issue-list"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="project-tab-issues"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="project-back-to-list"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="project-back"]').exists()).toBe(false)

    // Header: name with ellipsis title, description, no location line; list + two cards.
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/projects')
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-a"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe(longName)
    expect(wrapper.get('[data-testid="project-title"]').attributes('title')).toBe(longName)
    expect(wrapper.get('[data-testid="project-description"]').text()).toBe('项目说明')
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="project-tabs"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="project-tab-playbook"]').text()).toContain('Playbook')
    expect(wrapper.get('[data-testid="project-tab-docs"]').text()).toContain('文档')

    // Node location data stays in the project model (shown on the legacy settings page).
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-c"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('第二活跃项目')
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
  })

  it('remembers opened projects and keeps /projects as the list page', async () => {
    localStorage.setItem(LAST_PROJECT_STORAGE_KEY, 'proj-c')
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-a', name: '第一活跃' }),
        project({ id: 'proj-b', name: '归档项目', status: 'archived' }),
        project({ id: 'proj-c', name: '上次项目' }),
      ],
    })
    const { wrapper, router } = await mountProjectPage('/projects', hub)
    expect(wrapper.get('[data-testid="projects-page"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="project-title"]').exists()).toBe(false)
    expect(
      wrapper.findAll('[data-testid="project-rail"] [data-testid="project-row"]').map((row) => row.attributes('data-project-id')),
    ).toEqual(['proj-a', 'proj-c'])

    // Opening another project updates the remembered id and navigates to its issue tab.
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-a"]').trigger('click')
    await flushPromises()
    expect(localStorage.getItem(LAST_PROJECT_STORAGE_KEY)).toBe('proj-a')
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('第一活跃')

    // Returning to `/projects` goes back to the project list.
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/projects')
    expect(wrapper.get('[data-testid="projects-page"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="project-title"]').exists()).toBe(false)
  })

  it('keeps /projects as the list when the remembered project is missing or archived', async () => {
    localStorage.setItem(LAST_PROJECT_STORAGE_KEY, 'proj-archived')
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-archived', name: '归档记住项', status: 'archived' }),
        project({ id: 'proj-first', name: '第一活跃' }),
        project({ id: 'proj-second', name: '第二活跃' }),
      ],
    })
    const { wrapper } = await mountProjectPage('/projects', hub)
    expect(wrapper.find('[data-testid="project-title"]').exists()).toBe(false)
    expect(
      wrapper.findAll('[data-testid="project-rail"] [data-testid="project-row"]').map((row) => row.attributes('data-project-id')),
    ).toEqual(['proj-first', 'proj-second'])

    localStorage.setItem(LAST_PROJECT_STORAGE_KEY, 'does-not-exist')
    const hubMissing = createProjectHub({
      projects: [
        project({ id: 'proj-first', name: '第一活跃' }),
        project({ id: 'proj-second', name: '第二活跃' }),
      ],
    })
    const { wrapper: missingWrapper } = await mountProjectPage('/projects', hubMissing)
    expect(missingWrapper.find('[data-testid="project-title"]').exists()).toBe(false)
    expect(
      missingWrapper
        .findAll('[data-testid="project-rail"] [data-testid="project-row"]')
        .map((row) => row.attributes('data-project-id')),
    ).toEqual(['proj-first', 'proj-second'])
  })

  it('archives after confirm via PATCH, hides it from the list by default, and unarchives back to active', async () => {
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-a', name: '项目 A', repoUrl: 'https://github.com/acme/a' }),
        project({ id: 'proj-b', name: '项目 B' }),
      ],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-a/issues', hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm')

    // Dismissing the confirmation keeps the project active and sends no PATCH.
    confirm.mockResolvedValueOnce({ ok: false })
    await wrapper.get('[data-testid="project-menu"]').trigger('click')
    await wrapper.get('[data-testid="project-archive"]').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledWith(
      expect.objectContaining({
        title: '归档项目？',
        confirmLabel: '归档',
        confirmTestId: 'project-archive-confirm',
      }),
    )
    expect(hub.writes()).toEqual([])
    expect(wrapper.find('[data-testid="project-archived-tag"]').exists()).toBe(false)
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="project-row"][data-project-id="proj-a"]').exists()).toBe(true)
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-a"]').trigger('click')
    await flushPromises()

    // Confirmed archive PATCHes status=archived, keeps the pane open with the tag.
    confirm.mockResolvedValueOnce({ ok: true })
    await wrapper.get('[data-testid="project-menu"]').trigger('click')
    await wrapper.get('[data-testid="project-archive"]').trigger('click')
    await flushPromises()
    expect(hub.writes()).toEqual([
      expect.objectContaining({ method: 'PATCH', path: '/api/v1/projects/proj-a', body: { status: 'archived' } }),
    ])
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('项目 A')
    expect(wrapper.get('[data-testid="project-archived-tag"]').text()).toBe('已归档')
    expect(ui.toasts.some((toast) => toast.message === '项目「项目 A」已归档')).toBe(true)

    // Back on the list the archived project is hidden until 显示已归档 is toggled.
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="project-row"][data-project-id="proj-a"]').exists()).toBe(false)
    await wrapper.get('[data-testid="project-show-archived"]').setValue('all')
    await nextTick()
    expect(wrapper.find('[data-testid="project-row"][data-project-id="proj-a"]').exists()).toBe(true)

    // Unarchiving from the project menu PATCHes status=active and restores it.
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-a"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-menu"]').trigger('click')
    expect(wrapper.get('[data-testid="project-archive"]').text()).toBe('取消归档')
    await wrapper.get('[data-testid="project-archive"]').trigger('click')
    await flushPromises()
    expect(hub.writes()[1]).toMatchObject({
      method: 'PATCH',
      path: '/api/v1/projects/proj-a',
      body: { status: 'active' },
    })
    expect(wrapper.find('[data-testid="project-archived-tag"]').exists()).toBe(false)
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-row"][data-project-id="proj-a"]').attributes('data-archived')).toBeUndefined()
    expect(ui.toasts.some((toast) => toast.message === '项目「项目 A」已取消归档')).toBe(true)
  })
})

describe('project navigation hierarchy (feedback 067/091)', () => {
  it('builds the single two-level locator text per route', () => {
    expect(projectLocatorTitle({ routeName: 'projects' })).toBe('项目')
    expect(projectLocatorTitle({ routeName: 'project', projectName: '记账本' })).toBe('记账本')
    expect(projectLocatorTitle({ routeName: 'project-playbook', projectName: '记账本' })).toBe(
      '记账本 - Playbook',
    )
    expect(projectLocatorTitle({ routeName: 'project-knowledge', projectName: '记账本' })).toBe(
      '记账本 - 文档',
    )
    expect(
      projectLocatorTitle({ routeName: 'project-issue', projectName: '记账本', issueTitle: '同步不重复' }),
    ).toBe('记账本 - 同步不重复')
    expect(
      projectLocatorTitle({ routeName: 'project-issue', projectName: '记账本', issueNotFound: true }),
    ).toBe('记账本 - issue 不存在')
    expect(projectLocatorTitle({ routeName: 'project-settings', projectName: '记账本' })).toBe(
      '记账本 - 项目设置',
    )
  })

  it('keeps one back control per page and the issue/ project/ playbook/ docs locators', async () => {
    const hub = createProjectHub({
      projects: [
        project({
          id: 'proj-1',
          name: '记账本',
          repoUrl: 'https://github.com/acme/app',
          defaultBranch: 'main',
        }),
      ],
      issues: {
        'proj-1': [issue('iss-1', 'open', '同步不重复', { projectId: 'proj-1', number: 2 })],
      },
      playbooks: {
        'proj-1': { content: '## Track\n\n- 同步与存储：负责同步\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
      knowledge: { 'proj-1': [{ path: 'docs/guide.md', content: '# 指南' }] },
    })
    const backs = (wrapper: Awaited<ReturnType<typeof mountProjectPage>>['wrapper']) =>
      wrapper.findAll('[data-testid="project-back"], [data-testid="project-back-to-list"]')

    // Project list: 项目 title, no back or caption; only the create button.
    const root = await mountProjectPage('/projects', hub)
    expect(root.wrapper.get('[data-testid="projects-title"]').text()).toBe('项目')
    expect(backs(root.wrapper)).toHaveLength(0)
    expect(root.wrapper.find('[data-testid="project-back-caption"]').exists()).toBe(false)
    expect(root.wrapper.get('[data-testid="project-locator-head"]').exists()).toBe(true)
    expect(root.wrapper.get('[data-testid="projects-create"]').exists()).toBe(true)
    expect(root.wrapper.find('[data-testid="project-menu"]').exists()).toBe(false)
    expect(root.wrapper.find('[data-testid="project-title"]').exists()).toBe(false)
    root.wrapper.unmount()

    // Project home: 项目名 locator, single 项目列表 back, one 列表 section then two cards.
    const home = await mountProjectPage('/projects/proj-1/issues', hub)
    expect(home.wrapper.get('[data-testid="project-title"]').text()).toBe('记账本')
    expect(backs(home.wrapper)).toHaveLength(1)
    expect(home.wrapper.get('[data-testid="project-back-to-list"]').exists()).toBe(true)
    expect(home.wrapper.find('[data-testid="project-back"]').exists()).toBe(false)
    expect(home.wrapper.get('[data-testid="project-back-caption"]').text()).toBe('项目列表')
    expect(home.wrapper.find('[data-testid="projects-create"]').exists()).toBe(false)
    expect(home.wrapper.get('[data-testid="project-menu"]').exists()).toBe(true)
    expect(home.wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
    expect(home.wrapper.get('[data-testid="project-issue-list"]').text()).toContain('列表')
    expect(home.wrapper.find('[data-testid="project-tab-issues"]').exists()).toBe(false)
    expect(home.wrapper.find('[data-testid="project-tabs"]').exists()).toBe(false)
    const cards = home.wrapper.findAll('[data-testid="project-entries"] .project-entry-card')
    expect(cards.map((card) => card.attributes('data-testid'))).toEqual([
      'project-tab-playbook',
      'project-tab-docs',
    ])
    expect(cards.map((card) => card.text())).toEqual([
      expect.stringContaining('Playbook'),
      expect.stringContaining('文档'),
    ])
    expect(
      home.wrapper.get('[data-testid="project-issue-list"]').element.compareDocumentPosition(
        home.wrapper.get('[data-testid="project-entries"]').element,
      ) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()

    await home.wrapper.get('[data-testid="project-tab-playbook"]').trigger('click')
    await flushPromises()
    expect(home.router.currentRoute.value.path).toBe('/projects/proj-1/playbook')
    expect(home.wrapper.find('[data-testid="project-title"]').exists()).toBe(false)
    expect(home.wrapper.get('[data-testid="project-locator"]').text()).toBe('记账本 - Playbook')
    expect(backs(home.wrapper)).toHaveLength(1)
    expect(home.wrapper.get('[data-testid="project-back"]').exists()).toBe(true)
    expect(home.wrapper.find('[data-testid="project-back-to-list"]').exists()).toBe(false)
    expect(home.wrapper.get('[data-testid="project-back-caption"]').text()).toBe('项目')
    expect(home.wrapper.find('[data-testid="projects-create"]').exists()).toBe(false)
    expect(home.wrapper.get('[data-testid="project-menu"]').exists()).toBe(true)
    expect(home.wrapper.find('[data-testid="project-tab-playbook"]').exists()).toBe(false)

    // Playbook back goes to project home (not the project list), then the home back goes to /projects.
    await home.wrapper.get('[data-testid="project-back"]').trigger('click')
    await flushPromises()
    expect(home.router.currentRoute.value.path).toBe('/projects/proj-1/issues')
    await home.wrapper.get('[data-testid="project-tab-docs"]').trigger('click')
    await flushPromises()
    expect(home.router.currentRoute.value.path).toBe('/projects/proj-1/docs')
    expect(home.wrapper.get('[data-testid="project-locator"]').text()).toBe('记账本 - 文档')
    expect(home.wrapper.get('[data-testid="project-back-caption"]').text()).toBe('项目')
    expect(backs(home.wrapper)).toHaveLength(1)
    expect(home.wrapper.find('[data-testid="projects-create"]').exists()).toBe(false)
    expect(home.wrapper.get('[data-testid="project-menu"]').exists()).toBe(true)
    // 172: docs are a fixed left tree + right content layout, no page-width bar.
    expect(home.wrapper.find('.knowledge-browser-bar').exists()).toBe(false)
    expect(home.wrapper.get('.knowledge-browser-index [data-testid="knowledge-search"]').exists()).toBe(true)
    await home.wrapper.get('[data-testid="project-back"]').trigger('click')
    await flushPromises()
    expect(home.router.currentRoute.value.path).toBe('/projects/proj-1/issues')
    await home.wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(home.router.currentRoute.value.path).toBe('/projects')
    home.wrapper.unmount()

    // Issue page: unified header on top (back + caption + locator + settings), no create button.
    const issuePage = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(issuePage.wrapper.get('[data-testid="project-locator"]').text()).toBe('记账本 - #2 同步不重复')
    expect(issuePage.wrapper.find('.issue-crumb').exists()).toBe(false)
    expect(issuePage.wrapper.find('[data-testid="issue-track-source-hint"]').exists()).toBe(false)
    expect(issuePage.wrapper.find('.project-locator-row').exists()).toBe(true)
    expect(issuePage.wrapper.text()).not.toContain('Track 是来自项目 Playbook 的标签')
    expect(issuePage.wrapper.get('[data-testid="issue-title"]').text()).toContain('同步不重复')
    expect(issuePage.wrapper.text()).not.toContain('issue：记账本')
    expect(backs(issuePage.wrapper)).toHaveLength(1)
    const issueBack = issuePage.wrapper.get('[data-testid="project-back"]')
    expect(issueBack.exists()).toBe(true)
    expect(issuePage.wrapper.find('[data-testid="project-back-to-list"]').exists()).toBe(false)
    expect(issuePage.wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
    expect(issuePage.wrapper.get('[data-testid="project-back-caption"]').text()).toBe('项目')
    expect(issuePage.wrapper.find('[data-testid="projects-create"]').exists()).toBe(false)
    expect(issuePage.wrapper.get('[data-testid="project-menu"]').exists()).toBe(true)
    expect(issueBack.attributes('title')).toBe('返回项目')
    expect(issueBack.attributes('aria-label')).toBe('返回项目')
    expect(issueBack.get('svg[data-icon="arrow-left"]').attributes('width')).toBe('24')
    await issueBack.trigger('click')
    await flushPromises()
    expect(issuePage.router.currentRoute.value.path).toBe('/projects/proj-1/issues')
    issuePage.wrapper.unmount()
  })

  it('172 unifies the header design/order/size across every project page', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '记账本' })],
      issues: {
        'proj-1': [issue('iss-1', 'open', '同步不重复', { projectId: 'proj-1', number: 2 })],
      },
      playbooks: {
        'proj-1': { content: '## Track\n\n- 同步与存储：负责同步\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
      knowledge: { 'proj-1': [{ path: 'docs/guide.md', content: '# 指南' }] },
    })
    // 138: back caption is the destination noun; aria-label/title is the verb phrase.
    const routes: Array<{ path: string; title: string; titleTestId: string; backTestId?: string; backLabel?: string; backAria?: string }> = [
      { path: '/projects', title: '项目', titleTestId: 'projects-title' },
      { path: '/projects/proj-1/issues', title: '记账本', titleTestId: 'project-title', backTestId: 'project-back-to-list', backLabel: '项目列表', backAria: '返回项目列表' },
      { path: '/projects/proj-1/issues/iss-1', title: '记账本 - #2 同步不重复', titleTestId: 'project-locator', backTestId: 'project-back', backLabel: '项目', backAria: '返回项目' },
      { path: '/projects/proj-1/playbook', title: '记账本 - Playbook', titleTestId: 'project-locator', backTestId: 'project-back', backLabel: '项目', backAria: '返回项目' },
      { path: '/projects/proj-1/docs', title: '记账本 - 文档', titleTestId: 'project-locator', backTestId: 'project-back', backLabel: '项目', backAria: '返回项目' },
      { path: '/projects/proj-1/settings', title: '记账本 - 项目设置', titleTestId: 'project-locator', backTestId: 'project-back', backLabel: '项目', backAria: '返回项目' },
    ]
    for (const item of routes) {
      const { wrapper } = await mountProjectPage(item.path, hub)
      const header = wrapper.get('[data-testid="project-locator-head"]')
      expect(header.element.tagName).toBe('HEADER')
      const title = header.get(`[data-testid="${item.titleTestId}"]`)
      expect(title.text()).toBe(item.title)
      // Every page title uses the same .page-title sizing.
      expect(title.classes()).toContain('page-title')
      if (item.backTestId) {
        const back = header.get(`[data-testid="${item.backTestId}"]`)
        const caption = header.get('[data-testid="project-back-caption"]')
        expect(caption.text()).toBe(item.backLabel)
        expect(back.attributes('title')).toBe(item.backAria)
        expect(back.attributes('aria-label')).toBe(item.backAria)
        // Left → right order: back arrow, caption, current page title; both on the left.
        expect(
          back.element.compareDocumentPosition(caption.element) & Node.DOCUMENT_POSITION_FOLLOWING,
        ).toBeTruthy()
        expect(
          caption.element.compareDocumentPosition(title.element) & Node.DOCUMENT_POSITION_FOLLOWING,
        ).toBeTruthy()
        expect(header.get('.project-page-head-main').element.contains(back.element)).toBe(true)
        expect(header.get('.project-page-head-main').element.contains(title.element)).toBe(true)
        const actions = header.get('[data-testid="project-locator-actions"]')
        expect(actions.element.contains(back.element)).toBe(false)
      } else {
        // 138: the back column is still rendered on /projects (empty rail) so the
        // title starts at the same x on every project page.
        expect(header.find('.project-page-head-back').exists()).toBe(true)
        expect(header.find('.project-page-head-back.is-empty').exists()).toBe(true)
        expect(header.find('[data-testid="project-back-caption"]').exists()).toBe(false)
      }
      // Project pages never offer the create-project button; every project page
      // carries the settings menu on the far right.
      if (item.path === '/projects') {
        expect(header.find('[data-testid="project-menu"]').exists()).toBe(false)
        expect(wrapper.get('.ui-list-toolbar').find('[data-testid="projects-create"]').exists()).toBe(true)
        expect(header.find('[data-testid="projects-create"]').exists()).toBe(false)
      } else {
        expect(wrapper.find('[data-testid="projects-create"]').exists()).toBe(false)
        const actions = header.get('[data-testid="project-locator-actions"]')
        const menu = actions.get('[data-testid="project-menu"]')
        expect(menu.attributes('aria-label')).toBe('项目设置')
        expect(menu.get('svg[data-icon="settings"]').exists()).toBe(true)
      }
      wrapper.unmount()
    }

    // The header is one shared component with the same dimensions on every page.
    const headerSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/ProjectHeader.vue'),
      'utf8',
    )
    const css = headerSource.slice(headerSource.indexOf('<style scoped>'))
    // 138: the header is a fixed-height rail (72/60 ≤720); every inner column
    // keeps a constant size so route switches cannot move anything.
    expect(css).toMatch(/\.project-page-head\s*\{[^}]*height:\s*var\(--project-header-h\)/s)
    expect(css).toMatch(/\.project-page-head\s*\{[^}]*align-items:\s*center/s)
    expect(css).toMatch(/\.project-page-head-back\s*\{[^}]*width:\s*var\(--project-header-back-w\)/s)
    expect(css).toMatch(/\.project-desc\s*\{[^}]*height:\s*var\(--project-header-sub-h\)/s)
    expect(css).toMatch(/\.project-locator-actions\s*\{[^}]*align-items:\s*center/s)
    expect(css).not.toMatch(/align-items:\s*flex-end/)
    // 208: rounded ghost back column: arrow on top, caption below; no border/background until hover.
    const backRule = css.match(/\.project-back-button\s*\{([^}]*)\}/)
    expect(backRule, '.project-back-button rule').toBeTruthy()
    expect(backRule![1]).toMatch(/flex-direction:\s*column/)
    expect(backRule![1]).toMatch(/align-items:\s*center/)
    expect(Number(backRule![1]!.match(/min-height:\s*([\d.]+)px/)?.[1] ?? 0)).toBeGreaterThanOrEqual(40)
    expect(backRule![1]).toMatch(/border-radius:\s*var\(--radius-xl\)/)
    expect(backRule![1]).toMatch(/border:\s*1px solid transparent/)
    expect(backRule![1]).toMatch(/background:\s*transparent/)
    expect(css).toMatch(/\.project-back-button:hover\s*\{[^}]*background:/s)
    expect(css).toMatch(/\.project-back-button:focus-visible\s*\{[^}]*outline:/s)
    const captionRule = css.match(/\.project-back-caption\s*\{([^}]*)\}/)
    expect(captionRule, '.project-back-caption rule').toBeTruthy()
    expect(captionRule![1]).toMatch(/font-size:\s*var\(--font-size-xs\)/)
    // 208: the caption is centred under the arrow inside the vertical back column.
    expect(captionRule![1]).toMatch(/text-align:\s*center/)
    expect(captionRule![1]).not.toMatch(/align-self:\s*flex-end/)
    // 185: the project settings gear shares the same 40px circular ghost look.
    const menuRule = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/DesktopProjectPage.vue'),
      'utf8',
    ).match(/\.project-menu-button\s*\{([^}]*)\}/)
    expect(menuRule, '.project-menu-button rule').toBeTruthy()
    expect(menuRule![1]).toMatch(/width:\s*40px/)
    expect(menuRule![1]).toMatch(/height:\s*40px/)
    expect(menuRule![1]).toMatch(/border-radius:\s*var\(--radius-pill\)/)
    expect(menuRule![1]).toMatch(/border:\s*1px solid transparent/)
    expect(menuRule![1]).toMatch(/background:\s*transparent/)
    const pageSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/DesktopProjectPage.vue'),
      'utf8',
    )
    expect(pageSource).toContain("import ProjectHeader from './ProjectHeader.vue'")
    expect(pageSource).toMatch(/<ListToolbar title="列表"[\s\S]*?<Button[\s\S]*?projects-create[\s\S]*?<\/ListToolbar>/)
  })


  it('186 makes the back arrow and caption one clickable button: clicking the caption goes back', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '记账本' })],
      issues: {
        'proj-1': [issue('iss-1', 'open', '同步不重复', { projectId: 'proj-1', number: 2 })],
      },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues/iss-1')
    const back = wrapper.get('[data-testid="project-back"]')
    const caption = wrapper.get('[data-testid="project-back-caption"]')
    // One button wraps both the arrow and the text: the whole block is clickable.
    expect(back.element.tagName).toBe('BUTTON')
    expect(back.element.contains(caption.element)).toBe(true)
    expect(back.element.contains(back.get('svg[data-icon="arrow-left"]').element)).toBe(true)
    expect(back.attributes('aria-label')).toBe('返回项目')
    await caption.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues')
    // The back-to-list variant works the same way from the project home.
    const listBack = wrapper.get('[data-testid="project-back-to-list"]')
    const listCaption = wrapper.get('[data-testid="project-back-caption"]')
    expect(listBack.element.contains(listCaption.element)).toBe(true)
    await listCaption.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects')
    wrapper.unmount()
  })

  it('138 reserves a constant subtitle slot: a description never changes the header height or the rows around it', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '记账本', description: '断网也能记账' })],
      issues: {
        'proj-1': [issue('iss-1', 'open', '同步不重复', { projectId: 'proj-1', number: 2 })],
      },
    })
    // Overview carries a description; issue detail does not. The subtitle slot is
    // rendered on both (same height) and only the test hook differs.
    const overview = await mountProjectPage('/projects/proj-1/issues', hub)
    expect(overview.wrapper.get('[data-testid="project-description"]').text()).toBe('断网也能记账')
    const detail = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(detail.wrapper.find('[data-testid="project-description"]').exists()).toBe(false)
    for (const page of [overview, detail]) {
      // The slot exists on every surface, empty or not (fixed `--project-header-sub-h`).
      expect(page.wrapper.find('.project-desc').exists()).toBe(true)
      const header = page.wrapper.get('[data-testid="project-locator-head"]')
      const mainEl = header.get('.project-page-head-main').element
      const actionsEl = header.get('[data-testid="project-locator-actions"]').element
      const backEl = header.get('[data-testid="project-back"], [data-testid="project-back-to-list"]').element
      const titleEl = header.get('.project-page-title').element
      const copyEl = header.get('.project-page-head-copy').element
      // 208: back and title copy start at the top edge of the main column, so
      // adding/removing a description line cannot shift them; the actions stay
      // a direct header child so they can centre against the whole header.
      expect(mainEl.contains(backEl)).toBe(true)
      expect(mainEl.contains(titleEl)).toBe(true)
      expect(copyEl.contains(titleEl)).toBe(true)
      expect(actionsEl.parentElement).toBe(header.element)
      const iconEl = header.get('svg[data-icon="arrow-left"]').element
      const captionEl = header.get('[data-testid="project-back-caption"]').element
      const backControl = header.get('[data-testid="project-back"], [data-testid="project-back-to-list"]').element
      expect(backControl.contains(iconEl)).toBe(true)
      expect(backControl.contains(captionEl)).toBe(true)
      expect(iconEl.compareDocumentPosition(captionEl) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    }
    overview.wrapper.unmount()
    detail.wrapper.unmount()

    // The header box has a fixed height (not min-height) and the subtitle slot a
    // fixed height; a one-line / two-line / missing description cannot resize it.
    const headerSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/ProjectHeader.vue'),
      'utf8',
    )
    const css = headerSource.slice(headerSource.indexOf('<style scoped>'))
    expect(css).toMatch(/\.project-page-head\s*\{[^}]*height:\s*var\(--project-header-h\)/s)
    expect(css).not.toMatch(/\.project-page-head-main\s*\{[^}]*min-height:/s)
    expect(css).toMatch(/\.project-desc\s*\{[^}]*height:\s*var\(--project-header-sub-h\)/s)
    expect(css).toMatch(/\.project-desc\s*\{[^}]*text-overflow:\s*ellipsis/s)
    expect(css).toMatch(/\.project-desc\s*\{[^}]*white-space:\s*nowrap/s)
    expect(css).toMatch(/\.project-locator-actions\s*\{[^}]*align-items:\s*center/s)
  })

  it('208 puts the caption under the back arrow, title/description in the right column and centres the settings gear', async () => {
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-1', name: '记账本', description: '断网也能记账、联网后自动同步的记账本' }),
      ],
      issues: {
        'proj-1': [issue('iss-1', 'open', '同步不重复', { projectId: 'proj-1', number: 2 })],
      },
    })
    const overview = await mountProjectPage('/projects/proj-1/issues', hub)
    const header = overview.wrapper.get('[data-testid="project-locator-head"]')
    const main = header.get('.project-page-head-main')
    const backCol = header.get('.project-page-head-back')
    const back = backCol.get('[data-testid="project-back-to-list"]')
    const icon = back.get('svg[data-icon="arrow-left"]')
    const caption = back.get('[data-testid="project-back-caption"]')
    const copy = header.get('.project-page-head-copy')
    const title = copy.get('[data-testid="project-title"]')
    const desc = copy.get('[data-testid="project-description"]')
    // Left column: arrow first, destination caption below it, both inside the
    // one clickable back button.
    expect(back.element.tagName).toBe('BUTTON')
    expect(back.element.contains(icon.element)).toBe(true)
    expect(back.element.contains(caption.element)).toBe(true)
    expect(icon.element.compareDocumentPosition(caption.element) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    // Second column: title + optional description, left-aligned with each other.
    expect(main.element.children[0]).toBe(backCol.element)
    expect(main.element.children[1]).toBe(copy.element)
    expect(copy.element.contains(title.element)).toBe(true)
    expect(copy.element.contains(desc.element)).toBe(true)
    expect(title.element.compareDocumentPosition(desc.element) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    // Far right: settings actions stay a direct child of the header so they can
    // centre vertically against the whole header.
    const actions = header.get('[data-testid="project-locator-actions"]')
    expect(actions.element.parentElement).toBe(header.element)
    expect(actions.get('[data-testid="project-menu"]').exists()).toBe(true)
    expect(actions.get('svg[data-icon="settings"]').exists()).toBe(true)
    overview.wrapper.unmount()

    // `/projects` keeps the back column as an empty rail (138): no button, same width.
    const root = await mountProjectPage('/projects', hub)
    const rootHeader = root.wrapper.get('[data-testid="project-locator-head"]')
    expect(rootHeader.find('.project-page-head-back').exists()).toBe(true)
    expect(rootHeader.find('.project-page-head-back.is-empty').exists()).toBe(true)
    expect(rootHeader.find('[data-testid="project-back-caption"]').exists()).toBe(false)
    expect(rootHeader.get('.project-page-head-copy [data-testid="projects-title"]').exists()).toBe(true)
    root.wrapper.unmount()

    const headerSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/ProjectHeader.vue'),
      'utf8',
    )
    const css = headerSource.slice(headerSource.indexOf('<style scoped>'))
    const headRule = css.match(/\.project-page-head\s*\{([^}]*)\}/)
    expect(headRule?.[1]).toMatch(/align-items:\s*center/)
    expect(headRule?.[1]).toMatch(/height:\s*var\(--project-header-h\)/)
    const backColRule = css.match(/\.project-page-head-back\s*\{([^}]*)\}/)
    expect(backColRule?.[1]).toMatch(/width:\s*var\(--project-header-back-w\)/)
    const actionsRule = css.match(/\.project-locator-actions\s*\{([^}]*)\}/)
    expect(actionsRule?.[1]).toMatch(/align-items:\s*center/)
    expect(actionsRule?.[1]).toMatch(/min-width:\s*40px/)
  })

  it('221 enlarges and left-shifts the back arrow, shrinks the caption and keeps actions on the title row', async () => {
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-1', name: '超长项目名称超长项目名称超长项目名称超长项目名称超长项目名称' }),
      ],
      issues: {
        'proj-1': [issue('iss-1', 'open', '同步不重复', { projectId: 'proj-1', number: 2 })],
      },
    })
    const overview = await mountProjectPage('/projects/proj-1/issues', hub)
    const header = overview.wrapper.get('[data-testid="project-locator-head"]')
    const icon = header.get('svg[data-icon="arrow-left"]')
    expect(icon.attributes('width')).toBe('24')
    expect(icon.attributes('height')).toBe('24')
    expect(header.get('[data-testid="project-locator-actions"]').element.parentElement).toBe(header.element)
    overview.wrapper.unmount()

    const headerSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/ProjectHeader.vue'),
      'utf8',
    )
    const css = headerSource.slice(headerSource.indexOf('<style scoped>'))
    const iconRule = css.match(/\.project-back-icon\s*\{([^}]*)\}/)
    expect(iconRule, '.project-back-icon rule').toBeTruthy()
    expect(Number(iconRule![1]!.match(/width:\s*([\d.]+)px/)?.[1] ?? 0)).toBeGreaterThanOrEqual(24)
    // The left shift belongs to the whole back column (not the icon alone) so
    // the caption stays centred under the enlarged arrow (15-admin-issues e2e).
    expect(iconRule![1]).toMatch(/margin:\s*0;/)
    const backRule = css.match(/\.project-page-head-back\s*\{([^}]*)\}/)
    expect(backRule, '.project-page-head-back rule').toBeTruthy()
    expect(backRule![1]).toMatch(/margin-left:\s*calc\(var\(--space-3\)\s*\*\s*-1\)/)
    const captionRule = css.match(/\.project-back-caption\s*\{([^}]*)\}/)
    expect(captionRule, '.project-back-caption rule').toBeTruthy()
    expect(captionRule![1]).toMatch(/font-size:\s*var\(--font-size-xs\)/)
    const copyRule = css.match(/\.project-page-head-copy\s*\{([^}]*)\}/)
    expect(copyRule, '.project-page-head-copy rule').toBeTruthy()
    expect(copyRule![1]).toMatch(/flex-direction:\s*column/)
    expect(copyRule![1]).toMatch(/justify-content:\s*center/)
    expect(css).not.toMatch(/flex-wrap:\s*wrap/)
  })

  it('184 adds a project UI skill banning left-border selected states and removes the remaining left bars', () => {
    const root = path.resolve(process.cwd(), '..')
    const skill = fs.readFileSync(path.join(root, '.agents/skills/ui/SKILL.md'), 'utf8')
    expect(skill).toMatch(/^---\nname: ui\n/)
    expect(skill).toContain('左侧')
    expect(skill).toContain('border')
    expect(skill).toContain('圆角填充')
    expect(skill).toContain('ghost')
    expect(skill).toContain('nav-item.active')
    const agents = fs.readFileSync(path.join(root, 'AGENTS.md'), 'utf8')
    expect(agents).toMatch(/\|\s*改 UI[^|]*\|\s*`ui`\s*\|/)
    const readme = fs.readFileSync(path.join(root, 'docs/README.md'), 'utf8')
    expect(readme).toContain('`ui`')

    const playbookSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/ProjectPlaybookPanel.vue'),
      'utf8',
    )
    const playbookStyle = playbookSource.slice(playbookSource.indexOf('<style scoped>'))
    expect(playbookStyle).not.toMatch(/\.playbook-toc-item\s*\{[^}]*border-left:/s)
    expect(playbookStyle).not.toMatch(/\.playbook-toc-item\.active\s*\{[^}]*border-left-color/s)
    const activeToc = playbookStyle.match(/\.playbook-toc-item\.active\s*\{([^}]*)\}/)
    expect(activeToc, '.playbook-toc-item.active rule').toBeTruthy()
    expect(activeToc![1]).toMatch(/background:/)

    const issueDetail = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/IssueDetail.vue'),
      'utf8',
    )
    expect(issueDetail).not.toContain('box-shadow: inset 2px 0 0')
  })

  it('only offers Playbook-defined Tracks on the issue detail Track selector', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      issues: {
        'proj-1': [
          issue('iss-1', 'open', '事项', {
            projectId: 'proj-1',
            number: 1,
            track: '后端',
          }),
        ],
      },
      playbooks: {
        'proj-1': {
          content: '## Track\n\n- 前端：负责页面\n- 后端：负责服务\n',
          updatedAt: '2026-12-26T00:00:00Z',
        },
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    await wrapper.get('[data-testid="issue-track-select"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[role="option"]').map((option) => option.text())).toEqual([
      '未设置',
      '前端',
      '后端',
    ])
  })
})

describe('project create and edit dialogs', () => {
  it('validates name/location, keeps modes mutually exclusive, and creates a repo project', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '现有项目' })],
      nodes: [node({ id: 'node-1', name: '构建机' }), node({ id: 'node-rev', name: '已撤销', status: 'revoked' })],
    })
    const { wrapper, router } = await mountProjectPage('/projects', hub)
    const ui = useUiStore()

    await wrapper.get('[data-testid="projects-create"]').trigger('click')
    await flushPromises()
    const dialog = () => wrapper.get('[data-testid="projects-create-dialog"]')
    expect(dialog().attributes('data-mode')).toBe('create')
    expect(wrapper.find('[data-testid="project-location-repo-fields"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="project-location-node-fields"]').exists()).toBe(false)

    // Name is required.
    await dialog().trigger('submit')
    await nextTick()
    expect(wrapper.get('[data-testid="projects-create-error"]').text()).toBe('请填写项目名')
    expect(hub.writes()).toEqual([])

    // Select repo mode, fill it, then switch to node mode: repo fields are cleared.
    await wrapper.get('[data-testid="project-location-repo"]').setValue(true)
    await nextTick()
    await wrapper.get('[data-testid="project-repo-url-input"]').setValue('https://github.com/acme/old')
    await wrapper.get('[data-testid="project-default-branch-input"]').setValue('main')
    await wrapper.get('[data-testid="project-location-node"]').setValue(true)
    await nextTick()
    expect(wrapper.find('[data-testid="project-location-repo-fields"]').exists()).toBe(false)
    const nodeOptions = wrapper.get('[data-testid="project-node-select"]').findAll('option')
    expect(nodeOptions.map((option) => option.text()).join('|')).toContain('构建机')
    expect(nodeOptions.map((option) => option.text()).join('|')).not.toContain('已撤销')
    await wrapper.get('[data-testid="project-node-select"]').setValue('node-1')
    await wrapper.get('[data-testid="project-directory-input"]').setValue('/srv/app')

    // Switch back to repo mode: node fields are cleared and repo fields start empty.
    await wrapper.get('[data-testid="project-location-repo"]').setValue(true)
    await nextTick()
    expect(wrapper.find('[data-testid="project-location-node-fields"]').exists()).toBe(false)
    expect((wrapper.get('[data-testid="project-repo-url-input"]').element as HTMLInputElement).value).toBe('')
    expect((wrapper.get('[data-testid="project-default-branch-input"]').element as HTMLInputElement).value).toBe('')

    await wrapper.get('[data-testid="project-name-input"]').setValue('新仓库项目')
    await wrapper.get('[data-testid="project-description-input"]').setValue('项目说明')
    await dialog().trigger('submit')
    await nextTick()
    expect(wrapper.get('[data-testid="projects-create-error"]').text()).toBe('请填写 Git 仓库地址')

    await wrapper.get('[data-testid="project-repo-url-input"]').setValue('https://github.com/acme/new')
    await wrapper.get('[data-testid="project-default-branch-input"]').setValue('dev')
    await dialog().trigger('submit')
    await flushPromises()

    expect(hub.writes()).toEqual([
      expect.objectContaining({
        method: 'POST',
        path: '/api/v1/projects',
        body: {
          name: '新仓库项目',
          description: '项目说明',
          repoUrl: 'https://github.com/acme/new',
          defaultBranch: 'dev',
        },
      }),
    ])
    expect(wrapper.find('[data-testid="projects-create-dialog"]').exists()).toBe(false)
    expect(router.currentRoute.value.fullPath).toBe('/projects/proj-new-1/issues')
    expect(wrapper.find('[data-testid="project-rail"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('新仓库项目')
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-row"][data-project-id="proj-new-1"]').text()).toContain('新仓库项目')
    expect(ui.toasts.some((toast) => toast.message === '项目「新仓库项目」已创建')).toBe(true)
  })

  it('validates node mode and creates a machine-directory project with nodeId + directory only', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '现有项目' })],
      nodes: [node({ id: 'node-1', name: '构建机' })],
    })
    const { wrapper } = await mountProjectPage('/projects', hub)
    await wrapper.get('[data-testid="projects-create"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-name-input"]').setValue('节点项目')
    await wrapper.get('[data-testid="project-location-node"]').setValue(true)
    await nextTick()
    await wrapper.get('[data-testid="project-node-select"]').setValue('node-1')
    await wrapper.get('[data-testid="projects-create-dialog"]').trigger('submit')
    await nextTick()
    expect(wrapper.get('[data-testid="projects-create-error"]').text()).toBe('请填写机器上的目录')

    await wrapper.get('[data-testid="project-directory-input"]').setValue('/srv/app')
    await wrapper.get('[data-testid="projects-create-dialog"]').trigger('submit')
    await flushPromises()
    expect(hub.writes()).toEqual([
      expect.objectContaining({
        method: 'POST',
        path: '/api/v1/projects',
        body: { name: '节点项目', nodeId: 'node-1', directory: '/srv/app' },
      }),
    ])
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
  })

  it('shows backend errors inline without dropping input, and cancel closes without a write', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '现有项目' })],
      failWrite: { method: 'POST', message: '仓库地址格式不对' },
    })
    const { wrapper } = await mountProjectPage('/projects', hub)

    // Cancel before submitting writes nothing.
    await wrapper.get('[data-testid="projects-create"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-name-input"]').setValue('不保存')
    await wrapper.get('[data-testid="project-create-cancel"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="projects-create-dialog"]').exists()).toBe(false)
    expect(hub.writes()).toEqual([])

    // Backend error stays inline and preserves every input.
    await wrapper.get('[data-testid="projects-create"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-name-input"]').setValue('错误项目')
    await wrapper.get('[data-testid="project-description-input"]').setValue('保留说明')
    await wrapper.get('[data-testid="project-location-repo"]').setValue(true)
    await nextTick()
    await wrapper.get('[data-testid="project-repo-url-input"]').setValue('not-a-repo')
    await wrapper.get('[data-testid="project-default-branch-input"]').setValue('main')
    await wrapper.get('[data-testid="projects-create-dialog"]').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[data-testid="projects-create-dialog"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="projects-create-error"]').text()).toBe('仓库地址格式不对')
    expect((wrapper.get('[data-testid="project-name-input"]').element as HTMLInputElement).value).toBe('错误项目')
    expect((wrapper.get('[data-testid="project-description-input"]').element as HTMLTextAreaElement).value).toBe('保留说明')
    expect((wrapper.get('[data-testid="project-repo-url-input"]').element as HTMLInputElement).value).toBe('not-a-repo')
    expect((wrapper.get('[data-testid="project-default-branch-input"]').element as HTMLInputElement).value).toBe('main')
    expect(hub.projects).toHaveLength(1)

    await wrapper.get('[data-testid="project-create-cancel"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="projects-create-dialog"]').exists()).toBe(false)
    expect(hub.projects).toHaveLength(1)
    expect(hub.writes()).toHaveLength(1)
  })

  it('edits a project with PATCH (location hidden and kept), updates header, and cancel discards changes', async () => {
    const hub = createProjectHub({
      projects: [
        project({
          id: 'proj-1',
          name: '原项目名',
          description: '原说明',
          repoUrl: 'https://github.com/acme/old',
          defaultBranch: 'main',
        }),
      ],
      nodes: [node({ id: 'node-1', name: '构建机' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    const ui = useUiStore()

    // Open edit: name is prefilled, the location block is hidden in edit mode, cancel discards.
    await wrapper.get('[data-testid="project-menu"]').trigger('click')
    await wrapper.get('[data-testid="project-edit"]').trigger('click')
    await flushPromises()
    const dialog = () => wrapper.get('[data-testid="projects-create-dialog"]')
    expect(dialog().attributes('data-mode')).toBe('edit')
    expect((wrapper.get('[data-testid="project-name-input"]').element as HTMLInputElement).value).toBe('原项目名')
    expect((wrapper.get('[data-testid="project-description-input"]').element as HTMLTextAreaElement).value).toBe('原说明')
    expect(wrapper.find('[data-testid="project-location-mode"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="project-repo-url-input"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="project-location-repo"]').exists()).toBe(false)
    await wrapper.get('[data-testid="project-name-input"]').setValue('不保存的名字')
    await wrapper.get('[data-testid="project-create-cancel"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="projects-create-dialog"]').exists()).toBe(false)
    expect(hub.writes()).toEqual([])
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('原项目名')
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)

    // Reopen, rename + description, save: PATCH keeps the existing location untouched.
    await wrapper.get('[data-testid="project-menu"]').trigger('click')
    await wrapper.get('[data-testid="project-edit"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-name-input"]').setValue('改名项目')
    await wrapper.get('[data-testid="project-description-input"]').setValue('新说明')
    await dialog().trigger('submit')
    await flushPromises()

    expect(hub.writes()).toEqual([
      expect.objectContaining({
        method: 'PATCH',
        path: '/api/v1/projects/proj-1',
        body: {
          name: '改名项目',
          description: '新说明',
          repoUrl: 'https://github.com/acme/old',
          defaultBranch: 'main',
          nodeId: '',
          directory: '',
        },
      }),
    ])
    expect(wrapper.find('[data-testid="projects-create-dialog"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('改名项目')
    expect(wrapper.get('[data-testid="project-description"]').text()).toBe('新说明')
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-row"][data-project-id="proj-1"]').text()).toContain('改名项目')
    expect(ui.toasts.some((toast) => toast.message === '项目「改名项目」已更新')).toBe(true)
  })

  it('keeps machine-directory location untouched when editing name and description', async () => {
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-1', name: '节点项目', nodeId: 'node-1', directory: '/srv/app' }),
      ],
      nodes: [node({ id: 'node-1', name: '构建机' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    await wrapper.get('[data-testid="project-menu"]').trigger('click')
    await wrapper.get('[data-testid="project-edit"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="project-location-mode"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="project-node-select"]').exists()).toBe(false)
    await wrapper.get('[data-testid="project-name-input"]').setValue('节点改名')
    await wrapper.get('[data-testid="projects-create-dialog"]').trigger('submit')
    await flushPromises()
    expect(hub.writes()).toEqual([
      expect.objectContaining({
        method: 'PATCH',
        path: '/api/v1/projects/proj-1',
        body: {
          name: '节点改名',
          description: '',
          repoUrl: '',
          defaultBranch: '',
          nodeId: 'node-1',
          directory: '/srv/app',
        },
      }),
    ])
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
  })

  it('shows edit backend errors inline and preserves inputs without closing', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '原项目名', repoUrl: 'https://github.com/acme/old' })],
      failWrite: { method: 'PATCH', message: '项目名已被占用' },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    await wrapper.get('[data-testid="project-menu"]').trigger('click')
    await wrapper.get('[data-testid="project-edit"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-name-input"]').setValue('冲突名字')
    await wrapper.get('[data-testid="projects-create-dialog"]').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-testid="projects-create-dialog"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="projects-create-error"]').text()).toBe('项目名已被占用')
    expect((wrapper.get('[data-testid="project-name-input"]').element as HTMLInputElement).value).toBe('冲突名字')
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('原项目名')
  })

  it('applies SSE project.updated to rail/header without overwriting the open edit form', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '原项目', description: '原说明' })],
      nodes: [node({ id: 'node-1', name: '构建机' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    const events = useEventsStore()
    events.start()
    await flushSse()

    hub.pushSse('project.updated', {
      projectId: 'proj-1',
      project: {
        id: 'proj-1',
        name: 'SSE 新名',
        description: 'SSE 新说明',
        status: 'active',
        repoUrl: 'https://github.com/acme/sse',
        defaultBranch: 'release',
      },
    })
    await flushSse()
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('SSE 新名')
    expect(wrapper.get('[data-testid="project-description"]').text()).toBe('SSE 新说明')
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)

    // While editing, SSE updates the underlying header/list but keeps typed input.
    await wrapper.get('[data-testid="project-menu"]').trigger('click')
    await wrapper.get('[data-testid="project-edit"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-name-input"]').setValue('正在输入的草稿名')
    hub.pushSse('project.updated', {
      projectId: 'proj-1',
      project: {
        id: 'proj-1',
        name: 'SSE 第二次名',
        description: 'SSE 第二次说明',
        status: 'active',
      },
    })
    await flushSse()
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('SSE 第二次名')
    expect(wrapper.get('[data-testid="project-description"]').text()).toBe('SSE 第二次说明')
    expect(wrapper.find('[data-testid="project-location"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="projects-create-dialog"]').exists()).toBe(true)
    expect((wrapper.get('[data-testid="project-name-input"]').element as HTMLInputElement).value).toBe('正在输入的草稿名')

    // The list reflects the SSE rename too.
    await wrapper.get('[data-testid="projects-create-close"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-row"][data-project-id="proj-1"]').text()).toContain('SSE 第二次名')
    events.stop()
  })
})
