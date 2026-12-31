import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { MessageView as ViewChatMessage } from '../../src/types'
import { normalizeMessage, sendRequestDecision } from '../../src/api/rooms'
import type { DecisionState, MessageContentObject, RequestState } from '../../src/api/types'
import DecisionCard from '../../src/components/room/DecisionCard.vue'
import RequestCard from '../../src/components/room/RequestCard.vue'
import DesktopLeaderPage from '../../src/components/leader/DesktopLeaderPage.vue'
import { resetDraftCacheForTests } from '../../src/lib/drafts'
import { resetOutboxCacheForTests } from '../../src/lib/outbox'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageContent from '../../src/components/ui/MessageContent.vue'
import { useRoomsStore } from '../../src/stores/rooms'
import router from '../../src/router'

const TODAY = new Date()
TODAY.setHours(15, 52, 0, 0)
const TODAY_ISO = TODAY.toISOString()

function timestampAt(hours: number, minutes: number): { iso: string; hhmm: string } {
  const date = new Date()
  date.setHours(hours, minutes, 0, 0)
  const hhmm = `${String(hours).padStart(2, '0')}:${String(minutes).padStart(2, '0')}`
  return { iso: date.toISOString(), hhmm }
}

function envelope(payload: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}
function ok(data: unknown): Response {
  return envelope({ ok: true, data })
}
function fail(status: number, error: Record<string, unknown>): Response {
  return envelope({ ok: false, error }, status)
}

const actorLeader = { id: 'leader-1', name: '小周', role: 'leader' }
const actorBoss = { id: 'boss', name: 'Boss', role: 'boss', isBoss: true }

function decisionMessage(over: Record<string, unknown> = {}) {
  return {
    id: 'dec-1',
    seq: 2,
    author: 'cos',
    authorKind: 'cos',
    kind: 'text',
    content: [{ type: 'decision', request: 'req-1', approve: true }],
    decisions: [
      {
        request: 'req-1',
        kind: 'handback',
        title: '#32 断网提示',
        url: '/projects/p1/issues/issue-32',
        approve: true,
        decidedBy: actorLeader,
      },
    ],
    createdAt: TODAY_ISO,
    ...over,
  }
}

