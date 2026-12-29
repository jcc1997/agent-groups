import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent, ChatMessage as ApiChatMessage, Room, RoomMember } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'
import { normalizeMessage } from '../../src/api/rooms'
import RoomActivityLine from '../../src/components/room/RoomActivityLine.vue'
import DesktopLeaderPage from '../../src/components/leader/DesktopLeaderPage.vue'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import ThreadPanel from '../../src/components/ui/ThreadPanel.vue'
import { messageViews } from '../../src/lib/leaderView'
import { resetDraftCacheForTests } from '../../src/lib/drafts'
import { resetOutboxCacheForTests } from '../../src/lib/outbox'
import { useAgentsStore } from '../../src/stores/agents'
import { useDeliveryFailuresStore } from '../../src/stores/deliveryFailures'
import { useNodesStore } from '../../src/stores/nodes'
import { useRoomsStore } from '../../src/stores/rooms'
import { useUiStore } from '../../src/stores/ui'
import { useWorkingStore } from '../../src/stores/working'
import type { Route } from '../../src/types'

const mocks = vi.hoisted(() => ({
  retryAgent: vi.fn(),
}))

vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return {
    ...actual,
    retryAgent: mocks.retryAgent,
  }
})

const NOW = Date.now()
const isoMinutesAgo = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString()

function makeAgent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'leader-1',
    name: '小周',
    role: 'leader',
    runtime: 'dsh',
    status: 'idle',
    statusRaw: 'idle',
    ...overrides,
  }
}

function makeNode(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
    id: 'node-1',
    name: 'Mac',
    status: 'offline',
    version: '1.0.0',
    platform: 'darwin',
    arch: 'arm64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    lastSeenAt: new Date(NOW - 5 * 60_000 - 10_000).toISOString(),
    runtimes: [],
    ...overrides,
  }
}

function makeMember(
  roomId: string,
  agentId: string,
  role: string,
  displayName: string,
): RoomMember {
  return {
    id: `${roomId}:${agentId}`,
    roomId,
    agentId,
    role,
    displayName,
    joinedAt: isoMinutesAgo(120),
  }
}

function makeRoom(overrides: Partial<Room> & Pick<Room, 'id' | 'kind'>): Room {
  return {
    status: 'open',
    latestSeq: 0,
    members: [],
    latestMessage: null,
    ...overrides,
  }
}

function seedAgents(list: Agent[]): void {
  const store = useAgentsStore()
  for (const agent of list) store.upsert(agent)
}

function seedLeaderRoom(roomId = 'room-1'): void {
  useRoomsStore().upsertRoom(
    makeRoom({
      id: roomId,
      kind: 'leader',
      agentId: 'leader-1',
      members: ['boss', 'leader-1'],
    }),
  )
}

function seedTeamRoom(roomId = 'room-team'): void {
  useRoomsStore().upsertRoom(
    makeRoom({
      id: roomId,
      kind: 'office',
      agentId: 'leader-1',
      members: [
        makeMember(roomId, 'leader-1', 'leader', '小周'),
        makeMember(roomId, 'niuma-1', 'niuma', '阿牛'),
        makeMember(roomId, 'niuma-2', 'niuma', '阿土'),
      ],
    }),
  )
}

function mountActivity(roomId = 'room-1', leaderId = 'leader-1') {
  const onNavigate = vi.fn()
  const wrapper = mount(RoomActivityLine, {
    props: { roomId, leaderId, onNavigate },
  })
  return { wrapper, onNavigate }
}

