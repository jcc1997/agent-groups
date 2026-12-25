import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { describe, expect, it, vi } from 'vitest'
import DesktopLeaderIndex from '../../src/components/leader/DesktopLeaderIndex.vue'
import DesktopProjectPage from '../../src/components/project/DesktopProjectPage.vue'
import IssueDetail from '../../src/components/project/IssueDetail.vue'
import KnowledgeFileView from '../../src/components/project/KnowledgeFileView.vue'
import KnowledgeTree from '../../src/components/project/KnowledgeTree.vue'
import AgentsSection from '../../src/components/settings/AgentsSection.vue'
import CoSSection from '../../src/components/settings/CoSSection.vue'
import NodesSection from '../../src/components/settings/NodesSection.vue'
import PromptTemplatesSection from '../../src/components/settings/PromptTemplatesSection.vue'
import SkillsRepoSection from '../../src/components/settings/SkillsRepoSection.vue'
import { useCoSStore } from '../../src/stores/cos'
import { useProjectsStore } from '../../src/stores/projects'
import type { Issue } from '../../src/api/types'

function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

function pendingFetch() {
  let resolveFetch!: (response: Response) => void
  const promise = new Promise<Response>((resolve) => {
    resolveFetch = resolve
  })
  const fetchMock = vi.fn(() => promise)
  vi.stubGlobal('fetch', fetchMock)
  return { fetchMock, resolveFetch, promise }
}

function leaderIndexProps(overrides: Record<string, unknown> = {}) {
  return {
    leaders: [],
    leaderSites: {},
    cos: null,
    activeId: '',
    onSelect: vi.fn(),
    onSelectCoS: vi.fn(),
    onClickIndex: vi.fn(),
    onFocusList: vi.fn(),
    onPointerDown: vi.fn(),
    ...overrides,
  }
}

const ISSUE: Issue = {
  id: 'iss_1',
  projectId: 'proj_1',
  title: '一个 issue',
  goal: '目标',
  acceptance: '验收',
  constraints: '',
  status: 'open',
  acceptanceRound: 0,
}

describe('leader list loading and empty states', () => {
  it('shows skeleton rows on first load, then the EmptyState with a create action', async () => {
    const onCreate = vi.fn()
    const wrapper = mount(DesktopLeaderIndex, {
      props: leaderIndexProps({ loading: true, cosLoading: true, onCreate }),
    })
    const skeleton = wrapper.get('[data-testid="leader-index-loading"]')
    expect(skeleton.attributes('aria-hidden')).toBe('true')
    expect(skeleton.classes()).toContain('ui-skeleton--row')
    expect(wrapper.find('[data-testid="cos-row-loading"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="leader-empty"]').exists()).toBe(false)

    await wrapper.setProps({ loading: false, cosLoading: false })
    expect(wrapper.find('[data-testid="leader-index-loading"]').exists()).toBe(false)
    const empty = wrapper.get('[data-testid="leader-empty"]')
    expect(empty.text()).toContain('还没有 leader')
    expect(empty.text()).toContain('Leader 负责接住目标')

    await wrapper.get('[data-testid="leader-empty-create"]').trigger('click')
    expect(onCreate).toHaveBeenCalledTimes(1)
  })

  it('explains archived-only lists without offering a duplicate create action', async () => {
    const wrapper = mount(DesktopLeaderIndex, {
      props: leaderIndexProps({ archivedCount: 2 }),
    })
    const empty = wrapper.get('[data-testid="leader-empty"]')
    expect(empty.text()).toContain('没有活跃的 leader')
    expect(empty.text()).toContain('显示已归档')
    expect(wrapper.find('[data-testid="leader-empty-create"]').exists()).toBe(false)
  })
})