function mockFetch(onPost?: (body: Record<string, unknown>, callIndex: number) => Response | Promise<Response>) {
  let postCalls = 0
  const fetchMock = vi.fn(async (input: string | URL, init?: RequestInit) => {
    const url = String(input)
    if (url.includes('/messages') && init?.method === 'POST') {
      postCalls += 1
      const body = JSON.parse(String(init.body ?? '{}')) as Record<string, unknown>
      if (onPost) return onPost(body, postCalls)
      return ok({ message: decisionMessage() })
    }
    if (url.includes('/api/v1/projects/p1')) {
      return ok({
        project: { id: 'p1', name: '项目', status: 'active' },
        issues: [{ id: 'issue-32', title: '断网提示', status: 'open', projectId: 'p1' }],
      })
    }
    if (url.includes('/api/v1/projects/p3') || url.includes('/api/v1/projects/p4')) {
      return ok({ project: { id: 'p3', name: '项目', status: 'active' }, issues: [] })
    }
    if (url.includes('/api/v1/issues/issue-32')) {
      return ok({
        issue: { id: 'issue-32', title: '断网提示', status: 'open', projectId: 'p1' },
        tasks: [{ id: 'task-42', title: '处理联网提示', status: 'in_progress', issueId: 'issue-32' }],
      })
    }
    return ok({})
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

function requestPart(over: Partial<MessageContentObject> = {}): MessageContentObject {
  return {
    type: 'request',
    kind: 'handback',
    url: '/projects/p1/issues/issue-32',
    body: Array.from({ length: 10 }, (_, i) => `line ${i + 1}`).join('\n'),
    ...over,
  }
}

function pendingState(over: Partial<RequestState> = {}): RequestState {
  return { status: 'pending', pendingWith: actorLeader, ...over }
}

function mountRequest(props: Record<string, unknown> = {}) {
  return mount(RequestCard, {
    attachTo: document.body,
    props: {
      part: requestPart(),
      state: pendingState(),
      requestMessageId: 'req-1',
      roomId: 'room-1',
      ...props,
    },
  })
}

function postBodies(fetchMock: ReturnType<typeof mockFetch>): Record<string, unknown>[] {
  return fetchMock.mock.calls
    .filter(([url, init]) => String(url).includes('/messages') && (init as RequestInit | undefined)?.method === 'POST')
    .map(([, init]) => JSON.parse(String((init as RequestInit).body)) as Record<string, unknown>)
}

describe('T5 request/decision normalization and decision API', () => {
  it('normalizes requests and decisions projections from server JSON', () => {
    const msg = normalizeMessage({
      id: 'req-1',
      seq: 1,
      authorId: 'leader-1',
      authorKind: 'leader',
      kind: 'text',
      content: [{ type: 'request', kind: 'handback', body: '请确认' }],
      requests: [
        {
          status: 'approved',
          decidedBy: { id: 'boss', name: 'Boss', role: 'boss', isBoss: true },
          decidedAt: TODAY_ISO,
          decisionMessageId: 'dec-1',
          reason: '同意',
          result: { label: 'task 已完成', refId: 'task_42', url: 'https://example.com/task/42' },
        },
      ],
      decisions: [
        {
          request: 'req-1',
          kind: 'handback',
          title: '#32 断网提示',
          url: '/projects/p1/issues/issue-32',
          approve: true,
          decidedBy: { id: 'leader-1', name: '小周', role: 'leader' },
        },
      ],
    })
    expect(msg.requests?.[0]).toEqual({
      status: 'approved',
      decidedBy: { id: 'boss', name: 'Boss', role: 'boss', isBoss: true },
      decidedAt: TODAY_ISO,
      decisionMessageId: 'dec-1',
      reason: '同意',
      result: { label: 'task 已完成', refId: 'task_42', url: 'https://example.com/task/42' },
    })
    expect(msg.decisions?.[0]).toEqual({
      request: 'req-1',
      kind: 'handback',
      title: '#32 断网提示',
      url: '/projects/p1/issues/issue-32',
      approve: true,
      decidedBy: { id: 'leader-1', name: '小周', role: 'leader' },
    })
  })

  it('sendRequestDecision posts a decision content part and optional rejection reason', async () => {
    const fetchMock = vi.fn(async () => ok({ message: decisionMessage() }))
    vi.stubGlobal('fetch', fetchMock)
    await sendRequestDecision('room-1', {
      request: 'req-1',
      approve: true,
      clientRequestId: 'c-1',
    })
    await sendRequestDecision('room-1', {
      request: 'req-1',
      approve: false,
      reason: '请补充',
      clientRequestId: 'c-2',
    })
    const bodies = fetchMock.mock.calls.map(([, init]) => JSON.parse(String((init as RequestInit).body)))
    expect(bodies[0]).toEqual({
      kind: 'text',
      content: [{ type: 'decision', request: 'req-1', approve: true }],
      clientRequestId: 'c-1',
    })
    expect(bodies[0]!.data).toBeUndefined()
    expect(bodies[0]!.text).toBeUndefined()
    expect(bodies[1]).toEqual({
      kind: 'text',
      content: [{ type: 'decision', request: 'req-1', approve: false }, '请补充'],
      clientRequestId: 'c-2',
    })
  })
})

describe('rooms.decideRequest store integration', () => {
  function seedRequest() {
    const rooms = useRoomsStore()
    rooms.applyIncomingMessage({
      roomId: 'room-1',
      message: {
        id: 'req-1',
        seq: 1,
        author: 'leader-1',
        authorKind: 'leader',
        kind: 'text',
        content: [{ type: 'request', kind: 'handback', body: '请确认' }],
        requests: [pendingState()],
      },
    })
    return rooms
  }

  it('merges the returned decision message and updates the request projection', async () => {
    const fetchMock = mockFetch(() =>
      ok({
        message: decisionMessage({
          content: [{ type: 'decision', request: 'req-1', approve: true }, '同意'],
          decisions: [
            {
              request: 'req-1',
              kind: 'handback',
              title: '#32 断网提示',
              url: '/projects/p1/issues/issue-32',
              approve: true,
              decidedBy: actorLeader,
            },
          ],
        }),
      }),
    )
    const rooms = seedRequest()
    const out = await rooms.decideRequest('room-1', { request: 'req-1', approve: true })

    expect(out.error).toBeUndefined()
    expect(out.message?.id).toBe('dec-1')
    expect(out.state?.status).toBe('approved')
    expect(out.state?.decidedBy).toEqual(actorLeader)
    const bodies = postBodies(fetchMock as never)
    expect(bodies[0]?.content).toEqual([{ type: 'decision', request: 'req-1', approve: true }])
    expect(typeof bodies[0]?.clientRequestId).toBe('string')
    expect(rooms.messagesOf('room-1').map((m) => m.id)).toEqual(['req-1', 'dec-1'])
    expect(rooms.messagesOf('room-1')[0]?.requests?.[0]).toMatchObject({
      status: 'approved',
      decidedBy: actorLeader,
      decisionMessageId: 'dec-1',
    })
    expect(rooms.messagesOf('room-1')[0]?.requests?.[0]?.pendingWith).toBeUndefined()
  })

  it('maps 409 details.actual into the request projection and returns actual', async () => {
    mockFetch(() =>
      fail(409, {
        code: 'CONFLICT',
        message: 'request req-1 has already been approved',
        details: {
          requestId: 'req-1',
          actual: {
            status: 'approved',
            approve: true,
            decidedBy: actorLeader,
            decidedAt: TODAY_ISO,
            decisionMessageId: 'dec-9',
            reason: '同意',
          },
        },
      }),
    )
    const rooms = seedRequest()
    const out = await rooms.decideRequest('room-1', { request: 'req-1', approve: true })

    expect(out.code).toBe('CONFLICT')
    expect(out.error).toContain('already been approved')
    expect(out.actual).toMatchObject({
      status: 'approved',
      decidedBy: actorLeader,
      decidedAt: TODAY_ISO,
      decisionMessageId: 'dec-9',
      reason: '同意',
    })
    expect((out.actual as RequestState & { approve?: boolean })?.approve).toBe(true)
    const state = rooms.messagesOf('room-1')[0]?.requests?.[0]
    expect(state?.status).toBe('approved')
    expect(state?.decisionMessageId).toBe('dec-9')
    expect(state?.pendingWith).toBeUndefined()
  })

  it('applies message.updated to replace request projections with the server state', async () => {
    const rooms = seedRequest()
    rooms.applyIncomingMessage(
      {
        roomId: 'room-1',
        message: {
          id: 'req-1',
          seq: 1,
          author: 'leader-1',
          authorKind: 'leader',
          kind: 'text',
          content: [{ type: 'request', kind: 'handback', body: '请确认' }],
          requests: [
            {
              status: 'approved',
              decidedBy: actorLeader,
              decidedAt: TODAY_ISO,
              decisionMessageId: 'dec-1',
              result: { label: 'task 已完成' },
            },
          ],
        },
      },
      { countUnread: false },
    )
    const state = rooms.messagesOf('room-1')[0]?.requests?.[0]
    expect(state?.status).toBe('approved')
    expect(state?.pendingWith).toBeUndefined()
    expect(state?.result?.label).toBe('task 已完成')
  })

  it('applies a withdrawn message.updated projection and clears pendingWith', () => {
    const rooms = seedRequest()
    expect(rooms.messagesOf('room-1')[0]?.requests?.[0]?.status).toBe('pending')
    rooms.applyIncomingMessage(
      {
        roomId: 'room-1',
        message: {
          id: 'req-1',
          seq: 1,
          author: 'leader-1',
          authorKind: 'leader',
          kind: 'text',
          content: [{ type: 'request', kind: 'handback', body: '请确认' }],
          requests: [{ status: 'withdrawn' }],
        },
      },
      { countUnread: false },
    )
    const state = rooms.messagesOf('room-1')[0]?.requests?.[0]
    expect(state?.status).toBe('withdrawn')
    expect(state?.pendingWith).toBeUndefined()
    expect(state?.decidedBy).toBeUndefined()
  })
})

describe('RequestCard pending state and actions', () => {
  beforeEach(() => {
    mockFetch()
  })

  it('shows the copper pending card, waiting actor, resolved title and 8-line fold', async () => {
    const wrapper = mountRequest()
    await flushPromises()
    const card = wrapper.get('[data-testid="request-card"]')
    expect(card.attributes('data-request-status')).toBe('pending')
    expect(card.classes()).toContain('request-card--pending')
    expect(wrapper.get('[data-testid="request-kind"]').text()).toBe('HANDBACK')
    expect(wrapper.get('[data-testid="request-waiting"]').text()).toBe('等小周批')
    expect(wrapper.find('[data-testid="request-title"]').text()).toContain('#32 断网提示')
    expect(wrapper.get('[data-testid="request-body"]').text()).toContain('line 1')
    expect(wrapper.get('[data-testid="request-body"]').text()).not.toContain('line 9')
    expect(wrapper.get('[data-testid="request-body-toggle"]').text()).toBe('展开全文')
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="request-reject"]').exists()).toBe(true)

    await wrapper.get('[data-testid="request-body-toggle"]').trigger('click')
    expect(wrapper.get('[data-testid="request-body"]').text()).toContain('line 10')
    expect(wrapper.get('[data-testid="request-body-toggle"]').text()).toBe('收起')
  })

  it('opens an in-app request title in the current window via router.push (#119)', async () => {
    const push = vi.spyOn(router, 'push').mockResolvedValue(undefined as never)
    const openSpy = vi.spyOn(window, 'open')
    const wrapper = mountRequest()
    await flushPromises()
    const link = wrapper.get('[data-testid="request-title"]')
    expect(link.attributes('href')).toBe('/projects/p1/issues/issue-32')
    expect(link.attributes('target')).toBeUndefined()
    expect(link.attributes('rel')).toBeUndefined()
    await link.trigger('click')
    expect(push).toHaveBeenCalledWith('/projects/p1/issues/issue-32')
    expect(openSpy).not.toHaveBeenCalled()
    push.mockRestore()
    openSpy.mockRestore()
  })

  it('keeps external request titles opening in a new tab (#119)', async () => {
    const wrapper = mountRequest({ part: requestPart({ url: 'https://example.com/request-doc' }) })
    await flushPromises()
    const link = wrapper.get('[data-testid="request-title"]')
    expect(link.attributes('href')).toBe('https://example.com/request-doc')
    expect(link.attributes('target')).toBe('_blank')
    expect(link.attributes('rel')).toBe('noopener noreferrer')
  })

  it('uses 等 CoS 批 / FINAL ROLLUP and folds only after line 8', async () => {
    const wrapper = mountRequest({
      part: requestPart({ kind: 'final_rollup', url: '', body: '第一行\n第二行\n第三行\n第四行\n第五行\n第六行\n第七行\n第八行\n第九行' }),
      state: pendingState({ pendingWith: { id: 'cos', name: 'CoS', role: 'cos' } }),
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="request-kind"]').text()).toBe('FINAL ROLLUP')
    expect(wrapper.get('[data-testid="request-waiting"]').text()).toBe('等 CoS 批')
    expect(wrapper.get('[data-testid="request-body"]').text()).toContain('第八行')
    expect(wrapper.get('[data-testid="request-body"]').text()).not.toContain('第九行')
  })

  it('approves directly, shows 正在通过…, sends exact body, and collapses into 小周通过了', async () => {
    let release!: (response: Response) => void
    const fetchMock = mockFetch(() => new Promise<Response>((resolve) => { release = resolve }))
    const wrapper = mountRequest()
    await flushPromises()

    await wrapper.get('[data-testid="request-approve"]').trigger('click')
    await flushPromises()
    const approve = wrapper.get('[data-testid="request-approve"]')
    expect(approve.text()).toBe('正在通过…')
    expect(approve.attributes('disabled')).toBeDefined()

    const body = postBodies(fetchMock as never)[0]!
    expect(body.content).toEqual([{ type: 'decision', request: 'req-1', approve: true }])
    expect(body.kind).toBe('text')
    expect(body.data).toBeUndefined()
    expect(body.text).toBeUndefined()
    expect(typeof body.clientRequestId).toBe('string')

    release(ok({ message: decisionMessage() }))
    await flushPromises()
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="request-card"]').attributes('data-request-status')).toBe('approved')
    expect(wrapper.get('[data-testid="request-decided-by"]').text()).toBe('小周通过了')
    expect(wrapper.get('[data-testid="request-decided-at"]').text()).toBe('15:52')
    expect(wrapper.get('[data-testid="request-card"]').text()).toContain('✓')
    expect(wrapper.get('[data-testid="request-card"]').text()).toContain('小周通过了')

    // Expand still shows the full body.
    await wrapper.get('[data-testid="request-summary"]').trigger('click')
    expect(wrapper.get('[data-testid="request-detail"]').text()).toContain('line 10')
  })

  it('shows Boss 通过了 for a Boss decision and renders result.label (with link)', async () => {
    mockFetch(() =>
      ok({
        message: decisionMessage({
          decisions: [
            {
              request: 'req-1',
              kind: 'handback',
              title: '#32 断网提示',
              url: '/projects/p1/issues/issue-32',
              approve: true,
              decidedBy: actorBoss,
            },
          ],
        }),
      }),
    )
    const wrapper = mountRequest()
    await flushPromises()
    await wrapper.get('[data-testid="request-approve"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="request-decided-by"]').text()).toBe('Boss 通过了')

    await wrapper.setProps({
      state: {
        status: 'approved',
        decidedBy: actorLeader,
        decidedAt: TODAY_ISO,
        result: { label: 'task 已完成', url: 'https://example.com/task/42' },
      } satisfies RequestState,
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="request-result"]').text()).toContain('task 已完成')
    const link = wrapper.get('[data-testid="request-result-link"]')
    expect(link.attributes('href')).toBe('https://example.com/task/42')
    expect(link.attributes('target')).toBe('_blank')
  })

  it('rejects with an inline reason form, requires non-empty text, then collapses to 没通过 + reason', async () => {
    let release!: (response: Response) => void
    const fetchMock = mockFetch(() => new Promise<Response>((resolve) => { release = resolve }))
    const wrapper = mountRequest()
    await flushPromises()

    await wrapper.get('[data-testid="request-reject"]').trigger('click')
    const textarea = wrapper.get('[data-testid="request-reject-reason"]')
    expect(textarea.attributes('placeholder')).toBe('哪里不行、要改成什么样…')
    const submit = wrapper.get('[data-testid="request-reject-submit"]')
    expect(submit.text()).toBe('发回去')
    expect(submit.attributes('disabled')).toBeDefined()

    await textarea.setValue('   ')
    expect(wrapper.get('[data-testid="request-reject-submit"]').attributes('disabled')).toBeDefined()
    await textarea.setValue('横屏时提示被挡住了')
    expect(wrapper.get('[data-testid="request-reject-submit"]').attributes('disabled')).toBeUndefined()

    await wrapper.get('[data-testid="request-reject-submit"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="request-reject-submit"]').text()).toBe('正在发回…')
    const body = postBodies(fetchMock as never)[0]!
    expect(body.content).toEqual([
      { type: 'decision', request: 'req-1', approve: false },
      '横屏时提示被挡住了',
    ])
    expect(body.kind).toBe('text')

    release(
      ok({
        message: decisionMessage({
          content: [
            { type: 'decision', request: 'req-1', approve: false },
            '横屏时提示被挡住了',
          ],
          decisions: [
            {
              request: 'req-1',
              kind: 'handback',
              title: '#32 断网提示',
              url: '/projects/p1/issues/issue-32',
              approve: false,
              decidedBy: actorLeader,
            },
          ],
        }),
      }),
    )
    await flushPromises()
    const card = wrapper.get('[data-testid="request-card"]')
    expect(card.attributes('data-request-status')).toBe('rejected')
    expect(card.text()).toContain('✕')
    expect(card.text()).toContain('小周没通过')
    expect(card.text()).toContain('横屏时提示被挡住了')
    expect(wrapper.get('[data-testid="request-decided-at"]').text()).toBe('15:52')
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(false)
  })

  it('cancels the rejection form without posting', async () => {
    const fetchMock = mockFetch()
    const wrapper = mountRequest()
    await flushPromises()
    await wrapper.get('[data-testid="request-reject"]').trigger('click')
    await wrapper.get('[data-testid="request-reject-cancel"]').trigger('click')
    expect(wrapper.find('[data-testid="request-reject-reason"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(true)
    expect(postBodies(fetchMock as never)).toHaveLength(0)
  })

  it('restores buttons and shows error + retry on a failed approval; retry succeeds', async () => {
    const fetchMock = mockFetch((_body, call) => {
      if (call === 1) return fail(500, { code: 'INTERNAL', message: 'hub 暂时出错' })
      return ok({ message: decisionMessage() })
    })
    const wrapper = mountRequest()
    await flushPromises()
    await wrapper.get('[data-testid="request-approve"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="request-approve"]').text()).toBe('通过')
    expect(wrapper.get('[data-testid="request-approve"]').attributes('disabled')).toBeUndefined()
    expect(wrapper.get('[data-testid="request-error"]').text()).toContain('hub 暂时出错')
    expect(wrapper.find('[data-testid="request-retry"]').exists()).toBe(true)

    await wrapper.get('[data-testid="request-retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="request-card"]').attributes('data-request-status')).toBe('approved')
    const posts = postBodies(fetchMock as never)
    expect(posts).toHaveLength(2)
    expect(posts[1]?.clientRequestId).toBe(posts[0]?.clientRequestId)
  })

  it('keeps the rejection input on failure and retries it', async () => {
    const fetchMock = mockFetch((_body, call) => {
      if (call === 1) return fail(500, { code: 'INTERNAL', message: '发回失败' })
      return ok({
        message: decisionMessage({
          content: [{ type: 'decision', request: 'req-1', approve: false }, '要改'],
          decisions: [
            {
              request: 'req-1',
              kind: 'handback',
              title: '#32 断网提示',
              approve: false,
              decidedBy: actorLeader,
            },
          ],
        }),
      })
    })
    const wrapper = mountRequest()
    await flushPromises()
    await wrapper.get('[data-testid="request-reject"]').trigger('click')
    await wrapper.get('[data-testid="request-reject-reason"]').setValue('要改')
    await wrapper.get('[data-testid="request-reject-submit"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="request-error"]').text()).toContain('发回失败')
    expect((wrapper.get('[data-testid="request-reject-reason"]').element as HTMLTextAreaElement).value).toBe('要改')
    await wrapper.get('[data-testid="request-retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="request-card"]').attributes('data-request-status')).toBe('rejected')
    expect(postBodies(fetchMock as never)).toHaveLength(2)
  })

  it('handles a 409 conflict by applying details.actual and showing who already passed it', async () => {
    mockFetch(() =>
      fail(409, {
        code: 'CONFLICT',
        message: 'request req-1 has already been approved',
        details: {
          requestId: 'req-1',
          actual: {
            status: 'approved',
            approve: true,
            decidedBy: actorLeader,
            decidedAt: TODAY_ISO,
            decisionMessageId: 'dec-9',
          },
        },
      }),
    )
    const wrapper = mountRequest()
    await flushPromises()
    await wrapper.get('[data-testid="request-approve"]').trigger('click')
    await flushPromises()
    const card = wrapper.get('[data-testid="request-card"]')
    expect(card.attributes('data-request-status')).toBe('approved')
    expect(wrapper.get('[data-testid="request-notice"]').text()).toBe('小周已经通过了')
    expect(wrapper.get('[data-testid="request-decided-by"]').text()).toBe('小周通过了')
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(false)
  })

  it('renders withdrawn as 不用批了 with no action buttons and expandable body', async () => {
    const wrapper = mountRequest({ state: { status: 'withdrawn' } })
    await flushPromises()
    expect(wrapper.get('[data-testid="request-withdrawn"]').text()).toBe('不用批了')
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="request-reject"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('line 10')
    await wrapper.get('[data-testid="request-summary"]').trigger('click')
    expect(wrapper.get('[data-testid="request-detail"]').text()).toContain('line 10')
  })

  it('turns a pending card into 不用批了 when the server state becomes withdrawn', async () => {
    const wrapper = mountRequest()
    await flushPromises()
    expect(wrapper.get('[data-testid="request-card"]').attributes('data-request-status')).toBe('pending')
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="request-waiting"]').exists()).toBe(true)

    await wrapper.setProps({ state: { status: 'withdrawn' } })
    await flushPromises()
    expect(wrapper.get('[data-testid="request-card"]').attributes('data-request-status')).toBe('withdrawn')
    expect(wrapper.get('[data-testid="request-withdrawn"]').text()).toBe('不用批了')
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="request-reject"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="request-waiting"]').exists()).toBe(false)
    await wrapper.get('[data-testid="request-summary"]').trigger('click')
    expect(wrapper.get('[data-testid="request-detail"]').text()).toContain('line 10')
  })

  it('renders superseded as 已关闭 with no action buttons and expandable body', async () => {
    const wrapper = mountRequest({ state: { status: 'superseded' } })
    await flushPromises()
    expect(wrapper.get('[data-testid="request-card"]').attributes('data-request-status')).toBe('superseded')
    expect(wrapper.get('[data-testid="request-withdrawn"]').text()).toBe('已关闭')
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="request-reject"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="request-waiting"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('line 10')
    await wrapper.get('[data-testid="request-summary"]').trigger('click')
    expect(wrapper.get('[data-testid="request-detail"]').text()).toContain('line 10')
  })
})