function startWorking(agentId: string, name: string, roomId: string, role = 'niuma', minutesAgo = 3): void {
  useWorkingStore().applyEvent({
    agentId,
    agentName: name,
    role,
    roomId,
    working: true,
    since: isoMinutesAgo(minutesAgo),
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.retryAgent.mockResolvedValue(undefined)
  resetDraftCacheForTests()
  resetOutboxCacheForTests()
})

describe('RoomActivityLine: working', () => {
  it('shows one working leader with duration, and renders nothing when nobody reports a state', () => {
    seedAgents([makeAgent()])
    seedLeaderRoom()
    startWorking('leader-1', '小周', 'room-1', 'leader', 3)
    const { wrapper } = mountActivity()
    const working = wrapper.get('[data-testid="activity-working"]')
    expect(working.text()).toContain('小周 在工作 · 3 分钟')
    expect(working.classes()).not.toContain('message-item')
    expect(wrapper.get('[data-testid="activity-line"]').classes()).not.toContain('message-item')
    expect(wrapper.find('.message-item').exists()).toBe(false)
    expect(wrapper.find('[data-testid="activity-retry"]').exists()).toBe(false)
  })

  it('formats 刚刚, N 分钟 and N 小时 and accepts the agent working projection without an SSE entry', async () => {
    seedAgents([makeAgent({ working: true, workingSince: isoMinutesAgo(2) })])
    seedLeaderRoom()
    const { wrapper } = mountActivity()
    expect(wrapper.get('[data-testid="activity-working"]').text()).toContain('小周 在工作 · 2 分钟')

    seedAgents([makeAgent({ working: true, workingSince: new Date(Date.now() - 10_000).toISOString() })])
    await nextTick()
    expect(wrapper.get('[data-testid="activity-working"]').text()).toContain('小周 在工作 · 刚刚')

    seedAgents([makeAgent({ working: true, workingSince: isoMinutesAgo(125) })])
    await nextTick()
    expect(wrapper.get('[data-testid="activity-working"]').text()).toContain('小周 在工作 · 2 小时')

    seedAgents([makeAgent({ working: false })])
    await nextTick()
    expect(wrapper.find('[data-testid="activity-line"]').exists()).toBe(false)
  })

  it('merges multiple working people into one line with names only', () => {
    seedAgents([
      makeAgent(),
      makeAgent({ id: 'niuma-1', name: '阿牛', role: 'niuma', leaderId: 'leader-1' }),
      makeAgent({ id: 'niuma-2', name: '阿土', role: 'niuma', leaderId: 'leader-1' }),
    ])
    seedTeamRoom()
    startWorking('niuma-1', '阿牛', 'room-team', 'niuma', 4)
    startWorking('niuma-2', '阿土', 'room-team', 'niuma', 6)
    const { wrapper } = mountActivity('room-team')
    const rows = wrapper.findAll('[data-testid="activity-working"]')
    expect(rows).toHaveLength(1)
    expect(rows[0]!.text()).toBe('阿牛、阿土 在工作')
    expect(rows[0]!.attributes('data-count')).toBe('2')
  })

  it('does not render when there is no working, error, offline or unreplied state', () => {
    seedAgents([makeAgent()])
    seedLeaderRoom()
    const { wrapper } = mountActivity()
    expect(wrapper.find('[data-testid="activity-line"]').exists()).toBe(false)
  })
})

describe('RoomActivityLine: error', () => {
  it('shows each classified error reason', async () => {
    seedAgents([
      makeAgent({
        status: 'error',
        statusRaw: 'error',
        model: 'gpt-x',
        lastError: 'provider said no',
        lastErrorKind: 'model_unavailable',
      }),
    ])
    seedLeaderRoom()
    const { wrapper } = mountActivity()
    expect(wrapper.get('[data-testid="activity-error"]').text()).toContain(
      '小周 这一轮出错了：模型 gpt-x 不可用',
    )

    seedAgents([
      makeAgent({ status: 'error', statusRaw: 'error', lastError: 'turn stalled', lastErrorKind: 'timeout' }),
    ])
    await nextTick()
    expect(wrapper.get('[data-testid="activity-error"]').text()).toContain('小周 这一轮出错了：这一轮超时了')

    seedAgents([
      makeAgent({ status: 'error', statusRaw: 'error', lastError: 'boom raw', lastErrorKind: 'other' }),
    ])
    await nextTick()
    expect(wrapper.get('[data-testid="activity-error"]').text()).toContain('小周 这一轮出错了：boom raw')
  })

  it('retries the agent, disables the button while pending, and navigates to /agents/{id}#model', async () => {
    const failing = makeAgent({
      status: 'error',
      statusRaw: 'error',
      model: 'gpt-x',
      lastError: 'provider said no',
      lastErrorKind: 'model_unavailable',
    })
    seedAgents([failing])
    seedLeaderRoom()
    let resolveRetry!: (value: Agent | undefined) => void
    mocks.retryAgent.mockReturnValue(
      new Promise<Agent | undefined>((resolve) => {
        resolveRetry = resolve
      }),
    )
    const { wrapper, onNavigate } = mountActivity()
    await wrapper.get('[data-testid="activity-retry"]').trigger('click')
    await nextTick()
    expect(mocks.retryAgent).toHaveBeenCalledWith('leader-1')
    const retryButton = wrapper.get('[data-testid="activity-retry"]')
    expect(retryButton.attributes('disabled')).toBeDefined()
    expect(retryButton.text()).toContain('重试中')

    resolveRetry(makeAgent({ status: 'idle', statusRaw: 'idle' }))
    await flushPromises()
    expect(wrapper.find('[data-testid="activity-error"]').exists()).toBe(false)
    expect(useUiStore().toasts.some((toast) => toast.message === '已重试')).toBe(true)

    // Re-seed an error so the navigation action is visible again.
    seedAgents([failing])
    await nextTick()
    await wrapper.get('[data-testid="activity-change-model"]').trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/agents/leader-1#model')
  })

  it('shows an error toast when retry fails and keeps the error row', async () => {
    seedAgents([
      makeAgent({
        status: 'error',
        statusRaw: 'error',
        lastError: 'provider down',
        lastErrorKind: 'auth',
      }),
    ])
    seedLeaderRoom()
    mocks.retryAgent.mockRejectedValueOnce(new Error('retry boom'))
    const { wrapper } = mountActivity()
    await wrapper.get('[data-testid="activity-retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="activity-error"]').text()).toContain('认证失败')
    expect(wrapper.get('[data-testid="activity-retry"]').attributes('disabled')).toBeUndefined()
    const toasts = useUiStore().toasts
    expect(toasts.some((toast) => toast.tone === 'error' && toast.message.includes('重试失败：retry boom'))).toBe(true)
  })
})

