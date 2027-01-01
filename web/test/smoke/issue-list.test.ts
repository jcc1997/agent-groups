import fs from 'node:fs'
import path from 'node:path'
import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../src/api/client'
import { createIssue, normalizeIssue } from '../../src/api/projects'
import type { Issue } from '../../src/api/types'
import { formatDateTime } from '../../src/lib/format'
import { useEventsStore } from '../../src/stores/events'
import { useProjectsStore } from '../../src/stores/projects'
import { useUiStore } from '../../src/stores/ui'
import IssueList from '../../src/components/project/IssueList.vue'
import {
  agent,
  createProjectHub,
  flushSse,
  issue,
  jsonResponse,
  mountProjectPage,
  project,
} from './projectTestUtils'

const TRACK_PLAYBOOK = `# Playbook

## Track
- 前端：负责页面
- 后端：负责服务
`

function rowIds(wrapper: Awaited<ReturnType<typeof mountProjectPage>>['wrapper']): string[] {
  return wrapper
    .findAll('[data-testid="issue-row"]')
    .map((node) => node.attributes('data-issue-id') ?? '')
}

function rowById(
  wrapper: Awaited<ReturnType<typeof mountProjectPage>>['wrapper'],
  id: string,
) {
  return wrapper.get(`[data-testid="issue-row"][data-issue-id="${id}"]`)
}

describe('issue data model and create API', () => {
  it('normalizes number, priority, track, frame, task counts, archive, pendingRequest and defaults', () => {
    const normalized = normalizeIssue({
      id: 'iss_1',
      project_id: 'proj-1',
      number: '7',
      title: '带全部新字段的 issue',
      goal: '目标',
      frame: 'Frame 内容',
      priority: 'HIGH',
      track: '前端',
      waiting_on_issue_id: 'iss_0',
      task_total: 3,
      task_done: 1,
      archived_at: '2026-12-26T00:00:00Z',
      owner_agent_id: 'leader-a',
      status: 'accepting',
      pending_request: {
        message_id: 'm1',
        room_id: 'r1',
        author_id: 'cos-agent',
        author_name: 'CoS',
        kind: 'handback',
        body: '请批准',
        created_at: '2026-12-26T01:00:00Z',
        url: '/rooms/r1/m1',
      },
    })
    expect(normalized).toMatchObject({
      id: 'iss_1',
      projectId: 'proj-1',
      number: 7,
      title: '带全部新字段的 issue',
      frame: 'Frame 内容',
      priority: 'high',
      track: '前端',
      waitingOnIssueId: 'iss_0',
      taskTotal: 3,
      taskDone: 1,
      archivedAt: '2026-12-26T00:00:00Z',
      ownerAgentId: 'leader-a',
      status: 'accepting',
    })
    expect(normalized.pendingRequest).toMatchObject({
      messageId: 'm1',
      roomId: 'r1',
      authorId: 'cos-agent',
      authorName: 'CoS',
      kind: 'handback',
      body: '请批准',
      createdAt: '2026-12-26T01:00:00Z',
      url: '/rooms/r1/m1',
    })

    const minimal = normalizeIssue({ id: 'iss_2', status: 'draft' })
    expect(minimal).toMatchObject({
      number: 0,
      priority: '',
      taskTotal: 0,
      taskDone: 0,
      frame: '',
      ownerStatus: 'none',
    })
    expect(minimal.pendingRequest).toBeUndefined()
    expect(minimal.track).toBeUndefined()
    expect(minimal.waitingOnIssueId).toBeUndefined()
    expect(minimal.archivedAt).toBeUndefined()

    for (const bad of [null, 'text', 42, ['x']]) {
      expect(normalizeIssue({ id: 'iss_3', pendingRequest: bad }).pendingRequest).toBeUndefined()
    }
    expect(normalizeIssue({ id: 'iss_4', pendingRequest: {} }).pendingRequest).toEqual({})

    // Legacy alias fields kept compatible; removed acceptance/constraints drop.
    const legacy = normalizeIssue({
      id: 'iss_5',
      status: 'open',
      acceptance: '旧验收',
      constraints: '旧约束',
      owner_name: '旧负责人',
      in_flight_task_ids: ['task_1'],
    })
    expect(legacy).toMatchObject({
      ownerName: '旧负责人',
      inFlightTaskIds: ['task_1'],
      inFlightTaskCount: 1,
    })
    if ('acceptance' in legacy || 'constraints' in legacy) {
      throw new Error('normalizeIssue must not keep legacy acceptance/constraints fields')
    }
  })

  it('createIssue POSTs only the chosen fields (omitEmpty), normalizes {issue}, and surfaces envelope errors', async () => {
    const requests: { url: string; method?: string; body: unknown }[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        if (url.endsWith('/api/v1/projects/proj-1/issues') && init?.method === 'POST') {
          const parsedBody = JSON.parse(String(init.body ?? '{}')) as Record<string, unknown>
          requests.push({
            url,
            method: init.method,
            body: parsedBody,
          })
          if (parsedBody.track === '不存在') {
            return jsonResponse(400, {
              ok: false,
              error: { code: 'BAD_ARG', message: 'track 不在 Playbook 中' },
            })
          }
          return jsonResponse(200, {
            ok: true,
            data: {
              issue: {
                id: 'iss_new',
                project_id: 'proj-1',
                number: 9,
                title: '新 issue',
                goal: '目标',
                priority: 'high',
                track: '前端',
                status: 'draft',
                task_total: 2,
                task_done: 0,
                pending_request: { message_id: 'm1', body: '待批' },
              },
            },
          })
        }
        return jsonResponse(400, {
          ok: false,
          error: { code: 'BAD_ARG', message: 'track 不在 Playbook 中' },
        })
      }),
    )

    const created = await createIssue('proj-1', {
      title: '  新 issue  ',
      goal: '  目标  ',
      track: ' 前端 ',
      priority: 'high',
      ownerAgentId: '',
      waitingOnIssueId: undefined,
    })
    expect(requests[0]).toEqual({
      url: '/api/v1/projects/proj-1/issues',
      method: 'POST',
      body: { title: '新 issue', goal: '目标', track: '前端', priority: 'high' },
    })
    expect(requests[0]!.body).not.toHaveProperty('importance')
    expect(requests[0]!.body).not.toHaveProperty('frame')
    expect(requests[0]!.body).not.toHaveProperty('ownerAgentId')
    expect(requests[0]!.body).not.toHaveProperty('waitingOnIssueId')
    expect(created).toMatchObject({
      id: 'iss_new',
      projectId: 'proj-1',
      number: 9,
      priority: 'high',
      track: '前端',
      taskTotal: 2,
      taskDone: 0,
      status: 'draft',
    })
    expect(created.pendingRequest).toMatchObject({ messageId: 'm1', body: '待批' })

    await expect(createIssue('proj-1', { title: '坏 track', track: '不存在' })).rejects.toMatchObject({
      name: 'ApiError',
      message: 'track 不在 Playbook 中',
    })
    await expect(createIssue('proj-1', { title: '坏 track', track: '不存在' })).rejects.toBeInstanceOf(
      ApiError,
    )
  })
})

