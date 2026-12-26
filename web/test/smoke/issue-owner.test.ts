import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { normalizeIssue } from '../../src/api/projects'
import type { Agent, Issue } from '../../src/api/types'
import IssueDetail from '../../src/components/project/IssueDetail.vue'
import { issueOwnerView, issueOwnerStatus, issueOwnerInFlight } from '../../src/lib/issueOwner'

function makeIssue(overrides: Partial<Issue> = {}): Issue {
  return {
    id: 'iss_1',
    projectId: 'proj_1',
    title: 'issue 标题',
    goal: '目标',
    status: 'open',
    acceptanceRound: 0,
    ownerAgentId: 'sunny-hana',
    ownerStatus: 'active',
    ownerName: 'Sunny Hana',
    ownerRunning: false,
    inFlight: false,
    inFlightTaskIds: [],
    inFlightTaskCount: 0,
    ...overrides,
  }
}

const leader: Agent = {
  id: 'sunny-hana',
  name: 'Sunny Hana',
  role: 'leader',
  runtime: 'opencode',
  status: 'idle',
  statusRaw: 'idle',
}

function mountDetail(issue: Issue, agents: Agent[] = [leader]) {
  return mount(IssueDetail, {
    props: {
      projectId: 'proj_1',
      issue,
      tasks: [],
      agents,
      onCancel: vi.fn(),
      onReopen: vi.fn(),
      onOpenBoard: vi.fn(),
      onOpenLeader: vi.fn(),
      onRetry: vi.fn(),
    },
  })
}

describe('normalizeIssue ownership projection', () => {
  it('reads the hub ownership + in-flight projection fields', () => {
    const req = normalizeIssue({
      id: 'iss_1',
      projectId: 'proj_1',
      title: 'T',
      status: 'open',
      ownerAgentId: 'sunny-hana',
      ownerStatus: 'active',
      ownerName: 'Sunny Hana',
      ownerRunning: true,
      inFlight: true,
      inFlightTaskIds: ['task_1', 'task_2'],
      inFlightTaskCount: 2,
    })
    expect(req.ownerAgentId).toBe('sunny-hana')
    expect(req.ownerStatus).toBe('active')
    expect(req.ownerName).toBe('Sunny Hana')
    expect(req.ownerRunning).toBe(true)
    expect(req.inFlight).toBe(true)
    expect(req.inFlightTaskIds).toEqual(['task_1', 'task_2'])
    expect(req.inFlightTaskCount).toBe(2)
  })

  it('also accepts snake_case fields from older/alternate payloads', () => {
    const req = normalizeIssue({
      id: 'iss_2',
      owner_agent_id: 'old-leader',
      owner_status: 'archived',
      owner_name: 'Old Leader',
      owner_running: false,
      in_flight: true,
      in_flight_task_ids: ['task_old'],
      in_flight_task_count: 1,
      status: 'accepting',
    })
    expect(req.ownerAgentId).toBe('old-leader')
    expect(req.ownerStatus).toBe('archived')
    expect(req.ownerName).toBe('Old Leader')
    expect(req.inFlight).toBe(true)
    expect(req.inFlightTaskIds).toEqual(['task_old'])
    expect(req.inFlightTaskCount).toBe(1)
    expect(req.status).toBe('accepting')
  })

  it('derives safe fallbacks when the projection fields are absent', () => {
    const owned = normalizeIssue({ id: 'iss_3', ownerAgentId: 'some-leader', status: 'open' })
    expect(owned.ownerStatus).toBe('active')
    expect(owned.inFlight).toBe(false)
    expect(owned.ownerRunning).toBe(false)
    expect(owned.inFlightTaskIds).toEqual([])
    expect(owned.inFlightTaskCount).toBe(0)

    const ownerless = normalizeIssue({ id: 'iss_4', status: 'open' })
    expect(ownerless.ownerStatus).toBe('none')
    expect(ownerless.inFlight).toBe(false)

    const running = normalizeIssue({ id: 'iss_5', ownerAgentId: 'some-leader', ownerRunning: true, status: 'open' })
    expect(running.inFlight).toBe(false)
    expect(running.ownerRunning).toBe(true)
    expect(running.inFlightTaskCount).toBe(0)

    const taskOnly = normalizeIssue({ id: 'iss_6', ownerAgentId: 'some-leader', inFlightTaskIds: ['task_1'], status: 'open' })
    expect(taskOnly.inFlight).toBe(true)
    expect(taskOnly.inFlightTaskCount).toBe(1)
  })
})

