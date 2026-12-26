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
    expect(counts).toEqual({ active: 2, pendingApproval: 2 })
    expect(projectCountsLabel(undefined)).toBe('0 进行中 · 0 等批准')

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
    expect(rowA.get('[data-testid="project-row-counts"]').text()).toBe('2 进行中 · 1 等批准')
    const rowC = rail.get('[data-testid="project-row"][data-project-id="proj-c"]')
    expect(rowC.get('[data-testid="project-row-counts"]').text()).toBe('1 进行中 · 0 等批准')
    expect(rail.find('[data-testid="project-row"][data-project-id="proj-b"]').exists()).toBe(false)

    // Show archived: archived row appears with its tag and remains enterable.
    await wrapper.get('[data-testid="project-show-archived"]').setValue(true)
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
    expect(wrapper.get('[data-testid="project-tab-issues"]').attributes('aria-selected')).toBe('true')
    expect(wrapper.get('[data-testid="project-back-to-list"]').exists()).toBe(true)

    // Header: name with ellipsis title, description, location summary, active issue tab.
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/projects')
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-a"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe(longName)
    expect(wrapper.get('[data-testid="project-title"]').attributes('title')).toBe(longName)
    expect(wrapper.get('[data-testid="project-description"]').text()).toBe('项目说明')
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('https://github.com/acme/app')
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('默认分支 main')
    expect(wrapper.get('[data-testid="project-tab-issues"]').attributes('aria-selected')).toBe('true')
    expect(wrapper.get('[data-testid="project-tab-playbook"]').attributes('aria-selected')).toBe('false')
    expect(wrapper.get('[data-testid="project-tab-docs"]').attributes('aria-selected')).toBe('false')

    // Node location summary uses the node name + directory.
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-c"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('第二活跃项目')
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('机器目录：构建机 · /srv/app')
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
    await wrapper.get('[data-testid="project-show-archived"]').setValue(true)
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

describe('project create and edit dialogs', () => {
  it('validates name/location, keeps modes mutually exclusive, and creates a repo project', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '现有项目' })],
      nodes: [node({ id: 'node-1', name: '构建机' }), node({ id: 'node-rev', name: '已撤销', status: 'revoked' })],
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues', hub)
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
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('https://github.com/acme/new')
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('默认分支 dev')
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
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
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
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('机器目录：构建机 · /srv/app')
  })

  it('shows backend errors inline without dropping input, and cancel closes without a write', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '现有项目' })],
      failWrite: { method: 'POST', message: '仓库地址格式不对' },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)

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
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('https://github.com/acme/old')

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
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('https://github.com/acme/old')
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('默认分支 main')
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
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('机器目录：构建机 · /srv/app')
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
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('https://github.com/acme/sse')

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
    expect(wrapper.get('[data-testid="project-location"]').text()).toContain('还没有')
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