describe('issue list rendering', () => {
  it('renders aligned columns, labels, leader avatar, tasks, priority, long-title tooltip and row navigation', async () => {
    const longTitle = '这是一个特别长的 issue 标题'.repeat(8)
    const projectOne = project({ id: 'proj-1', name: '项目一', playbook: TRACK_PLAYBOOK })
    const issues: Issue[] = [
      issue('iss-open', 'open', '普通进行中', {
        projectId: 'proj-1',
        number: 2,
        priority: 'low',
        track: '后端',
        updatedAt: '2026-12-26T01:00:00Z',
      }),
      issue('iss-pending', 'draft', '待批 issue', {
        projectId: 'proj-1',
        number: 1,
        priority: 'high',
        track: '前端',
        ownerAgentId: 'leader-a',
        taskTotal: 3,
        taskDone: 1,
        updatedAt: '2026-12-25T01:00:00Z',
        pendingRequest: {
          messageId: 'm1',
          roomId: 'r1',
          authorId: 'cos',
          authorName: 'CoS',
          kind: 'handback',
          body: '请批准',
          createdAt: '2026-12-25T00:30:00Z',
        },
      }),
      issue('iss-long', 'accepted', longTitle, {
        projectId: 'proj-1',
        number: 3,
        priority: 'medium',
        track: '前端',
        ownerAgentId: 'leader-b',
        taskTotal: 2,
        taskDone: 2,
        updatedAt: '2026-12-26T03:00:00Z',
      }),
      issue('iss-cancel', 'cancelled', '取消的', {
        projectId: 'proj-1',
        number: 4,
        priority: '',
        updatedAt: '2026-12-20T01:00:00Z',
      }),
    ]
    const hub = createProjectHub({
      projects: [projectOne],
      issues: { 'proj-1': issues },
      agents: [
        agent({ id: 'leader-a', name: 'Leader Alpha' }),
        agent({ id: 'leader-b', name: 'Leader Beta' }),
      ],
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues?status=all', hub)

    const headers = wrapper.get('[data-testid="issue-list-head"]').findAll('span').map((node) => node.text())
    expect(headers).toEqual(['#', '标题', '状态', '负责 Leader', '任务', '优先级', '最近动静'])

    // Pending first; remaining sorted by updatedAt desc.
    expect(rowIds(wrapper)).toEqual(['iss-pending', 'iss-long', 'iss-open', 'iss-cancel'])

    const pendingRow = rowById(wrapper, 'iss-pending')
    expect(pendingRow.get('[data-testid="issue-row-number"]').text()).toBe('#1')
    expect(pendingRow.get('[data-testid="issue-row-title"]').text()).toBe('待批 issue')
    expect(pendingRow.get('[data-testid="issue-row-status-label"]').text()).toBe('草稿')
    expect(pendingRow.get('[data-testid="issue-row-pending"]').text()).toBe('等 CoS 批')
    expect(pendingRow.get('[data-testid="issue-row-leader"]').text()).toContain('Leader Alpha')
    expect(pendingRow.get('[data-testid="issue-row-leader"] .ui-avatar').attributes('title')).toBe('Leader Alpha')
    expect(pendingRow.get('[data-testid="issue-row-tasks"]').text()).toBe('1/3')
    expect(pendingRow.get('[data-testid="issue-row-priority"]').text()).toBe('高')
    expect(pendingRow.get('[data-testid="issue-row-priority"]').classes()).toContain('issue-priority--high')
    expect(pendingRow.get('[data-testid="issue-row-updated"]').text()).toBe(
      formatDateTime('2026-12-25T01:00:00Z'),
    )

    const longRow = rowById(wrapper, 'iss-long')
    expect(longRow.get('[data-testid="issue-row-title"]').attributes('title')).toBe(longTitle)
    expect(longRow.get('[data-testid="issue-row-status-label"]').text()).toBe('已完成')
    expect(longRow.get('[data-testid="issue-row-priority"]').text()).toBe('中')
    expect(longRow.get('[data-testid="issue-row-leader"]').text()).toContain('Leader Beta')
    expect(longRow.get('[data-testid="issue-row-leader"] .ui-avatar').exists()).toBe(true)

    const openRow = rowById(wrapper, 'iss-open')
    expect(openRow.get('[data-testid="issue-row-status-label"]').text()).toBe('需求讨论 / 定稿中')
    expect(openRow.get('[data-testid="issue-row-tasks"]').text()).toBe('0/0')
    expect(openRow.get('[data-testid="issue-row-priority"]').text()).toBe('低')
    expect(openRow.get('[data-testid="issue-row-leader"]').text()).toContain('未指派')
    expect(openRow.find('[data-testid="issue-row-leader"] .ui-avatar').exists()).toBe(false)
    expect(openRow.find('[data-testid="issue-row-pending"]').exists()).toBe(false)

    const cancelRow = rowById(wrapper, 'iss-cancel')
    expect(cancelRow.get('[data-testid="issue-row-status-label"]').text()).toBe('已取消')
    expect(cancelRow.get('[data-testid="issue-row-priority"]').text()).toBe('—')
    expect(cancelRow.get('[data-testid="issue-row-number"]').text()).toBe('#4')

    // Row is a single button with no nested interactive children; clicking navigates to detail.
    const clickable = rowById(wrapper, 'iss-open')
    expect(clickable.element.tagName).toBe('BUTTON')
    expect(clickable.findAll('button, a').length).toBe(0)
    await clickable.trigger('click')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues/iss-open')
  })

  it('keeps archived rows hidden by default and marks them when status=archived or all', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '归档筛选', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-open', 'open', '进行中', { projectId: 'proj-1', number: 1, updatedAt: '2026-12-26T02:00:00Z' }),
          issue('iss-arch', 'open', '归档 issue', {
            projectId: 'proj-1',
            number: 2,
            archivedAt: '2026-12-25T02:00:00Z',
            updatedAt: '2026-12-25T01:00:00Z',
          }),
        ],
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    expect(rowIds(wrapper)).toEqual(['iss-open'])
    expect(wrapper.find('[data-testid="issue-row-archived"]').exists()).toBe(false)

    const archived = await mountProjectPage('/projects/proj-1/issues?status=archived', createProjectHub({
      projects: [project({ id: 'proj-1', name: '归档筛选', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-open', 'open', '进行中', { projectId: 'proj-1', number: 1, updatedAt: '2026-12-26T02:00:00Z' }),
          issue('iss-arch', 'open', '归档 issue', {
            projectId: 'proj-1',
            number: 2,
            archivedAt: '2026-12-25T02:00:00Z',
            updatedAt: '2026-12-25T01:00:00Z',
          }),
        ],
      },
    }))
    expect(rowIds(archived.wrapper)).toEqual(['iss-arch'])
    expect(archived.wrapper.get('[data-testid="issue-row-archived"]').text()).toBe('已归档')
  })
})

describe('issue list empty states and create dialog', () => {
  it('shows the no-issue prompt with 跟 CoS 说说你想做什么 and opens the create dialog', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '空项目', playbook: TRACK_PLAYBOOK })],
      issues: {},
      agents: [],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    const empty = wrapper.get('[data-testid="issues-empty"]')
    expect(empty.text()).toContain('跟 CoS 说说你想做什么')
    expect(empty.find('[data-testid="issue-create-empty"]').text()).toContain('新建 issue')
    expect(empty.find('[data-testid="issue-create-empty"]').text()).toContain('＋')
    expect(wrapper.find('[data-testid="issues-filter-empty"]').exists()).toBe(false)

    await wrapper.get('[data-testid="issue-create"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(true)
    await wrapper.get('[data-testid="issue-create-cancel"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(false)

    await wrapper.get('[data-testid="issue-create-empty"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(true)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(false)

    await wrapper.get('[data-testid="issue-create-empty"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(true)
    await wrapper.get('.create-backdrop').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(false)
  })

  it('shows a filtered-empty state with clear action when issues exist but no filter match', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '筛选空态', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-low', 'open', '低优先级', {
            projectId: 'proj-1',
            number: 1,
            priority: 'low',
            updatedAt: '2026-12-26T01:00:00Z',
          }),
        ],
      },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues?priority=high', hub)
    expect(wrapper.find('[data-testid="issues-empty"]').exists()).toBe(false)
    const empty = wrapper.get('[data-testid="issues-filter-empty"]')
    expect(empty.text()).toContain('没有匹配的 issue')
    expect(empty.text()).toContain('换个关键词')
    await empty.get('[data-testid="issues-filter-clear"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(router.currentRoute.value.query).toEqual({})
    expect(wrapper.find('[data-testid="issues-filter-empty"]').exists()).toBe(false)
    expect(rowIds(wrapper)).toEqual(['iss-low'])
  })

  it('validates title, submits the exact create payload, shows toast and navigates to the new issue', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss_1', 'open', '现有 issue', {
            projectId: 'proj-1',
            number: 1,
            track: '前端',
          }),
        ],
      },
      agents: [
        agent({ id: 'leader-a', name: 'Leader Alpha' }),
        agent({ id: 'leader-b', name: 'Leader Beta', status: 'archived' as never }),
        agent({ id: 'niuma-1', name: 'Niuma', role: 'niuma' }),
      ],
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues', hub)
    await wrapper.get('[data-testid="issue-create"]').trigger('click')
    await nextTick()

    const dialog = wrapper.get('[data-testid="issue-create-dialog"]')
    const titleInput = dialog.get('[data-testid="issue-title-input"]')
    const trackSelect = dialog.get('[data-testid="issue-track-select"]')
    const prioritySelect = dialog.get('[data-testid="issue-priority-select"]')
    const leaderSelect = dialog.get('[data-testid="issue-leader-select"]')
    const waitingSelect = dialog.get('[data-testid="issue-waiting-select"]')

    expect((titleInput.element as HTMLInputElement).value).toBe('')
    expect((dialog.get('[data-testid="issue-goal-input"]').element as HTMLTextAreaElement).value).toBe('')
    expect((trackSelect.element as HTMLSelectElement).value).toBe('')
    expect((prioritySelect.element as HTMLSelectElement).value).toBe('medium')
    expect((leaderSelect.element as HTMLSelectElement).value).toBe('')
    expect((waitingSelect.element as HTMLSelectElement).value).toBe('')
    expect(
      Array.from((trackSelect.element as HTMLSelectElement).options).map((option) => option.value),
    ).toEqual(['', '前端', '后端'])
    expect(
      Array.from((prioritySelect.element as HTMLSelectElement).options).map((option) => option.value),
    ).toEqual(['high', 'medium', 'low'])
    expect(
      Array.from((leaderSelect.element as HTMLSelectElement).options).map((option) => option.value),
    ).toEqual(['', 'leader-a'])
    expect(
      Array.from((waitingSelect.element as HTMLSelectElement).options).map((option) => option.text),
    ).toEqual(['无', '#1 现有 issue'])

    // Required validation: inline error, no POST.
    await dialog.get('[data-testid="issue-create-submit"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-testid="issue-create-error"]').text()).toBe('请填写 issue 标题')
    expect(hub.writes()).toEqual([])

    await titleInput.setValue('  新 issue  ')
    await dialog.get('[data-testid="issue-goal-input"]').setValue('背景和目标')
    await trackSelect.setValue('前端')
    await prioritySelect.setValue('high')
    await leaderSelect.setValue('leader-a')
    await waitingSelect.setValue('iss_1')
    await dialog.get('[data-testid="issue-create-submit"]').trigger('click')
    await flushPromises()
    await nextTick()
    await flushSse()

    const writes = hub.writes()
    expect(writes).toHaveLength(1)
    expect(writes[0]).toMatchObject({ method: 'POST', path: '/api/v1/projects/proj-1/issues' })
    expect(writes[0]!.body).toEqual({
      title: '新 issue',
      goal: '背景和目标',
      track: '前端',
      priority: 'high',
      ownerAgentId: 'leader-a',
      waitingOnIssueId: 'iss_1',
    })
    expect(writes[0]!.body).not.toHaveProperty('importance')
    expect(writes[0]!.body).not.toHaveProperty('frame')

    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(false)
    expect(useUiStore().toasts.some((toast) => toast.message.includes('新 issue'))).toBe(true)
    expect(useProjectsStore().details['proj-1']?.issues.some((item) => item.id === 'iss-new-1')).toBe(true)
    expect(hub.issues['proj-1']?.some((item) => item.id === 'iss-new-1')).toBe(true)
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues/iss-new-1')
  })

  it('omits empty optional fields when only the title is filled', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一', playbook: TRACK_PLAYBOOK })],
      issues: {},
      agents: [],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    await wrapper.get('[data-testid="issue-create"]').trigger('click')
    await nextTick()
    const dialog = wrapper.get('[data-testid="issue-create-dialog"]')
    await dialog.get('[data-testid="issue-title-input"]').setValue('仅标题')
    await dialog.get('[data-testid="issue-create-submit"]').trigger('click')
    await flushPromises()
    await nextTick()
    const writes = hub.writes()
    expect(writes).toHaveLength(1)
    expect(writes[0]!.body).toEqual({ title: '仅标题', priority: 'medium' })
  })

  it('shows the backend error in the dialog and preserves all inputs on failure', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss_1', 'open', '现有 issue', { projectId: 'proj-1', number: 1 }),
        ],
      },
      agents: [agent({ id: 'leader-a', name: 'Leader Alpha' })],
      failWrite: {
        method: 'POST',
        pathMatch: '/api/v1/projects/proj-1/issues',
        message: 'track 不在 Playbook 的 Track 列表里',
      },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues', hub)
    await wrapper.get('[data-testid="issue-create"]').trigger('click')
    await nextTick()
    const dialog = wrapper.get('[data-testid="issue-create-dialog"]')
    await dialog.get('[data-testid="issue-title-input"]').setValue('失败的 issue')
    await dialog.get('[data-testid="issue-goal-input"]').setValue('保留这段背景')
    await dialog.get('[data-testid="issue-track-select"]').setValue('前端')
    await dialog.get('[data-testid="issue-leader-select"]').setValue('leader-a')
    await dialog.get('[data-testid="issue-create-submit"]').trigger('click')
    await flushPromises()
    await nextTick()

    expect(hub.writes()).toHaveLength(1)
    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="issue-create-error"]').text()).toBe(
      'track 不在 Playbook 的 Track 列表里',
    )
    expect((wrapper.get('[data-testid="issue-title-input"]').element as HTMLInputElement).value).toBe(
      '失败的 issue',
    )
    expect((wrapper.get('[data-testid="issue-goal-input"]').element as HTMLTextAreaElement).value).toBe(
      '保留这段背景',
    )
    expect((wrapper.get('[data-testid="issue-track-select"]').element as HTMLSelectElement).value).toBe('前端')
    expect((wrapper.get('[data-testid="issue-leader-select"]').element as HTMLSelectElement).value).toBe(
      'leader-a',
    )
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues')

    // Editing clears the old error and lets the boss retry.
    await wrapper.get('[data-testid="issue-title-input"]').setValue('修改后的 issue')
    await nextTick()
    expect(wrapper.find('[data-testid="issue-create-error"]').exists()).toBe(false)
  })

  it('disables the submit control while creating and ignores duplicate submits', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一', playbook: TRACK_PLAYBOOK })],
      issues: {},
      agents: [],
    })
    const baseFetch = hub.fetchMock.getMockImplementation() as (
      input: RequestInfo | URL,
      init?: RequestInit,
    ) => Promise<Response>
    let release!: () => void
    const gate = new Promise<void>((resolve) => {
      release = resolve
    })
    let postAttempts = 0
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if ((init?.method ?? 'GET') === 'POST' && String(input).includes('/projects/proj-1/issues')) {
        postAttempts += 1
        await gate
      }
      return baseFetch(input, init)
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    await wrapper.get('[data-testid="issue-create"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="issue-title-input"]').setValue('防重复 issue')
    const form = wrapper.get('[data-testid="issue-create-dialog"]')
    await form.trigger('submit')
    await nextTick()
    const submit = wrapper.get('[data-testid="issue-create-submit"]')
    expect(submit.attributes('disabled')).toBeDefined()
    await form.trigger('submit')
    await nextTick()
    expect(postAttempts).toBe(1)
    release()
    await flushPromises()
    await flushSse()
    expect(postAttempts).toBe(1)
    expect(hub.writes()).toHaveLength(1)
    expect(wrapper.find('[data-testid="issue-create-dialog"]').exists()).toBe(false)
  })
})