describe('issueOwnerView (pure state helpers)', () => {
  it('active in-flight owner is protected and warns in plain language', () => {
    const view = issueOwnerView(
      makeIssue({
        ownerRunning: true,
        inFlight: true,
        inFlightTaskIds: ['task_1', 'task_2'],
        inFlightTaskCount: 2,
      }),
    )
    expect(view.status).toBe('active')
    expect(view.statusLabel).toBe('在职')
    expect(view.statusTone).toBe('ok')
    expect(view.ownerLabel).toBe('Sunny Hana')
    expect(view.inFlight).toBe(true)
    expect(view.protectedInFlight).toBe(true)
    expect(view.canLeaderClaim).toBe(false)
    expect(view.inFlightLabel).toContain('进行中工作 2')
    expect(view.inFlightLabel).toContain('负责人运行中')
    expect(view.inFlightTaskCount).toBe(2)
    expect(view.warning?.tone).toBe('danger')
    expect(view.warning?.title).toContain('其他人暂不可认领或接管')
    expect(view.warning?.detail).toContain('Sunny Hana')
    expect(view.warning?.detail).toContain('正在处理中')
    expect(view.warning?.detail).toContain('Boss')
    expect(view.warning?.detail).not.toContain('issue_owner')
    expect(view.warning?.detail).not.toContain('in_progress')
    expect(view.warning?.detail).not.toContain('POST')
    expect(view.overridePath).toBe('/api/v1/issues/iss_1/owner')
  })

  it('active owner running without in-progress tasks is informational only, not in flight', () => {
    const view = issueOwnerView(makeIssue({ ownerRunning: true, inFlight: false }))
    expect(view.inFlight).toBe(false)
    expect(view.protectedInFlight).toBe(false)
    expect(view.canLeaderClaim).toBe(true)
    expect(view.inFlightLabel).toBe('')
    expect(view.warning).toBeNull()
  })

  it('healthy active non-in-flight owner needs no warning', () => {
    const view = issueOwnerView(makeIssue())
    expect(view.statusLabel).toBe('在职')
    expect(view.inFlight).toBe(false)
    expect(view.protectedInFlight).toBe(false)
    expect(view.canLeaderClaim).toBe(true)
    expect(view.inFlightLabel).toBe('')
    expect(view.warning).toBeNull()
  })

  it('left (missing) owner is claimable and keeps in-flight work visible', () => {
    const view = issueOwnerView(
      makeIssue({
        ownerAgentId: 'proud-james',
        ownerStatus: 'left',
        ownerName: undefined,
        inFlight: true,
        inFlightTaskIds: ['task_old'],
        inFlightTaskCount: 1,
      }),
    )
    expect(view.status).toBe('left')
    expect(view.statusLabel).toBe('已离开')
    expect(view.statusTone).toBe('bad')
    expect(view.ownerLabel).toBe('proud-james')
    expect(view.inFlight).toBe(true)
    expect(view.protectedInFlight).toBe(false)
    expect(view.canLeaderClaim).toBe(true)
    expect(view.inFlightLabel).toContain('进行中工作 1')
    expect(view.warning?.tone).toBe('warn')
    expect(view.warning?.title).toContain('原负责人已离开')
    expect(view.warning?.detail).toContain('proud-james')
    expect(view.warning?.detail).toContain('已离开或不再是在职 leader')
    expect(view.warning?.detail).toContain('认领后会继续生效')
    expect(view.warning?.detail).not.toContain('issue_owner')
    expect(view.warning?.detail).not.toContain('MCP')
  })

  it('archived owner is claimable; unowned issue is claimable by leaders', () => {
    const archived = issueOwnerView(
      makeIssue({ ownerAgentId: 'old-leader', ownerStatus: 'archived', ownerName: 'Old Leader' }),
    )
    expect(archived.statusLabel).toBe('已归档')
    expect(archived.statusTone).toBe('muted')
    expect(archived.ownerLabel).toBe('Old Leader')
    expect(archived.canLeaderClaim).toBe(true)
    expect(archived.warning?.title).toContain('原负责人已归档')
    expect(archived.warning?.tone).toBe('warn')

    const unowned = issueOwnerView(
      makeIssue({ ownerAgentId: undefined, ownerStatus: 'none', ownerName: undefined }),
    )
    expect(unowned.statusLabel).toBe('无负责人')
    expect(unowned.ownerLabel).toBe('未分配负责人')
    expect(unowned.statusTone).toBe('warn')
    expect(unowned.canLeaderClaim).toBe(true)
    expect(unowned.protectedInFlight).toBe(false)
    expect(unowned.warning?.title).toBe('无负责人，可认领')
    expect(unowned.warning?.tone).toBe('claim')
    expect(unowned.inFlightLabel).toBe('')
    expect(unowned.warning?.detail).not.toContain('issue_owner')

    // left also covers an existing owner who is no longer a leader.
    const nonLeader = issueOwnerView(
      makeIssue({ ownerAgentId: 'niuma-1', ownerStatus: 'left', ownerName: 'Former Helper' }),
    )
    expect(nonLeader.statusLabel).toBe('已离开')
    expect(nonLeader.ownerLabel).toBe('Former Helper')
    expect(nonLeader.warning?.detail).toContain('已离开或不再是在职 leader')
    expect(nonLeader.canLeaderClaim).toBe(true)
  })

  it('falls back to ownerAgentId / in-flight fields when older payloads omit ownerStatus/inFlight', () => {
    const legacy = { id: 'iss_legacy', ownerAgentId: 'some-leader', inFlightTaskIds: ['task_1'], inFlightTaskCount: 1 } as Issue
    expect(issueOwnerStatus(legacy)).toBe('active')
    expect(issueOwnerInFlight(legacy)).toBe(true)
    const view = issueOwnerView(legacy)
    expect(view.status).toBe('active')
    expect(view.protectedInFlight).toBe(true)
    expect(view.ownerLabel).toBe('some-leader')
    expect(view.warning?.tone).toBe('danger')
  })
})