describe('projects list loading and empty states', () => {
  async function mountRoot() {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/projects', name: 'projects', component: { template: '<div />' } }],
    })
    await router.push('/projects')
    await router.isReady()
    return mount(DesktopProjectPage, {
      props: { route: { name: 'projects' }, mobile: false, onNavigate: vi.fn() },
      global: { plugins: [router] },
    })
  }

  it('shows the list skeleton while loading and the explanatory empty state once loaded', async () => {
    const projects = useProjectsStore()
    projects.projects = []
    projects.loaded = false
    const pending = pendingFetch()
    const wrapper = await mountRoot()
    await flushPromises()
    expect(wrapper.get('[data-testid="projects-loading"]').attributes('aria-hidden')).toBe('true')

    pending.resolveFetch(jsonResponse(200, { ok: true, data: { projects: [] } }))
    await flushPromises()
    await nextTick()
    expect(wrapper.find('[data-testid="projects-loading"]').exists()).toBe(false)
    const empty = wrapper.get('[data-testid="projects-empty"]')
    expect(empty.text()).toContain('还没有项目')
    expect(empty.text()).toContain('跟 CoS 说说你想做什么')
    expect(empty.find('[data-testid="projects-create-empty"]').exists()).toBe(true)
  })
})

describe('knowledge loading and empty states', () => {
  it('shows the knowledge tree skeleton first, then the empty state with guidance', async () => {
    const wrapper = mount(KnowledgeTree, {
      props: { files: [], loading: true, onSelect: vi.fn() },
    })
    expect(wrapper.get('[data-testid="knowledge-loading"]').attributes('aria-hidden')).toBe('true')
    expect(wrapper.find('[data-testid="knowledge-empty"]').exists()).toBe(false)

    await wrapper.setProps({ loading: false })
    const empty = wrapper.get('[data-testid="knowledge-empty"]')
    expect(empty.text()).toContain('还没有知识文件')
    expect(empty.text()).toContain('知识库用来放项目文档')
  })

  it('explains an empty knowledge file', () => {
    const wrapper = mount(KnowledgeFileView, {
      props: { path: 'docs/empty.md', content: '', loading: false, error: '' },
    })
    const empty = wrapper.get('[data-testid="knowledge-file-empty"]')
    expect(empty.text()).toContain('空文件')
    expect(empty.text()).toContain('保存内容后这里会显示 Markdown')
  })
})

describe('issue detail loading and empty states', () => {
  const handlers = {
    onCancel: vi.fn(),
    onReopen: vi.fn(),
    onOpenBoard: vi.fn(),
    onOpenLeader: vi.fn(),
    onRetry: vi.fn(),
  }

  it('shows a task skeleton while loading and an EmptyState when there are no tasks', async () => {
    const loading = mount(IssueDetail, {
      props: { projectId: 'proj_1', issue: ISSUE, loading: true, ...handlers },
    })
    expect(loading.find('.issue-tasks-skeleton').attributes('aria-hidden')).toBe('true')

    await loading.setProps({ loading: false, tasks: [] })
    const empty = loading.get('[data-testid="issue-tasks-empty"]')
    expect(empty.text()).toContain('还没有任务')
    expect(empty.text()).toContain('Leader 收到 issue 后会拆成任务')
  })
})

