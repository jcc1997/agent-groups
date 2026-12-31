import { nextTick } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { getIssueChanges, overrideIssueOwner } from '../../src/api/projects'
import type { Agent, Issue, IssueChange } from '../../src/api/types'
import { formatDateTime } from '../../src/lib/format'
import {
  issueActionCanArchive,
  issueActionCanCancel,
  issueActionCanReopen,
  issueActionCanUnarchive,
  issueChangeActorView,
  issueChangeMessageTarget,
  issueIsArchived,
} from '../../src/lib/issueActions'
import { issueCanReopen } from '../../src/lib/projectView'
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
  type HubOptions,
} from './projectTestUtils'

const leaderA = agent({ id: 'leader-1', name: '前端 Leader', runtime: 'claude' })
const leaderB = agent({ id: 'leader-2', name: '后端 Leader', runtime: 'codex' })
const leaderArchived = agent({
  id: 'leader-old',
  name: '归档 Leader',
  status: 'archived' as never,
  statusRaw: 'archived',
})
const niuma = agent({ id: 'niuma-1', name: '牛马甲', role: 'niuma', runtime: 'claude' })

function pageIssue(status = 'open', overrides: Partial<Issue> = {}): Issue {
  return issue('iss-1', status, '实现 issue 操作', {
    projectId: 'proj-1',
    number: 1,
    goal: '旧目标',
    frame: '旧 Frame',
    priority: 'medium',
    track: '前端',
    ownerAgentId: 'leader-1',
    ownerStatus: 'active',
    ownerName: '前端 Leader',
    ...overrides,
  })
}

function ch(overrides: Partial<IssueChange> & Pick<IssueChange, 'id'>): IssueChange {
  return {
    actorId: 'leader-1',
    actorName: '前端 Leader',
    actorRole: 'leader',
    isBoss: false,
    action: 'issue.update',
    summary: '前端 Leader 更新了 issue',
    createdAt: '2026-12-26T03:00:00Z',
    ...overrides,
  }
}

function makeHub(options: {
  status?: string
  issueOverrides?: Partial<Issue>
  issues?: Issue[]
  agents?: Agent[]
  changes?: IssueChange[]
  failWrite?: { method?: string; pathMatch?: string; status?: number; message: string }
} = {}) {
  const main = pageIssue(options.status ?? 'open', options.issueOverrides ?? {})
  return createProjectHub({
    projects: [project()],
    issues: { 'proj-1': options.issues ?? [main] },
    agents: options.agents ?? [leaderA, leaderB, leaderArchived, niuma],
    changes: { 'iss-1': options.changes ?? [] },
    playbooks: { 'proj-1': { content: '## Track\n- 前端：负责页面\n' } },
    ...(options.failWrite ? { failWrite: options.failWrite } : {}),
  })
}

function patchIssueCalls(hub: ReturnType<typeof createProjectHub>) {
  return hub.writes().filter((call) => call.method === 'PATCH' && call.path === '/api/v1/issues/iss-1')
}

async function openMenu(wrapper: Awaited<ReturnType<typeof mountProjectPage>>['wrapper']) {
  await wrapper.get('[data-testid="issue-more-menu"]').trigger('click')
  await nextTick()
}

/* ------------------------------- API helpers ----------------------------- */

