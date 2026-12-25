import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import SearchOverlay from '../../src/components/SearchOverlay.vue'
import type { Agent, Issue, Project, Task } from '../../src/api/types'

function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

const AGENTS: Agent[] = [
  { id: 'leader-1', name: 'Alpha Leader', role: 'leader', runtime: 'claude', status: 'idle', statusRaw: 'ready' },
  { id: 'niuma-1', name: 'Alpha Niuma', role: 'niuma', runtime: 'codex', status: 'busy', statusRaw: 'working' },
  { id: 'cos-1', name: 'Alpha CoS', role: 'cos', runtime: 'claude', status: 'idle', statusRaw: 'ready' },
]

const PROJECT: Project = {
  id: 'proj-1',
  name: 'Alpha 对账项目',
  description: 'alpha 目标说明',
  status: 'active',
}

const ISSUE: Issue = {
  id: 'iss-1',
  projectId: 'proj-1',
  title: 'Alpha issue 实现',
  goal: 'alpha 目标',
  acceptance: '验收',
  constraints: '',
  status: 'open',
  acceptanceRound: 0,
}

const TASK: Task = {
  id: 'task-1',
  issueId: 'iss-1',
  title: 'Alpha task 写导出',
  description: 'alpha task 描述',
  status: 'in_progress',
}

function setupFetch(
  options: {
    failIssueId?: string
    extraIssue?: Issue
    extraTask?: Task
    knowledgeFiles?: Array<{ path: string; bytes: number }>
  } = {},
) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input)
    if (url === '/api/v1/agents') return jsonResponse(200, { ok: true, data: { agents: AGENTS } })
    if (url === '/api/v1/projects') return jsonResponse(200, { ok: true, data: { projects: [PROJECT] } })
    if (url === '/api/v1/projects/proj-1') {
      const issues = options.extraIssue ? [ISSUE, options.extraIssue] : [ISSUE]
      return jsonResponse(200, { ok: true, data: { project: PROJECT, issues } })
    }
    if (url === '/api/v1/projects/proj-1/knowledge/tree') {
      return jsonResponse(200, {
        ok: true,
        data: { projectId: 'proj-1', files: options.knowledgeFiles ?? [{ path: 'docs/alpha.md', bytes: 12 }] },
      })
    }
    if (options.extraIssue && url === `/api/v1/issues/${options.extraIssue.id}`) {
      if (options.failIssueId === options.extraIssue.id) {
        return jsonResponse(500, { ok: false, error: { code: 'INTERNAL', message: 'task fetch failed' } })
      }
      const tasks = options.extraTask ? [options.extraTask] : []
      return jsonResponse(200, { ok: true, data: { issue: options.extraIssue, tasks } })
    }
    if (url === '/api/v1/issues/iss-1') {
      if (options.failIssueId === 'iss-1') {
        return jsonResponse(500, { ok: false, error: { code: 'INTERNAL', message: 'task fetch failed' } })
      }
      return jsonResponse(200, { ok: true, data: { issue: ISSUE, tasks: [TASK] } })
    }
    return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `unexpected ${url}` } })
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

async function mountSearch(options: Parameters<typeof setupFetch>[0] = {}) {
  const fetchMock = setupFetch(options)
  const onNavigate = vi.fn()
  const onClose = vi.fn()
  const wrapper = mount(SearchOverlay, { props: { mobile: false, onNavigate, onClose } })
  await flushPromises()
  await nextTick()
  await flushPromises()
  return { wrapper, onNavigate, onClose, fetchMock }
}

async function typeQuery(wrapper: ReturnType<typeof mount>, value: string) {
  await wrapper.get('[data-testid="search-input"]').setValue(value)
  await nextTick()
}