describe('RoomActivityLine: offline and precedence', () => {
  it('shows node name and minutes, suppresses working, and error wins over offline', async () => {
    useNodesStore().nodes = [makeNode()]
    seedAgents([
      makeAgent({
        id: 'leader-1',
        name: '小周',
        nodeId: 'node-1',
        working: true,
        workingSince: isoMinutesAgo(2),
      }),
    ])
    seedLeaderRoom()
    startWorking('leader-1', '小周', 'room-1', 'leader', 2)
    const { wrapper } = mountActivity()
    const offline = wrapper.get('[data-testid="activity-offline"]')
    expect(offline.text()).toContain('小周 离线：机器 Mac 断开了 5 分钟')
    expect(wrapper.find('[data-testid="activity-working"]').exists()).toBe(false)

    seedAgents([
      makeAgent({
        id: 'leader-1',
        name: '小周',
        nodeId: 'node-1',
        working: true,
        workingSince: isoMinutesAgo(2),
        status: 'error',
        statusRaw: 'error',
        lastError: 'turn stalled',
        lastErrorKind: 'timeout',
      }),
    ])
    await nextTick()
    expect(wrapper.get('[data-testid="activity-error"]').text()).toContain(
      '小周 这一轮出错了：这一轮超时了',
    )
    expect(wrapper.find('[data-testid="activity-offline"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="activity-working"]').exists()).toBe(false)
  })

  it('shows offline even when no working entry exists and disappears once the node is online', async () => {
    useNodesStore().nodes = [makeNode({ status: 'offline' })]
    seedAgents([makeAgent({ nodeId: 'node-1' })])
    seedLeaderRoom()
    const { wrapper } = mountActivity()
    expect(wrapper.get('[data-testid="activity-offline"]').text()).toContain('5 分钟')
    useNodesStore().nodes = [makeNode({ status: 'online' })]
    await nextTick()
    expect(wrapper.find('[data-testid="activity-line"]').exists()).toBe(false)
  })
})