describe('IssueDetail owner status, in-flight warning and guidance', () => {
  it('shows active + in-flight state and the Boss override hint for a protected owner', () => {
    const wrapper = mountDetail(
      makeIssue({
        ownerRunning: true,
        inFlight: true,
        inFlightTaskIds: ['task_1'],
        inFlightTaskCount: 1,
      }),
    )
    const ownerBlock = wrapper.get('[data-testid="issue-owner"]')
    expect(ownerBlock.text()).toContain('Sunny Hana')
    expect(ownerBlock.text()).toContain('负责')
    const statusChip = wrapper.get('[data-testid="issue-owner-status"]')
    expect(statusChip.text()).toBe('在职')
    expect(statusChip.classes()).toContain('owner-tone-ok')
    const inFlightChip = wrapper.get('[data-testid="issue-inflight"]')
    expect(inFlightChip.text()).toContain('进行中工作 1')
    expect(inFlightChip.text()).toContain('负责人运行中')
    expect(inFlightChip.classes()).toContain('protected')

    const warning = wrapper.get('[data-testid="issue-owner-warning"]')
    expect(warning.classes()).toContain('tone-danger')
    expect(warning.text()).toContain('其他人暂不可认领或接管')
    expect(warning.text()).toContain('正在处理中')
    expect(warning.text()).toContain('Boss')
    expect(warning.text()).not.toContain('issue_owner')
    expect(warning.text()).not.toContain('POST')
    expect(wrapper.find('[data-testid="issue-owner-claim-hint"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-owner-override-hint"]').exists()).toBe(false)
  })

  it('shows a claimable stale-owner (left) issue with a plain-language warning', () => {
    const wrapper = mountDetail(
      makeIssue({
        ownerAgentId: 'proud-james',
        ownerStatus: 'left',
        ownerName: undefined,
        inFlight: true,
        inFlightTaskIds: ['task_old'],
        inFlightTaskCount: 1,
      }),
      [],
    )
    const ownerBlock = wrapper.get('[data-testid="issue-owner"]')
    expect(ownerBlock.text()).toContain('proud-james')
    expect(ownerBlock.text()).toContain('已离开')
    const statusChip = wrapper.get('[data-testid="issue-owner-status"]')
    expect(statusChip.text()).toBe('已离开')
    expect(statusChip.classes()).toContain('owner-tone-bad')
    const inFlightChip = wrapper.get('[data-testid="issue-inflight"]')
    expect(inFlightChip.text()).toContain('进行中工作 1')
    expect(inFlightChip.classes()).not.toContain('protected')
    const warning = wrapper.get('[data-testid="issue-owner-warning"]')
    expect(warning.classes()).toContain('tone-warn')
    expect(warning.text()).toContain('原负责人已离开，可认领')
    expect(warning.text()).toContain('proud-james')
    expect(warning.text()).toContain('已离开或不再是在职 leader')
    expect(warning.text()).not.toContain('issue_owner')
    expect(warning.text()).not.toContain('MCP')
    expect(wrapper.find('[data-testid="issue-owner-claim-hint"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-owner-override-hint"]').exists()).toBe(false)
  })

  it('shows an unowned issue as claimable with a plain-language warning', () => {
    const wrapper = mountDetail(
      makeIssue({ ownerAgentId: undefined, ownerStatus: 'none', ownerName: undefined }),
      [],
    )
    expect(wrapper.get('[data-testid="issue-owner"]').text()).toContain('未分配负责人')
    expect(wrapper.get('[data-testid="issue-owner-status"]').text()).toBe('无负责人')
    expect(wrapper.find('[data-testid="issue-inflight"]').exists()).toBe(false)
    const warning = wrapper.get('[data-testid="issue-owner-warning"]')
    expect(warning.classes()).toContain('tone-claim')
    expect(warning.text()).toContain('无负责人，可认领')
    expect(warning.text()).not.toContain('issue_owner')
    expect(wrapper.find('[data-testid="issue-owner-claim-hint"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-owner-override-hint"]').exists()).toBe(false)
  })

  it('shows an archived owner warning but no warning for a healthy active owner', () => {
    const archived = mountDetail(
      makeIssue({ ownerAgentId: 'old-leader', ownerStatus: 'archived', ownerName: 'Old Leader' }),
      [],
    )
    expect(archived.get('[data-testid="issue-owner"]').text()).toContain('Old Leader')
    expect(archived.get('[data-testid="issue-owner-status"]').text()).toBe('已归档')
    expect(archived.get('[data-testid="issue-owner-status"]').classes()).toContain('owner-tone-muted')
    expect(archived.get('[data-testid="issue-owner-warning"]').text()).toContain('原负责人已归档，可认领')
    expect(archived.find('[data-testid="issue-owner-claim-hint"]').exists()).toBe(false)

    const idle = mountDetail(makeIssue())
    expect(idle.get('[data-testid="issue-owner-status"]').text()).toBe('在职')
    expect(idle.find('[data-testid="issue-inflight"]').exists()).toBe(false)
    expect(idle.find('[data-testid="issue-owner-warning"]').exists()).toBe(false)
    expect(idle.text()).not.toContain('issue_owner')
    expect(idle.text()).not.toContain('进行中工作')
  })

  it('does not show the protected chip or warning for an active owner who is only running', () => {
    const wrapper = mountDetail(makeIssue({ ownerRunning: true, inFlight: false }))
    expect(wrapper.find('[data-testid="issue-inflight"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-owner-warning"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('ownerRunning')
    expect(wrapper.text()).not.toContain('issue_owner')
  })
})
