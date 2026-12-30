import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import LinkCard from '../../src/components/ui/LinkCard.vue'
import type { Issue, Project, Task } from '../../src/api/types'
import { docTitleFromPath, parseLinkTarget } from '../../src/lib/linkCards'
import router, { viewRouteFromRouter } from '../../src/router'
import { useAgentsStore } from '../../src/stores/agents'
import { useEventsStore } from '../../src/stores/events'
import { useProjectsStore } from '../../src/stores/projects'

const api = vi.hoisted(() => ({
  getProject: vi.fn(),
  getIssue: vi.fn(),
  getKnowledgeTree: vi.fn(),
}))

vi.mock('../../src/api/projects', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/projects')>()
  return { ...actual, getProject: api.getProject, getIssue: api.getIssue }
})
vi.mock('../../src/api/knowledge', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/knowledge')>()
  return { ...actual, getKnowledgeTree: api.getKnowledgeTree }
})

function project(overrides: Partial<Project> = {}): Project {
  return { id: 'p1', name: '记账本', status: 'active', ...overrides }
}

function issue(overrides: Partial<Issue> = {}): Issue {
  return {
    id: 'i1',
    projectId: 'p1',
    title: '断网记账',
    goal: '',
    status: 'open',
    acceptanceRound: 0,
    ...overrides,
  }
}

function task(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-32',
    issueId: 'i1',
    title: '断网提示',
    status: 'in_progress',
    ...overrides,
  }
}

function seedIssue(issueOverrides: Partial<Issue> = {}): void {
  const projects = useProjectsStore()
  projects.projects = [project()]
  projects.details.p1 = { project: project(), issues: [issue(issueOverrides)] }
}

function mountCard(url: string) {
  return mount(LinkCard, {
    props: { url },
    global: { plugins: [router] },
  })
}

beforeEach(async () => {
  api.getProject.mockReset()
  api.getIssue.mockReset()
  api.getKnowledgeTree.mockReset()
  api.getProject.mockResolvedValue({ project: project(), issues: [] })
  api.getIssue.mockResolvedValue({ issue: issue(), tasks: [] })
  api.getKnowledgeTree.mockResolvedValue({ projectId: 'p1', files: [] })
  await router.replace('/leaders')
})

describe('parseLinkTarget', () => {
  it('recognizes issue, task and docs paths (relative and absolute)', () => {
    expect(parseLinkTarget('/projects/p1/issues/i1')).toMatchObject({ kind: 'issue', projectId: 'p1', issueId: 'i1' })
    expect(parseLinkTarget('https://hub.example/projects/p1/issues/i1?x=1')).toMatchObject({
      kind: 'issue',
      projectId: 'p1',
      issueId: 'i1',
      path: '/projects/p1/issues/i1',
    })
    expect(parseLinkTarget('/projects/p1/issues/i1#task-task-32')).toMatchObject({
      kind: 'task',
      projectId: 'p1',
      issueId: 'i1',
      taskId: 'task-32',
      path: '/projects/p1/issues/i1#task-task-32',
    })
    expect(parseLinkTarget('/projects/p1/docs/docs/architecture.md')).toMatchObject({
      kind: 'doc',
      projectId: 'p1',
      docPath: 'docs/architecture.md',
      route: '/projects/p1/docs/docs/architecture.md',
    })
  })

  it('keeps board doc node hash/nodeId with canonical encoding and strips .board.jsonl from titles', () => {
    const target = parseLinkTarget(
      '/projects/p1/docs/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#node%201%23x',
    )
    expect(target).toEqual({
      kind: 'doc',
      projectId: 'p1',
      docPath: 'docs/白板 计划#1.board.jsonl',
      nodeId: 'node 1#x',
      route:
        '/projects/p1/docs/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#node%201%23x',
    })
    expect(docTitleFromPath('docs/prd.board.jsonl')).toBe('prd')
    expect(docTitleFromPath('docs/PRD.BOARD.JSONL')).toBe('PRD')
    expect(docTitleFromPath('docs/guide.md')).toBe('guide')
    expect(docTitleFromPath('docs/readme.markdown')).toBe('readme')
    expect(docTitleFromPath('notes.txt')).toBe('notes.txt')
  })

  it('falls back to external for safe unknown URLs and unsafe for the rest', () => {
    expect(parseLinkTarget('https://example.com/a?b=1')).toMatchObject({
      kind: 'external',
      href: 'https://example.com/a?b=1',
    })
    expect(parseLinkTarget('/unknown/path')).toMatchObject({ kind: 'external', href: '/unknown/path' })
    expect(parseLinkTarget('javascript:alert(1)').kind).toBe('unsafe')
    expect(parseLinkTarget('//evil.example/x').kind).toBe('unsafe')
  })
})