describe('issue list SSE realtime', () => {
  it('refreshes task counts/rows from task.updated and issue.updated while preserving URL filters', async () => {
    const projectOne = project({ id: 'proj-1', name: '实时项目', playbook: TRACK_PLAYBOOK })
    const hub = createProjectHub({
      projects: [projectOne],
      issues: {
        'proj-1': [
          issue('iss-a', 'open', 'Alpha', {
            projectId: 'proj-1',
            number: 1,
            priority: 'high',
            track: '前端',
            ownerAgentId: 'leader-a',
            taskTotal: 3,
            taskDone: 1,
            updatedAt: '2026-12-26T02:00:00Z',
          }),
          issue('iss-b', 'draft', 'Beta', {
            projectId: 'proj-1',
            number: 2,
            priority: 'high',
            track: '前端',
            taskTotal: 1,
            taskDone: 0,
            updatedAt: '2026-12-26T01:00:00Z',
          }),
          issue('iss-c', 'open', 'Gamma', {
            projectId: 'proj-1',
            number: 3,
            priority: 'low',
            track: '后端',
            taskTotal: 1,
            taskDone: 0,
            updatedAt: '2026-12-26T04:00:00Z',
          }),
          issue('iss-d', 'accepted', 'Done', {
            projectId: 'proj-1',
            number: 4,
            priority: 'high',
            track: '前端',
            updatedAt: '2026-12-26T03:00:00Z',
          }),
        ],
      },
      agents: [agent({ id: 'leader-a', name: 'Leader Alpha' })],
    })
    const { wrapper, router, onNavigate } = await mountProjectPage('/projects/proj-1/issues?priority=high', hub)
    expect(rowIds(wrapper)).toEqual(['iss-a', 'iss-b'])
    expect(rowById(wrapper, 'iss-a').get('[data-testid="issue-row-tasks"]').text()).toBe('1/3')
    const events = useEventsStore()
    events.start()
    await flushSse()

    // task.updated reloads taskDone/taskTotal via loadProject(force) without losing filters.
    hub.issues['proj-1']!.find((item) => item.id === 'iss-a')!.taskDone = 2
    hub.pushSse('task.updated', {
      projectId: 'proj-1',
      issueId: 'iss-a',
      taskId: 'task-1',
      action: 'update',
    })
    await flushSse()
    expect(router.currentRoute.value.query).toEqual({ priority: 'high' })
    expect(rowById(wrapper, 'iss-a').get('[data-testid="issue-row-tasks"]').text()).toBe('2/3')
    expect(rowIds(wrapper)).toEqual(['iss-a', 'iss-b'])

    // issue.updated brings pendingRequest first and updates the row content.
    const beta = hub.issues['proj-1']!.find((item) => item.id === 'iss-b')!
    beta.title = 'Beta 待批'
    beta.pendingRequest = {
      messageId: 'm1',
      roomId: 'r1',
      authorId: 'cos',
      authorName: 'CoS',
      kind: 'handback',
      body: '请批准',
      createdAt: '2026-12-26T05:00:00Z',
    }
    hub.pushSse('issue.updated', { projectId: 'proj-1', issueId: 'iss-b', action: 'update' })
    await flushSse()
    expect(router.currentRoute.value.query).toEqual({ priority: 'high' })
    expect(rowIds(wrapper)).toEqual(['iss-b', 'iss-a'])
    expect(rowById(wrapper, 'iss-b').get('[data-testid="issue-row-title"]').text()).toBe('Beta 待批')
    expect(rowById(wrapper, 'iss-b').get('[data-testid="issue-row-pending"]').text()).toBe('等 CoS 批')

    // playbook.updated reparses the Track filter options.
    hub.pushSse('playbook.updated', {
      projectId: 'proj-1',
      content: '## Track\n- 新轨道：负责新方向\n',
      updatedAt: '2026-12-26T06:00:00Z',
    })
    await flushSse()
    expect(
      Array.from(
        (wrapper.get('[data-testid="issue-filter-track"]').element as HTMLSelectElement).options,
      ).map((option) => option.value),
    ).toEqual(['', '新轨道', '__none__'])

    // The project list reflects the SSE counts too.
    await onNavigate('/projects')
    await flushPromises()
    expect(wrapper.get('[data-testid="project-row"][data-project-id="proj-1"] [data-testid="project-row-counts"]').text()).toBe(
      '4 个 issue · 2 进行中 · 1 未处理 · 1 位 Leader · 1 等批准',
    )
  })

  it('reloads a loaded issue detail on issue.updated/task.updated', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '详情刷新', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-a', 'open', 'Alpha', {
            projectId: 'proj-1',
            number: 1,
            priority: 'high',
            taskTotal: 2,
            taskDone: 0,
            updatedAt: '2026-12-26T02:00:00Z',
          }),
        ],
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    await wrapper.get('[data-testid="issue-row"]').trigger('click')
    await flushPromises()
    const events = useEventsStore()
    events.start()
    await flushSse()
    expect(useProjectsStore().issueDetails['iss-a']).toBeTruthy()
    hub.calls.length = 0

    hub.issues['proj-1']![0]!.taskDone = 1
    hub.pushSse('task.updated', {
      projectId: 'proj-1',
      issueId: 'iss-a',
      taskId: 'task-1',
      action: 'update',
    })
    await flushSse()
    expect(
      hub.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/projects/proj-1'),
    ).toBe(true)
    expect(hub.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/issues/iss-a')).toBe(
      true,
    )
  })

  it('reloads cached issue detail when returning after updates happened on another route', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '详情重进', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-a', 'open', 'Alpha', {
            projectId: 'proj-1',
            number: 1,
            priority: 'high',
            updatedAt: '2026-12-26T02:00:00Z',
          }),
        ],
      },
    })
    const first = await mountProjectPage('/projects/proj-1/issues/iss-a', hub)
    await flushPromises()
    expect(first.wrapper.get('[data-testid="issue-status"]').text()).toBe('需求讨论 / 定稿中')
    first.wrapper.unmount()

    // The cascade finishes while the Boss is on another route; only the
    // global SSE activity marker reaches the store.
    hub.issues['proj-1']![0]!.status = 'accepted'
    useProjectsStore().applyIssueActivity(
      { projectId: 'proj-1', issueId: 'iss-a', action: 'accept' },
      'issue',
    )

    const second = await mountProjectPage('/projects/proj-1/issues/iss-a', hub)
    await flushSse()
    expect(second.wrapper.get('[data-testid="issue-status"]').text()).toBe('已完成')
  })

  it('coalesces rapid issue/task events so forced project reloads never overlap', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '并发刷新', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-a', 'open', 'Alpha', { projectId: 'proj-1', number: 1, priority: 'high' }),
        ],
      },
    })
    await mountProjectPage('/projects/proj-1/issues', hub)
    const projectsStore = useProjectsStore()
    const original = projectsStore.loadProject.bind(projectsStore)
    let release!: () => void
    const gate = new Promise<void>((resolve) => {
      release = resolve
    })
    let calls = 0
    let active = 0
    let maxActive = 0
    vi.spyOn(projectsStore, 'loadProject').mockImplementation(async (projectIdValue, force) => {
      calls += 1
      active += 1
      maxActive = Math.max(maxActive, active)
      if (calls === 1) await gate
      try {
        return await original(projectIdValue, force)
      } finally {
        active -= 1
      }
    })

    projectsStore.applyIssueActivity({ projectId: 'proj-1', issueId: 'iss-a', action: 'u1' }, 'issue')
    projectsStore.applyIssueActivity({ projectId: 'proj-1', issueId: 'iss-a', action: 'u2' }, 'task')
    projectsStore.applyIssueActivity({ projectId: 'proj-1', issueId: 'iss-a', action: 'u3' }, 'issue')
    await Promise.resolve()
    await nextTick()
    expect(calls).toBe(1)
    expect(active).toBe(1)
    expect(maxActive).toBe(1)

    release()
    await flushSse()
    expect(maxActive).toBe(1)
    expect(calls).toBeLessThanOrEqual(2)
    expect(calls).toBeGreaterThanOrEqual(1)
  })
})