describe('issue changes and owner override API', () => {
  it('getIssueChanges requests limit and normalizes changes with detail/room/message tolerance', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, {
        ok: true,
        data: {
          changes: [
            {
              id: 12,
              actor_id: 'cos-agent',
              actor_name: 'E2E CoS',
              actor_role: 'cos',
              is_boss: false,
              action: 'task.complete',
              summary: 'CoS 标记任务完成',
              detail: { decisionMessageId: 'msg-1' },
              created_at: '2026-12-26T01:00:00Z',
              room_id: 'room-1',
              message_id: 'msg-2',
            },
            { id: 'chg-2', summary: '缺少字段也不崩' },
          ],
        },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const changes = await getIssueChanges('iss-1')
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/issues/iss-1/changes?limit=50',
      expect.objectContaining({ method: 'GET' }),
    )
    expect(changes[0]).toMatchObject({
      id: 12,
      actorId: 'cos-agent',
      actorName: 'E2E CoS',
      actorRole: 'cos',
      isBoss: false,
      action: 'task.complete',
      summary: 'CoS 标记任务完成',
      detail: { decisionMessageId: 'msg-1' },
      createdAt: '2026-12-26T01:00:00Z',
      roomId: 'room-1',
      messageId: 'msg-2',
    })
    expect(changes[1]).toMatchObject({
      id: 'chg-2',
      actorId: '',
      actorName: '',
      actorRole: '',
      isBoss: false,
      action: '',
      summary: '缺少字段也不崩',
      createdAt: '',
    })
    expect(changes[1]?.detail).toBeUndefined()
    expect(changes[1]?.roomId).toBeUndefined()

    await getIssueChanges('iss-1', 20)
    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/v1/issues/iss-1/changes?limit=20',
      expect.anything(),
    )
  })

  it('overrideIssueOwner posts the exact payload including empty ownerAgentId and normalizes the result', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, {
        ok: true,
        data: {
          issue: {
            id: 'iss-1',
            projectId: 'proj-1',
            title: '释放负责人',
            status: 'open',
            ownerAgentId: '',
            ownerStatus: 'none',
          },
          previousOwnerAgentId: 'leader-1',
          changed: true,
          action: 'override',
        },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const result = await overrideIssueOwner('iss-1', {
      ownerAgentId: '',
      reason: '原负责人离开',
      scope: 'owner',
    })
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/issues/iss-1/owner',
      expect.objectContaining({ method: 'POST', body: JSON.stringify({ ownerAgentId: '', reason: '原负责人离开', scope: 'owner' }) }),
    )
    expect(result).toMatchObject({
      previousOwnerAgentId: 'leader-1',
      changed: true,
      action: 'override',
    })
    expect(result.issue.id).toBe('iss-1')
    expect(result.issue.ownerAgentId).toBeUndefined()
    expect(result.issue.ownerStatus).toBe('none')

    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'reason and scope are required' } }),
      ),
    )
    await expect(
      overrideIssueOwner('iss-1', { ownerAgentId: 'leader-2', reason: '', scope: '' }),
    ).rejects.toThrow('reason and scope are required')
  })

  it('derives menu availability including cancelled reopen/archive and archived unarchive', () => {
    expect(issueActionCanCancel({ status: 'open' })).toBe(true)
    expect(issueActionCanCancel({ status: 'cancelled' })).toBe(false)
    expect(issueActionCanReopen({ status: 'open' })).toBe(false)
    expect(issueActionCanReopen({ status: 'accepted' })).toBe(true)
    expect(issueActionCanReopen({ status: 'closed' })).toBe(true)
    expect(issueActionCanReopen({ status: 'cancelled' })).toBe(true)
    expect(issueCanReopen({ status: 'cancelled' })).toBe(true)
    expect(issueCanReopen({ status: 'open' })).toBe(false)
    expect(issueActionCanArchive({ status: 'open' })).toBe(false)
    expect(issueActionCanArchive({ status: 'accepted' })).toBe(true)
    expect(issueActionCanArchive({ status: 'closed' })).toBe(true)
    expect(issueActionCanArchive({ status: 'cancelled' })).toBe(true)
    expect(issueActionCanArchive({ status: 'accepted', archivedAt: '2026-12-26T00:00:00Z' })).toBe(false)
    expect(issueActionCanUnarchive({ status: 'accepted', archivedAt: '2026-12-26T00:00:00Z' })).toBe(true)
    expect(issueIsArchived({ status: 'accepted', archivedAt: '' })).toBe(false)
    expect(issueIsArchived({ status: 'accepted', archivedAt: '2026-12-26T00:00:00Z' })).toBe(true)
  })

  it('labels actors (Boss/CoS/other) and derives /rooms/{roomId}#msg-{messageId} links', () => {
    expect(issueChangeActorView(ch({ id: 1, isBoss: true, actorName: 'x', actorRole: 'leader' }))).toEqual({
      label: 'Boss',
      roleTag: '',
    })
    expect(issueChangeActorView(ch({ id: 2, actorName: 'x', actorRole: 'boss' })).label).toBe('Boss')
    expect(
      issueChangeActorView(ch({ id: 3, actorName: 'E2E CoS', actorRole: 'cos' })),
    ).toEqual({ label: 'CoS', roleTag: '' })
    expect(
      issueChangeActorView(ch({ id: 4, actorName: '前端 Leader', actorRole: 'leader' })),
    ).toEqual({ label: '前端 Leader', roleTag: 'Leader' })
    expect(
      issueChangeActorView(ch({ id: 5, actorName: '', actorId: 'agent-x', actorRole: '' })),
    ).toEqual({ label: 'agent-x', roleTag: '' })

    expect(
      issueChangeMessageTarget({
        roomId: 'room-1',
        messageId: 'msg-1',
        detail: { decisionMessageId: 'ignored' },
      }),
    ).toBe('/rooms/room-1#msg-msg-1')
    expect(issueChangeMessageTarget({ roomId: 'room-2', detail: { decisionMessageId: 'dec-2' } })).toBe(
      '/rooms/room-2#msg-dec-2',
    )
    expect(
      issueChangeMessageTarget({ roomId: 'room-3', detail: '{"requestMessageId":"req-3"}' }),
    ).toBe('/rooms/room-3#msg-req-3')
    expect(issueChangeMessageTarget({ roomId: 'room 4', messageId: 'a/b' })).toBe(
      '/rooms/room%204#msg-a%2Fb',
    )
    expect(issueChangeMessageTarget({ messageId: 'msg-no-room' })).toBe('')
    expect(issueChangeMessageTarget({ roomId: 'room-no-msg' })).toBe('')
    expect(issueChangeMessageTarget({ roomId: 'room-bad', detail: 'not-json' })).toBe('')
  })
})

/* --------------------------------- menu ---------------------------------- */