describe('LinkCard issue / task / docs', () => {
  it('renders an issue card from the store with live status and owner', async () => {
    seedIssue({ ownerName: '小周' })
    const wrapper = mountCard('/projects/p1/issues/i1')
    await flushPromises()

    const card = wrapper.get('[data-testid="link-card"]')
    expect(card.element.tagName).toBe('BUTTON')
    expect(card.attributes('data-kind')).toBe('issue')
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('断网记账')
    expect(wrapper.get('[data-testid="link-card-status"]').text()).toBe('需求讨论 / 定稿中')
    expect(wrapper.get('[data-testid="link-card-owner"]').text()).toBe('小周')
    expect(api.getProject).not.toHaveBeenCalled()
  })

  it('keeps the issue title attribute full and truncates via the title class', async () => {
    const longTitle = '非常长的 issue 标题'.repeat(20)
    seedIssue({ title: longTitle })
    const wrapper = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    const card = wrapper.get('[data-testid="link-card"]')
    expect(card.attributes('title')).toBe(longTitle)
    expect(wrapper.get('[data-testid="link-card-title"]').classes()).toContain('link-card-title')
  })

  it('updates the issue status and title when the store changes', async () => {
    const projects = useProjectsStore()
    seedIssue({ title: '旧标题', status: 'open' })
    const wrapper = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    expect(wrapper.get('[data-testid="link-card-status"]').text()).toBe('需求讨论 / 定稿中')

    projects.details.p1!.issues[0] = issue({ title: '新标题', status: 'accepted' })
    await nextTick()
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('新标题')
    expect(wrapper.get('[data-testid="link-card-status"]').text()).toBe('已完成')
  })

  it('resolves an issue through getProject when the store has no project detail', async () => {
    api.getProject.mockResolvedValue({
      project: project(),
      issues: [issue({ title: '远程 issue', status: 'open', ownerAgentId: 'a1' })],
    })
    const agents = useAgentsStore()
    agents.agents = [{ id: 'a1', name: '小周', role: 'leader', runtime: 'fake', status: 'idle', statusRaw: 'idle' }]
    const wrapper = mountCard('https://hub.example/projects/p1/issues/i1')
    await flushPromises()
    expect(api.getProject).toHaveBeenCalledWith('p1')
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('远程 issue')
    expect(wrapper.get('[data-testid="link-card-owner"]').text()).toBe('小周')
  })

  it('renders a task card with status and owner resolved from the issue detail', async () => {
    const projects = useProjectsStore()
    projects.details.p1 = { project: project(), issues: [issue()] }
    projects.issueDetails.i1 = {
      issue: issue(),
      tasks: [task({ ownerAgentId: 'a2' })],
    }
    const agents = useAgentsStore()
    agents.agents = [{ id: 'a2', name: '阿牛', role: 'niuma', runtime: 'fake', status: 'idle', statusRaw: 'idle' }]

    const wrapper = mountCard('/projects/p1/issues/i1#task-task-32')
    await flushPromises()
    expect(wrapper.get('[data-testid="link-card"]').attributes('data-kind')).toBe('task')
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('断网提示')
    expect(wrapper.get('[data-testid="link-card-status"]').text()).toBe('需求讨论 / 定稿中')
    expect(wrapper.get('[data-testid="link-card-owner"]').text()).toBe('阿牛')
    expect(api.getIssue).not.toHaveBeenCalled()
  })

  it('fetches the issue from the URL when resolving a task and the store is empty', async () => {
    api.getIssue.mockResolvedValue({
      issue: issue(),
      tasks: [task({ title: '远程 task', status: 'done' })],
    })
    const wrapper = mountCard('/projects/p1/issues/i1#task-task-32')
    await flushPromises()
    expect(api.getIssue).toHaveBeenCalledWith('i1')
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('远程 task')
    expect(wrapper.get('[data-testid="link-card-status"]').text()).toBe('已完成')
  })

  it('resolves a #task-{number} anchor by task number when the task id differs', async () => {
    const projects = useProjectsStore()
    projects.details.p1 = { project: project(), issues: [issue()] }
    projects.issueDetails.i1 = {
      issue: issue(),
      tasks: [
        task({
          id: 'task_abc',
          number: 1,
          title: '实现断网记账和本地存储',
          status: 'done',
          ownerAgentId: 'a2',
        }),
      ],
    }
    const agents = useAgentsStore()
    agents.agents = [{ id: 'a2', name: '阿牛', role: 'niuma', runtime: 'fake', status: 'idle', statusRaw: 'idle' }]

    const wrapper = mountCard('/projects/p1/issues/i1#task-1')
    await flushPromises()
    const card = wrapper.get('[data-testid="link-card"]')
    expect(card.attributes('data-kind')).toBe('task')
    expect(card.attributes('data-unavailable')).toBeUndefined()
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('实现断网记账和本地存储')
    expect(wrapper.get('[data-testid="link-card-status"]').text()).toBe('已完成')
    expect(wrapper.get('[data-testid="link-card-owner"]').text()).toBe('阿牛')
  })

  it('renders a docs card with filename title and path, and loads the knowledge tree', async () => {
    api.getKnowledgeTree.mockResolvedValue({
      projectId: 'p1',
      files: [{ path: 'docs/architecture.md', bytes: 120 }],
    })
    const wrapper = mountCard('/projects/p1/docs/docs/architecture.md')
    await flushPromises()
    expect(api.getKnowledgeTree).toHaveBeenCalledWith('p1')
    expect(wrapper.get('[data-testid="link-card"]').attributes('data-kind')).toBe('doc')
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('architecture')
    expect(wrapper.get('[data-testid="link-card-meta"]').text()).toContain('docs/architecture.md')
    expect(wrapper.get('[data-testid="link-card"]').attributes('title')).toBe('docs/architecture.md')
  })

  it('renders a .board.jsonl doc card as available and opens the node hash', async () => {
    api.getKnowledgeTree.mockResolvedValue({
      projectId: 'p1',
      files: [{ path: 'prd.board.jsonl', bytes: 12 }],
    })
    const wrapper = mountCard('/projects/p1/docs/prd.board.jsonl#n1a0')
    await flushPromises()
    const card = wrapper.get('[data-testid="link-card"]')
    expect(card.attributes('data-kind')).toBe('doc')
    expect(card.attributes('disabled')).toBeUndefined()
    expect(card.attributes('data-unavailable')).toBeUndefined()
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('prd')
    expect(wrapper.get('[data-testid="link-card-meta"]').text()).toContain('prd.board.jsonl')
    await card.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/p1/docs/prd.board.jsonl')
    expect(router.currentRoute.value.hash).toBe('#n1a0')
  })

  it('refreshes documentation availability on knowledge/board SSE activity and coalesces bursts', async () => {
    api.getKnowledgeTree.mockResolvedValue({ projectId: 'p1', files: [] })
    const wrapper = mountCard('/projects/p1/docs/prd.board.jsonl#n1a0')
    await flushPromises()
    expect(wrapper.get('[data-testid="link-card"]').attributes('data-unavailable')).toBe('true')
    expect(api.getKnowledgeTree).toHaveBeenCalledTimes(1)
    expect(api.getProject).toHaveBeenCalledTimes(1)

    api.getKnowledgeTree.mockResolvedValue({
      projectId: 'p1',
      files: [{ path: 'prd.board.jsonl', bytes: 12 }],
    })
    const events = useEventsStore()
    events.applyKnowledgeActivity({ projectId: 'p1', path: 'prd.board.jsonl', action: 'updated' })
    events.applyKnowledgeActivity({ projectId: 'p1', path: 'prd.board.jsonl', action: 'updated' })
    events.applyBoardActivity({
      projectId: 'p1',
      path: 'prd.board.jsonl',
      changedIds: ['n1a0'],
      action: 'edit',
    })
    await flushPromises()
    await flushPromises()
    expect(api.getKnowledgeTree).toHaveBeenCalledTimes(2)
    expect(api.getProject).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid="link-card"]').attributes('data-unavailable')).toBeUndefined()

    api.getKnowledgeTree.mockResolvedValue({ projectId: 'p1', files: [] })
    events.applyBoardActivity({
      projectId: 'p1',
      path: 'prd.board.jsonl',
      changedIds: ['n1a0'],
      action: 'delete',
    })
    await flushPromises()
    await flushPromises()
    expect(api.getKnowledgeTree).toHaveBeenCalledTimes(3)
    expect(wrapper.get('[data-testid="link-card"]').attributes('data-unavailable')).toBe('true')
  })

  it('ignores SSE updates after unmount and stale in-flight refresh results', async () => {
    api.getKnowledgeTree.mockResolvedValueOnce({
      projectId: 'p1',
      files: [{ path: 'prd.board.jsonl', bytes: 12 }],
    })
    let resolveTree: (tree: { projectId: string; files: { path: string; bytes: number }[] }) => void =
      () => {}
    api.getKnowledgeTree.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveTree = resolve
        }),
    )
    const wrapper = mountCard('/projects/p1/docs/prd.board.jsonl#n1a0')
    await flushPromises()
    expect(api.getKnowledgeTree).toHaveBeenCalledTimes(1)

    const events = useEventsStore()
    events.applyKnowledgeActivity({ projectId: 'p1', path: 'prd.board.jsonl', action: 'updated' })
    await flushPromises()
    expect(api.getKnowledgeTree).toHaveBeenCalledTimes(2)

    wrapper.unmount()
    resolveTree({ projectId: 'p1', files: [] })
    await flushPromises()
    events.applyKnowledgeActivity({ projectId: 'p1', path: 'prd.board.jsonl', action: 'updated' })
    await flushPromises()
    expect(api.getKnowledgeTree).toHaveBeenCalledTimes(2)
  })

  it('refreshes issue and task cards on issue/task SSE activity', async () => {
    api.getProject.mockResolvedValueOnce({
      project: project(),
      issues: [issue({ title: '旧标题', status: 'open' })],
    })
    const issueCard = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    expect(issueCard.get('[data-testid="link-card-title"]').text()).toBe('旧标题')
    expect(issueCard.get('[data-testid="link-card-status"]').text()).toBe('需求讨论 / 定稿中')

    api.getProject.mockResolvedValue({
      project: project(),
      issues: [issue({ title: '新标题', status: 'accepted', ownerName: '小周' })],
    })
    const projects = useProjectsStore()
    projects.applyIssueActivity({ projectId: 'p1', issueId: 'i1', action: 'updated' }, 'issue')
    await flushPromises()
    await flushPromises()
    expect(api.getProject).toHaveBeenCalledTimes(2)
    expect(issueCard.get('[data-testid="link-card-title"]').text()).toBe('新标题')
    expect(issueCard.get('[data-testid="link-card-status"]').text()).toBe('已完成')
    expect(issueCard.get('[data-testid="link-card-owner"]').text()).toBe('小周')

    projects.details.p1 = { project: project(), issues: [issue()] }
    projects.issueDetails.i1 = {
      issue: issue(),
      tasks: [task({ title: '旧任务', status: 'in_progress' })],
    }
    const taskCard = mountCard('/projects/p1/issues/i1#task-task-32')
    await flushPromises()
    expect(taskCard.get('[data-testid="link-card-title"]').text()).toBe('旧任务')
    expect(taskCard.get('[data-testid="link-card-status"]').text()).toBe('进行中')

    api.getIssue.mockResolvedValueOnce({
      issue: issue(),
      tasks: [task({ title: '新任务', status: 'done', ownerAgentId: 'a2' })],
    })
    const agents = useAgentsStore()
    agents.agents = [{ id: 'a2', name: '阿牛', role: 'niuma', runtime: 'fake', status: 'idle', statusRaw: 'idle' }]
    projects.applyIssueActivity({ projectId: 'p1', issueId: 'i1', action: 'updated' }, 'task')
    await flushPromises()
    await flushPromises()
    expect(api.getIssue).toHaveBeenCalledWith('i1')
    expect(taskCard.get('[data-testid="link-card-title"]').text()).toBe('新任务')
    expect(taskCard.get('[data-testid="link-card-status"]').text()).toBe('已完成')
    expect(taskCard.get('[data-testid="link-card-owner"]').text()).toBe('阿牛')
  })

  it('disables missing/deleted targets with 已经删除或归档', async () => {
    const projects = useProjectsStore()
    projects.details.p1 = { project: project(), issues: [] }
    const wrapper = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    const card = wrapper.get('[data-testid="link-card"]')
    expect(card.attributes('disabled')).toBeDefined()
    expect(card.attributes('data-unavailable')).toBe('true')
    expect(wrapper.get('[data-testid="link-card-meta"]').text()).toContain('已经删除或归档')
  })

  it('marks archived projects and missing docs as unavailable', async () => {
    api.getProject.mockResolvedValue({
      project: project({ status: 'archived' }),
      issues: [issue()],
    })
    const archived = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    expect(archived.get('[data-testid="link-card"]').attributes('disabled')).toBeDefined()
    expect(archived.text()).toContain('已经删除或归档')
    expect(archived.get('[data-testid="link-card-title"]').text()).toBe('断网记账')

    api.getKnowledgeTree.mockResolvedValue({ projectId: 'p1', files: [{ path: 'docs/other.md', bytes: 1 }] })
    const missingDoc = mountCard('/projects/p1/docs/docs/gone.md')
    await flushPromises()
    expect(missingDoc.get('[data-testid="link-card"]').attributes('disabled')).toBeDefined()
    expect(missingDoc.text()).toContain('已经删除或归档')
  })

  it('disables missing tasks too', async () => {
    const projects = useProjectsStore()
    projects.details.p1 = { project: project(), issues: [issue()] }
    projects.issueDetails.i1 = { issue: issue(), tasks: [task({ id: 'task-other' })] }
    const wrapper = mountCard('/projects/p1/issues/i1#task-missing')
    await flushPromises()
    expect(wrapper.get('[data-testid="link-card"]').attributes('data-unavailable')).toBe('true')
    expect(wrapper.get('[data-testid="link-card-meta"]').text()).toContain('已经删除或归档')
  })
})