describe('issue list layout feedback 114-115', () => {
  const issueListSource = () =>
    fs.readFileSync(path.join(process.cwd(), 'src/components/project/IssueList.vue'), 'utf8')
  const desktopProjectSource = () =>
    fs.readFileSync(path.join(process.cwd(), 'src/components/project/DesktopProjectPage.vue'), 'utf8')
  const listSurfaceSource = () =>
    fs.readFileSync(path.join(process.cwd(), 'src/components/ui/ListSurface.vue'), 'utf8')
  const appCssSource = () =>
    fs.readFileSync(path.join(process.cwd(), 'src/styles/app.css'), 'utf8')
  const gridColumns = (source: string): string[] => {
    const match = source.match(/grid-template-columns:\s*([^;]+);/)
    if (!match) throw new Error('grid-template-columns missing')
    return match[1]!.replace(/,\s+/g, ',').split(/\s+/)
  }

  it('114 gives project-issue-list a stable min-height even with few issues', async () => {
    const source = desktopProjectSource()
    const block = source.match(/\.project-issue-list-section\s*\{([^}]*)\}/)
    expect(block, '.project-issue-list-section rule').toBeTruthy()
    const minHeight = Number(block![1]!.match(/min-height:\s*(\d+)px/)?.[1] ?? 0)
    expect(minHeight).toBeGreaterThanOrEqual(240)

    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '列表高度', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-a', 'open', '只有一条', { projectId: 'proj-1', number: 1 }),
        ],
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    const section = wrapper.get('[data-testid="project-issue-list"]')
    expect(section.classes()).toContain('project-issue-list-section')
    expect(section.find('[data-testid="issue-row"]').exists()).toBe(true)

    const emptyHub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '空列表高度', playbook: TRACK_PLAYBOOK })],
      issues: { 'proj-1': [] },
    })
    const empty = await mountProjectPage('/projects/proj-1/issues', emptyHub)
    expect(empty.wrapper.get('[data-testid="project-issue-list"]').exists()).toBe(true)
    expect(empty.wrapper.get('[data-testid="issues-empty"]').exists()).toBe(true)
  })

  it('115 keeps columns left-to-right in header order and gives spare width only to the title', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '列宽顺序', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-a', 'open', '同步不重复', {
            projectId: 'proj-1',
            number: 2,
            ownerAgentId: 'leader-a',
            priority: 'medium',
            taskTotal: 0,
            taskDone: 0,
            updatedAt: '2026-12-26T03:00:00Z',
          }),
        ],
      },
      agents: [agent({ id: 'leader-a', name: '小周' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)

    const headers = wrapper.get('[data-testid="issue-list-head"]').findAll('span').map((node) => node.text())
    expect(headers).toEqual(['#', '标题', '状态', '负责 Leader', '任务', '优先级', '最近动静'])
    const cells = rowById(wrapper, 'iss-a')
      .element.children
    expect(Array.from(cells).map((node) => node.getAttribute('data-testid'))).toEqual([
      'issue-row-number',
      'issue-row-title',
      'issue-row-status',
      'issue-row-leader',
      'issue-row-tasks',
      'issue-row-priority',
      'issue-row-updated',
    ])

    const columns = gridColumns(issueListSource())
    expect(columns).toHaveLength(7)
    // Title is the only flexible column; every deterministic column is fixed.
    expect(columns[1]).toBe('minmax(0,1fr)')
    expect(columns.filter((column) => column.includes('fr'))).toEqual(['minmax(0,1fr)'])
    expect(columns).toEqual(['40px', 'minmax(0,1fr)', '128px', '112px', '48px', '44px', '132px'])

    const source = issueListSource()
    expect(source).toMatch(/\.issue-list-head,\s*\.issue-row\s*\{[^}]*grid-template-columns:/s)
    expect(source).toMatch(/\.issue-list-head,\s*\.issue-row\s*\{[^}]*min-width:\s*760px/s)
    // The shared ListSurface owns the horizontal scroll model.
    expect(listSurfaceSource()).toMatch(/\.ui-list-surface--scroll\s*\{[^}]*overflow:\s*auto/s)
    expect(source).toMatch(/\.issue-row-title\s*\{[^}]*min-width:\s*0/s)
  })

  it('147 gives issue-list its own bounded scroll container with a sticky header', async () => {
    const source = issueListSource()
    // Surface + sticky-head primitives are now shared (ListSurface + .ui-list-head).
    const surface = listSurfaceSource()
    const surfaceRule = surface.match(/\.ui-list-surface\s*\{([^}]*)\}/)
    expect(surfaceRule, '.ui-list-surface rule').toBeTruthy()
    expect(surfaceRule![1]!).toMatch(/border:\s*1px solid var\(--hair\)/)
    expect(surfaceRule![1]!).toMatch(/border-radius:/)
    expect(surfaceRule![1]!).toMatch(/background:/)
    const scrollRule = surface.match(/\.ui-list-surface--scroll\s*\{([^}]*)\}/)
    expect(scrollRule, '.ui-list-surface--scroll rule').toBeTruthy()
    expect(scrollRule![1]!).toMatch(/max-height:\s*(min\([^)]*\)|\d+px)/)
    expect(scrollRule![1]!).toMatch(/overflow:\s*auto/)
    expect(source).toMatch(/<ListSurface[^>]*test-id="issue-list"/s)
    expect(source).toMatch(/class="ui-list-head issue-list-head"/)
    const headRule = appCssSource().match(/\.ui-list-head\s*\{([^}]*)\}/)
    expect(headRule, '.ui-list-head rule').toBeTruthy()
    expect(headRule![1]).toMatch(/position:\s*sticky/)
    expect(headRule![1]).toMatch(/top:\s*0/)
    expect(headRule![1]).toMatch(/background:/)

    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '列表容器', playbook: TRACK_PLAYBOOK })],
      issues: {
        'proj-1': [
          issue('iss-a', 'open', '容器内 issue', { projectId: 'proj-1', number: 1 }),
        ],
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues', hub)
    const list = wrapper.get('[data-testid="issue-list"]')
    expect(list.classes()).toContain('issue-list')
    expect(list.find('[data-testid="issue-list-head"]').exists()).toBe(true)
    // Filter bar stays outside the scrolling list container.
    expect(wrapper.get('[data-testid="project-filter-row"]').element.contains(list.element)).toBe(false)
  })
})

