import fs from 'node:fs'
import path from 'node:path'
import { nextTick } from 'vue'
import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { getIssue, normalizeTask, updateIssue } from '../../src/api/projects'
import type { Agent, Issue, IssueChange, Task } from '../../src/api/types'
import {
  emptyIssueFrameCopy,
  issuePendingRequestBanner,
  issueTaskStatusLabel,
  issueTaskStatusTone,
  issueTrackSelectOptions,
  pendingRequestTarget,
  taskAnchorFromHash,
  taskAnchorId,
  taskDependencyDisplays,
} from '../../src/lib/issueDetail'
import { useEventsStore } from '../../src/stores/events'
import { useUiStore } from '../../src/stores/ui'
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

const leader = agent({ id: 'leader-1', name: '前端 Leader', runtime: 'claude' })
const niumaA = agent({ id: 'niuma-1', name: '牛马甲', role: 'niuma', runtime: 'claude' })
const niumaB = agent({ id: 'niuma-2', name: '牛马乙', role: 'niuma', runtime: 'claude' })

function detailIssue(overrides: Partial<Issue> = {}): Issue {
  return issue('iss-1', 'open', '实现 issue 详情页', {
    projectId: 'proj-1',
    number: 3,
    goal: '旧目标\n第二行',
    frame: '',
    priority: 'medium',
    track: '前端',
    ownerAgentId: 'leader-1',
    ownerStatus: 'active',
    ownerName: '前端 Leader',
    ...overrides,
  })
}

function tasksFixture(): Task[] {
  return [
    {
      id: 'task-1',
      issueId: 'iss-1',
      number: 1,
      title: '调研需求',
      description: '旧版描述作为 Brief',
      brief: '',
      completionCriteria: '完成 3 场访谈',
      status: 'done',
      ownerAgentId: 'niuma-1',
      branch: 'feat/task-1',
      mrUrl: 'https://git.example.com/mr/1',
      dependsOnIds: [],
      updatedAt: '2026-12-26T01:00:00Z',
    },
    {
      id: 'task-2',
      issueId: 'iss-1',
      number: 2,
      title: '实现页面',
      description: 'ignored when brief exists',
      brief: '## 实现 Brief\n\n- 支持原地编辑',
      completionCriteria: '',
      status: 'in_progress',
      ownerAgentId: 'niuma-2',
      dependsOnIds: ['task-1'],
      updatedAt: '2026-12-26T02:00:00Z',
    },
    {
      id: 'task-3',
      issueId: 'iss-1',
      number: 3,
      title: '收尾',
      description: '',
      brief: '',
      completionCriteria: '',
      status: 'backlog',
      dependsOnIds: [],
    },
  ]
}

function makeHub(overrides: {
  issues?: Issue[]
  tasks?: Record<string, Task[]>
  agents?: Agent[]
  changes?: IssueChange[]
  failWrite?: { method?: string; pathMatch?: string; message: string }
} = {}) {
  return createProjectHub({
    projects: [project()],
    issues: { 'proj-1': overrides.issues ?? [detailIssue()] },
    tasks: overrides.tasks ?? {},
    agents: overrides.agents ?? [leader, niumaA, niumaB],
    changes: { 'iss-1': overrides.changes ?? [] },
    playbooks: { 'proj-1': { content: TRACK_PLAYBOOK } },
    ...(overrides.failWrite ? { failWrite: overrides.failWrite } : {}),
  })
}

function change(overrides: Partial<IssueChange> & Pick<IssueChange, 'id'>): IssueChange {
  return {
    actorId: 'leader-1',
    actorName: '前端 Leader',
    actorRole: 'leader',
    isBoss: false,
    action: 'issue.update',
    summary: '前端 Leader 更新了 issue',
    createdAt: '2026-12-26T01:00:00Z',
    ...overrides,
  }
}

function issuePatches(hub: ReturnType<typeof createProjectHub>) {
  return hub.writes().filter((call) => call.method === 'PATCH' && call.path === '/api/v1/issues/iss-1')
}

async function chooseSelect(wrapper: VueWrapper, testId: string, value: string): Promise<void> {
  await wrapper.get(`[data-testid="${testId}"]`).trigger('click')
  await flushPromises()
  await wrapper.get(`[role="option"][data-value="${value}"]`).trigger('click')
  await flushPromises()
}

/* ------------------------------ API / helpers ---------------------------- */