describe('LinkCard navigation', () => {
  it('opens an issue in the current page on normal click', async () => {
    seedIssue()
    const wrapper = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    await wrapper.get('[data-testid="link-card"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/p1/issues/i1')
  })

  it('opens a task with its #task- anchor on normal click', async () => {
    const projects = useProjectsStore()
    projects.details.p1 = { project: project(), issues: [issue()] }
    projects.issueDetails.i1 = { issue: issue(), tasks: [task()] }
    const wrapper = mountCard('/projects/p1/issues/i1#task-task-32')
    await flushPromises()
    await wrapper.get('[data-testid="link-card"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/p1/issues/i1')
    expect(router.currentRoute.value.hash).toBe('#task-task-32')
  })

  it('opens a docs link at /projects/{id}/docs/{path}', async () => {
    api.getKnowledgeTree.mockResolvedValue({
      projectId: 'p1',
      files: [{ path: 'docs/architecture.md', bytes: 120 }],
    })
    const wrapper = mountCard('/projects/p1/docs/docs/architecture.md')
    await flushPromises()
    await wrapper.get('[data-testid="link-card"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/p1/docs/docs/architecture.md')
    expect(router.currentRoute.value.name).toBe('project-knowledge')
    expect(viewRouteFromRouter(router.currentRoute.value)).toMatchObject({
      name: 'project-knowledge',
      projectId: 'p1',
      fileId: 'docs/architecture.md',
    })
  })

  it('opens a new tab on meta/ctrl click and middle click without changing the current route', async () => {
    seedIssue()
    const open = vi.fn()
    vi.stubGlobal('open', open)
    const wrapper = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    const card = wrapper.get('[data-testid="link-card"]')

    await card.trigger('click', { metaKey: true })
    expect(open).toHaveBeenLastCalledWith('/projects/p1/issues/i1', '_blank', 'noopener')

    await card.trigger('click', { ctrlKey: true })
    expect(open).toHaveBeenLastCalledWith('/projects/p1/issues/i1', '_blank', 'noopener')

    await card.trigger('auxclick', { button: 1 })
    expect(open).toHaveBeenCalledTimes(3)
    expect(router.currentRoute.value.path).toBe('/leaders')
  })

  it('does nothing when an unavailable card is clicked', async () => {
    const projects = useProjectsStore()
    projects.details.p1 = { project: project(), issues: [] }
    const open = vi.fn()
    vi.stubGlobal('open', open)
    const wrapper = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    await wrapper.get('[data-testid="link-card"]').trigger('click')
    await wrapper.get('[data-testid="link-card"]').trigger('click', { metaKey: true })
    await flushPromises()
    expect(open).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/leaders')
  })

  it('renders unknown safe URLs as an ordinary safe anchor and unsafe URLs without a link', () => {
    const external = mountCard('https://example.com/a?b=1')
    const anchor = external.get('a[data-testid="link-card"]')
    expect(anchor.attributes('href')).toBe('https://example.com/a?b=1')
    expect(anchor.attributes('target')).toBe('_blank')
    expect(anchor.attributes('rel')).toBe('noopener noreferrer')
    expect(external.get('[data-testid="link-card-title"]').text()).toContain('example.com')

    const unsafe = mountCard('javascript:alert(1)')
    expect(unsafe.find('a').exists()).toBe(false)
    expect(unsafe.get('[data-testid="link-card"]').attributes('href')).toBeUndefined()
    expect(unsafe.text()).toContain('javascript:alert(1)')
  })
})