describe('Playbook Track link into the issue list', () => {
  it('opens the issue list with ?track applied and rows filtered', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: 'Playbook 项目' })],
      playbooks: { 'proj-1': { content: TRACK_PLAYBOOK, updatedAt: '2026-12-26T00:00:00Z' } },
      issues: {
        'proj-1': [
          issue('iss-front', 'open', '前端 issue', {
            projectId: 'proj-1',
            number: 1,
            track: '前端',
            updatedAt: '2026-12-26T02:00:00Z',
          }),
          issue('iss-back', 'open', '后端 issue', {
            projectId: 'proj-1',
            number: 2,
            track: '后端',
            updatedAt: '2026-12-26T03:00:00Z',
          }),
        ],
      },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/playbook', hub)
    const links = wrapper.findAll('[data-testid="playbook-track-link"]')
    expect(links).toHaveLength(2)
    expect(links[0]!.attributes('href')).toBe(`/projects/proj-1/issues?track=${encodeURIComponent('前端')}`)
    await links[0]!.trigger('click')
    await flushPromises()
    await nextTick()
    await flushSse()

    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues')
    expect(router.currentRoute.value.query).toEqual({ track: '前端' })
    expect((wrapper.get('[data-testid="issue-filter-track"]').element as HTMLSelectElement).value).toBe('前端')
    expect(rowIds(wrapper)).toEqual(['iss-front'])
  })
})