describe('issue ⋯ menu', () => {
  it('opens, closes on Escape and outside click, and shows only applicable items for an open issue', async () => {
    const hub = makeHub({ status: 'open' })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(wrapper.find('[data-testid="issue-more-dropdown"]').exists()).toBe(false)
    await openMenu(wrapper)
    const menu = wrapper.get('[data-testid="issue-more-dropdown"]')
    expect(menu.text()).toContain('编辑')
    expect(menu.text()).toContain('取消')
    expect(menu.text()).toContain('改派')
    expect(menu.text()).not.toContain('重新打开')
    expect(menu.text()).not.toContain('归档')

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(wrapper.find('[data-testid="issue-more-dropdown"]').exists()).toBe(false)

    await openMenu(wrapper)
    document.body.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await nextTick()
    expect(wrapper.find('[data-testid="issue-more-dropdown"]').exists()).toBe(false)

    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-title"]').trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="issue-more-dropdown"]').exists()).toBe(false)
  })

  it('shows reopen + archive for accepted/closed/cancelled and unarchive + archived badge for archived', async () => {
    const accepted = makeHub({ status: 'accepted' })
    const acceptedMount = await mountProjectPage('/projects/proj-1/issues/iss-1', accepted)
    await openMenu(acceptedMount.wrapper)
    const acceptedMenu = acceptedMount.wrapper.get('[data-testid="issue-more-dropdown"]')
    expect(acceptedMenu.text()).toContain('重新打开')
    expect(acceptedMenu.text()).toContain('归档')
    expect(acceptedMenu.text()).not.toContain('取消归档')
    expect(acceptedMenu.text()).toContain('取消')
  })

  it('shows reopen + archive but no cancel for a cancelled issue', async () => {
    const hub = makeHub({ status: 'cancelled' })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    await openMenu(wrapper)
    const menu = wrapper.get('[data-testid="issue-more-dropdown"]')
    expect(menu.text()).toContain('重新打开')
    expect(menu.text()).toContain('归档')
    expect(menu.text()).toContain('改派')
    expect(menu.text()).not.toContain('取消 issue')
  })

  it('shows the archived badge and 取消归档 for an archived issue instead of 归档', async () => {
    const hub = makeHub({
      status: 'accepted',
      issueOverrides: { archivedAt: '2026-12-26T04:00:00Z' },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(wrapper.get('[data-testid="issue-archived-badge"]').text()).toBe('已归档')
    await openMenu(wrapper)
    const menu = wrapper.get('[data-testid="issue-more-dropdown"]')
    expect(menu.find('[data-testid="issue-menu-unarchive"]').exists()).toBe(true)
    expect(menu.find('[data-testid="issue-menu-archive"]').exists()).toBe(false)
  })
})

/* -------------------------------- actions -------------------------------- */

describe('issue actions: edit, cancel, reopen, owner, archive', () => {
  it('edits title and waitingOnIssueId via PATCH, trims required title, preserves fallback and refreshes changes', async () => {
    const other2 = issue('iss-2', 'open', '第二个 issue', {
      projectId: 'proj-1', number: 2, ownerAgentId: 'leader-1', ownerStatus: 'active',
    })
    const other3 = issue('iss-3', 'draft', '第三个 issue', {
      projectId: 'proj-1', number: 3,
    })
    const hub = makeHub({
      issueOverrides: { waitingOnIssueId: 'iss-ghost' },
      issues: [pageIssue('open', { waitingOnIssueId: 'iss-ghost' }), other2, other3],
      changes: [ch({ id: 1, summary: '旧改动' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    const toast = vi.spyOn(ui, 'toast')

    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-edit"]').trigger('click')
    await nextTick()
    const dialog = wrapper.get('[data-testid="issue-edit-dialog"]')
    const titleInput = dialog.get('[data-testid="issue-edit-title-input"]')
    const waitingSelect = dialog.get('[data-testid="issue-edit-waiting-select"]')
    expect((titleInput.element as HTMLInputElement).value).toBe('实现 issue 操作')
    expect((waitingSelect.element as HTMLSelectElement).value).toBe('iss-ghost')
    expect(
      Array.from((waitingSelect.element as HTMLSelectElement).options).map((option) => [option.value, option.textContent?.trim()]),
    ).toEqual([
      ['', '无'],
      ['iss-2', '#2 第二个 issue'],
      ['iss-3', '#3 第三个 issue'],
      ['iss-ghost', 'iss-ghost（当前关联）'],
    ])

    await titleInput.setValue('  新标题  ')
    await waitingSelect.setValue('iss-2')
    hub.changes['iss-1'] = [ch({ id: 2, summary: '前端 Leader 编辑了标题' }), ch({ id: 1, summary: '旧改动' })]
    await dialog.get('[data-testid="issue-edit-save"]').trigger('submit')
    await flushPromises()
    expect(patchIssueCalls(hub).at(-1)?.body).toEqual({ title: '新标题', waitingOnIssueId: 'iss-2' })
    expect(wrapper.find('[data-testid="issue-edit-dialog"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-title"]').text()).toContain('#1 新标题')
    expect(toast).toHaveBeenCalledWith('issue 已更新')
    expect(hub.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/issues/iss-1/changes')).toBe(true)
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('前端 Leader 编辑了标题')

    // Clearing waitingOnIssueId sends an explicit empty string.
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="issue-edit-waiting-select"]').setValue('')
    await wrapper.get('[data-testid="issue-edit-title-input"]').setValue('再改标题')
    await wrapper.get('[data-testid="issue-edit-dialog"]').trigger('submit')
    await flushPromises()
    expect(patchIssueCalls(hub).at(-1)?.body).toEqual({ title: '再改标题', waitingOnIssueId: '' })
    expect(wrapper.get('[data-testid="issue-title"]').text()).toContain('#1 再改标题')

    // Required title: inline error, no PATCH.
    const writesBefore = hub.writes().length
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="issue-edit-title-input"]').setValue('   ')
    await wrapper.get('[data-testid="issue-edit-dialog"]').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[data-testid="issue-edit-error"]').text()).toBe('请填写 issue 标题')
    expect(hub.writes().length).toBe(writesBefore)
    expect(wrapper.find('[data-testid="issue-edit-dialog"]').exists()).toBe(true)
  })

  it('keeps the edit dialog open with backend error and preserved inputs on PATCH failure', async () => {
    const hub = makeHub({
      failWrite: { method: 'PATCH', pathMatch: '/issues/iss-1', status: 400, message: 'title is too long' },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="issue-edit-title-input"]').setValue('很长的标题')
    await wrapper.get('[data-testid="issue-edit-dialog"]').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[data-testid="issue-edit-error"]').text()).toBe('title is too long')
    expect((wrapper.get('[data-testid="issue-edit-title-input"]').element as HTMLInputElement).value).toBe('很长的标题')
    expect(wrapper.get('[data-testid="issue-title"]').text()).toContain('实现 issue 操作')
    expect(wrapper.find('[data-testid="issue-edit-dialog"]').exists()).toBe(true)
  })

  it('cancels after confirmation with optional reason, updates state and refreshes changes; failure keeps state', async () => {
    const hub = makeHub({ changes: [ch({ id: 1, summary: '旧改动' })] })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true, note: '方向调整' })
    const toast = vi.spyOn(ui, 'toast')
    hub.changes['iss-1'] = [ch({ id: 2, action: 'issue.cancel', summary: 'Boss 取消了 issue' })]

    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-cancel"]').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledWith(
      expect.objectContaining({
        title: '取消 issue？',
        note: expect.objectContaining({ required: false }),
        confirmTestId: 'issue-cancel-confirm',
      }),
    )
    expect(hub.writes()).toEqual([
      expect.objectContaining({ method: 'POST', path: '/api/v1/issues/iss-1/cancel', body: { reason: '方向调整' } }),
    ])
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('已取消')
    expect(toast).toHaveBeenCalledWith('issue 已取消')
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('Boss 取消了 issue')
    expect(hub.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/issues/iss-1/changes')).toBe(true)
    await openMenu(wrapper)
    const menu = wrapper.get('[data-testid="issue-more-dropdown"]')
    expect(menu.find('[data-testid="issue-menu-cancel"]').exists()).toBe(false)
    expect(menu.find('[data-testid="issue-menu-reopen"]').exists()).toBe(true)
  })

  it('shows cancel failure without changing the issue state', async () => {
    const hub = makeHub({
      failWrite: { method: 'POST', pathMatch: '/cancel', status: 400, message: 'cancel rejected by hub' },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true, note: '原因' })
    const toast = vi.spyOn(ui, 'toast')
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-cancel"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="issue-action-error"]').text()).toContain('cancel rejected by hub')
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('需求讨论 / 定稿中')
    expect(hub.issues['proj-1']![0]!.status).toBe('open')
    expect(toast).toHaveBeenCalledWith('取消失败：cancel rejected by hub', 'error')
  })

  it('reopens accepted/closed/cancelled issues after confirmation (status open, closedAt cleared)', async () => {
    const hub = makeHub({
      status: 'cancelled',
      issueOverrides: { closedAt: '2026-12-26T02:00:00Z' },
      changes: [ch({ id: 1, summary: '旧改动' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    const toast = vi.spyOn(ui, 'toast')
    hub.changes['iss-1'] = [ch({ id: 2, action: 'issue.reopen', summary: 'Boss 重新打开了 issue' })]

    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-reopen"]').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledWith(
      expect.objectContaining({ title: '重开 issue？', confirmTestId: 'issue-reopen-confirm' }),
    )
    expect(hub.writes()).toEqual([
      expect.objectContaining({ method: 'POST', path: '/api/v1/issues/iss-1/reopen' }),
    ])
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('需求讨论 / 定稿中')
    expect(hub.issues['proj-1']![0]!.status).toBe('open')
    expect(hub.issues['proj-1']![0]!.closedAt).toBeUndefined()
    expect(toast).toHaveBeenCalledWith('issue 已重开，等待新一轮交付/验收')
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('Boss 重新打开了 issue')
  })

  it('shows reopen failure without changing state', async () => {
    const hub = makeHub({
      status: 'accepted',
      failWrite: { method: 'POST', pathMatch: '/reopen', status: 409, message: 'cannot reopen now' },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-reopen"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="issue-action-error"]').text()).toContain('cannot reopen now')
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('已完成')
    expect(hub.issues['proj-1']![0]!.status).toBe('accepted')
  })

  it('owner dialog lists active leaders + 解除负责人, validates required reason/scope, submits payload and updates owner', async () => {
    const hub = makeHub({
      issueOverrides: { ownerAgentId: 'leader-1' },
      changes: [ch({ id: 1, summary: '旧改动' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    const toast = vi.spyOn(ui, 'toast')
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-owner"]').trigger('click')
    await nextTick()
    const dialog = wrapper.get('[data-testid="issue-owner-dialog"]')
    const select = dialog.get('[data-testid="issue-owner-select"]')
    expect((select.element as HTMLSelectElement).value).toBe('leader-1')
    expect(
      Array.from((select.element as HTMLSelectElement).options).map((option) => [option.value, option.textContent?.trim()]),
    ).toEqual([
      ['', '解除负责人'],
      ['leader-1', '前端 Leader'],
      ['leader-2', '后端 Leader'],
    ])

    // Required validation: no POST.
    await dialog.get('[data-testid="issue-owner-save"]').trigger('submit')
    await flushPromises()
    expect(dialog.get('[data-testid="issue-owner-error"]').text()).toBe('请填写改派原因')
    expect(hub.writes()).toEqual([])

    await dialog.get('[data-testid="issue-owner-reason-input"]').setValue('  负责人调整  ')
    await dialog.get('[data-testid="issue-owner-save"]').trigger('submit')
    await flushPromises()
    expect(dialog.get('[data-testid="issue-owner-error"]').text()).toBe('请填写范围 / 说明')
    expect(hub.writes()).toEqual([])

    await dialog.get('[data-testid="issue-owner-scope-input"]').setValue(' owner ')
    await select.setValue('leader-2')
    hub.changes['iss-1'] = [ch({ id: 2, action: 'issue.owner.override', summary: 'Boss 把负责人改派给 后端 Leader' })]
    await dialog.get('[data-testid="issue-owner-save"]').trigger('submit')
    await flushPromises()
    expect(hub.writes()).toEqual([
      expect.objectContaining({
        method: 'POST',
        path: '/api/v1/issues/iss-1/owner',
        body: { ownerAgentId: 'leader-2', reason: '负责人调整', scope: 'owner' },
      }),
    ])
    expect(wrapper.find('[data-testid="issue-owner-dialog"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-owner"]').text()).toContain('后端 Leader')
    expect(hub.issues['proj-1']![0]!.ownerAgentId).toBe('leader-2')
    expect(toast).toHaveBeenCalledWith('负责人已更新')
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('Boss 把负责人改派给 后端 Leader')

    // Re-submitting the same owner reports changed=false ("负责人未变化") and can release with ''.
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-owner"]').trigger('click')
    await nextTick()
    const second = wrapper.get('[data-testid="issue-owner-dialog"]')
    await second.get('[data-testid="issue-owner-reason-input"]').setValue('保持不变')
    await second.get('[data-testid="issue-owner-scope-input"]').setValue('in-flight')
    await second.get('[data-testid="issue-owner-save"]').trigger('submit')
    await flushPromises()
    expect(toast).toHaveBeenCalledWith('负责人未变化')

    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-owner"]').trigger('click')
    await nextTick()
    const third = wrapper.get('[data-testid="issue-owner-dialog"]')
    await third.get('[data-testid="issue-owner-reason-input"]').setValue('解除')
    await third.get('[data-testid="issue-owner-scope-input"]').setValue('owner')
    await third.get('[data-testid="issue-owner-select"]').setValue('')
    await third.get('[data-testid="issue-owner-save"]').trigger('submit')
    await flushPromises()
    expect(hub.writes().at(-1)?.body).toEqual({
      ownerAgentId: '',
      reason: '解除',
      scope: 'owner',
    })
    expect(wrapper.get('[data-testid="issue-owner"]').text()).toContain('未指派')
    expect(hub.issues['proj-1']![0]!.ownerAgentId).toBeUndefined()
  })

  it('keeps the owner dialog open with backend error and preserved inputs on failure', async () => {
    const hub = makeHub({
      failWrite: {
        method: 'POST',
        pathMatch: '/owner',
        status: 400,
        message: 'ownerAgentId must be an active (non-archived) leader',
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-owner"]').trigger('click')
    await nextTick()
    const dialog = wrapper.get('[data-testid="issue-owner-dialog"]')
    await dialog.get('[data-testid="issue-owner-select"]').setValue('leader-2')
    await dialog.get('[data-testid="issue-owner-reason-input"]').setValue('改派原因')
    await dialog.get('[data-testid="issue-owner-scope-input"]').setValue('owner')
    await dialog.get('[data-testid="issue-owner-save"]').trigger('submit')
    await flushPromises()
    expect(dialog.get('[data-testid="issue-owner-error"]').text()).toBe(
      'ownerAgentId must be an active (non-archived) leader',
    )
    expect((dialog.get('[data-testid="issue-owner-reason-input"]').element as HTMLTextAreaElement).value).toBe('改派原因')
    expect((dialog.get('[data-testid="issue-owner-scope-input"]').element as HTMLInputElement).value).toBe('owner')
    expect(wrapper.get('[data-testid="issue-owner"]').text()).toContain('前端 Leader')
  })

  it('archives and unarchives via confirmed PATCH {archived}, shows the badge and refreshes changes', async () => {
    const hub = makeHub({
      status: 'accepted',
      changes: [ch({ id: 1, summary: '旧改动' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    const toast = vi.spyOn(ui, 'toast')
    hub.changes['iss-1'] = [ch({ id: 2, action: 'issue.archive', summary: 'Boss 归档了 issue' })]

    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-archive"]').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledWith(
      expect.objectContaining({ title: '归档 issue？', confirmTestId: 'issue-archive-confirm' }),
    )
    expect(patchIssueCalls(hub).at(-1)?.body).toEqual({ archived: true })
    expect(wrapper.get('[data-testid="issue-archived-badge"]').text()).toBe('已归档')
    expect(hub.issues['proj-1']![0]!.archivedAt).toBeTruthy()
    expect(toast).toHaveBeenCalledWith('issue 已归档')
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('Boss 归档了 issue')
    await openMenu(wrapper)
    expect(wrapper.find('[data-testid="issue-menu-unarchive"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="issue-menu-archive"]').exists()).toBe(false)

    hub.changes['iss-1'] = [ch({ id: 3, action: 'issue.unarchive', summary: 'Boss 取消归档 issue' })]
    await wrapper.get('[data-testid="issue-menu-unarchive"]').trigger('click')
    await flushPromises()
    expect(patchIssueCalls(hub).at(-1)?.body).toEqual({ archived: false })
    expect(wrapper.find('[data-testid="issue-archived-badge"]').exists()).toBe(false)
    expect(hub.issues['proj-1']![0]!.archivedAt).toBeUndefined()
    expect(toast).toHaveBeenCalledWith('issue 已取消归档')
  })

  it('shows archive CONFLICT errors without archiving or hiding the action', async () => {
    const hub = makeHub({
      status: 'accepted',
      failWrite: {
        method: 'PATCH',
        pathMatch: '/issues/iss-1',
        status: 409,
        message: 'only accepted or cancelled issues can be archived',
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true })
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-archive"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="issue-action-error"]').text()).toContain(
      'only accepted or cancelled issues can be archived',
    )
    expect(wrapper.find('[data-testid="issue-archived-badge"]').exists()).toBe(false)
    expect(hub.issues['proj-1']![0]!.archivedAt).toBeUndefined()
    await openMenu(wrapper)
    expect(wrapper.find('[data-testid="issue-menu-archive"]').exists()).toBe(true)
  })

  it('UI-12: retries the failed cancel action with its original payload (fail again, then succeed) without re-confirming', async () => {
    const options: HubOptions = {
      projects: [project()],
      issues: { 'proj-1': [pageIssue('open')] },
      agents: [leaderA, leaderB, leaderArchived, niuma],
      changes: { 'iss-1': [ch({ id: 1, summary: '旧改动' })] },
      playbooks: { 'proj-1': { content: '## Track\n- 前端：负责页面\n' } },
      failWrite: { method: 'POST', pathMatch: '/cancel', status: 400, message: 'cancel rejected by hub' },
    }
    const hub = createProjectHub(options)
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValue({ ok: true, note: '原因' })
    const toast = vi.spyOn(ui, 'toast')
    const cancelWrites = () =>
      hub.calls.filter((call) => call.method === 'POST' && call.path === '/api/v1/issues/iss-1/cancel')

    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-cancel"]').trigger('click')
    await flushPromises()
    expect(cancelWrites()).toHaveLength(1)
    expect(confirm).toHaveBeenCalledTimes(1)
    let banner = wrapper.get('[data-testid="issue-action-error"]')
    expect(banner.text()).toContain('操作失败，请重试。')
    expect(banner.text()).toContain('cancel rejected by hub')
    expect(banner.get('button').text()).toBe('重试操作')
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('需求讨论 / 定稿中')
    expect(cancelWrites()).toHaveLength(1)

    // Retry while the server still rejects: re-sends the same request, keeps the error, does not refresh.
    const getsBeforeRetry = hub.calls.filter((call) => call.method === 'GET').length
    await banner.get('button').trigger('click')
    await flushPromises()
    expect(cancelWrites()).toHaveLength(2)
    expect(cancelWrites()[1]?.body).toEqual({ reason: '原因' })
    expect(hub.calls.filter((call) => call.method === 'GET').length).toBe(getsBeforeRetry)
    expect(confirm).toHaveBeenCalledTimes(1)
    banner = wrapper.get('[data-testid="issue-action-error"]')
    expect(banner.text()).toContain('cancel rejected by hub')
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('需求讨论 / 定稿中')
    expect(cancelWrites()).toHaveLength(2)

    // Server recovers: retrying succeeds, clears the error and applies the original action.
    options.failWrite = undefined
    await banner.get('button').trigger('click')
    await flushPromises()
    expect(cancelWrites()).toHaveLength(3)
    expect(cancelWrites()[2]?.body).toEqual({ reason: '原因' })
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="issue-action-error"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-status"]').text()).toBe('已取消')
    expect(toast).toHaveBeenCalledWith('issue 已取消')
    expect(
      hub.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/issues/iss-1/changes'),
    ).toBe(true)
  })

  it('UI-12: disables retry while a retry is in flight and ignores duplicate clicks', async () => {
    const options: HubOptions = {
      projects: [project()],
      issues: { 'proj-1': [pageIssue('open')] },
      agents: [leaderA, leaderB, leaderArchived, niuma],
      changes: { 'iss-1': [] },
      playbooks: { 'proj-1': { content: '## Track\n- 前端：负责页面\n' } },
      failWrite: { method: 'POST', pathMatch: '/cancel', status: 400, message: 'cancel rejected by hub' },
    }
    const hub = createProjectHub(options)
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    vi.spyOn(useUiStore(), 'confirm').mockResolvedValue({ ok: true })
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-cancel"]').trigger('click')
    await flushPromises()

    const baseFetch = hub.fetchMock.getMockImplementation()!
    let attempts = 0
    let release: (() => void) | null = null
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if ((init?.method ?? 'GET').toUpperCase() === 'POST' && url.includes('/cancel')) {
        attempts += 1
        await new Promise<void>((resolve) => {
          release = resolve
        })
      }
      return baseFetch(input, init)
    })

    const retry = wrapper.get('[data-testid="issue-action-error"] button')
    // Two clicks before Vue re-renders the disabled state: the concurrency guard allows one request.
    const first = retry.trigger('click')
    const second = retry.trigger('click')
    await Promise.all([first, second])
    expect(attempts).toBe(1)
    expect(retry.attributes('disabled')).toBeDefined()
    expect(retry.text()).toBe('重试中…')

    release!()
    await flushPromises()
    expect(attempts).toBe(1)
    const settled = wrapper.get('[data-testid="issue-action-error"] button')
    expect(settled.attributes('disabled')).toBeUndefined()
    expect(settled.text()).toBe('重试操作')
    expect(wrapper.get('[data-testid="issue-action-error"]').text()).toContain('cancel rejected by hub')
  })

  it('UI-12: retries a failed archive PATCH with the same payload without reopening the confirm', async () => {
    const options: HubOptions = {
      projects: [project()],
      issues: { 'proj-1': [pageIssue('accepted')] },
      agents: [leaderA, leaderB, leaderArchived, niuma],
      changes: { 'iss-1': [] },
      playbooks: { 'proj-1': { content: '## Track\n- 前端：负责页面\n' } },
      failWrite: {
        method: 'PATCH',
        pathMatch: '/issues/iss-1',
        status: 409,
        message: 'only accepted or cancelled issues can be archived',
      },
    }
    const hub = createProjectHub(options)
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const confirm = vi.spyOn(useUiStore(), 'confirm').mockResolvedValue({ ok: true })
    await openMenu(wrapper)
    await wrapper.get('[data-testid="issue-menu-archive"]').trigger('click')
    await flushPromises()
    expect(patchIssueCalls(hub)).toHaveLength(1)
    expect(wrapper.get('[data-testid="issue-action-error"]').text()).toContain(
      'only accepted or cancelled issues can be archived',
    )

    options.failWrite = undefined
    await wrapper.get('[data-testid="issue-action-error"] button').trigger('click')
    await flushPromises()
    expect(patchIssueCalls(hub)).toHaveLength(2)
    expect(patchIssueCalls(hub)[1]?.body).toEqual({ archived: true })
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="issue-action-error"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-archived-badge"]').text()).toBe('已归档')
  })

  it('UI-12: issue loading failures refresh data from the banner button instead of showing an action retry', async () => {
    const hub = makeHub()
    const baseFetch = hub.fetchMock.getMockImplementation()!
    let failIssue = true
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (
        failIssue &&
        (init?.method ?? 'GET').toUpperCase() === 'GET' &&
        url.endsWith('/api/v1/issues/iss-1')
      ) {
        return jsonResponse(503, { ok: false, error: { code: 'INTERNAL', message: 'issue 暂时不可用' } })
      }
      return baseFetch(input, init)
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const banner = wrapper.get('[data-testid="issue-error"]')
    expect(banner.text()).toContain('issue 加载失败')
    expect(banner.text()).toContain('issue 暂时不可用')
    expect(banner.get('button').text()).toBe('刷新')
    expect(wrapper.find('[data-testid="issue-action-error"]').exists()).toBe(false)
    const issueGets = () =>
      hub.calls.filter((call) => call.method === 'GET' && call.path === '/api/v1/issues/iss-1')
    const before = issueGets().length

    failIssue = false
    await banner.get('button').trigger('click')
    await flushPromises()
    expect(issueGets().length).toBe(before + 1)
    expect(wrapper.find('[data-testid="issue-error"]').exists()).toBe(false)
    expect(hub.writes()).toEqual([])
  })
})

/* -------------------------------- changes -------------------------------- */

describe('issue changes log', () => {
  it('renders newest-first order, Boss/CoS/other labels, time, links and no raw JSON; links navigate to the message', async () => {
    const ordered: IssueChange[] = [
      ch({
        id: 4,
        actorId: 'cos-agent',
        actorName: 'E2E CoS',
        actorRole: 'cos',
        action: 'issue.complete',
        summary: 'CoS 提交了 Final Rollup',
        detail: { messageId: 'raw-detail-ignored' },
        createdAt: '2026-12-26T04:00:00Z',
        roomId: 'room-final',
        messageId: 'msg-final',
      }),
      ch({
        id: 3,
        actorId: 'boss',
        actorName: 'Boss',
        actorRole: 'boss',
        isBoss: true,
        action: 'task.complete',
        summary: 'Boss 验收了任务',
        detail: { decisionMessageId: 'msg-decision' },
        createdAt: '2026-12-26T03:00:00Z',
        roomId: 'room-handback',
      }),
      ch({
        id: 2,
        actorId: 'leader-2',
        actorName: '后端 Leader',
        actorRole: 'leader',
        action: 'issue.create',
        summary: '后端 Leader 创建了 issue',
        detail: '{"requestMessageId":"msg-request"}',
        createdAt: '2026-12-26T02:00:00Z',
        roomId: 'room-proposal',
      }),
      ch({
        id: 1,
        actorId: 'leader-1',
        actorName: '前端 Leader',
        actorRole: 'leader',
        summary: '前端 Leader 编辑了标题',
        detail: { something: 'not-rendered' },
        createdAt: '2026-12-26T01:00:00Z',
      }),
    ]
    const hub = makeHub({ changes: ordered })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const rows = wrapper.findAll('[data-testid="issue-change-row"]')
    expect(rows).toHaveLength(4)
    expect(rows.map((row) => row.get('[data-testid="issue-change-summary"]').text())).toEqual([
      'CoS 提交了 Final Rollup',
      'Boss 验收了任务',
      '后端 Leader 创建了 issue',
      '前端 Leader 编辑了标题',
    ])
    expect(rows.map((row) => row.get('[data-testid="issue-change-actor"]').text())).toEqual([
      'CoS',
      'Boss',
      '后端 Leader',
      '前端 Leader',
    ])
    expect(rows[2]!.get('[data-testid="issue-change-role"]').text()).toBe('Leader')
    expect(rows[0]!.get('[data-testid="issue-change-time"]').text()).toBe(
      formatDateTime('2026-12-26T04:00:00Z'),
    )
    const links = wrapper.findAll('[data-testid="issue-change-message-link"]')
    expect(links).toHaveLength(3)
    expect(links.map((link) => link.text())).toEqual(['查看消息', '查看消息', '查看消息'])
    expect(links.map((link) => link.attributes('href'))).toEqual([
      '/rooms/room-final#msg-msg-final',
      '/rooms/room-handback#msg-msg-decision',
      '/rooms/room-proposal#msg-msg-request',
    ])
    expect(rows[3]!.find('[data-testid="issue-change-message-link"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-changes"]').text()).not.toContain('decisionMessageId')
    expect(wrapper.get('[data-testid="issue-changes"]').text()).not.toContain('requestMessageId')
    expect(wrapper.get('[data-testid="issue-changes"]').text()).not.toContain('not-rendered')

    await links[0]!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/rooms/room-final#msg-msg-final')
    expect(router.currentRoute.value.hash).toBe('#msg-msg-final')
  })

  it('shows the empty changes state when there are no changes', async () => {
    const hub = makeHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const empty = wrapper.get('[data-testid="issue-changes-empty"]')
    expect(empty.text()).toContain('还没有改动记录')
    expect(wrapper.find('[data-testid="issue-change-row"]').exists()).toBe(false)
  })

  it('shows changes loading/error independently and retries without blocking the issue page', async () => {
    const hub = makeHub({ changes: [ch({ id: 1, summary: '重试后的改动' })] })
    const baseFetch = hub.fetchMock.getMockImplementation()!
    let failChanges = true
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (failChanges && url.includes('/changes')) {
        return jsonResponse(503, { ok: false, error: { code: 'INTERNAL', message: 'changes 暂时不可用' } })
      }
      return baseFetch(input, init)
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    // Other content still renders while changes fail.
    expect(wrapper.get('[data-testid="issue-title"]').text()).toContain('实现 issue 操作')
    expect(wrapper.get('[data-testid="issue-goal"]').text()).toContain('旧目标')
    const error = wrapper.get('[data-testid="issue-changes-error"]')
    expect(error.text()).toContain('改动记录加载失败，请重试。')
    expect(error.text()).toContain('changes 暂时不可用')
    expect(wrapper.find('[data-testid="issue-changes-empty"]').exists()).toBe(false)

    failChanges = false
    await error.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="issue-changes-error"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('重试后的改动')
  })

  it('refreshes changes after any in-page write (T7a goal save) without touching drafts', async () => {
    const hub = makeHub({ changes: [ch({ id: 1, summary: '旧改动' })] })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('旧改动')
    await wrapper.get('[data-testid="issue-goal"]').trigger('click')
    await wrapper.get('[data-testid="issue-goal-input"]').setValue('新目标草稿')
    hub.changes['iss-1'] = [ch({ id: 2, summary: 'goal 更新后的改动' }), ch({ id: 1, summary: '旧改动' })]
    await wrapper.get('[data-testid="issue-goal-save"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('goal 更新后的改动')
  })

  it('refreshes changes on issue.updated/task.updated SSE without overwriting an unsaved goal draft', async () => {
    const hub = makeHub({ changes: [ch({ id: 1, summary: '旧改动' })] })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    const events = useEventsStore()
    events.start()
    await flushSse()
    await wrapper.get('[data-testid="issue-goal"]').trigger('click')
    await wrapper.get('[data-testid="issue-goal-input"]').setValue('正在写的草稿')

    hub.changes['iss-1'] = [ch({ id: 2, summary: 'SSE 后的改动' }), ch({ id: 1, summary: '旧改动' })]
    hub.pushSse('issue.updated', { projectId: 'proj-1', issueId: 'iss-1', action: 'update' })
    await flushSse()
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('SSE 后的改动')
    expect((wrapper.get('[data-testid="issue-goal-input"]').element as HTMLTextAreaElement).value).toBe(
      '正在写的草稿',
    )

    hub.changes['iss-1'] = [ch({ id: 3, summary: 'task SSE 后的改动' })]
    hub.pushSse('task.updated', { projectId: 'proj-1', issueId: 'iss-1', taskId: 'task-1', action: 'update' })
    await flushSse()
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('task SSE 后的改动')
    expect((wrapper.get('[data-testid="issue-goal-input"]').element as HTMLTextAreaElement).value).toBe(
      '正在写的草稿',
    )
  })

  it('refreshes changes on reconnect resyncEpoch', async () => {
    const hub = makeHub({ changes: [ch({ id: 1, summary: '旧改动' })] })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('旧改动')
    hub.changes['iss-1'] = [ch({ id: 2, summary: '重连后的改动' })]
    const events = useEventsStore()
    events.resyncEpoch += 1
    await flushSse()
    expect(wrapper.get('[data-testid="issue-change-list"]').text()).toContain('重连后的改动')
  })
})