describe('LinkCard first render without loading flicker and kind icons', () => {
  it('renders a cached title immediately on remount instead of flashing the #id fallback', async () => {
    api.getProject.mockResolvedValueOnce({
      project: project(),
      issues: [issue({ title: '断网记账' })],
    })
    const first = mountCard('/projects/p1/issues/i1')
    await flushPromises()
    expect(first.get('[data-testid="link-card-title"]').text()).toBe('断网记账')
    first.unmount()

    // Fresh store (no project details) + a fetch that never resolves: the
    // remount must still show the known title from cache, not `#1`.
    const projects = useProjectsStore()
    projects.projects = []
    projects.details = {}
    api.getProject.mockImplementationOnce(() => new Promise(() => {}))
    const second = mountCard('/projects/p1/issues/i1')
    const card = second.get('[data-testid="link-card"]')
    expect(second.get('[data-testid="link-card-title"]').text()).toBe('断网记账')
    expect(card.attributes('data-unavailable')).toBeUndefined()
    expect(card.attributes('disabled')).toBeUndefined()
    await card.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/p1/issues/i1')
  })

  it('uses the store title on the very first render without waiting for a fetch', () => {
    seedIssue({ title: '断网记账', status: 'open' })
    const wrapper = mountCard('/projects/p1/issues/i1')
    expect(wrapper.get('[data-testid="link-card-title"]').text()).toBe('断网记账')
    expect(wrapper.get('[data-testid="link-card-status"]').text()).toBe('需求讨论 / 定稿中')
    expect(api.getProject).not.toHaveBeenCalled()
  })

  it('renders kind icons via Icon svg instead of bare glyphs', async () => {
    const projects = useProjectsStore()
    projects.details.p1 = { project: project(), issues: [issue()] }
    projects.issueDetails.i1 = { issue: issue(), tasks: [task()] }

    const issueCard = mountCard('/projects/p1/issues/i1')
    const taskCard = mountCard('/projects/p1/issues/i1#task-task-32')
    const docCard = mountCard('/projects/p1/docs/docs/architecture.md')
    await flushPromises()
    for (const card of [issueCard, taskCard, docCard]) {
      const icon = card.get('.link-card-icon')
      expect(icon.find('svg').exists()).toBe(true)
      expect(icon.text().trim()).toBe('')
      expect(icon.text()).not.toContain('☐')
      expect(icon.text()).not.toContain('◇')
      expect(icon.text()).not.toContain('▤')
    }
    // Keep the existing testids/title behavior intact.
    expect(taskCard.get('[data-testid="link-card-title"]').text()).toBe('断网提示')
    expect(docCard.get('[data-testid="link-card-title"]').text()).toBe('architecture')
  })
})
