import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import AcceptancesPage from '../../src/components/AcceptancesPage.vue'
import ConfirmHost from '../../src/components/ui/ConfirmHost.vue'
import AcceptanceCard from '../../src/components/room/AcceptanceCard.vue'
import { navItems } from '../../src/lib/nav'
import { roomsForLeader } from '../../src/lib/leader'
import { routeMeta, routePath, viewRouteFromRouter } from '../../src/router'
import type { AcceptanceListItem } from '../../src/api/types'
import type { Leader } from '../../src/types'

function jsonResponse(status: number, payload: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

function item(overrides: Partial<AcceptanceListItem> = {}): AcceptanceListItem {
  return {
    id: 'msg_a',
    requirementId: 'req_a',
    requirementTitle: '对账页改造',
    requirementStatus: 'accepting',
    projectId: 'proj_1',
    projectName: '验收闭环项目',
    round: 1,
    leaderId: 'leader-a',
    leaderName: '验收 leader A',
    leaderStatus: 'archived',
    roomId: 'room_a',
    roomStatus: 'open',
    status: 'submitted',
    summary: '完成对账页',
    howVerified: 'go test ./...',
    knownLimits: '仅桌面端',
    branch: 'feat/reconcile',
    evidence: ['PR #18 https://github.com/jcc1997/agent-groups/pull/18', 'make check passed'],
    urls: [
      'https://github.com/jcc1997/agent-groups/pull/18',
      'https://preview.example.com/demo',
      'https://cdn.example.com/shot.png',
    ],
    images: ['https://cdn.example.com/shot.png'],
    prs: ['PR #18', 'https://github.com/jcc1997/agent-groups/pull/18'],
    shas: ['0123456789abcdef0123456789abcdef01234567'],
    checks: ['go test ./...', 'make check passed'],
    submittedAt: '2026-12-18T10:00:00Z',
    ageHours: 30,
    flags: ['leader_archived', 'duplicate', 'stale', 'evidence_mismatch'],
    supersedeCandidates: [],
    ...overrides,
  }
}

function stubQueueFetch(initial: AcceptanceListItem[]) {
  let list = [...initial]
  const calls: Array<{ url: string; method: string; body?: Record<string, unknown> }> = []
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    let body: Record<string, unknown> | undefined
    if (typeof init?.body === 'string') body = JSON.parse(init.body) as Record<string, unknown>
    calls.push({ url, method, body })
    if (method === 'GET' && url.startsWith('/api/v1/acceptances?')) {
      return jsonResponse(200, { ok: true, data: { acceptances: list, total: list.length, generatedAt: '2026-12-19T00:00:00Z' } })
    }
    const approve = url.match(/^\/api\/v1\/acceptances\/([^/]+)\/approve$/)
    if (method === 'POST' && approve) {
      const id = decodeURIComponent(approve[1])
      list = list.filter((entry) => entry.id !== id)
      return jsonResponse(200, {
        ok: true,
        data: {
          acceptance: { id, requirementId: 'req_a', leaderId: 'leader-a', roomId: 'room_a', round: 1, status: 'accepted' },
          requirement: { id: 'req_a', status: 'accepted', closedAt: '2026-12-19T00:00:00Z' },
          changed: true,
        },
      })
    }
    const reject = url.match(/^\/api\/v1\/acceptances\/([^/]+)\/reject$/)
    if (method === 'POST' && reject) {
      const id = decodeURIComponent(reject[1])
      if (!body?.reason) return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'rejection reason is required' } })
      list = list.filter((entry) => entry.id !== id)
      return jsonResponse(200, {
        ok: true,
        data: {
          acceptance: { id, requirementId: 'req_a', leaderId: 'leader-a', roomId: 'room_a', round: 1, status: 'rejected' },
          requirement: { id: 'req_a', status: 'open' },
          changed: true,
        },
      })
    }
    const supersede = url.match(/^\/api\/v1\/acceptances\/([^/]+)\/supersede$/)
    if (method === 'POST' && supersede) {
      const id = decodeURIComponent(supersede[1])
      if (!body?.reason) return jsonResponse(400, { ok: false, error: { code: 'BAD_ARG', message: 'supersede reason is required' } })
      list = list.filter((entry) => entry.id !== id)
      return jsonResponse(200, {
        ok: true,
        data: {
          acceptance: { id, requirementId: 'req_b', leaderId: 'leader-b', roomId: 'room_b', round: 1, status: 'superseded' },
          requirement: { id: 'req_b', status: 'cancelled', closedAt: '2026-12-19T00:00:00Z' },
          changed: true,
        },
      })
    }
    return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: 'not found' } })
  })
  vi.stubGlobal('fetch', fetchMock)
  return { calls, fetchMock }
}