describe('issue detail API and view helpers', () => {
  it('normalizes task T3 fields with safe defaults and legacy support', () => {
    const full = normalizeTask({
      id: 'task-9',
      issue_id: 'iss-1',
      number: '9',
      title: '全字段任务',
      description: '旧描述',
      brief: '## Brief',
      completion_criteria: '测试通过',
      status: 'IN_PROGRESS',
      owner_agent_id: 'niuma-1',
      depends_on_ids: ['task-1', '', 'task-2'],
    })
    expect(full).toMatchObject({
      id: 'task-9',
      issueId: 'iss-1',
      number: 9,
      title: '全字段任务',
      description: '旧描述',
      brief: '## Brief',
      completionCriteria: '测试通过',
      status: 'in_progress',
      ownerAgentId: 'niuma-1',
      dependsOnIds: ['task-1', 'task-2'],
    })

    const minimal = normalizeTask({ id: 'task-min', title: '最小任务' })
    expect(minimal).toMatchObject({
      number: 0,
      description: '',
      brief: '',
      completionCriteria: '',
      dependsOnIds: [],
      status: 'backlog',
    })
  })

  it('reads project, playbook and tracks from GET /issues/{id}', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, {
        ok: true,
        data: {
          issue: {
            id: 'iss-1',
            project_id: 'proj-1',
            number: 2,
            title: '详情',
            goal: 'G',
            frame: 'F',
            status: 'open',
          },
          tasks: [
            {
              id: 'task-1',
              issue_id: 'iss-1',
              number: 1,
              title: '任务一',
              brief: 'Brief',
              completion_criteria: 'DoD',
              depends_on_ids: [],
              status: 'done',
            },
          ],
          project: { id: 'proj-1', name: '项目一', status: 'active' },
          playbook: '## Track\n- 前端：负责页面\n',
          tracks: ['前端'],
        },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const detail = await getIssue('iss-1')
    expect(detail.issue.number).toBe(2)
    expect(detail.project?.name).toBe('项目一')
    expect(detail.playbook).toContain('前端')
    expect(detail.tracks).toEqual(['前端'])
    expect(detail.tasks[0]).toMatchObject({
      id: 'task-1',
      number: 1,
      brief: 'Brief',
      completionCriteria: 'DoD',
      dependsOnIds: [],
    })
  })

  it('updateIssue PATCHes only provided fields, keeps empty strings/false, and uses envelope messages', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, {
        ok: true,
        data: { issue: { id: 'iss-1', projectId: 'proj-1', title: '新标题', priority: 'high', status: 'open' } },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const updated = await updateIssue('iss-1', {
      title: '新标题',
      track: '',
      priority: 'high',
      archived: false,
    })
    expect(updated.title).toBe('新标题')
    expect(updated.priority).toBe('high')
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('/api/v1/issues/iss-1')
    expect(init.method).toBe('PATCH')
    expect(JSON.parse(String(init.body))).toEqual({
      title: '新标题',
      track: '',
      priority: 'high',
      archived: false,
    })

    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'track 不在 Playbook 中' } }),
      ),
    )
    await expect(updateIssue('iss-1', { track: '不存在' })).rejects.toThrow('track 不在 Playbook 中')
  })

  it('builds pending-approval copy/targets, track options, empty Frame copy and task helpers', () => {
    const finalRollup = issuePendingRequestBanner({
      messageId: 'msg-1',
      roomId: 'room-1',
      authorName: '后端 Leader',
      kind: 'final_rollup',
    })
    expect(finalRollup?.copy).toBe('「后端 Leader请你批 Final Rollup」')
    expect(finalRollup?.path).toBe('/rooms/room-1#msg-msg-1')

    const proposal = issuePendingRequestBanner({
      messageId: 'msg-2',
      roomId: 'room-2',
      authorName: 'CoS',
      kind: 'proposal',
      url: '/rooms/room-2?from=issue#msg-msg-2',
    })
    expect(proposal?.copy).toBe('「CoS请你批 Proposal」')
    expect(proposal?.path).toBe('/rooms/room-2?from=issue#msg-msg-2')
    expect(issuePendingRequestBanner(undefined)).toBeNull()

    expect(issuePendingRequestBanner({ authorName: 'X', kind: 'handback' })?.copy).toBe('「X请你批 Handback」')
    expect(issuePendingRequestBanner({ authorName: 'X', kind: 'request' })?.copy).toBe(
      '「X请你批 Request」',
    )
    // external URLs fall back to the canonical room message anchor.
    expect(
      pendingRequestTarget({ url: 'https://example.com/x', roomId: 'room-3', messageId: 'm3' }),
    ).toBe('/rooms/room-3#msg-m3')
    // in-site url without an anchor still gains #msg-.
    expect(pendingRequestTarget({ url: '/rooms/room-4', messageId: 'm4' })).toBe('/rooms/room-4#msg-m4')

    expect(issueTrackSelectOptions(['前端', '后端', '前端'], '未知')).toEqual([
      { value: '', label: '未设置' },
      { value: '前端', label: '前端' },
      { value: '后端', label: '后端' },
      { value: '未知', label: '未知' },
    ])

    expect(emptyIssueFrameCopy({ ownerAgentId: 'leader-1', ownerName: '' }, [leader])).toBe('—')
    expect(emptyIssueFrameCopy({ ownerAgentId: '', ownerName: '' }, [leader])).toBe('—')
    expect(emptyIssueFrameCopy({ ownerAgentId: 'gone', ownerName: '旧 Leader' }, [leader])).toBe('—')

    expect(issueTaskStatusLabel('backlog')).toBe('待处理')
    expect(issueTaskStatusLabel('in_progress')).toBe('进行中')
    expect(issueTaskStatusLabel('blocked')).toBe('阻塞')
    expect(issueTaskStatusLabel('done')).toBe('完成')
    expect(issueTaskStatusLabel('cancelled')).toBe('取消')
    expect(issueTaskStatusTone('done')).toBe('done')
    expect(issueTaskStatusTone('in_progress')).toBe('active')
    expect(taskAnchorId({ number: 2 })).toBe('task-2')
    expect(taskAnchorId({ number: 0 })).toBe('')
    expect(taskAnchorFromHash('#task-2')).toBe('task-2')
    expect(taskAnchorFromHash('#other')).toBe('')

    const taskList = tasksFixture()
    expect(taskDependencyDisplays(taskList[1]!, taskList)[0]).toMatchObject({
      id: 'task-1',
      label: '#1 · task-1',
    })
    expect(taskDependencyDisplays({ dependsOn: '[]' }, taskList)).toEqual([])
    expect(taskDependencyDisplays({ dependsOn: 'task-9' }, taskList)[0]?.id).toBe('task-9')
  })
})

/* ------------------------------- issue page ------------------------------ */