describe('RoomActivityLine: unreplied and ordering', () => {
  it('shows unreplied at the bottom row with a retry button, calls retryAgent, and hides for normal agents', async () => {
    seedAgents([makeAgent({ status: 'unreplied', statusRaw: 'unreplied' })])
    seedLeaderRoom()
    mocks.retryAgent.mockResolvedValueOnce(makeAgent({ status: 'idle', statusRaw: 'idle' }))
    const { wrapper } = mountActivity()
    const row = wrapper.get('[data-testid="activity-unreplied"]')
    expect(row.text()).toContain('小周 上一条没有回复')
    expect(row.attributes('title')).toBe('消息已送达，但这一轮没有产生回复，可点击重试')
    const retry = wrapper.get('[data-testid="unreplied-retry"]')
    expect(retry.text()).toContain('重试')
    await retry.trigger('click')
    await flushPromises()
    expect(mocks.retryAgent).toHaveBeenCalledWith('leader-1')
    expect(wrapper.find('[data-testid="activity-line"]').exists()).toBe(false)

    seedAgents([makeAgent({ status: 'idle', statusRaw: 'idle', lastTurn: { status: 'replied' } })])
    await nextTick()
    expect(wrapper.find('[data-testid="activity-line"]').exists()).toBe(false)
  })

  it('shows each unreplied team member and supports lastTurn outcomes', async () => {
    seedAgents([
      makeAgent(),
      makeAgent({
        id: 'niuma-1',
        name: '阿牛',
        role: 'niuma',
        leaderId: 'leader-1',
        status: 'unreplied',
        statusRaw: 'unreplied',
      }),
      makeAgent({
        id: 'niuma-2',
        name: '阿土',
        role: 'niuma',
        leaderId: 'leader-1',
        lastTurn: { status: 'deliveredNoReply' },
      }),
    ])
    seedTeamRoom()
    const { wrapper } = mountActivity('room-team')
    const rows = wrapper.findAll('[data-testid="activity-unreplied"]')
    expect(rows.map((row) => row.text())).toEqual([
      expect.stringContaining('阿牛 上一条没有回复'),
      expect.stringContaining('阿土 上一条没有回复'),
    ])
    expect(wrapper.findAll('[data-testid="unreplied-retry"]')).toHaveLength(2)
    expect(wrapper.find('[data-testid="activity-working"]').exists()).toBe(false)
  })

  it('treats an explicit no_reply turn as silent, not unreplied', async () => {
    seedAgents([
      makeAgent(),
      makeAgent({
        id: 'niuma-1',
        name: '阿牛',
        role: 'niuma',
        leaderId: 'leader-1',
        status: 'idle',
        statusRaw: 'idle',
        lastTurn: { status: 'no_reply' },
      }),
      makeAgent({
        id: 'niuma-2',
        name: '阿土',
        role: 'niuma',
        leaderId: 'leader-1',
        status: 'idle',
        statusRaw: 'idle',
        lastTurn: { status: 'deliveredNoReply' },
      }),
      makeAgent({
        id: 'niuma-3',
        name: '阿花',
        role: 'niuma',
        leaderId: 'leader-1',
        status: 'unreplied',
        statusRaw: 'unreplied',
      }),
    ])
    seedTeamRoom()
    const { wrapper } = mountActivity('room-team')
    const rows = wrapper.findAll('[data-testid="activity-unreplied"]')
    expect(rows.map((row) => row.text())).toEqual([
      expect.stringContaining('阿土 上一条没有回复'),
      expect.stringContaining('阿花 上一条没有回复'),
    ])
    expect(wrapper.text()).not.toContain('阿牛 上一条没有回复')

    seedAgents([
      makeAgent({
        id: 'niuma-1',
        name: '阿牛',
        role: 'niuma',
        leaderId: 'leader-1',
        status: 'idle',
        statusRaw: 'idle',
        lastTurn: { status: 'no_reply' },
      }),
    ])
    await nextTick()
    expect(
      wrapper
        .findAll('[data-testid="activity-unreplied"]')
        .filter((row) => row.text().includes('阿牛')),
    ).toHaveLength(0)
  })

  it('does not treat no_reply spellings or reasons as unreplied', async () => {
    seedAgents([
      makeAgent({ id: 'leader-1', name: '小周', lastTurn: { status: 'no_reply' } }),
      makeAgent({ id: 'niuma-1', name: '阿牛', role: 'niuma', leaderId: 'leader-1', lastTurn: { status: 'no-reply' } }),
      makeAgent({ id: 'niuma-2', name: '阿土', role: 'niuma', leaderId: 'leader-1', lastTurn: { status: 'no reply' } }),
    ])
    seedLeaderRoom()
    const { wrapper } = mountActivity()
    expect(wrapper.find('[data-testid="activity-unreplied"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="unreplied-retry"]').exists()).toBe(false)
  })

  it('orders offline/error alerts first, working merged next, unreplied last', () => {
    useNodesStore().nodes = [makeNode({ id: 'node-2', name: 'NodeB', status: 'offline' })]
    seedAgents([
      makeAgent({ id: 'leader-1', name: '小周', status: 'error', statusRaw: 'error', lastErrorKind: 'timeout' }),
      makeAgent({ id: 'niuma-1', name: '阿牛', role: 'niuma', leaderId: 'leader-1', nodeId: 'node-2' }),
      makeAgent({ id: 'niuma-2', name: '阿土', role: 'niuma', leaderId: 'leader-1' }),
      makeAgent({
        id: 'niuma-3',
        name: '阿花',
        role: 'niuma',
        leaderId: 'leader-1',
        status: 'unreplied',
        statusRaw: 'unreplied',
      }),
    ])
    useRoomsStore().upsertRoom(
      makeRoom({
        id: 'room-team',
        kind: 'office',
        agentId: 'leader-1',
        members: [
          makeMember('room-team', 'leader-1', 'leader', '小周'),
          makeMember('room-team', 'niuma-1', 'niuma', '阿牛'),
          makeMember('room-team', 'niuma-2', 'niuma', '阿土'),
          makeMember('room-team', 'niuma-3', 'niuma', '阿花'),
        ],
      }),
    )
    startWorking('niuma-2', '阿土', 'room-team', 'niuma', 1)
    const { wrapper } = mountActivity('room-team')
    const order = Array.from(wrapper.get('[data-testid="activity-line"]').element.children).map(
      (el) => (el as HTMLElement).dataset.testid,
    )
    expect(order.slice(0, 2).sort()).toEqual(['activity-error', 'activity-offline'])
    expect(order.slice(2)).toEqual(['activity-working', 'activity-unreplied'])
  })
})