describe('H1 acceptance queue (Boss 待验收)', () => {
  beforeEach(() => {
    vi.useRealTimers()
  })

  it('renders flags, links/images, PR/SHA/checks and keeps every pending card resolvable in place', async () => {
    const first = item({
      requirementIds: ['req_a', 'req_extra'],
      requirementTitles: ['对账页改造', '导出改造'],
    })
    const second = item({
      id: 'msg_b',
      requirementId: 'req_b',
      requirementTitle: '图片池改造',
      leaderId: 'leader-b',
      leaderName: '归档 leader B',
      leaderStatus: 'missing',
      roomId: 'room_b',
      evidence: [],
      urls: [],
      images: [],
      prs: [],
      shas: [],
      checks: [],
      ageHours: 3,
      flags: ['leader_missing', 'evidence_missing'],
      supersedeCandidates: [],
    })
    const { calls } = stubQueueFetch([first, second])
    const onNavigate = vi.fn()
    const wrapper = mount(AcceptancesPage, {
      props: { route: { name: 'acceptances' }, mobile: false, onNavigate },
      attachTo: document.body,
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="acceptances-page"]').text()).toContain('共 2 张待验收')
    const rows = wrapper.findAll('[data-testid="acceptance-queue-item"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].attributes('data-acceptance-id')).toBe('msg_a')
    expect(rows[0].text()).toContain('对账页改造')
    expect(rows[0].text()).toContain('验收 leader A')
    expect(rows[0].text()).toContain('已归档')
    expect(rows[0].text()).toContain('已等待 1 天 6 小时')
    expect(rows[0].get('[data-testid="acceptance-queue-flag-leader_archived"]').text()).toBe('Leader 已归档')
    expect(rows[0].get('[data-testid="acceptance-queue-flag-duplicate"]').text()).toBe('疑似重复')
    expect(rows[0].get('[data-testid="acceptance-queue-flag-stale"]').text()).toBe('滞留 / 过期')
    expect(rows[0].get('[data-testid="acceptance-queue-flag-evidence_mismatch"]').text()).toBe('证据重叠')
    // Links and parsed image preview, PR/SHA/check chips.
    const links = rows[0].findAll<HTMLAnchorElement>('[data-testid="acceptance-queue-link"]')
    expect(links.map((link) => link.attributes('href'))).toEqual([
      'https://github.com/jcc1997/agent-groups/pull/18',
      'https://preview.example.com/demo',
    ])
    const image = rows[0].get<HTMLImageElement>('[data-testid="acceptance-queue-image"]')
    expect(image.attributes('src')).toBe('https://cdn.example.com/shot.png')
    expect(rows[0].findAll('[data-testid="acceptance-queue-pr"]').map((node) => node.text())).toContain('PR #18')
    expect(rows[0].get('[data-testid="acceptance-queue-sha"]').text()).toBe('0123456789abcdef0123456789abcdef01234567')
    expect(rows[0].findAll('[data-testid="acceptance-queue-check"]').map((node) => node.text())).toContain('make check passed')

    // Second row: leader missing still has an enabled 通过 action (no blocked
    // "Leader 缺失" placeholder), and evidence_missing flag is visible.
    expect(rows[1].get('[data-testid="acceptance-queue-flag-leader_missing"]').text()).toBe('Leader 缺失')
    expect(rows[1].get('[data-testid="acceptance-queue-flag-evidence_missing"]').text()).toBe('缺少证据')
    expect(rows[1].get<HTMLButtonElement>('[data-testid="acceptance-queue-approve"]').element.disabled).toBe(false)
    // Acceptance rooms are gone from the UI: no 查看验收卡 deep-link button.
    expect(wrapper.find('[data-testid="acceptance-queue-open"]').exists()).toBe(false)
    // n:1: the queue lists every linked requirement.
    expect(rows[0].get('[data-testid="acceptance-queue-requirement-ids"]').text()).toContain('导出改造')
    // The queue is an inbox: it can jump to the leader-room conversation.
    await rows[0].get('[data-testid="acceptance-queue-open-room"]').trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/leaders/leader-a/direct')

    // Reject with required reason via the real confirm host → POST then refresh.
    const confirmWrapper = mount(ConfirmHost, { attachTo: document.body })
    await rows[0].get('[data-testid="acceptance-queue-reject"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(document.body.querySelector('[data-testid="confirm-dialog"]')).not.toBeNull()
    // Reject copy is roomless: it tells the Boss the Leader is notified, no
    // closed acceptance-room wording.
    const dialogText = document.body.querySelector('[data-testid="confirm-dialog"]')!.textContent ?? ''
    expect(dialogText).not.toContain('验收房间')
    expect(dialogText).toContain('Leader 会收到原因')
    const reason = document.body.querySelector<HTMLTextAreaElement>('[data-testid="acceptance-queue-reason"]')
    expect(reason).not.toBeNull()
    reason!.value = '移动端仍然溢出'
    reason!.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    document.body.querySelector<HTMLButtonElement>('[data-testid="acceptance-queue-confirm-reject"]')!.click()
    await flushPromises()
    const rejectCall = calls.find((call) => call.method === 'POST' && call.url.endsWith('/msg_a/reject'))
    expect(rejectCall?.body).toEqual({ reason: '移动端仍然溢出' })
    await nextTick()
    expect(wrapper.findAll('[data-testid="acceptance-queue-item"]')).toHaveLength(1)
    expect(wrapper.text()).not.toContain('对账页改造')
    confirmWrapper.unmount()
  })

  it('supersedes with a required reason and optional prefilled candidate requirement', async () => {
    const only = item({
      id: 'msg_b',
      requirementId: 'req_b',
      requirementTitle: '图片池改造',
      leaderId: 'leader-b',
      leaderName: '归档 leader B',
      leaderStatus: 'archived',
      roomId: 'room_b',
      evidence: [],
      urls: [],
      images: [],
      prs: [],
      shas: [],
      checks: [],
      flags: ['leader_archived', 'superseded_candidate'],
      supersedeCandidates: ['req_new'],
    })
    const { calls } = stubQueueFetch([only])
    const wrapper = mount(AcceptancesPage, {
      props: { route: { name: 'acceptances' }, mobile: true, onNavigate: vi.fn() },
      attachTo: document.body,
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="acceptance-queue-item"]').exists()).toBe(true)
    await wrapper.get('[data-testid="acceptance-queue-supersede"]').trigger('click')
    await nextTick()
    expect(document.body.querySelector('[data-testid="acceptance-supersede-dialog"]')).not.toBeNull()
    expect(document.body.querySelector<HTMLInputElement>('[data-testid="acceptance-supersede-by"]')?.value).toBe('req_new')
    const reason = document.body.querySelector<HTMLTextAreaElement>('[data-testid="acceptance-supersede-reason"]')!
    reason.value = '已由新图片池需求替代'
    reason.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    document.body.querySelector<HTMLButtonElement>('[data-testid="acceptance-supersede-submit"]')!.click()
    await flushPromises()
    const post = calls.find((call) => call.method === 'POST' && call.url.endsWith('/msg_b/supersede'))
    expect(post?.body).toEqual({ reason: '已由新图片池需求替代', supersededBy: 'req_new' })
    await nextTick()
    expect(document.body.querySelector('[data-testid="acceptance-supersede-dialog"]')).toBeNull()
    expect(wrapper.findAll('[data-testid="acceptance-queue-item"]')).toHaveLength(0)
    expect(wrapper.text()).toContain('没有待验收的卡片')
  })

  it('requires a supersede reason before sending and shows API errors inline', async () => {
    const only = item({ flags: [], supersedeCandidates: [] })
    const { calls } = stubQueueFetch([only])
    const wrapper = mount(AcceptancesPage, {
      props: { route: { name: 'acceptances' }, mobile: false, onNavigate: vi.fn() },
      attachTo: document.body,
    })
    await flushPromises()
    await wrapper.get('[data-testid="acceptance-queue-supersede"]').trigger('click')
    await nextTick()
    document.body.querySelector<HTMLButtonElement>('[data-testid="acceptance-supersede-submit"]')!.click()
    await flushPromises()
    expect(calls.some((call) => call.method === 'POST')).toBe(false)
    expect(document.body.querySelector('[data-testid="acceptance-supersede-error"]')?.textContent).toContain('请填写替代原因')
  })

  it('approves directly from the queue (confirm + optional note) and refreshes the pending list', async () => {
    const normal = item({ id: 'msg_a', requirementId: 'req_a' })
    const orphan = item({
      id: 'msg_b',
      requirementId: 'req_b',
      requirementTitle: '孤儿需求',
      leaderId: 'leader-gone',
      leaderName: 'leader-gone',
      leaderStatus: 'missing',
      roomId: 'room_gone',
      roomStatus: 'missing',
      evidence: [],
      urls: [],
      images: [],
      prs: [],
      shas: [],
      checks: [],
      flags: ['leader_missing', 'stale'],
      supersedeCandidates: [],
    })
    const { calls } = stubQueueFetch([normal, orphan])
    const wrapper = mount(AcceptancesPage, {
      props: { route: { name: 'acceptances' }, mobile: false, onNavigate: vi.fn() },
      attachTo: document.body,
    })
    await flushPromises()
    const confirmWrapper = mount(ConfirmHost, { attachTo: document.body })

    // The missing-leader card can be approved: no room / no member needed.
    const orphanRow = wrapper.get('[data-testid="acceptance-queue-item"][data-acceptance-id="msg_b"]')
    await orphanRow.get('[data-testid="acceptance-queue-approve"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(document.body.querySelector('[data-testid="confirm-dialog"]')).not.toBeNull()
    const note = document.body.querySelector<HTMLTextAreaElement>('[data-testid="acceptance-queue-approve-note"]')
    expect(note).not.toBeNull()
    note!.value = '孤儿卡也通过'
    note!.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    document.body.querySelector<HTMLButtonElement>('[data-testid="acceptance-queue-confirm-approve"]')!.click()
    await flushPromises()
    const approveCall = calls.find((call) => call.method === 'POST' && call.url.endsWith('/msg_b/approve'))
    expect(approveCall?.body).toEqual({ note: '孤儿卡也通过' })
    await nextTick()
    expect(wrapper.findAll('[data-testid="acceptance-queue-item"]')).toHaveLength(1)
    expect(wrapper.text()).not.toContain('孤儿需求')
    expect(wrapper.text()).toContain('共 1 张待验收')

    // Remaining normal card: empty note sends {} and the pending list empties.
    await wrapper.get('[data-testid="acceptance-queue-approve"]').trigger('click')
    await flushPromises()
    await nextTick()
    document.body.querySelector<HTMLButtonElement>('[data-testid="acceptance-queue-confirm-approve"]')!.click()
    await flushPromises()
    const secondApprove = calls.filter((call) => call.method === 'POST' && call.url.endsWith('/approve'))
    expect(secondApprove).toHaveLength(2)
    expect(secondApprove[1].url).toContain('/msg_a/approve')
    expect(secondApprove[1].body).toEqual({})
    await nextTick()
    expect(wrapper.findAll('[data-testid="acceptance-queue-item"]')).toHaveLength(0)
    expect(wrapper.text()).toContain('没有待验收的卡片')
    confirmWrapper.unmount()
  })

  it('shared nav exposes 待验收 and legacy acceptance URLs resolve to the direct Leader room', () => {
    expect(navItems).toContainEqual({ id: 'acceptances', label: '待验收', icon: 'acceptance', path: '/acceptances' })
    const route = viewRouteFromRouter({ name: 'acceptances', params: {}, query: {} })
    expect(route).toEqual({ name: 'acceptances' })
    expect(routePath(route)).toBe('/acceptances')
    expect(routeMeta(route).section).toBe('acceptances')
    expect(routeMeta(route).view).toBe('root')

    const legacy = viewRouteFromRouter({ name: 'leader-acceptance', params: { leaderId: 'leader-a' }, query: { room: 'room_x' } })
    expect(legacy).toEqual({ name: 'leader', leaderId: 'leader-a', room: 'direct' })
    expect(routePath(legacy)).toBe('/leaders/leader-a/direct')
    // Even a stale route-shaped acceptance room only maps to the direct room.
    expect(routePath({ name: 'leader', leaderId: 'leader-a', room: 'acceptance' })).toBe('/leaders/leader-a/direct')
    // The Leader workspace exposes no acceptance tab even when legacy data has one.
    const withAcceptance = { id: 'leader-a', acceptance: { summary: 'old' } } as unknown as Leader
    expect(roomsForLeader(withAcceptance)).toEqual(['direct'])
  })

  it('acceptance card renders withdrawn / superseded derived statuses', () => {
    const base = {
      kind: 'acceptance' as const,
      id: 'msg_x',
      title: '验收：对账页改造',
      summary: '完成',
      round: 1,
      requirementId: 'req_a',
    }
    const withdrawn = mount(AcceptanceCard, { props: { card: { ...base, status: 'withdrawn' } } })
    expect(withdrawn.attributes('data-status')).toBe('withdrawn')
    expect(withdrawn.text()).toContain('已关闭')
    expect(withdrawn.find('[data-testid="acceptance-accept"]').exists()).toBe(false)
    const superseded = mount(AcceptanceCard, { props: { card: { ...base, status: 'superseded' } } })
    expect(superseded.attributes('data-status')).toBe('superseded')
    expect(superseded.text()).toContain('已替代')
    expect(superseded.find('[data-testid="acceptance-reject"]').exists()).toBe(false)
  })
})