describe('issue detail page', () => {
  it('renders #number title/status, opens the leader room from the owner, and drops old facts/acceptance/board', async () => {
    const hub = makeHub({ issues: [detailIssue({ status: 'accepting' })] })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    const title = wrapper.get('[data-testid="issue-title"]').text()
    expect(title).toContain('#3')
    expect(title).toContain('实现 issue 详情页')
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('进行中')
    expect(wrapper.find('[data-testid="issue-pending-request"]').exists()).toBe(false)

    expect(wrapper.find('.issue-facts').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-acceptance"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-board-card"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-open-board"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('验收标准')
    expect(wrapper.text()).not.toContain('硬约束')
    expect(
      hub.calls.some(
        (call) =>
          call.path.includes('/boards/') ||
          call.path.includes('acceptance') ||
          call.path.includes('/knowledge/'),
      ),
    ).toBe(false)

    expect(wrapper.get('[data-testid="issue-owner"]').text()).toContain('前端 Leader')
    await wrapper.get('[data-testid="issue-owner"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/rooms/leader-1')
  })

  it('maps legacy closed to 已完成 and unowned issues to 未指派', async () => {
    const hub = makeHub({
      issues: [
        detailIssue({
          status: 'closed',
          ownerAgentId: undefined,
          ownerStatus: 'none',
          ownerName: undefined,
          frame: '已有 Frame',
        }),
      ],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('已完成')
    const owner = wrapper.get('[data-testid="issue-owner"]')
    expect(owner.text()).toContain('未指派')
    expect(owner.text()).toContain('未分配负责人')
    expect(wrapper.get('[data-testid="issue-frame"]').text()).toContain('已有 Frame')
  })

  it('PATCHes priority/Track immediately and rolls back with backend errors on failure', async () => {
    const hub = makeHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const priority = wrapper.get('[data-testid="issue-priority-select"]')
    const track = wrapper.get('[data-testid="issue-track-select"]')
    expect(priority.text()).toContain('中')
    expect(track.text()).toContain('前端')

    await track.trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[role="option"]').map((option) => option.text())).toEqual([
      '未设置',
      '前端',
      '后端',
    ])
    await track.trigger('click')
    await flushPromises()

    await chooseSelect(wrapper, 'issue-priority-select', 'high')
    expect(issuePatches(hub).at(-1)?.body).toEqual({ priority: 'high' })
    expect(priority.text()).toContain('高')

    await chooseSelect(wrapper, 'issue-track-select', '后端')
    expect(issuePatches(hub).at(-1)?.body).toEqual({ track: '后端' })
    expect(track.text()).toContain('后端')

    // Clearing Track sends an explicit empty string.
    await chooseSelect(wrapper, 'issue-track-select', '')
    expect(issuePatches(hub).at(-1)?.body).toEqual({ track: '' })
    expect(track.text()).toContain('未设置')
  })

  it('rolls back priority/Track and shows backend errors when the PATCH fails', async () => {
    const failHub = makeHub({
      failWrite: { method: 'PATCH', pathMatch: '/issues/iss-1', message: 'Track 已失效' },
    })
    const failed = await mountProjectPage('/projects/proj-1/issues/iss-1', failHub)
    const failPriority = failed.wrapper.get('[data-testid="issue-priority-select"]')
    const failTrack = failed.wrapper.get('[data-testid="issue-track-select"]')
    await chooseSelect(failed.wrapper, 'issue-priority-select', 'high')
    expect(failPriority.text()).toContain('中')
    expect(failed.wrapper.get('[data-testid="issue-priority-error"]').text()).toContain('Track 已失效')
    expect(issuePatches(failHub).at(-1)?.body).toEqual({ priority: 'high' })

    await chooseSelect(failed.wrapper, 'issue-track-select', '后端')
    expect(failTrack.text()).toContain('前端')
    expect(failed.wrapper.get('[data-testid="issue-track-error"]').text()).toContain('Track 已失效')
    expect(issuePatches(failHub).at(-1)?.body).toEqual({ track: '后端' })
  })

  it('118 edits goal directly: no edit button, icon save/cancel only while dirty, shortcuts, and staying in edit mode on error', async () => {
    const hub = makeHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    // Direct editing: no 编辑 button, no toolbar until the draft changes.
    expect(wrapper.find('[data-testid="issue-goal-edit"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-goal-input"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-goal-save"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-goal-cancel"]').exists()).toBe(false)

    await wrapper.get('[data-testid="issue-goal"]').trigger('click')
    const input = wrapper.get('[data-testid="issue-goal-input"]')
    expect((input.element as HTMLTextAreaElement).value).toBe('旧目标\n第二行')
    expect(wrapper.find('[data-testid="issue-goal-save"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-goal-cancel"]').exists()).toBe(false)

    await input.setValue('新目标\n- 要点')
    const saveButton = wrapper.get('[data-testid="issue-goal-save"]')
    const cancelButton = wrapper.get('[data-testid="issue-goal-cancel"]')
    expect(saveButton.classes()).toContain('icon-btn')
    expect(cancelButton.classes()).toContain('icon-btn')
    expect(saveButton.attributes('aria-label')).toBe('保存')
    expect(saveButton.attributes('title')).toBe('保存')
    expect(cancelButton.attributes('aria-label')).toBe('取消')
    expect(cancelButton.attributes('title')).toBe('取消')
    expect(saveButton.find('svg[data-icon="check"]').exists()).toBe(true)
    expect(cancelButton.find('svg[data-icon="close"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="issue-goal-section"]').find('[data-testid="issue-goal-actions"]').exists()).toBe(true)

    await saveButton.trigger('click')
    await flushPromises()
    expect(issuePatches(hub).at(-1)?.body).toEqual({ goal: '新目标\n- 要点' })
    expect(wrapper.find('[data-testid="issue-goal-input"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-goal"]').text()).toContain('新目标')
    expect(wrapper.get('[data-testid="issue-goal"]').text()).toContain('要点')

    // Cancel restores and sends no request; buttons hide when the draft is clean again.
    const writesBeforeCancel = hub.writes().length
    await wrapper.get('[data-testid="issue-goal"]').trigger('click')
    const cancelInput = wrapper.get('[data-testid="issue-goal-input"]')
    await cancelInput.setValue('不会保存')
    expect(wrapper.find('[data-testid="issue-goal-cancel"]').exists()).toBe(true)
    await cancelInput.setValue('新目标\n- 要点')
    expect(wrapper.find('[data-testid="issue-goal-cancel"]').exists()).toBe(false)
    await cancelInput.setValue('不会保存')
    await wrapper.get('[data-testid="issue-goal-cancel"]').trigger('click')
    await flushPromises()
    expect(hub.writes().length).toBe(writesBeforeCancel)
    expect(wrapper.get('[data-testid="issue-goal"]').text()).toContain('新目标')

    // Ctrl+Enter saves; Esc cancels.
    await wrapper.get('[data-testid="issue-goal"]').trigger('click')
    const shortcutInput = wrapper.get('[data-testid="issue-goal-input"]')
    await shortcutInput.setValue('快捷键保存')
    await shortcutInput.trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()
    expect(issuePatches(hub).at(-1)?.body).toEqual({ goal: '快捷键保存' })
    expect(wrapper.get('[data-testid="issue-goal"]').text()).toContain('快捷键保存')

    const writesBeforeEsc = hub.writes().length
    await wrapper.get('[data-testid="issue-goal"]').trigger('click')
    await wrapper.get('[data-testid="issue-goal-input"]').setValue('Esc 放弃')
    await wrapper.get('[data-testid="issue-goal-input"]').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(hub.writes().length).toBe(writesBeforeEsc)
    expect(wrapper.find('[data-testid="issue-goal-input"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-goal"]').text()).toContain('快捷键保存')

    const failHub = makeHub({
      failWrite: { method: 'PATCH', pathMatch: '/issues/iss-1', message: 'goal 保存失败' },
    })
    const failed = await mountProjectPage('/projects/proj-1/issues/iss-1', failHub)
    await failed.wrapper.get('[data-testid="issue-goal"]').trigger('click')
    await failed.wrapper.get('[data-testid="issue-goal-input"]').setValue('失败草稿')
    await failed.wrapper.get('[data-testid="issue-goal-save"]').trigger('click')
    await flushPromises()
    expect(failed.wrapper.get('[data-testid="issue-goal-error"]').text()).toContain('goal 保存失败')
    const failedInput = failed.wrapper.get('[data-testid="issue-goal-input"]')
    expect((failedInput.element as HTMLTextAreaElement).value).toBe('失败草稿')
    expect(failed.wrapper.find('[data-testid="issue-goal-save"]').exists()).toBe(true)
  })

  it('118 edits empty Frame directly from its placeholder and saves with the icon button', async () => {
    const hub = makeHub({ issues: [detailIssue({ frame: '   ' })] })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(wrapper.get('[data-testid="issue-frame-empty"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="issue-frame"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-frame-edit"]').exists()).toBe(false)

    await wrapper.get('[data-testid="issue-frame-empty"]').trigger('click')
    const input = wrapper.get('[data-testid="issue-frame-input"]')
    expect(wrapper.find('[data-testid="issue-frame-save"]').exists()).toBe(false)
    await input.setValue('Frame 第一行\n第二行')
    const save = wrapper.get('[data-testid="issue-frame-save"]')
    expect(save.attributes('aria-label')).toBe('保存')
    expect(save.find('svg[data-icon="check"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="issue-frame-cancel"]').find('svg[data-icon="close"]').exists()).toBe(true)
    await input.trigger('keydown', { key: 'Enter', metaKey: true })
    await flushPromises()
    expect(issuePatches(hub).at(-1)?.body).toEqual({ frame: 'Frame 第一行\n第二行' })
    expect(wrapper.find('[data-testid="issue-frame-empty"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-frame"]').text()).toContain('Frame 第一行')

    // Non-empty Frame is also directly editable by clicking its content.
    await wrapper.get('[data-testid="issue-frame"]').trigger('click')
    const again = wrapper.get('[data-testid="issue-frame-input"]')
    expect((again.element as HTMLTextAreaElement).value).toBe('Frame 第一行\n第二行')
    await again.setValue('改过的 Frame')
    await wrapper.get('[data-testid="issue-frame-save"]').trigger('click')
    await flushPromises()
    expect(issuePatches(hub).at(-1)?.body).toEqual({ frame: '改过的 Frame' })
    expect(wrapper.get('[data-testid="issue-frame"]').text()).toContain('改过的 Frame')
  })

  it('118 places the check/cancel icon pair at the bottom-right of the section and keeps the empty Frame copy', async () => {
    const source = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/IssueDetail.vue'),
      'utf8',
    )
    const css = source.slice(source.indexOf('<style scoped>'))
    expect(css).toMatch(/\.issue-edit-actions\s*\{[^}]*justify-content:\s*space-between/s)
    expect(css).toMatch(/\.issue-edit-icons\s*\{[^}]*margin-left:\s*auto/s)
    expect(css).toMatch(/\.issue-direct-edit\s*\{[^}]*cursor:\s*text/s)
    const goalPart = source.slice(
      source.indexOf('data-testid="issue-goal-section"'),
      source.indexOf('data-testid="issue-frame-section"'),
    )
    expect(goalPart).not.toContain('issue-goal-edit')
    expect(goalPart.indexOf('issue-goal-input')).toBeLessThan(goalPart.indexOf('issue-goal-actions'))
    expect(goalPart.indexOf('issue-goal-actions')).toBeLessThan(goalPart.indexOf('issue-goal-view'))
    const framePart = source.slice(
      source.indexOf('data-testid="issue-frame-section"'),
      source.indexOf('data-testid="issue-tasks"'),
    )
    expect(framePart).not.toContain('issue-frame-edit')
    expect(framePart).toContain('issue-frame-empty')
  })

  it('UI-11: leaves embedded Control/link keyboard activation alone and enters edit only from the block itself', async () => {
    const goal = '背景见 [设计文档](https://example.com/design)'
    const frame = '对照 [验收说明](https://example.com/frame)'
    const hub = makeHub({ issues: [detailIssue({ goal, frame })] })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const keyDown = (target: Element, key: string): KeyboardEvent => {
      const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true })
      target.dispatchEvent(event)
      return event
    }

    const goalView = wrapper.get('[data-testid="issue-goal-view"]')
    const frameView = wrapper.get('[data-testid="issue-frame-view"]')
    const goalLink = goalView.get('a')
    const frameLink = frameView.get('a')
    expect(goalLink.attributes('href')).toBe('https://example.com/design')
    expect(frameLink.attributes('href')).toBe('https://example.com/frame')
    // Embedded links stay reachable with Tab (link and its ancestors are not removed from tab order).
    expect(goalLink.attributes('tabindex')).toBeUndefined()
    expect(frameLink.attributes('tabindex')).toBeUndefined()
    ;(goalLink.element as HTMLElement).focus()
    expect(document.activeElement).toBe(goalLink.element)
    ;(frameLink.element as HTMLElement).focus()
    expect(document.activeElement).toBe(frameLink.element)

    // Enter/Space on embedded links bubble up, keep native activation and never open the editor.
    for (const key of ['Enter', ' ']) {
      expect(keyDown(goalLink.element, key).defaultPrevented).toBe(false)
      expect(keyDown(frameLink.element, key).defaultPrevented).toBe(false)
    }
    // Other nested controls (e.g. a button inside rendered content) are left to the target too.
    const embeddedButton = document.createElement('button')
    embeddedButton.type = 'button'
    goalView.element.appendChild(embeddedButton)
    expect(keyDown(embeddedButton, 'Enter').defaultPrevented).toBe(false)
    expect(keyDown(embeddedButton, ' ').defaultPrevented).toBe(false)
    expect(wrapper.find('[data-testid="issue-goal-input"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-frame-input"]').exists()).toBe(false)

    // The blocks themselves still enter edit mode from Enter and Space.
    const goalEnter = keyDown(goalView.element, 'Enter')
    await nextTick()
    expect(goalEnter.defaultPrevented).toBe(true)
    expect(wrapper.find('[data-testid="issue-goal-input"]').exists()).toBe(true)
    await wrapper.get('[data-testid="issue-goal-input"]').trigger('keydown', { key: 'Escape' })
    await nextTick()
    const goalSpace = keyDown(wrapper.get('[data-testid="issue-goal-view"]').element, ' ')
    await nextTick()
    expect(goalSpace.defaultPrevented).toBe(true)
    expect(wrapper.find('[data-testid="issue-goal-input"]').exists()).toBe(true)
    await wrapper.get('[data-testid="issue-goal-input"]').trigger('keydown', { key: 'Escape' })
    await nextTick()

    const frameEnter = keyDown(wrapper.get('[data-testid="issue-frame-view"]').element, 'Enter')
    await nextTick()
    expect(frameEnter.defaultPrevented).toBe(true)
    expect(wrapper.find('[data-testid="issue-frame-input"]').exists()).toBe(true)
    await wrapper.get('[data-testid="issue-frame-input"]').trigger('keydown', { key: 'Escape' })
    await nextTick()
    const frameSpace = keyDown(wrapper.get('[data-testid="issue-frame-view"]').element, ' ')
    await nextTick()
    expect(frameSpace.defaultPrevented).toBe(true)
    expect(wrapper.find('[data-testid="issue-frame-input"]').exists()).toBe(true)
  })

  it('guards unsaved drafts on route leave, keeps the draft when blocked, and allows after save/cancel', async () => {
    const hub = makeHub()
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: false })

    await wrapper.get('[data-testid="issue-goal"]').trigger('click')
    await wrapper.get('[data-testid="issue-goal-input"]').setValue('未保存草稿')
    await wrapper.get('[data-testid="project-back"]').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(confirm.mock.calls[0]?.[0]).toMatchObject({
      title: '有未保存的修改，离开将丢失。',
      confirmLabel: '离开',
      cancelLabel: '留下',
    })
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues/iss-1')
    expect((wrapper.get('[data-testid="issue-goal-input"]').element as HTMLTextAreaElement).value).toBe('未保存草稿')
    expect(wrapper.find('[data-testid="issue-goal-save"]').exists()).toBe(true)
    expect(hub.writes().length).toBe(0)

    // Saving clears dirty; leaving no longer prompts.
    await wrapper.get('[data-testid="issue-goal-save"]').trigger('click')
    await flushPromises()
    confirm.mockClear()
    await wrapper.get('[data-testid="project-back"]').trigger('click')
    await flushPromises()
    expect(confirm).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues')
  })

  it('clears dirty after cancel so leaving no longer prompts', async () => {
    const hub = makeHub()
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const confirm = vi.spyOn(useUiStore(), 'confirm').mockResolvedValue({ ok: false })
    await wrapper.get('[data-testid="issue-frame-empty"]').trigger('click')
    await wrapper.get('[data-testid="issue-frame-input"]').setValue('未保存 Frame')
    await wrapper.get('[data-testid="issue-frame-cancel"]').trigger('click')
    await wrapper.get('[data-testid="project-back"]').trigger('click')
    await flushPromises()
    expect(confirm).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues')
  })

  it('banner shows pending request copy, opens the room message anchor, and has no approve button', async () => {
    const hub = makeHub({
      issues: [
        detailIssue({
          pendingRequest: {
            messageId: 'msg-1',
            roomId: 'room-1',
            authorId: 'cos-1',
            authorName: 'CoS',
            kind: 'proposal',
            body: '请批 Proposal',
            createdAt: '2026-12-26T01:00:00Z',
          },
        }),
      ],
    })
    const { wrapper, router, onNavigate } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const banner = wrapper.get('[data-testid="issue-pending-request"]')
    expect(banner.text()).toContain('「CoS请你批 Proposal」')
    expect(banner.attributes('href')).toBe('/rooms/room-1#msg-msg-1')
    expect(
      wrapper
        .get('[data-testid="issue-detail"]')
        .findAll('button')
        .some((button) => button.text().includes('批准')),
    ).toBe(false)

    await banner.trigger('click')
    await flushPromises()
    expect(onNavigate).toHaveBeenCalledWith('/rooms/room-1#msg-msg-1')
    expect(router.currentRoute.value.fullPath).toBe('/rooms/room-1#msg-msg-1')
    expect(router.currentRoute.value.hash).toBe('#msg-msg-1')
  })

  it('keeps the active draft during SSE refresh, updates tasks/fields, and removes the pending banner', async () => {
    const hub = makeHub({
      issues: [
        detailIssue({
          frame: '旧 Frame',
          pendingRequest: {
            messageId: 'msg-1',
            roomId: 'room-1',
            authorName: '后端 Leader',
            kind: 'final_rollup',
            body: '请批',
          },
        }),
      ],
      tasks: { 'iss-1': [tasksFixture()[0]!] },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(wrapper.get('[data-testid="issue-pending-request"]').text()).toContain(
      '「后端 Leader请你批 Final Rollup」',
    )
    expect(wrapper.get('[data-testid="task-row"]').text()).toContain('调研需求')

    const events = useEventsStore()
    events.start()
    await flushSse()

    await wrapper.get('[data-testid="issue-goal"]').trigger('click')
    await wrapper.get('[data-testid="issue-goal-input"]').setValue('本地草稿')

    const serverIssue = hub.issues['proj-1']!.find((item) => item.id === 'iss-1')!
    serverIssue.goal = '服务端新目标'
    serverIssue.frame = '服务端新 Frame'
    delete serverIssue.pendingRequest
    hub.tasks['iss-1'] = [tasksFixture()[1]!]
    hub.pushSse('issue.updated', { projectId: 'proj-1', issueId: 'iss-1', action: 'update' })
    await flushSse()

    expect((wrapper.get('[data-testid="issue-goal-input"]').element as HTMLTextAreaElement).value).toBe('本地草稿')
    expect(wrapper.find('[data-testid="issue-pending-request"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="task-row"]').text()).toContain('实现页面')
    expect(wrapper.get('[data-testid="issue-frame"]').text()).toContain('服务端新 Frame')

    await wrapper.get('[data-testid="issue-goal-cancel"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-testid="issue-goal"]').text()).toContain('服务端新目标')
  })

  it('lists tasks with number/status/owner and expands Brief, completion criteria, dependencies, branch and MR', async () => {
    const hub = makeHub({ tasks: { 'iss-1': tasksFixture() } })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    const rows = wrapper.findAll('[data-testid="task-row"]')
    expect(rows).toHaveLength(3)
    const row1 = wrapper.get('[data-testid="task-row"][data-task-id="task-1"]')
    expect(row1.get('[data-testid="task-number"]').text()).toBe('#1')
    expect(row1.text()).toContain('调研需求')
    expect(row1.get('[data-testid="task-owner"]').text()).toBe('牛马甲')
    expect(row1.get('[data-testid="task-status"]').text()).toBe('完成')
    const row2 = wrapper.get('[data-testid="task-row"][data-task-id="task-2"]')
    expect(row2.get('[data-testid="task-number"]').text()).toBe('#2')
    expect(row2.get('[data-testid="task-owner"]').text()).toBe('牛马乙')
    expect(row2.get('[data-testid="task-status"]').text()).toBe('进行中')
    const row3 = wrapper.get('[data-testid="task-row"][data-task-id="task-3"]')
    expect(row3.get('[data-testid="task-status"]').text()).toBe('待处理')
    expect(row3.get('[data-testid="task-owner"]').text()).toBe('未指派')

    await row1.get('[data-testid="task-toggle"]').trigger('click')
    const detail1 = row1.get('[data-testid="task-detail"]')
    expect(detail1.get('[data-testid="task-brief"]').text()).toContain('旧版描述作为 Brief')
    expect(detail1.get('[data-testid="task-completion-criteria"]').text()).toContain('完成 3 场访谈')
    expect(detail1.get('[data-testid="task-dependencies"]').text()).toContain('无')
    expect(detail1.get('[data-testid="task-branch"]').text()).toContain('feat/task-1')
    const mrLink = detail1.get('[data-testid="task-mr"] a')
    expect(mrLink.attributes('href')).toBe('https://git.example.com/mr/1')
    expect(mrLink.attributes('target')).toBe('_blank')

    await row2.get('[data-testid="task-toggle"]').trigger('click')
    const detail2 = row2.get('[data-testid="task-detail"]')
    expect(detail2.get('[data-testid="task-brief"]').text()).toContain('实现 Brief')
    expect(detail2.get('[data-testid="task-brief"]').text()).toContain('支持原地编辑')
    expect(detail2.get('[data-testid="task-completion-criteria"]').text()).toContain('—')
    expect(detail2.get('[data-testid="task-dependencies"]').text()).toContain('#1')
    expect(detail2.get('[data-testid="task-dependencies"]').text()).toContain('task-1')

    await row3.get('[data-testid="task-toggle"]').trigger('click')
    const detail3 = row3.get('[data-testid="task-detail"]')
    expect(detail3.get('[data-testid="task-brief-empty"]').text()).toBe('还没有 Brief')
    expect(detail3.get('[data-testid="task-dependencies-empty"]').text()).toBe('无')
  })

  it('shows 还没有任务 when an issue has no tasks', async () => {
    const hub = makeHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const empty = wrapper.get('[data-testid="issue-tasks-empty"]')
    expect(empty.text()).toContain('还没有任务')
  })

  it('scrolls to and highlights #task-N after async tasks load from a deep link', async () => {
    const scroll = vi.fn()
    const descriptor = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollIntoView')
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: scroll,
    })
    try {
      const hub = makeHub({ tasks: { 'iss-1': tasksFixture() } })
      const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1#task-2', hub)
      await flushPromises()
      await nextTick()
      expect(wrapper.get('[data-testid="task-row"][data-task-id="task-1"]').attributes('id')).toBe('task-1')
      const row2 = wrapper.get('[data-testid="task-row"][data-task-id="task-2"]')
      expect(row2.attributes('id')).toBe('task-2')
      expect(row2.classes()).toContain('task-highlight')
      expect(row2.attributes('data-highlighted')).toBe('true')
      expect(scroll).toHaveBeenCalled()
      expect(row2.find('[data-testid="task-detail"]').exists()).toBe(true)
    } finally {
      if (descriptor) Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', descriptor)
      else delete (HTMLElement.prototype as unknown as Record<string, unknown>).scrollIntoView
    }
  })
})