describe('RequestCard decided/withdrawn summary line (issue #40)', () => {
  beforeEach(() => {
    mockFetch()
  })

  function requestCardSource(): string {
    return readFileSync(resolve(process.cwd(), 'src/components/room/RequestCard.vue'), 'utf8')
  }

  function cssRule(source: string, selector: string): string {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    return source.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))?.[1] ?? ''
  }

  function summaryChildClasses(wrapper: ReturnType<typeof mountRequest>): string[] {
    return Array.from(wrapper.get('[data-testid="request-summary"]').element.children).map(
      (node) => (node as HTMLElement).className,
    )
  }

  it('keeps the approved summary line single-line: non-shrinking kind/meta + ellipsized title', async () => {
    const longTitle = '这是一个非常非常长的标题用来验证截断不会把 kind 或 meta 挤成竖排'
    const wrapper = mountRequest({
      part: requestPart({ url: '', body: `${longTitle}\n第二行正文` }),
      state: {
        status: 'approved',
        decidedBy: actorBoss,
        decidedAt: TODAY_ISO,
        result: { label: 'task 已完成' },
      },
    })
    await flushPromises()

    const summary = wrapper.get('[data-testid="request-summary"]')
    expect(summary.element.tagName).toBe('BUTTON')
    expect(summary.classes()).toContain('request-decided-line')
    expect(summaryChildClasses(wrapper)).toEqual([
      'request-verdict',
      'request-kind',
      'request-title',
      'request-decided-meta',
      'request-chevron',
    ])
    expect(summary.get('[data-testid="request-kind"]').text()).toBe('HANDBACK')
    expect(summary.get('[data-testid="request-title"]').text()).toBe(longTitle)
    expect(summary.get('[data-testid="request-decided-by"]').text()).toBe('Boss 通过了')
    expect(summary.get('[data-testid="request-decided-at"]').text()).toBe('15:52')

    // Expand still exposes the full body.
    await summary.trigger('click')
    expect(wrapper.get('[data-testid="request-detail"]').text()).toContain('第二行正文')

    // Layout invariants that keep the line single-line at ~320px: the title is
    // the only flexible child (min-width: 0 + ellipsis) while verdict/kind/meta/
    // chevron keep their intrinsic width and never wrap.
    const source = requestCardSource()
    const line = cssRule(source, '.request-decided-line')
    expect(line).toMatch(/display:\s*flex/)
    expect(line).toMatch(/min-width:\s*0/)
    expect(line).toMatch(/overflow:\s*hidden/)
    const kind = cssRule(source, '.request-kind')
    expect(kind).toMatch(/white-space:\s*nowrap/)
    expect(kind).toMatch(/flex:\s*0 0 auto/)
    const meta = cssRule(source, '.request-decided-meta')
    expect(meta).toMatch(/white-space:\s*nowrap/)
    expect(meta).toMatch(/flex:\s*0 0 auto/)
    const title = cssRule(source, '.request-title')
    expect(title).toMatch(/min-width:\s*0/)
    expect(title).toMatch(/overflow:\s*hidden/)
    expect(title).toMatch(/text-overflow:\s*ellipsis/)
    expect(title).toMatch(/white-space:\s*nowrap/)
    const decidedTitle = cssRule(source, '.request-decided-line .request-title')
    expect(decidedTitle).toMatch(/flex:\s*1 1 auto/)
    expect(decidedTitle).toMatch(/display:\s*block/)
    expect(cssRule(source, '.request-verdict')).toMatch(/flex:\s*0 0 auto/)
    expect(cssRule(source, '.request-chevron')).toMatch(/flex:\s*0 0 auto/)
  })

  it('keeps the rejected summary line single-line and still exposes reason and body on expand', async () => {
    const wrapper = mountRequest({
      part: requestPart({ url: '', body: '被拒绝的卡片正文\n更多细节' }),
      state: {
        status: 'rejected',
        decidedBy: actorLeader,
        decidedAt: TODAY_ISO,
        reason: '横屏时提示被挡住了',
      },
    })
    await flushPromises()

    const summary = wrapper.get('[data-testid="request-summary"]')
    expect(summary.classes()).toContain('request-decided-line')
    expect(summaryChildClasses(wrapper)).toEqual([
      'request-verdict',
      'request-kind',
      'request-title',
      'request-decided-meta',
      'request-chevron',
    ])
    expect(summary.text()).toContain('✕')
    expect(summary.get('[data-testid="request-decided-by"]').text()).toBe('小周没通过')
    expect(wrapper.get('[data-testid="request-reason"]').text()).toBe('横屏时提示被挡住了')
    expect(wrapper.find('[data-testid="request-detail"]').exists()).toBe(false)

    await summary.trigger('click')
    expect(wrapper.get('[data-testid="request-detail"]').text()).toContain('更多细节')
    expect(wrapper.get('[data-testid="request-detail-reason"]').text()).toBe('横屏时提示被挡住了')
  })

  it('keeps the withdrawn summary label non-shrinking and single-line', async () => {
    const wrapper = mountRequest({
      part: requestPart({ url: '', body: '已撤回的请求正文' }),
      state: { status: 'withdrawn' },
    })
    await flushPromises()

    const summary = wrapper.get('[data-testid="request-summary"]')
    expect(summary.classes()).toContain('request-withdrawn-line')
    expect(summaryChildClasses(wrapper)).toEqual([
      'request-withdrawn-label',
      'request-kind',
      'request-title',
      'request-chevron',
    ])
    const label = cssRule(requestCardSource(), '.request-withdrawn-label')
    expect(label).toMatch(/white-space:\s*nowrap/)
    expect(label).toMatch(/flex:\s*0 0 auto/)
  })
})