describe('IssueList row accessible name', () => {
  it('lets visible row text (status, leader, progress, priority) name the row instead of aria-label', async () => {
    const pending = issue('iss-a11y', 'open', '可访问名称 issue', {
      projectId: 'proj-1',
      number: 7,
      priority: 'high',
      ownerAgentId: 'leader-a',
      taskDone: 2,
      taskTotal: 5,
      updatedAt: '2026-12-26T03:00:00Z',
      pendingRequest: {
        messageId: 'm1',
        roomId: 'r1',
        authorId: 'cos',
        authorName: 'CoS',
        kind: 'handback',
        body: '请批准',
        createdAt: '2026-12-26T02:30:00Z',
      },
    })
    const archived = issue('iss-archived', 'open', '归档 issue', {
      projectId: 'proj-1',
      number: 9,
      priority: 'low',
      archivedAt: '2026-12-25T00:00:00Z',
    })
    const wrapper = mount(IssueList, {
      props: {
        issues: [pending, archived],
        agents: [agent({ id: 'leader-a', name: 'Leader Alpha' })],
      },
    })
    const rows = wrapper.findAll('[data-testid="issue-row"]')
    expect(rows).toHaveLength(2)
    for (const row of rows) {
      expect(row.element.tagName).toBe('BUTTON')
      expect(row.attributes('aria-label')).toBeUndefined()
      expect(row.attributes('aria-labelledby')).toBeUndefined()
      expect(row.attributes('tabindex')).toBeUndefined()
      expect(row.findAll('button, a').length).toBe(0)
    }
    const pendingRow = rows.find((row) => row.attributes('data-issue-id') === 'iss-a11y')!
    expect(pendingRow.text()).toContain('#7')
    expect(pendingRow.text()).toContain('可访问名称 issue')
    expect(pendingRow.text()).toContain('需求讨论 / 定稿中')
    expect(pendingRow.text()).toContain('等 CoS 批')
    expect(pendingRow.text()).toContain('Leader Alpha')
    expect(pendingRow.text()).toContain('2/5')
    expect(pendingRow.text()).toContain('高')
    const archivedRow = rows.find((row) => row.attributes('data-issue-id') === 'iss-archived')!
    expect(archivedRow.text()).toContain('归档 issue')
    expect(archivedRow.text()).toContain('已归档')
    expect(archivedRow.text()).toContain('未指派')

    await pendingRow.trigger('click')
    expect(wrapper.emitted('open')).toBeTruthy()
    expect(wrapper.emitted('open')![0]).toEqual([pending])
  })
})