describe('issue detail feedback 061-065', () => {
  const issueDetailSource = () =>
    fs.readFileSync(path.join(process.cwd(), 'src/components/project/IssueDetail.vue'), 'utf8')
  const scopedCss = (source: string) => source.slice(source.indexOf('<style scoped>'))

  it('061 renders empty Frame as a minimal placeholder instead of a verbose sentence', async () => {
    const hub = makeHub({ issues: [detailIssue({ frame: '' })] })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const empty = wrapper.get('[data-testid="issue-frame-empty"]')
    expect(empty.text()).toBe('—')
    expect(wrapper.get('[data-testid="issue-frame-section"]').text()).not.toContain('还没写 Frame')
  })

  it('062 renders changes inside a bounded card, newest first', async () => {
    const hub = makeHub({
      changes: [
        change({ id: '1', summary: '旧改动', createdAt: '2026-12-26T01:00:00Z' }),
        change({ id: '3', summary: '最新改动', createdAt: '2026-12-26T03:00:00Z' }),
        change({ id: '2', summary: '中间改动', createdAt: '2026-12-26T02:00:00Z' }),
      ],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const card = wrapper.get('[data-testid="issue-change-card"]')
    const list = card.get('[data-testid="issue-change-list"]')
    expect(list.findAll('[data-testid="issue-change-row"]')).toHaveLength(3)
    expect(list.findAll('[data-testid="issue-change-summary"]').map((row) => row.text())).toEqual([
      '最新改动',
      '中间改动',
      '旧改动',
    ])
    const css = scopedCss(issueDetailSource())
    expect(css).toMatch(/\.issue-change-card\s*\{[^}]*max-height\s*:/s)
    expect(css).toMatch(/\.issue-change-card\s*\{[^}]*overflow-y\s*:\s*auto/s)
  })

  it('063 drops the redundant owner status chip without losing owner state info', async () => {
    const leftHub = makeHub({
      issues: [
        detailIssue({
          ownerAgentId: 'gone',
          ownerStatus: 'left',
          ownerName: '旧 Leader',
        }),
      ],
    })
    const left = await mountProjectPage('/projects/proj-1/issues/iss-1', leftHub)
    expect(left.wrapper.find('[data-testid="issue-owner-status"]').exists()).toBe(false)
    const owner = left.wrapper.get('[data-testid="issue-owner"]')
    expect(owner.text()).toContain('旧 Leader')
    expect(owner.text()).toContain('已离开')
    expect(owner.attributes('title')).toContain('旧 Leader')
    expect(left.wrapper.get('[data-testid="issue-owner-warning"]').text()).toContain('原负责人已离开')

    const healthy = await mountProjectPage('/projects/proj-1/issues/iss-1', makeHub())
    expect(healthy.wrapper.find('[data-testid="issue-owner-status"]').exists()).toBe(false)
    expect(healthy.wrapper.text()).not.toContain('在职')
  })

  it('064 keeps a single divider between the header and the first section', async () => {
    const hub = makeHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const header = wrapper.get('header.issue-detail-head')
    expect(header.exists()).toBe(true)
    expect(wrapper.get('[data-testid="issue-goal-section"]').classes()).toContain('issue-block')
    // The shared .issue-detail-head rule draws a bottom border; the component
    // must remove it so the next section's top border is the only divider.
    const css = scopedCss(issueDetailSource())
    expect(css).toMatch(/\.issue-detail-head\s*\{[^}]*border-bottom\s*:\s*(0|none)/s)
  })

  it('065 renders the header as a wrapping tag list with clickable leader/status/priority/track tags', async () => {
    const hub = makeHub()
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const tags = wrapper.get('[data-testid="issue-tags"]')

    const owner = tags.get('[data-testid="issue-owner"]')
    expect(owner.text()).toContain('前端 Leader')
    expect(owner.find('.issue-tag-chevron').exists()).toBe(true)
    expect(owner.text()).not.toContain('负责')
    expect(owner.text()).not.toContain('Claude')
    expect(owner.attributes('title')).toContain('Claude Code')

    const status = tags.get('[data-testid="issue-status"]')
    expect(status.text()).toBe('需求讨论 / 定稿中')

    const priorityTag = tags.get('[data-testid="issue-priority-tag"]')
    expect(priorityTag.text()).toContain('优先级')
    expect(priorityTag.get('[data-testid="issue-priority-select"]').text()).toContain('中')
    await priorityTag.get('.issue-tag-key').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[role="option"]').map((option) => option.text())).toEqual(['高', '中', '低'])
    await wrapper.get('[role="option"][data-value="high"]').trigger('click')
    await flushPromises()
    expect(issuePatches(hub).at(-1)?.body).toEqual({ priority: 'high' })
    expect(priorityTag.get('[data-testid="issue-priority-select"]').text()).toContain('高')

    const trackTag = tags.get('[data-testid="issue-track-tag"]')
    expect(trackTag.text()).toContain('Track')
    expect(trackTag.get('[data-testid="issue-track-select"]').text()).toContain('前端')
    await trackTag.get('.issue-tag-key').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[role="option"]').map((option) => option.text())).toEqual([
      '未设置',
      '前端',
      '后端',
    ])
    await wrapper.get('[role="option"][data-value="后端"]').trigger('click')
    await flushPromises()
    expect(issuePatches(hub).at(-1)?.body).toEqual({ track: '后端' })
    expect(trackTag.get('[data-testid="issue-track-select"]').text()).toContain('后端')

    await owner.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/rooms/leader-1')
  })
})