describe('DecisionCard small approval card', () => {
  const decision: DecisionState = {
    request: 'req-1',
    kind: 'handback',
    title: '#32 断网提示',
    url: '/projects/p1/issues/issue-32',
    approve: false,
    decidedBy: actorLeader,
  }

  it('renders ✓/✕ + kind + title from decisions projection', async () => {
    const wrapper = mount(DecisionCard, { props: { decision, messageId: 'dec-1', roomId: 'room-1' } })
    const card = wrapper.get('[data-testid="decision-card"]')
    expect(card.text()).toContain('✕ 没通过')
    expect(card.classes()).toContain('approval-decision-card')
    expect(wrapper.get('[data-testid="decision-card"]').attributes('data-approve')).toBe('false')
    expect(card.text()).toContain('HANDBACK')
    expect(card.text()).toContain('#32 断网提示')
    expect(card.text()).toContain('›')

    await wrapper.setProps({ decision: { ...decision, approve: true } })
    expect(wrapper.get('[data-testid="decision-card"]').text()).toContain('✓ 通过')
  })

  it('falls back to referenced request content when the decision summary lacks fields', async () => {
    const rooms = useRoomsStore()
    rooms.applyIncomingMessage({
      roomId: 'room-1',
      message: {
        id: 'req-1',
        seq: 1,
        author: 'leader-1',
        authorKind: 'leader',
        kind: 'text',
        content: [{ type: 'request', kind: 'proposal', body: '建议拆成两步' }],
        requests: [pendingState()],
      },
    })
    const wrapper = mount(DecisionCard, {
      props: {
        decision: { request: 'req-1', approve: true },
        roomId: 'room-1',
        messageId: 'dec-1',
      },
    })
    await flushPromises()
    const text = wrapper.get('[data-testid="decision-card"]').text()
    expect(text).toContain('✓ 通过')
    expect(text).toContain('PROPOSAL')
    expect(text).toContain('建议拆成两步')
  })

  it('scrolls to the request card and flashes it when clicked', async () => {
    const original = Element.prototype.scrollIntoView
    const scrollSpy = vi.fn()
    Element.prototype.scrollIntoView = scrollSpy
    const viewRequest: ViewChatMessage = {
      id: 'req-1',
      from: 'leader',
      name: '小周',
      text: '',
      seq: 1,
      content: [{ type: 'request', kind: 'handback', body: '请确认' }],
      requests: [pendingState()],
    }
    const viewDecision: ViewChatMessage = {
      id: 'dec-1',
      from: 'cos',
      name: 'CoS',
      text: '',
      seq: 2,
      content: [{ type: 'decision', request: 'req-1', approve: false }],
      decisions: [decision],
    }
    const MessageStack = defineComponent({
      props: { roomId: String, messages: Array },
      setup(props) {
        return () =>
          h(
            'div',
            (props.messages as ViewChatMessage[]).map((message) =>
              h(MessageBubble, {
                key: message.id,
                messageId: message.id,
                roomId: props.roomId,
                requests: message.requests,
                decisions: message.decisions,
                name: message.name,
                text: message.text,
                content: message.content,
              }),
            ),
          )
      },
    })
    const wrapper = mount(MessageStack, {
      attachTo: document.body,
      props: { roomId: 'room-1', messages: [viewRequest, viewDecision] },
    })
    try {
      await flushPromises()
      const card = wrapper.get('[data-testid="decision-card"]')
      await card.trigger('click')
      const reqCard = wrapper.get('[data-request-message-id="req-1"]')
      expect(scrollSpy).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' })
      expect(reqCard.classes()).toContain('is-request-target')
      expect(reqCard.classes()).toContain('request-flash')
    } finally {
      wrapper.unmount()
      Element.prototype.scrollIntoView = original
    }
  })

  it('MessageContent renders request/decision cards when projections exist', async () => {
    mockFetch()
    const wrapper = mount(MessageContent, {
      attachTo: document.body,
      props: {
        messageId: 'req-1',
        roomId: 'room-1',
        content: [requestPart({ body: '请确认' })],
        requests: [pendingState()],
      },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="request-card"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="request-approve"]').exists()).toBe(true)
  })
})


describe('Leader room wiring', () => {
  it('renders a pending request, posts a Boss approval, and updates the message projection', async () => {
    resetDraftCacheForTests()
    resetOutboxCacheForTests()
    const requestMsg = {
      id: 'req-1',
      seq: 1,
      authorId: 'leader-1',
      authorKind: 'leader',
      kind: 'text',
      content: [{ type: 'request', kind: 'handback', url: '/projects/p1/issues/issue-32', body: '没做的：横屏没试\n1. 断网提示 ✓' }],
      requests: [
        { status: 'pending', pendingWith: { id: 'leader-1', name: '小周', role: 'leader' } },
      ],
      createdAt: TODAY_ISO,
    }
    const decisionMsg = {
      id: 'dec-old',
      seq: 2,
      authorId: 'cos',
      authorKind: 'cos',
      kind: 'text',
      content: [{ type: 'decision', request: 'req-1', approve: true }],
      decisions: [
        {
          request: 'req-1',
          kind: 'handback',
          title: '#32 断网提示',
          url: '/projects/p1/issues/issue-32',
          approve: true,
          decidedBy: actorBoss,
        },
      ],
      createdAt: TODAY_ISO,
    }
    let postedBody: Record<string, unknown> | null = null
    const fetchMock = vi.fn(async (input: string | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/rooms/room-1/messages') && init?.method === 'POST') {
        postedBody = JSON.parse(String(init.body)) as Record<string, unknown>
        return ok({
          message: {
            id: 'dec-new',
            seq: 3,
            authorId: 'cos',
            authorKind: 'cos',
            kind: 'text',
            content: [{ type: 'decision', request: 'req-1', approve: true }, '可以'],
            decisions: [
              {
                request: 'req-1',
                kind: 'handback',
                title: '#32 断网提示',
                url: '/projects/p1/issues/issue-32',
                approve: true,
                decidedBy: actorBoss,
              },
            ],
            createdAt: TODAY_ISO,
          },
        })
      }
      if (url.includes('/rooms/room-1/messages')) {
        return ok({ messages: [requestMsg, decisionMsg], latestSeq: 2 })
      }
      if (url.includes('/api/v1/projects/p1')) {
        return ok({
          project: { id: 'p1', name: '项目', status: 'active' },
          issues: [{ id: 'issue-32', title: '断网提示', status: 'open', projectId: 'p1' }],
        })
      }
      if (url.match(/\/rooms\/room-1(\?|$)/)) {
        return ok({
          room: { id: 'room-1', kind: 'leader', status: 'open', latestSeq: 2, agentId: 'leader-1' },
          latestSeq: 2,
          members: ['boss', 'cos', 'leader-1'],
        })
      }
      if (url.includes('/rooms')) {
        return ok({
          rooms: [
            {
              id: 'room-1',
              kind: 'leader',
              agentId: 'leader-1',
              status: 'open',
              latestSeq: 2,
              members: ['boss', 'cos', 'leader-1'],
            },
          ],
        })
      }
      if (url.includes('/agents')) {
        return ok({
          agents: [
            {
              id: 'leader-1',
              name: '小周',
              role: 'leader',
              runtime: 'dsh',
              status: 'idle',
              directRoomId: 'room-1',
            },
          ],
        })
      }
      if (url.includes('/cos')) {
        return ok({
          agent: { id: 'cos', name: 'CoS', role: 'cos', runtime: 'dsh', status: 'idle' },
          roomId: 'boss-room',
          currentRoomId: 'boss-room',
        })
      }
      return ok({})
    })
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: {
        route: { name: 'leader', leaderId: 'room-1', room: 'direct' },
        onNavigate: vi.fn(),
      },
    })
    try {
      const waitFor = async (check: () => boolean): Promise<void> => {
        const start = Date.now()
        while (!check()) {
          if (Date.now() - start > 1500) throw new Error('waitFor timed out')
          await new Promise((resolve) => setTimeout(resolve, 10))
          await flushPromises()
        }
      }
      await waitFor(() => wrapper.find('[data-testid="request-card"]').exists())
      expect(wrapper.find('[data-testid="request-card"]').attributes('data-request-status')).toBe('pending')
      expect(wrapper.find('[data-testid="decision-card"]').exists()).toBe(true)

      await wrapper.get('[data-testid="request-approve"]').trigger('click')
      await waitFor(
        () => wrapper.find('[data-testid="request-card"]').attributes('data-request-status') === 'approved',
      )
      expect(postedBody?.content).toEqual([{ type: 'decision', request: 'req-1', approve: true }])
      expect(wrapper.get('[data-testid="request-decided-by"]').text()).toBe('Boss 通过了')
    } finally {
      wrapper.unmount()
    }
  })
})