describe('RoomActivityLine: delivery failed', () => {
  it('renders an inline failure row for a non-CoS participant without any toast', () => {
    seedAgents([
      makeAgent(),
      makeAgent({ id: 'niuma-1', name: '阿牛', role: 'niuma', leaderId: 'leader-1' }),
      makeAgent({ id: 'niuma-2', name: '阿土', role: 'niuma', leaderId: 'leader-1' }),
    ])
    seedTeamRoom()
    useDeliveryFailuresStore().record({
      agentId: 'niuma-1',
      agentName: '阿牛',
      roomId: 'room-team',
      error: 'agent is error: provider down',
    })
    const { wrapper } = mountActivity('room-team')
    const row = wrapper.get('[data-testid="activity-delivery-failed"]')
    expect(row.attributes('data-agent-id')).toBe('niuma-1')
    expect(row.classes()).toEqual(expect.arrayContaining(['activity-row', 'activity-row--error']))
    expect(row.text()).toContain('阿牛 投递失败：agent is error: provider down')
    expect(useUiStore().toasts).toHaveLength(0)
  })

  it('ignores failures for CoS, for non-participants, and for other rooms; resolves the name from the agents store', async () => {
    seedAgents([
      makeAgent(),
      makeAgent({ id: 'niuma-1', name: '阿牛', role: 'niuma', leaderId: 'leader-1' }),
      makeAgent({ id: 'niuma-2', name: '阿土', role: 'niuma', leaderId: 'leader-1' }),
    ])
    useRoomsStore().upsertRoom(
      makeRoom({
        id: 'room-team',
        kind: 'office',
        agentId: 'leader-1',
        members: [
          makeMember('room-team', 'leader-1', 'leader', '小周'),
          makeMember('room-team', 'niuma-1', 'niuma', '阿牛'),
          makeMember('room-team', 'cos-1', 'cos', 'CoS'),
        ],
      }),
    )
    const failures = useDeliveryFailuresStore()
    // CoS target in this room is never rendered inline.
    failures.record({ agentId: 'cos-1', agentName: 'CoS', roomId: 'room-team', error: 'cos down' })
    // Another room's failure must not leak into this room's activity line.
    failures.record({ agentId: 'niuma-2', agentName: '阿土', roomId: 'room-other', error: 'other room down' })
    const { wrapper } = mountActivity('room-team')
    expect(wrapper.find('[data-testid="activity-delivery-failed"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="activity-line"]').exists()).toBe(false)

    // Only the agent id is recorded: the display name falls back to the agents store.
    failures.record({ agentId: 'niuma-1', roomId: 'room-team', error: 'agent is error: boom' })
    await nextTick()
    const rows = wrapper.findAll('[data-testid="activity-delivery-failed"]')
    expect(rows).toHaveLength(1)
    expect(rows[0]!.attributes('data-agent-id')).toBe('niuma-1')
    expect(rows[0]!.text()).toContain('阿牛 投递失败：agent is error: boom')

    // Clearing the store removes the inline row (no stale failure left behind).
    failures.clearAgent('niuma-1')
    await nextTick()
    expect(wrapper.find('[data-testid="activity-delivery-failed"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="activity-line"]').exists()).toBe(false)
  })

  it('keeps the delivery failure inline alongside error alerts and before the working row', () => {
    seedAgents([
      makeAgent({ status: 'error', statusRaw: 'error', lastError: 'provider said no', lastErrorKind: 'other' }),
      makeAgent({ id: 'niuma-1', name: '阿牛', role: 'niuma', leaderId: 'leader-1' }),
      makeAgent({ id: 'niuma-2', name: '阿土', role: 'niuma', leaderId: 'leader-1' }),
    ])
    seedTeamRoom()
    startWorking('niuma-2', '阿土', 'room-team', 'niuma', 1)
    useDeliveryFailuresStore().record({
      agentId: 'niuma-1',
      agentName: '阿牛',
      roomId: 'room-team',
      error: 'agent is error: boom',
    })
    const { wrapper } = mountActivity('room-team')
    const order = Array.from(wrapper.get('[data-testid="activity-line"]').element.children).map(
      (el) => (el as HTMLElement).dataset.testid,
    )
    expect(order).toEqual(['activity-error', 'activity-delivery-failed', 'activity-working'])
    expect(useUiStore().toasts).toHaveLength(0)
  })
})