describe('issue tags feedback 148', () => {
  it('uses one font-size/line-height/height/padding treatment for every tag in issue-tags', async () => {
    const hub = makeHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const tags = wrapper.get('[data-testid="issue-tags"]')
    // Owner / status / priority / Track plus the task count all render together.
    for (const testId of ['issue-owner', 'issue-status', 'issue-priority-tag', 'issue-track-tag']) {
      expect(tags.find(`[data-testid="${testId}"]`).exists()).toBe(true)
    }
    expect(tags.find('.issue-task-count').exists()).toBe(true)

    const source = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/IssueDetail.vue'),
      'utf8',
    )
    const css = source.slice(source.indexOf('<style scoped>'))
    const rule = (selector: string) => {
      const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
      const match = css.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))
      expect(match, `${selector} rule`).toBeTruthy()
      return match![1]!
    }
    const sizeOf = (body: string) => body.match(/font-size:\s*([^;]+);/)?.[1]?.trim() ?? ''
    const base = rule('.issue-tag')
    expect(sizeOf(base)).toBe('var(--font-size-11-5)')
    expect(base).toMatch(/line-height:\s*var\(--line-height-snug\)/)
    expect(base).toMatch(/min-height:\s*28px/)
    expect(base).toMatch(/padding:\s*var\(--space-0-5\) var\(--space-2-5\)/)
    // Status / key / note / select trigger / task count / inflight chip all match.
    expect(sizeOf(rule('.issue-tag--status'))).toBe(sizeOf(base))
    expect(sizeOf(rule('.issue-tag-key'))).toBe(sizeOf(base))
    expect(sizeOf(rule('.issue-tag-note'))).toBe(sizeOf(base))
    expect(sizeOf(rule('.issue-task-count'))).toBe(sizeOf(base))
    expect(sizeOf(rule('.issue-tag-list .issue-inflight-chip'))).toBe(sizeOf(base))
    const trigger = css.match(/\.issue-tag--select :deep\(\.ui-select-trigger\)\s*\{([^}]*)\}/)
    expect(trigger, '.issue-tag--select trigger rule').toBeTruthy()
    expect(sizeOf(trigger![1]!)).toBe(sizeOf(base))
    expect(rule('.issue-tag--select')).toMatch(
      /padding:\s*var\(--space-0-5\) var\(--space-2-5\)/,
    )
  })
})