describe('settings sections loading and empty states', () => {
  it('AgentsSection: row skeleton while loading, then agent rows', async () => {
    const pending = pendingFetch()
    const wrapper = mount(AgentsSection)
    await flushPromises()
    const skeleton = wrapper.get('[data-testid="agents-loading"]')
    expect(skeleton.attributes('aria-hidden')).toBe('true')
    expect(skeleton.classes()).toContain('ui-skeleton--row')

    pending.resolveFetch(
      jsonResponse(200, {
        ok: true,
        data: {
          agents: [{ id: 'leader-1', name: 'Leader One', role: 'leader', status: 'idle', runtime: 'claude' }],
          nodes: [],
        },
      }),
    )
    await flushPromises()
    await nextTick()
    expect(wrapper.find('[data-testid="agents-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="agent-row"]').text()).toContain('Leader One')
  })

  it('AgentsSection: empty state explains what appears here and how to start', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse(200, { ok: true, data: { agents: [], nodes: [] } })),
    )
    const wrapper = mount(AgentsSection)
    await flushPromises()
    await nextTick()
    const empty = wrapper.get('[data-testid="agents-empty"]')
    expect(empty.text()).toContain('还没有 leader 或 niuma')
    expect(empty.text()).toContain('创建 Leader 后')
  })

  it('NodesSection: row skeleton while loading, then node rows and empty state', async () => {
    const pending = pendingFetch()
    const wrapper = mount(NodesSection)
    await flushPromises()
    const skeleton = wrapper.get('[data-testid="nodes-loading"]')
    expect(skeleton.classes()).toContain('ui-skeleton--row')
    expect(skeleton.attributes('aria-hidden')).toBe('true')

    pending.resolveFetch(
      jsonResponse(200, {
        ok: true,
        data: { agents: [], nodes: [{ id: 'node-1', name: 'Mac', status: 'online', compatible: true }] },
      }),
    )
    await flushPromises()
    await nextTick()
    expect(wrapper.find('[data-testid="nodes-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="node-row"]').text()).toContain('Mac')

    await wrapper.unmount()
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse(200, { ok: true, data: { agents: [], nodes: [] } })),
    )
    const emptyWrapper = mount(NodesSection)
    await flushPromises()
    await nextTick()
    const empty = emptyWrapper.get('[data-testid="nodes-empty"]')
    expect(empty.text()).toContain('还没有执行节点')
    expect(empty.text()).toContain('添加节点')
  })

  it('PromptTemplatesSection: skeleton while loading, then template rows and empty state', async () => {
    const pending = pendingFetch()
    const wrapper = mount(PromptTemplatesSection, { props: { onNavigate: vi.fn() } })
    await flushPromises()
    const skeleton = wrapper.get('[data-testid="prompt-template-loading"]')
    expect(skeleton.classes()).toContain('ui-skeleton--row')
    expect(wrapper.find('[data-testid="prompt-fixed-platform-loading"]').exists()).toBe(true)

    pending.resolveFetch(
      jsonResponse(200, {
        ok: true,
        data: {
          agents: [],
          runtimes: [],
          templates: [{ id: 'tpl-1', name: '我的人格模板', body: '正文', role: 'leader', enabled: true }],
        },
      }),
    )
    await flushPromises()
    await nextTick()
    expect(wrapper.find('[data-testid="prompt-template-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="prompt-template-row"]').text()).toContain('我的人格模板')

    await wrapper.unmount()
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse(200, { ok: true, data: { agents: [], runtimes: [], templates: [] } })),
    )
    const emptyWrapper = mount(PromptTemplatesSection, { props: { onNavigate: vi.fn() } })
    await flushPromises()
    await nextTick()
    const empty = emptyWrapper.get('[data-testid="prompt-template-empty"]')
    expect(empty.text()).toContain('还没有人格模板')
    expect(empty.text()).toContain('新建模板')
  })

  it('SkillsRepoSection: skeleton while loading, rows after load, and explanatory empty state', async () => {
    const pending = pendingFetch()
    const wrapper = mount(SkillsRepoSection)
    await flushPromises()
    const skeleton = wrapper.get('[data-testid="skills-loading"]')
    expect(skeleton.classes()).toContain('ui-skeleton--row')

    pending.resolveFetch(
      jsonResponse(200, {
        ok: true,
        data: { agents: [], skills: [{ id: 'sk-1', name: 'My Skill', description: '说明', body: '正文' }] },
      }),
    )
    await flushPromises()
    await nextTick()
    expect(wrapper.find('[data-testid="skills-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="skill-row"]').text()).toContain('My Skill')

    await wrapper.unmount()
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse(200, { ok: true, data: { agents: [], skills: [] } })),
    )
    const emptyWrapper = mount(SkillsRepoSection)
    await flushPromises()
    await nextTick()
    const empty = emptyWrapper.get('[data-testid="skills-empty"]')
    expect(empty.text()).toContain('还没有 skill')
    expect(empty.text()).toContain('新增 skill')
  })

  it('CoSSection: card skeleton while loading and an explanatory empty state with Create', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse(200, { ok: true, data: { skills: [], sites: [] } })),
    )
    const cos = useCoSStore()
    cos.loading = true
    const loading = mount(CoSSection, { props: { onNavigate: vi.fn() } })
    const skeleton = loading.get('[data-testid="cos-loading"]')
    expect(skeleton.classes()).toContain('ui-skeleton--card')
    expect(skeleton.attributes('aria-hidden')).toBe('true')
    loading.unmount()

    cos.loading = false
    cos.info = null
    cos.loaded = false
    const empty = mount(CoSSection, { props: { onNavigate: vi.fn() } })
    const state = empty.get('[data-testid="cos-empty"]')
    expect(state.text()).toContain('还没有 CoS')
    expect(state.text()).toContain('创建后会有一个老板房')
    expect(state.find('[data-testid="cos-create"]').exists()).toBe(true)
  })
})