describe('Boss badge (bossAuthored)', () => {
  const EMPTY_DRAFT = { html: '', images: [], reference: null }

  it('normalizes bossAuthored and propagates it to message and thread views', () => {
    const raw = normalizeMessage({
      id: 'm1',
      author: 'cos-1',
      authorName: 'CoS',
      authorKind: 'cos',
      kind: 'text',
      content: ['我替 Boss 说'],
      ts: isoMinutesAgo(1),
      bossAuthored: true,
    })
    expect(raw.bossAuthored).toBe(true)
    expect(normalizeMessage({ id: 'm2', content: ['hello'] }).bossAuthored).toBeUndefined()
    expect(normalizeMessage({ id: 'm3', content: ['hello'], boss_authored: true }).bossAuthored).toBe(true)

    const chat = (overrides: Partial<ApiChatMessage> = {}): ApiChatMessage => ({
      id: 'c1',
      seq: 1,
      author: 'cos-1',
      authorName: 'CoS',
      authorKind: 'cos',
      kind: 'text',
      content: ['CoS 消息'],
      data: {},
      ts: isoMinutesAgo(1),
      ...overrides,
    })
    const views = messageViews(
      [
        chat({ id: 'root', bossAuthored: true }),
        chat({ id: 'reply', threadRootId: 'root', bossAuthored: true }),
      ],
      { leaderId: 'leader-1', leaderName: '小周', cosName: 'CoS' },
    )
    expect(views.top[0]!.bossAuthored).toBe(true)
    expect(views.repliesByRoot.get('root')?.[0]?.bossAuthored).toBe(true)
  })

  it('renders the Boss badge beside CoS in the main message and hides it without the flag', () => {
    const withBadge = mount(MessageBubble, {
      props: {
        messageId: 'm1',
        name: 'CoS',
        role: 'CoS',
        text: '我替 Boss 说',
        bossAuthored: true,
      },
    })
    expect(withBadge.get('.msg-meta').text()).toContain('CoS')
    expect(withBadge.get('.msg-meta').text()).toContain('Boss')
    expect(withBadge.get('[data-testid="boss-authored-badge"]').text()).toBe('Boss')

    const withoutBadge = mount(MessageBubble, {
      props: { messageId: 'm2', name: 'CoS', role: 'CoS', text: 'CoS 自己说的' },
    })
    expect(withoutBadge.find('[data-testid="boss-authored-badge"]').exists()).toBe(false)
  })

  it('renders the Boss badge for thread root and replies', () => {
    const wrapper = mount(ThreadPanel, {
      props: {
        root: {
          id: 'root',
          from: 'cos',
          name: 'CoS',
          role: 'CoS',
          text: '根消息',
          content: ['根消息'],
          at: '15:40',
          bossAuthored: true,
        },
        replies: [
          {
            id: 'r1',
            name: 'CoS',
            role: 'CoS',
            text: 'Boss 说的回复',
            content: ['Boss 说的回复'],
            seq: 2,
            at: '15:41',
            bossAuthored: true,
          },
          {
            id: 'r2',
            name: 'Cos',
            role: 'CoS',
            text: '普通回复',
            content: ['普通回复'],
            seq: 3,
            at: '15:42',
          },
        ],
        draft: EMPTY_DRAFT,
        draftKey: 'room:room-1:thread:root',
        onClose: vi.fn(),
        onSend: vi.fn(() => null),
        onUpdateDraftHtml: vi.fn(),
        onUpdateDraftState: vi.fn(),
      },
    })
    expect(wrapper.get('.thread-root-name').text()).toBe('CoS')
    expect(wrapper.get('[data-testid="thread-root"] [data-testid="boss-authored-badge"]').text()).toBe('Boss')
    const replies = wrapper.findAll('[data-testid="thread-reply"]')
    expect(replies[0]!.find('[data-testid="boss-authored-badge"]').exists()).toBe(true)
    expect(replies[1]!.find('[data-testid="boss-authored-badge"]').exists()).toBe(false)

  })
})