describe('SearchOverlay six result types', () => {
  it('shows project, issue, task, room, Agent and document groups in order', async () => {
    const { wrapper } = await mountSearch()
    expect(wrapper.find('.search-results').exists()).toBe(false)

    await typeQuery(wrapper, 'alpha')
    const labels = wrapper.findAll('.search-group-label').map((node) => node.text())
    expect(labels).toEqual(['项目', 'issue', 'task', '房间', 'Agent', '文档'])

    const types = wrapper.findAll('[data-testid="search-result"]').map((node) => node.attributes('data-result-type'))
    expect(types).toEqual(['project', 'issue', 'task', 'room', 'agent', 'agent', 'agent', 'knowledge'])

    // Rooms are only Leaders (no CoS / niuma rooms); Agents include all three roles.
    expect(wrapper.findAll('[data-result-type="room"]')).toHaveLength(1)
    expect(wrapper.get('[data-result-type="room"]').text()).toContain('Alpha Leader')
    expect(wrapper.get('[data-result-type="room"]').text()).toContain('Claude Code')
    const agentRows = wrapper.findAll('[data-result-type="agent"]')
    expect(agentRows.map((node) => node.text()).join('\n')).toContain('Alpha Niuma')
    expect(agentRows.map((node) => node.text()).join('\n')).toContain('Alpha CoS')
    expect(wrapper.get('[data-result-type="task"]').text()).toContain('Alpha task 写导出')
    expect(wrapper.get('[data-result-type="knowledge"]').text()).toContain('alpha.md')
    expect(wrapper.get('[data-result-type="knowledge"]').text()).toContain('Alpha 对账项目')
    expect(wrapper.get('[data-testid="search-input"]').attributes('placeholder')).toBe(
      '搜索项目、issue、task、房间、Agent、文档',
    )
  })

  it('opens each result at its URL and closes the overlay', async () => {
    const { wrapper, onNavigate, onClose } = await mountSearch()
    await typeQuery(wrapper, 'alpha')

    await wrapper.get('[data-result-type="project"]').trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/projects/proj-1/issues')

    await wrapper.get('[data-result-type="issue"]').trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/projects/proj-1/issues/iss-1')

    await wrapper.get('[data-result-type="task"]').trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/projects/proj-1/issues/iss-1#task-task-1')

    await wrapper.get('[data-result-type="room"]').trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/rooms/leader-1')

    const agentRows = wrapper.findAll('[data-result-type="agent"]')
    await agentRows.find((node) => node.text().includes('Alpha Leader'))!.trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/agents/leader-1')
    await agentRows.find((node) => node.text().includes('Alpha Niuma'))!.trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/agents/niuma-1')
    await agentRows.find((node) => node.text().includes('Alpha CoS'))!.trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/agents/cos-1')

    await wrapper.get('[data-result-type="knowledge"]').trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/projects/proj-1/docs/docs/alpha.md')

    expect(onNavigate).toHaveBeenCalledTimes(8)
    expect(onClose).toHaveBeenCalledTimes(8)
  })

  it('shows no meeting results and keeps empty/no-match states', async () => {
    const { wrapper } = await mountSearch({})

    await typeQuery(wrapper, 'meeting')
    expect(wrapper.findAll('[data-testid="search-result"]')).toHaveLength(0)
    expect(wrapper.find('[data-result-type="meeting"]').exists()).toBe(false)
    expect(wrapper.get('.search-empty').text()).toContain('没有匹配结果')

    await typeQuery(wrapper, 'zzz')
    expect(wrapper.findAll('[data-testid="search-result"]')).toHaveLength(0)
    expect(wrapper.get('.search-empty').text()).toContain('没有匹配结果')

    await typeQuery(wrapper, '   ')
    expect(wrapper.find('.search-results').exists()).toBe(false)
    expect(wrapper.find('.search-empty').exists()).toBe(false)
  })

  it('keeps other task results when one issue task fetch fails', async () => {
    const secondIssue: Issue = { ...ISSUE, id: 'iss-2', title: 'Beta issue', goal: 'beta' }
    const secondTask: Task = { ...TASK, id: 'task-2', issueId: 'iss-2', title: 'Beta task 成功', description: 'beta' }
    const { wrapper } = await mountSearch({
      extraIssue: secondIssue,
      extraTask: secondTask,
      failIssueId: 'iss-1',
    })
    await typeQuery(wrapper, 'beta')
    const taskRows = wrapper.findAll('[data-result-type="task"]')
    expect(taskRows).toHaveLength(1)
    expect(taskRows[0].text()).toContain('Beta task 成功')

    await taskRows[0].trigger('click')
  })

  it('matches case-insensitively and encodes document paths', async () => {
    const { wrapper, onNavigate } = await mountSearch({
      knowledgeFiles: [{ path: 'docs/My Guide 说明.md', bytes: 8 }],
    })

    await typeQuery(wrapper, 'MY GUIDE 说明')
    await wrapper.get('[data-result-type="knowledge"]').trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith(
      '/projects/proj-1/docs/docs/My%20Guide%20%E8%AF%B4%E6%98%8E.md',
    )

    await typeQuery(wrapper, 'ALPHA')
    expect(wrapper.get('[data-result-type="project"]').text()).toContain('Alpha 对账项目')
    expect(wrapper.findAll('[data-result-type="task"]')).toHaveLength(1)
  })
})