// T125-3a (issue #125 A-03 + A-16): phones get a multi-line issue row that
// keeps owner / tasks / priority / updated on screen, plus a one-line filter
// rail and a page-flowing list (no capped inner scroll).
describe('issue list phone layout (T125-3a A-03/A-16)', () => {
  const read = (rel: string) => fs.readFileSync(path.join(process.cwd(), rel), 'utf8')

  it('keeps every column in each row DOM (number, title, status, owner, tasks, priority, updated)', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      issues: {
        'proj-1': [
          issue('iss-a', 'discussing', 'A', { projectId: 'proj-1', number: 1, ownerAgentId: 'leader-a', priority: 'high' }),
        ],
      },
      agents: [agent({ id: 'leader-a', name: '小周' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues?status=all', hub)
    await flushPromises()
    await nextTick()
    const row = wrapper.get('[data-testid="issue-row"][data-issue-id="iss-a"]')
    for (const id of [
      'issue-row-number',
      'issue-row-title',
      'issue-row-status',
      'issue-row-leader',
      'issue-row-tasks',
      'issue-row-priority',
      'issue-row-updated',
    ]) {
      expect(row.find(`[data-testid="${id}"]`).exists(), id).toBe(true)
    }
    // The row is still the single clickable button.
    expect(row.element.tagName).toBe('BUTTON')
  })

  it('defines a <=720 row layout that drops the fixed 760px width and hides the column head', () => {
    const list = read('src/components/project/IssueList.vue')
    const css = list.slice(list.indexOf('<style scoped>'), list.lastIndexOf('</style>'))
    const phone = css.match(/@media \(max-width: 720px\) \{([\s\S]*)\}\s*$/)
    expect(phone, 'phone media block').toBeTruthy()
    const block = phone![1]!
    // Head is hidden on phones; rows use grid areas and may shrink below 760px.
    expect(block).toMatch(/\.issue-list-head\s*\{\s*display:\s*none;\s*\}/)
    expect(block).toMatch(/grid-template-areas:/)
    expect(block).toMatch(/min-width:\s*0;/)
    // All 7 cells are placed in the phone grid.
    for (const area of ['num title title', 'status status leader', 'priority tasks updated']) {
      expect(block.replace(/\s+/g, ' ')).toContain(area)
    }
    // Desktop keeps the 7-column, 760px-min table.
    expect(css).toMatch(/min-width:\s*760px/)
    expect(css).toMatch(/grid-template-columns:\s*40px/)
  })

  it('lets the list flow with the page and keeps the filter rail on one scrollable line at <=720', () => {
    const surface = read('src/components/ui/ListSurface.vue')
    const surfaceCss = surface.slice(surface.indexOf('<style scoped>'), surface.lastIndexOf('</style>'))
    expect(surfaceCss).toMatch(/\.ui-list-surface--scroll\s*\{\s*max-height:\s*min\(46vh, 460px\);\s*overflow:\s*auto;/)
    expect(surfaceCss).toMatch(
      /@media \(max-width: 720px\) \{\s*\.ui-list-surface--scroll \{\s*max-height:\s*none;\s*overflow:\s*hidden;/,
    )

    const filter = read('src/components/ui/ListFilterBar.vue')
    const filterCss = filter.slice(filter.indexOf('<style scoped>'), filter.lastIndexOf('</style>'))
    const phoneBlock = filterCss.match(/@media \(max-width: 720px\) \{([\s\S]*)\}\s*$/)
    expect(phoneBlock, 'filter phone media block').toBeTruthy()
    expect(phoneBlock![1]!).toMatch(/\.ui-list-filter \{[^}]*flex-wrap:\s*nowrap;[^}]*overflow-x:\s*auto;/s)
    // issue #136: filter selects/clear share the phone control height (44px).
    expect(phoneBlock![1]!).toMatch(/\.ui-list-filter__select \{[^}]*height:\s*var\(--control-height\);/s)
    // The old 2x2 grid on <=640 is gone.
    expect(filterCss).not.toMatch(/@media \(max-width: 640px\)/)
  })
})