describe('DesktopLeaderPage activity row wiring', () => {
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

  function pageFetch(options: { agents: Agent[]; messages: Record<string, unknown>[]; rooms: Room[] }) {
    const fetchMock = vi.fn(async (input: string) => {
      const url = String(input)
      if (url.includes('/messages')) return ok({ messages: options.messages, latestSeq: 2 })
      const single = url.match(/\/rooms\/([^/?]+)(\?|$)/)
      if (single) {
        const id = decodeURIComponent(single[1]!)
        return ok({
          room: options.rooms.find((room) => room.id === id) ?? {
            id,
            kind: 'office',
            status: 'open',
            latestSeq: 2,
            members: [],
          },
        })
      }
      if (url.includes('/rooms')) return ok({ rooms: options.rooms })
      if (url.includes('/agents')) return ok({ agents: options.agents })
      if (url.includes('/sites')) return ok({ sites: [] })
      if (url.includes('/skills')) return ok({ skills: [] })
      if (url.includes('/nodes')) return ok({ nodes: [] })
      if (url.includes('/cos')) {
        return ok({
          agent: { id: 'cos-1', name: 'CoS', role: 'cos', runtime: 'dsh', status: 'idle' },
          roomId: 'room-boss',
          currentRoomId: 'room-boss',
        })
      }
      if (url.includes('/meta')) return ok({ runtimes: [] })
      return ok({})
    })
    vi.stubGlobal('fetch', fetchMock)
    return fetchMock
  }

  async function waitFor(check: () => boolean, timeoutMs = 1500): Promise<void> {
    const started = Date.now()
    while (!check()) {
      if (Date.now() - started > timeoutMs) throw new Error('waitFor timed out')
      await new Promise((resolve) => setTimeout(resolve, 10))
      await flushPromises()
    }
  }

  it('renders unreplied at the bottom above the composer (not in the header), retries, and shows Boss badge in main messages', async () => {
    seedAgents([makeAgent({ status: 'unreplied', statusRaw: 'unreplied' })])
    seedLeaderRoom('room-leader-1')
    mocks.retryAgent.mockResolvedValueOnce(makeAgent({ status: 'idle', statusRaw: 'idle' }))
    const rooms = [
      makeRoom({
        id: 'room-leader-1',
        kind: 'leader',
        agentId: 'leader-1',
        members: ['boss', 'leader-1'],
      }),
    ]
    pageFetch({
      agents: [makeAgent({ status: 'unreplied', statusRaw: 'unreplied' })],
      rooms,
      messages: [
        {
          id: 'leader-msg',
          seq: 1,
          author: 'leader-1',
          authorName: '小周',
          authorKind: 'leader',
          kind: 'text',
          content: ['Leader 消息'],
          ts: isoMinutesAgo(2),
        },
        {
          id: 'cos-msg',
          seq: 2,
          author: 'cos-1',
          authorName: 'CoS',
          authorKind: 'cos',
          kind: 'text',
          content: ['Boss 让 CoS 说的'],
          ts: isoMinutesAgo(1),
          bossAuthored: true,
        },
      ],
    })
    const onNavigate = vi.fn()
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: {
        route: { name: 'leader', leaderId: 'room-leader-1', room: 'direct' } as Route,
        onNavigate,
      },
    })
    await waitFor(() => wrapper.find('[data-testid="activity-line"]').exists() && wrapper.find('[data-message-id="cos-msg"]').exists())

    expect(wrapper.get('.room-head').text()).not.toContain('未回复')
    expect(wrapper.get('.room-head').find('[data-testid="unreplied-retry"]').exists()).toBe(false)
    const activity = wrapper.get('[data-testid="activity-line"]')
    expect(activity.text()).toContain('小周 上一条没有回复')
    expect(activity.find('[data-testid="unreplied-retry"]').exists()).toBe(true)
    const timeline = wrapper.get('.timeline').element
    expect(timeline.contains(activity.element)).toBe(true)
    const lastMessage = wrapper.get('[data-message-id="cos-msg"]').element
    expect(
      lastMessage.compareDocumentPosition(activity.element) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    const composer = wrapper.get('[data-testid="chat-composer"]').element
    expect(
      activity.element.compareDocumentPosition(composer) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()

    const cosMeta = wrapper.get('[data-message-id="cos-msg"] .msg-meta')
    expect(cosMeta.text()).toContain('CoS')
    expect(cosMeta.get('[data-testid="boss-authored-badge"]').text()).toBe('Boss')
    expect(
      wrapper.find('[data-message-id="leader-msg"] [data-testid="boss-authored-badge"]').exists(),
    ).toBe(false)

    await activity.get('[data-testid="unreplied-retry"]').trigger('click')
    await flushPromises()
    expect(mocks.retryAgent).toHaveBeenCalledWith('leader-1')
    await waitFor(() => wrapper.find('[data-testid="activity-line"]').exists() === false)
  })

  it('wires team room members into the activity line and keeps the header free of unreplied controls', async () => {
    const teamAgents = [
      makeAgent(),
      makeAgent({ id: 'niuma-1', name: '阿牛', role: 'niuma', leaderId: 'leader-1', status: 'unreplied', statusRaw: 'unreplied' }),
      makeAgent({ id: 'niuma-2', name: '阿土', role: 'niuma', leaderId: 'leader-1' }),
    ]
    seedAgents(teamAgents)
    seedTeamRoom('room-office-1')
    pageFetch({
      agents: teamAgents,
      rooms: [
        makeRoom({
          id: 'room-office-1',
          kind: 'office',
          agentId: 'leader-1',
          members: [
            makeMember('room-office-1', 'leader-1', 'leader', '小周'),
            makeMember('room-office-1', 'niuma-1', 'niuma', '阿牛'),
            makeMember('room-office-1', 'niuma-2', 'niuma', '阿土'),
          ],
        }),
      ],
      messages: [
        {
          id: 'team-msg',
          seq: 1,
          author: 'leader-1',
          authorName: '小周',
          authorKind: 'leader',
          kind: 'text',
          content: ['开始干活'],
          ts: isoMinutesAgo(1),
        },
      ],
    })
    const onNavigate = vi.fn()
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: {
        route: { name: 'leader', leaderId: 'room-office-1', room: 'direct' } as Route,
        onNavigate,
      },
    })
    await waitFor(() => wrapper.find('[data-testid="activity-line"]').exists() && wrapper.find('[data-message-id="team-msg"]').exists())
    const activity = wrapper.get('[data-testid="activity-line"]')
    expect(activity.text()).toContain('阿牛 上一条没有回复')
    expect(activity.find('[data-testid="unreplied-retry"]').exists()).toBe(true)
    expect(wrapper.get('.room-head').text()).not.toContain('未回复')
  })

  it('shows the Boss badge for bossAuthored thread root and replies on a team room route', async () => {
    seedAgents([makeAgent()])
    const rooms = [
      makeRoom({
        id: 'room-leader-1',
        kind: 'office',
        agentId: 'leader-1',
        members: ['boss', 'leader-1'],
      }),
    ]
    pageFetch({
      agents: [makeAgent()],
      rooms,
      messages: [
        {
          id: 'thread-root',
          seq: 1,
          author: 'cos-1',
          authorName: 'CoS',
          authorKind: 'cos',
          kind: 'text',
          content: ['thread 根消息'],
          ts: isoMinutesAgo(3),
          bossAuthored: true,
        },
        {
          id: 'thread-reply',
          seq: 2,
          author: 'cos-1',
          authorName: 'CoS',
          authorKind: 'cos',
          kind: 'text',
          content: ['thread 回复'],
          ts: isoMinutesAgo(2),
          threadRootId: 'thread-root',
          bossAuthored: true,
        },
        {
          id: 'thread-reply-2',
          seq: 3,
          author: 'cos-1',
          authorName: 'CoS',
          authorKind: 'cos',
          kind: 'text',
          content: ['普通回复'],
          ts: isoMinutesAgo(1),
          threadRootId: 'thread-root',
        },
      ],
    })
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: {
        route: {
          name: 'leader',
          leaderId: 'room-leader-1',
          room: 'direct',
          thread: 'thread-root',
        } as Route,
        onNavigate: vi.fn(),
      },
    })
    await waitFor(() => wrapper.find('[data-testid="thread-panel"]').exists())
    const panel = wrapper.get('[data-testid="thread-panel"]')
    expect(panel.get('.thread-root-name').text()).toBe('CoS')
    expect(panel.get('[data-testid="thread-root"] [data-testid="boss-authored-badge"]').text()).toBe('Boss')
    const replies = panel.findAll('[data-testid="thread-reply"]')
    expect(replies).toHaveLength(2)
    expect(replies[0]!.find('[data-testid="boss-authored-badge"]').exists()).toBe(true)
    expect(replies[1]!.find('[data-testid="boss-authored-badge"]').exists()).toBe(false)
  })

  it('renders the transient working indicator in the main room timeline and clears it when work ends', async () => {
    const busy = makeAgent({ status: 'busy', statusRaw: 'running' })
    seedAgents([busy])
    seedLeaderRoom('room-leader-1')
    pageFetch({
      agents: [busy],
      rooms: [
        makeRoom({
          id: 'room-leader-1',
          kind: 'leader',
          agentId: 'leader-1',
          members: ['boss', 'leader-1'],
        }),
      ],
      messages: [],
    })
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: {
        route: { name: 'leader', leaderId: 'room-leader-1', room: 'direct' } as Route,
        onNavigate: vi.fn(),
      },
    })
    await waitFor(() => wrapper.find('[data-testid="chat-composer"]').exists())
    expect(wrapper.find('[data-testid="working-indicator"]').exists()).toBe(false)

    useWorkingStore().applyEvent({
      agentId: 'leader-1',
      agentName: '小周',
      role: 'leader',
      roomId: 'room-leader-1',
      working: true,
      reason: 'turn.started',
    })
    await nextTick()
    const indicator = wrapper.get('[data-testid="working-indicator"]')
    expect(indicator.attributes('data-room-id')).toBe('room-leader-1')
    expect(indicator.attributes('data-count')).toBe('1')
    const pill = indicator.get('[data-testid="working-agent"][data-agent-id="leader-1"]')
    expect(pill.text()).toContain('小周')
    expect(pill.text()).toContain('干活中')
    expect(wrapper.get('.timeline').element.contains(indicator.element)).toBe(true)
    expect(wrapper.findAll('.message-item').some((node) => node.text().includes('干活中'))).toBe(false)

    useWorkingStore().applyEvent({
      agentId: 'leader-1',
      working: false,
      roomId: 'room-leader-1',
      reason: 'turn.finished',
    })
    await nextTick()
    expect(wrapper.find('[data-testid="working-indicator"]').exists()).toBe(false)
  })
})