// T125-3a (issue #125 A-11/A-13/A-14): phone issue detail — smaller title,
// left-aligned task rows, copper related-doc links.
describe('issue detail phone layout (T125-3a A-11/A-13/A-14)', () => {
  const detailCss = () => {
    const source = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/IssueDetail.vue'),
      'utf8',
    )
    return source.slice(source.indexOf('<style scoped>'), source.lastIndexOf('</style>'))
  }
  const phoneBlock = () => {
    const css = detailCss()
    const match = css.match(/@media \(max-width: 720px\) \{([\s\S]*)\}\s*$/)
    expect(match, 'phone media block').toBeTruthy()
    return match![1]!
  }

  it('138 drops the in-content issue title (the page header owns it) and stops the task row spreading apart', () => {
    const block = phoneBlock()
    // 138: the issue title moved to ProjectHeader; there is no second page-level
    // heading (nor a phone font-size for it) inside IssueDetail any more.
    expect(block).not.toMatch(/\.issue-detail-title/)
    expect(detailCss()).not.toMatch(/\.issue-detail-title/)
    expect(detailCss()).not.toMatch(/font-size:\s*26px/)
    expect(block).toMatch(/\.task-summary \{\s*justify-content:\s*flex-start;/)
    expect(block).toMatch(/\.task-title \{\s*flex:\s*1 1 auto;\s*text-align:\s*left;/)
    expect(block).toMatch(/\.task-meta \{\s*margin-left:\s*auto;/)
  })

  it('paints related-doc links with the copper token instead of the UA blue', () => {
    const css = detailCss()
    expect(css).toMatch(/\.issue-related-doc-link \{[^}]*color:\s*var\(--copper-ink\);/s)
    expect(css).toMatch(/\.issue-related-doc-link:hover \{[^}]*color:\s*var\(--copper\);/s)
    expect(css).not.toMatch(/\.issue-related-doc-link \{[^}]*color:\s*(blue|#00f|rgb\()/s)
  })
})
