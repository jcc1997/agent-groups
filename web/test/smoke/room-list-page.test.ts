import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent, Room, RoomMember } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'
import { listRooms } from '../../src/api/rooms'
import type { ChatMessage } from '../../src/api/types'
import type { Route } from '../../src/types'
import TeamAvatar from '../../src/components/ui/TeamAvatar.vue'
import DesktopLeaderIndex from '../../src/components/leader/DesktopLeaderIndex.vue'
import DesktopLeaderPage from '../../src/components/leader/DesktopLeaderPage.vue'
import { buildLeaderViews } from '../../src/lib/leaderView'
import {
  anchorActiveRow,
  buildRoomListRows,
  formatRoomClockTime,
  sortRoomRows,
} from '../../src/lib/roomList'
import { resetDraftCacheForTests } from '../../src/lib/drafts'
import { resetOutboxCacheForTests } from '../../src/lib/outbox'
import {
  NAV_SIDEBAR_WIDTH_DEFAULT,
  NAV_SIDEBAR_WIDTH_KEY,
  NAV_SIDEBAR_WIDTH_MAX,
  NAV_SIDEBAR_WIDTH_MIN,
  ROOM_LIST_COLLAPSED_KEY,
  ROOM_SIDEBAR_WIDTH_DEFAULT,
  ROOM_SIDEBAR_WIDTH_KEY,
  ROOM_SIDEBAR_WIDTH_MAX,
  ROOM_SIDEBAR_WIDTH_MIN,
  clampNavSidebarWidth,
  clampRoomSidebarWidth,
  parseNavSidebarWidth,
  parseRoomSidebarWidth,
  readNavSidebarWidth,
  readRoomListCollapsed,
  readRoomSidebarWidth,
  writeNavSidebarWidth,
  writeRoomListCollapsed,
  writeRoomSidebarWidth,
} from '../../src/lib/sidebarPrefs'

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

const NOW = Date.now()
const isoMinutesAgo = (minutes: number) => new Date(NOW - minutes * 60_000).toISOString()

function member(
  id: string,
  roomId: string,
  agentId: string,
  role: string,
  displayName: string,
): RoomMember {
  return { id, roomId, agentId, role, displayName, joinedAt: isoMinutesAgo(120) }
}

function leaderAgent(id: string, name: string, overrides: Partial<Agent> = {}): Agent {
  return {
    id,
    name,
    role: 'leader',
    runtime: 'dsh',
    status: 'idle',
    statusRaw: 'idle',
    ...overrides,
  }
}

function niumaAgent(id: string, name: string, leaderId: string): Agent {
  return {
    id,
    name,
    role: 'niuma',
    runtime: 'opencode',
    status: 'idle',
    statusRaw: 'idle',
    leaderId,
  }
}

function room(overrides: Partial<Room> & Pick<Room, 'id' | 'kind'>): Room {
  return {
    status: 'open',
    latestSeq: 0,
    members: [],
    latestMessage: null,
    ...overrides,
  }
}

const AGENTS: Agent[] = [
  leaderAgent('leader-1', '小周', { status: 'busy', statusRaw: 'busy', directRoomId: 'room-leader-1', nodeId: 'node-1', model: 'model-x' }),
  leaderAgent('leader-2', '老王', { status: 'error', statusRaw: 'error', directRoomId: 'room-leader-2' }),
  niumaAgent('niuma-1', '阿牛', 'leader-1'),
  niumaAgent('niuma-2', '阿花', 'leader-1'),
]

const ROOMS: Room[] = [
  room({
    id: 'room-leader-1',
    kind: 'leader',
    agentId: 'leader-1',
    latestSeq: 5,
    latestMessage: {
      id: 'm5',
      seq: 5,
      createdAt: isoMinutesAgo(5),
      authorId: 'leader-1',
      authorName: '小周',
      authorRole: 'leader',
      kind: 'text',
      text: 'Frame 写好了',
    },
    members: [
      member('mem-boss', 'room-leader-1', '', 'boss', '你'),
      member('mem-leader', 'room-leader-1', 'leader-1', 'leader', '小周'),
    ],
  }),
  room({
    id: 'room-office-1',
    kind: 'office',
    agentId: 'leader-1',
    latestSeq: 4,
    latestMessage: {
      id: 'm4',
      seq: 4,
      createdAt: isoMinutesAgo(2),
      authorId: 'niuma-1',
      authorName: '阿牛',
      authorRole: 'niuma',
      kind: 'text',
      text: '做完了',
    },
    members: [
      member('mem-leader', 'room-office-1', 'leader-1', 'leader', '小周'),
      member('mem-n1', 'room-office-1', 'niuma-1', 'niuma', '阿牛'),
      member('mem-n2', 'room-office-1', 'niuma-2', 'niuma', '阿花'),
    ],
  }),
  room({
    id: 'room-leader-2',
    kind: 'leader',
    agentId: 'leader-2',
    latestSeq: 3,
    latestMessage: {
      id: 'm3',
      seq: 3,
      createdAt: isoMinutesAgo(60),
      authorId: 'leader-2',
      authorName: '老王',
      authorRole: 'leader',
      kind: 'text',
      text: 'Frame 写好了',
      threadRootId: 'root-1',
    },
    members: ['boss', 'leader-2'],
  }),
  room({
    id: 'room-office-2',
    kind: 'office',
    agentId: 'leader-2',
    latestSeq: 0,
    latestMessage: null,
    members: [member('mem-l2', 'room-office-2', 'leader-2', 'leader', '老王')],
  }),
  // Old rooms are never listed.
  room({
    id: 'room-meeting-1',
    kind: 'meeting',
    latestSeq: 99,
    latestMessage: { id: 'm99', seq: 99, createdAt: isoMinutesAgo(1), text: 'meeting noise' },
  }),
  room({
    id: 'room-acceptance-1',
    kind: 'acceptance',
    latestSeq: 98,
    latestMessage: { id: 'm98', seq: 98, createdAt: isoMinutesAgo(1), text: 'acceptance noise' },
  }),
]

const OFFICE_MESSAGES: ChatMessage[] = [
  {
    id: 'office-root',
    seq: 1,
    author: 'leader-1',
    authorName: '小周',
    authorKind: 'leader',
    kind: 'text',
    content: ['团队开始干活'],
    data: {},
  },
  {
    id: 'office-reply',
    seq: 2,
    author: 'niuma-1',
    authorName: '阿牛',
    authorKind: 'niuma',
    kind: 'text',
    content: ['收到'],
    threadRootId: 'office-root',
    data: {},
  },
]

function pageFetch(options: { messages?: ChatMessage[]; rooms?: Room[] } = {}) {
  const messages = options.messages ?? OFFICE_MESSAGES
  const rooms = options.rooms ?? ROOMS
  const posts: Array<{ url: string; body: Record<string, unknown> }> = []
  const fetchMock = vi.fn(async (input: string, init?: RequestInit) => {
    const url = String(input)
    if (url.includes('/messages')) {
      if (init?.method === 'POST') {
        const body = JSON.parse(String(init.body ?? '{}')) as Record<string, unknown>
        posts.push({ url, body })
        return ok({
          message: {
            id: 'sent-1',
            seq: 3,
            author: 'boss',
            authorKind: 'boss',
            kind: 'text',
            content: body.content,
            threadRootId: body.threadRootId,
            clientRequestId: body.clientRequestId,
          },
        })
      }
      return ok({ messages, latestSeq: 2 })
    }
    const single = url.match(/\/rooms\/([^/?]+)(\?|$)/)
    if (single) {
      const id = decodeURIComponent(single[1]!)
      switch (id) {
        case 'room-office-1':
          return ok({
            room: {
              id,
              kind: 'office',
              status: 'open',
              latestSeq: 2,
              members: [
                member('mem-leader', id, 'leader-1', 'leader', '小周'),
                member('mem-n1', id, 'niuma-1', 'niuma', '阿牛'),
                member('mem-n2', id, 'niuma-2', 'niuma', '阿花'),
              ],
            },
          })
        case 'room-leader-1':
          return ok({
            room: { id, kind: 'leader', agentId: 'leader-1', status: 'open', latestSeq: 5, members: ['boss', 'leader-1'] },
          })
        default:
          return ok({
            room: rooms.find((item) => item.id === id) ?? { id, kind: 'leader', status: 'open', latestSeq: 0, members: [] },
          })
      }
    }
    if (url.includes('/rooms')) return ok({ rooms })
    if (url.includes('/agents')) return ok({ agents: AGENTS })
    if (url.includes('/sites')) {
      return ok({ sites: [{ agentId: 'boss', role: 'boss', currentRoomId: 'room-boss', room: { id: 'room-boss', kind: 'boss' } }] })
    }
    if (url.includes('/skills')) return ok({ skills: [] })
    if (url.includes('/nodes')) return ok({ nodes: [{ id: 'node-1', name: 'NodeA', status: 'online' }] })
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
  return { fetchMock, posts }
}

async function waitFor(check: () => boolean, timeoutMs = 1500): Promise<void> {
  const started = Date.now()
  while (!check()) {
    if (Date.now() - started > timeoutMs) throw new Error('waitFor timed out')
    await new Promise((resolve) => setTimeout(resolve, 10))
    await flushPromises()
  }
}

function mountPage(route: Route, options: { messages?: ChatMessage[]; rooms?: Room[] } = {}) {
  const { fetchMock, posts } = pageFetch(options)
  const onNavigate = vi.fn()
  const wrapper = mount(DesktopLeaderPage, {
    attachTo: document.body,
    props: { route, onNavigate },
  })
  return { wrapper, onNavigate, fetchMock, posts }
}

beforeEach(() => {
  resetDraftCacheForTests()
  resetOutboxCacheForTests()
})

describe('room list view model', () => {
  it('formats row times as HH:MM clock labels and shows no dot for idle/stopped leaders', () => {
    expect(formatRoomClockTime(new Date(2026, 11, 26, 12, 12).toISOString())).toBe('12:12')
    expect(formatRoomClockTime(new Date(2026, 11, 26, 0, 5).toISOString())).toBe('00:05')
    expect(formatRoomClockTime(undefined)).toBe('')
    expect(formatRoomClockTime('not-a-date')).toBe('')

    const idle = leaderAgent('leader-idle', '空闲 Leader', { directRoomId: 'room-leader-idle' })
    const views = buildLeaderViews([idle])
    const rows = buildRoomListRows(
      [room({ id: 'room-leader-idle', kind: 'leader', agentId: 'leader-idle', members: ['leader-idle'] })],
      views,
      [idle],
    )
    expect(rows).toHaveLength(1)
    expect(rows[0]!.dotState).toBe('none')
  })

  it('builds the second line: Leader node - runtime - model, Office Niuma count (178)', () => {
    const agents = [
      leaderAgent('leader-1', '小周', { directRoomId: 'room-leader-1', nodeId: 'node-1', model: 'model-x' }),
      leaderAgent('leader-2', '老王', { directRoomId: 'room-leader-2' }),
      niumaAgent('niuma-1', '阿牛', 'leader-1'),
      niumaAgent('niuma-2', '阿花', 'leader-1'),
    ]
    const nodes = [{ id: 'node-1', name: 'NodeA', status: 'online' }] as unknown as ExecutionNode[]
    const leaders = buildLeaderViews(agents, nodes, {
      'leader-1': 'room-leader-1',
      'leader-2': 'room-leader-2',
    })
    const rows = buildRoomListRows(
      [
        room({ id: 'room-leader-1', kind: 'leader', agentId: 'leader-1', members: ['leader-1'] }),
        room({ id: 'room-leader-2', kind: 'leader', agentId: 'leader-2', members: ['leader-2'] }),
        room({ id: 'room-office-1', kind: 'office', agentId: 'leader-1', members: ['leader-1', 'niuma-1', 'niuma-2'] }),
        room({ id: 'room-office-2', kind: 'office', agentId: 'leader-2', members: ['leader-2'] }),
      ],
      leaders,
      agents,
    )
    const byId = (id: string) => rows.find((row) => row.roomId === id)!
    expect(byId('room-leader-1').metaLine).toBe('NodeA - dsh - model-x')
    expect(byId('room-leader-1').subagentCount).toBe(0)
    expect(byId('room-leader-2').metaLine).toBe('未分配 - dsh - runtime 默认')
    expect(byId('room-office-1').metaLine).toBe('Niuma 2')
    expect(byId('room-office-1').subagentCount).toBe(2)
    expect(byId('room-office-2').metaLine).toBe('Niuma 0')
    expect(byId('room-office-2').subagentCount).toBe(0)
  })

  it('sorts newer activity first, empty rooms last, and anchors the active row in place', () => {
    const agents = [
      leaderAgent('leader-a', 'A'),
      leaderAgent('leader-b', 'B'),
      leaderAgent('leader-c', 'C'),
    ]
    const baseRooms = [
      room({ id: 'room-a', kind: 'leader', agentId: 'leader-a', latestMessage: { id: 'a', seq: 3, createdAt: isoMinutesAgo(3), text: 'A' }, members: ['leader-a'] }),
      room({ id: 'room-b', kind: 'leader', agentId: 'leader-b', latestMessage: { id: 'b', seq: 2, createdAt: isoMinutesAgo(2), text: 'B' }, members: ['leader-b'] }),
      room({ id: 'room-c', kind: 'leader', agentId: 'leader-c', latestMessage: { id: 'c', seq: 1, createdAt: isoMinutesAgo(1), text: 'C' }, members: ['leader-c'] }),
      room({ id: 'room-empty', kind: 'leader', agentId: 'leader-a', latestMessage: null, members: ['leader-a'] }),
    ]
    const leaders = buildLeaderViews(agents, [], { 'leader-a': 'room-a', 'leader-b': 'room-b', 'leader-c': 'room-c' })
    const sorted = sortRoomRows(buildRoomListRows(baseRooms, leaders, agents))
    expect(sorted.map((row) => row.roomId)).toEqual(['room-a', 'room-b', 'room-c', 'room-empty'])

    const anchored = anchorActiveRow(sorted, 'room-b', 1)
    expect(anchored.map((row) => row.roomId)).toEqual(['room-a', 'room-b', 'room-c', 'room-empty'])
  })
})

describe('room list in DesktopLeaderPage', () => {
  it('lists leader + team rooms with names, times, previews, dots, no CoS/unread, and navigates', async () => {
    const { wrapper, onNavigate } = mountPage({ name: 'leaders' })
    await waitFor(() => wrapper.findAll('[data-testid="leader-row"]').length === 4)

    const rows = wrapper.findAll('[data-testid="leader-row"]')
    expect(rows.map((row) => row.attributes('data-room-id'))).toEqual([
      'room-leader-1',
      'room-office-1',
      'room-leader-2',
      'room-office-2',
    ])
    const byId = (id: string) => wrapper.get(`[data-testid="leader-row"][data-room-id="${id}"]`)

    // 165: Leader rows are three lines: 小周 / node - runtime - model / 12:12 + preview.
    expect(byId('room-leader-1').get('.room-row-top .leader-name').text()).toBe('小周')
    expect(byId('room-leader-1').get('[data-testid="room-row-meta"]').text()).toBe('NodeA - DSH - model-x')
    const leaderLatest = byId('room-leader-1').get('[data-testid="room-row-latest"]')
    expect(leaderLatest.get('[data-testid="room-row-time"]').text()).toMatch(/^\d{2}:\d{2}$/)
    expect(leaderLatest.get('[data-testid="room-row-latest-text"]').text()).toBe('Frame 写好了')
    expect(byId('room-leader-1').find('.room-row-top [data-testid="room-row-time"]').exists()).toBe(false)
    // 166/178: Office rows are three lines: 小周 的 Office / Niuma N / 12:12 author：preview.
    expect(byId('room-office-1').get('.room-row-top .leader-name').text()).toBe('小周 的 Office')
    expect(byId('room-office-1').get('[data-testid="room-row-meta"]').text()).toBe('Niuma 2')
    const officeLatest = byId('room-office-1').get('[data-testid="room-row-latest"]')
    expect(officeLatest.get('[data-testid="room-row-time"]').text()).toMatch(/^\d{2}:\d{2}$/)
    expect(officeLatest.get('[data-testid="room-row-latest-text"]').text()).toBe('阿牛：做完了')
    expect(byId('room-leader-2').get('[data-testid="room-row-meta"]').text()).toBe('未分配 - DSH - runtime 默认')
    expect(byId('room-leader-2').get('[data-testid="room-row-latest-text"]').text()).toBe('回复：Frame 写好了')
    expect(byId('room-office-2').get('[data-testid="room-row-meta"]').text()).toBe('Niuma 0')
    expect(byId('room-office-2').find('[data-testid="room-row-latest"]').exists()).toBe(false)
    // Line order inside the row: name → meta → time + latest preview.
    const rowHtml = byId('room-leader-1').html()
    expect(rowHtml.indexOf('room-row-top')).toBeLessThan(rowHtml.indexOf('room-row-meta'))
    expect(rowHtml.indexOf('room-row-meta')).toBeLessThan(rowHtml.indexOf('room-row-latest'))
    // Team rows use the fixed 2×2 team avatar grid with the named members
    // (up to 4); missing members leave empty cells.
    const teamCells = (id: string) => byId(id).get('[data-testid="team-avatar"]').findAll('.team-avatar-cell')
    const filledCells = (id: string) =>
      byId(id).get('[data-testid="team-avatar"]').findAll('.team-avatar-cell:not(.is-empty)')
    expect(teamCells('room-office-1')).toHaveLength(4)
    expect(filledCells('room-office-1')).toHaveLength(3)
    expect(byId('room-office-1').get('[data-testid="team-avatar"]').attributes('title')).toBe('小周 的 Office')
    // A one-member team also keeps the 4-cell grid (1 filled, 3 empty).
    expect(teamCells('room-office-2')).toHaveLength(4)
    expect(filledCells('room-office-2')).toHaveLength(1)
    expect(byId('room-office-2').get('[data-testid="team-avatar"]').attributes('title')).toBe('老王 的 Office')
    // Leader rows keep the single avatar, titled with the room name.
    expect(byId('room-leader-1').find('[data-testid="team-avatar"]').exists()).toBe(false)
    expect(byId('room-leader-1').attributes('title')).toBe('小周')
    // The ambiguous per-row info button and the ＋ header button are gone.
    expect(wrapper.findAll('[data-testid="leader-row"] [data-testid="room-info"]')).toHaveLength(0)
    expect(wrapper.findAll('[data-testid="leader-index"] [data-testid="room-info"]')).toHaveLength(0)
    expect(wrapper.find('[data-testid="room-create"]').exists()).toBe(false)

    // Old rows/filters never leak into the new room list.
    const indexText = wrapper.get('[data-testid="leader-index"]').text()
    expect(indexText).not.toContain('room-meeting-1')
    expect(indexText).not.toContain('meeting noise')
    expect(indexText).not.toContain('acceptance noise')
    expect(indexText).not.toContain('dsh')
    expect(wrapper.find('[data-testid="cos-row"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-row-loading"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leader-unread"]').exists()).toBe(false)
    expect(wrapper.find('.unread-badge').exists()).toBe(false)

    // Working = copper dot, error = red dot.
    expect(byId('room-leader-1').get('.room-status-dot').attributes('data-state')).toBe('working')
    expect(byId('room-office-1').get('.room-status-dot').attributes('data-state')).toBe('working')
    expect(byId('room-leader-2').get('.room-status-dot').attributes('data-state')).toBe('error')
    expect(byId('room-office-2').get('.room-status-dot').attributes('data-state')).toBe('error')

    // Row click navigates to that room id.
    await byId('room-office-1').trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/rooms/room-office-1')

    // The page-header 「＋ 创建 leader」 opens the create dialog.
    await wrapper.get('[data-testid="create-leader"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="create-leader-dialog"]').exists()).toBe(true)
  })

  it('freezes the active row slot while its room gets new activity, then re-sorts on switch', async () => {
    const agents = [
      leaderAgent('leader-a', 'A'),
      leaderAgent('leader-b', 'B'),
      leaderAgent('leader-c', 'C'),
    ]
    const makeRooms = (bSeq: number): Room[] => [
      room({ id: 'room-a', kind: 'leader', agentId: 'leader-a', latestSeq: 3, latestMessage: { id: 'a', seq: 3, createdAt: isoMinutesAgo(30), text: 'A' }, members: ['leader-a'] }),
      room({ id: 'room-b', kind: 'leader', agentId: 'leader-b', latestSeq: bSeq, latestMessage: { id: 'b', seq: bSeq, createdAt: isoMinutesAgo(1), text: 'B' }, members: ['leader-b'] }),
      room({ id: 'room-c', kind: 'leader', agentId: 'leader-c', latestSeq: 1, latestMessage: { id: 'c', seq: 1, createdAt: isoMinutesAgo(60), text: 'C' }, members: ['leader-c'] }),
    ]
    const leaders = buildLeaderViews(agents, [], { 'leader-a': 'room-a', 'leader-b': 'room-b', 'leader-c': 'room-c' })
    const wrapper = mount(DesktopLeaderIndex, {
      props: {
        rooms: makeRooms(2),
        agents,
        leaders,
        activeRoomId: 'room-b',
        onSelectRoom: vi.fn(),
        onOpenAgent: vi.fn(),
        onClickIndex: vi.fn(),
        onFocusList: vi.fn(),
        onPointerDown: vi.fn(),
      },
    })
    const order = () => wrapper.findAll('[data-testid="leader-row"]').map((row) => row.attributes('data-room-id'))
    expect(order()).toEqual(['room-a', 'room-b', 'room-c'])

    // B gets a newer message (seq 10): it must not jump while it is active.
    await wrapper.setProps({ rooms: makeRooms(10) })
    await nextTick()
    expect(order()).toEqual(['room-a', 'room-b', 'room-c'])

    // Switching active to C re-sorts by recency around C's new slot.
    await wrapper.setProps({ activeRoomId: 'room-c' })
    await nextTick()
    expect(order()).toEqual(['room-b', 'room-a', 'room-c'])
  })
})

describe('team room route and header', () => {
  it('opens /rooms/{officeRoomId}, loads its messages, sends to that room id, lists members for @, and shares the room header without a settings entry', async () => {
    const { wrapper, onNavigate, fetchMock, posts } = mountPage({
      name: 'leader',
      leaderId: 'room-office-1',
      room: 'direct',
    })
    await waitFor(() => wrapper.find('[data-message-id="office-root"]').exists())

    expect(fetchMock.mock.calls.some(([url]) => String(url).includes('/rooms/room-office-1/messages'))).toBe(true)
    expect(wrapper.get('[data-testid="room-name"]').text()).toBe('小周 的 Office')
    // Team room header and team threads keep the fixed 2×2 team avatar and thread UI.
    expect(wrapper.get('.room-head [data-testid="team-avatar"]').exists()).toBe(true)
    expect(wrapper.get('.room-head [data-testid="team-avatar"]').findAll('.team-avatar-cell')).toHaveLength(4)
    expect(wrapper.find('[data-testid="thread-summary"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="message-reply"]').exists()).toBe(true)
    const headerText = wrapper.get('.room-head').text()
    expect(headerText).not.toContain('未回复')
    expect(wrapper.find('[data-testid="unreplied-retry"]').exists()).toBe(false)
    expect(wrapper.find('.room-site').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leader-config-open"]').exists()).toBe(false)
    // Shared header: Office rooms are teams, not agents with a status, node,
    // runtime or model (107/177) and have no settings entry.
    expect(wrapper.find('.room-meta').exists()).toBe(false)
    expect(wrapper.get('[data-testid="room-head-row"]').text()).toBe('小周 的 Office')
    expect(wrapper.get('.room-head').text()).not.toContain('NodeA')
    expect(wrapper.get('.room-head').text()).not.toContain('DSH')
    expect(wrapper.get('.room-head').text()).not.toContain('model-x')
    expect(wrapper.find('[data-testid="room-status"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="room-head-node"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="room-head-runtime"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="room-head-model"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="room-info"]').exists()).toBe(false)

    // @ candidates include this team room's members (Leader + niumas).
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.innerHTML = '@'
    Object.defineProperty(editor, 'innerText', { configurable: true, get: () => '@' })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    const candidateMenu = document.body.querySelector('[data-testid="composer-candidates"]')
    expect(candidateMenu).toBeTruthy()
    expect(candidateMenu!.textContent ?? '').toContain('小周')
    expect(candidateMenu!.textContent ?? '').toContain('阿牛')
    expect(candidateMenu!.textContent ?? '').toContain('阿花')
    expect(candidateMenu!.textContent ?? '').not.toContain('CoS')

    // Sending posts to the office room id.
    editor.innerHTML = '大家好'
    Object.defineProperty(editor, 'innerText', { configurable: true, get: () => '大家好' })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await waitFor(() => posts.length === 1)
    expect(posts[0]!.url).toContain('/rooms/room-office-1/messages')
    expect(posts[0]!.body.content).toEqual(['大家好'])
  })

  it('leader-room @ candidates list the Leader only and never CoS (072)', async () => {
    const { wrapper } = mountPage({ name: 'leader', leaderId: 'room-leader-1', room: 'direct' })
    await waitFor(() => wrapper.find('[data-testid="message-item"]').exists())
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.innerHTML = '@'
    Object.defineProperty(editor, 'innerText', { configurable: true, get: () => '@' })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    const candidateMenu = document.body.querySelector('[data-testid="composer-candidates"]')
    expect(candidateMenu).toBeTruthy()
    expect(candidateMenu!.textContent ?? '').toContain('小周')
    expect(candidateMenu!.textContent ?? '').not.toContain('CoS')
  })

  it('keeps ?thread= working when the URL carries the room id', async () => {
    const { wrapper } = mountPage({
      name: 'leader',
      leaderId: 'room-office-1',
      room: 'direct',
      thread: 'office-reply',
    })
    await waitFor(() => wrapper.find('[data-testid="thread-panel"]').exists())
    const panel = wrapper.get('[data-testid="thread-panel"]')
    expect(panel.get('[data-testid="thread-root-text"]').text()).toContain('团队开始干活')
    expect(panel.get('[data-testid="thread-reply"]').text()).toContain('收到')
  })

  it('maps legacy /rooms/{leaderId} to that Leader room and ignores ?thread= there', async () => {
    const { wrapper, fetchMock } = mountPage({
      name: 'leader',
      leaderId: 'leader-1',
      room: 'direct',
      thread: 'office-reply',
    })
    await waitFor(() => wrapper.find('[data-message-id="office-root"]').exists())
    await waitFor(() => wrapper.find('[data-message-id="office-reply"]').exists())
    expect(wrapper.get('[data-testid="room-name"]').text()).toBe('小周')
    expect(
      fetchMock.mock.calls.some(([url]) => String(url).includes('/rooms/room-leader-1/messages')),
    ).toBe(true)
    // Leader rooms have no thread UI: the deep link degrades to the main room.
    expect(wrapper.find('[data-testid="thread-panel"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="thread-summary"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="message-reply"]').exists()).toBe(false)
    // The existing reply is shown inline as a one-line quote (reference form).
    const reply = wrapper.get('[data-message-id="office-reply"]')
    expect(reply.get('[data-testid="message-quote-ref"]').text()).toContain('团队开始干活')
    expect(reply.find('[data-testid="message-quote"]').exists()).toBe(true)
  })
})

describe('room summary contract and direct room-id routing', () => {
  it('listRooms keeps latestMessage and member rows from T7 summaries', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        ok({
          rooms: [
            {
              room: { id: 'room-office-9', kind: 'office', status: 'open', latestSeq: 7 },
              members: [
                { id: 'm1', roomId: 'room-office-9', agentId: 'leader-9', role: 'leader', displayName: '小九', joinedAt: '2026-12-01T00:00:00Z' },
                { id: 'm2', roomId: 'room-office-9', agentId: 'niuma-9', role: 'niuma', displayName: '阿九', joinedAt: '2026-12-01T00:00:00Z' },
              ],
              latestMessage: {
                id: 'msg-7',
                seq: 7,
                createdAt: '2026-12-25T10:00:00Z',
                authorId: 'niuma-9',
                authorName: '阿九',
                authorRole: 'niuma',
                kind: 'text',
                text: '交付完成',
                threadRootId: 'root-1',
              },
            },
          ],
        }),
      ),
    )
    const [room] = await listRooms()
    expect(room!.latestMessage).toMatchObject({
      id: 'msg-7',
      seq: 7,
      authorName: '阿九',
      text: '交付完成',
      threadRootId: 'root-1',
    })
    expect(room!.members).toHaveLength(2)
    expect(room!.members[0]).toMatchObject({ agentId: 'leader-9', role: 'leader', displayName: '小九' })
  })

  it('opens /rooms/{leaderRoomId} as the Leader room', async () => {
    const { wrapper, fetchMock } = mountPage({
      name: 'leader',
      leaderId: 'room-leader-1',
      room: 'direct',
    })
    await waitFor(() => wrapper.find('[data-testid="message-item"]').exists())
    expect(wrapper.get('[data-testid="room-name"]').text()).toBe('小周')
    expect(
      fetchMock.mock.calls.some(([url]) => String(url).includes('/rooms/room-leader-1/messages')),
    ).toBe(true)
    expect(wrapper.find('[data-testid="room-info"]').exists()).toBe(true)
  })
})

describe('room list search and shared header', () => {
  it('filters rooms by room name or Leader name, case-insensitively, with an empty-search state', async () => {
    const wrapper = mount(DesktopLeaderIndex, {
      props: {
        rooms: ROOMS,
        agents: AGENTS,
        leaders: buildLeaderViews(AGENTS, []),
        activeRoomId: 'room-leader-1',
        onSelectRoom: vi.fn(),
        onClickIndex: vi.fn(),
        onFocusList: vi.fn(),
        onPointerDown: vi.fn(),
      },
    })
    const rows = () => wrapper.findAll('[data-testid="leader-row"]').map((row) => row.attributes('data-room-id'))
    expect(rows()).toEqual(['room-leader-1', 'room-office-1', 'room-leader-2', 'room-office-2'])

    const search = wrapper.get('[data-testid="leader-search"]')
    // Room name match (Office).
    await search.setValue('office')
    expect(rows()).toEqual(['room-office-1', 'room-office-2'])

    // Leader name match (小周 owns both Office + Leader rooms).
    await search.setValue('小周')
    expect(rows()).toEqual(['room-leader-1', 'room-office-1'])

    // Case-insensitive room kind name.
    await search.setValue('OFFICE')
    expect(rows()).toEqual(['room-office-1', 'room-office-2'])

    // No match → search empty state (not the "no rooms" empty state).
    await search.setValue('不存在')
    expect(rows()).toEqual([])
    expect(wrapper.find('[data-testid="leader-empty"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="leader-search-empty"]').text()).toContain('没有匹配的房间')
    expect(wrapper.get('.index-head-right').text()).toContain('00')

    // Clear button restores the full list; Esc clears too.
    await wrapper.get('[data-testid="leader-search-reset"]').trigger('click')
    expect(rows()).toHaveLength(4)
    await search.setValue('老王')
    expect(rows()).toEqual(['room-leader-2', 'room-office-2'])
    await search.trigger('keydown', { key: 'Escape' })
    expect(rows()).toHaveLength(4)
  })

  it('keeps searching/rows inside the scrollable list column (root list is the scroll container)', () => {
    const wrapper = mount(DesktopLeaderIndex, {
      props: {
        rooms: ROOMS,
        agents: AGENTS,
        leaders: buildLeaderViews(AGENTS, []),
        onClickIndex: vi.fn(),
        onFocusList: vi.fn(),
        onPointerDown: vi.fn(),
      },
    })
    const root = wrapper.get('[data-testid="leader-index"]')
    expect(root.classes()).toContain('leader-index-inner')
    expect(root.find('[data-testid="leader-search"]').exists()).toBe(true)
    // Rows stay keyboard operable.
    expect(root.get('[data-testid="leader-row"]').attributes('tabindex')).toBe('0')
  })

  it('Leader room header shares the single-row layout: name, status icon, node, runtime, model (no room-meta)', async () => {
    const { wrapper } = mountPage({ name: 'leader', leaderId: 'room-leader-1', room: 'direct' })
    await waitFor(() => wrapper.find('[data-testid="room-head-row"]').exists())
    expect(wrapper.get('.page-title').text()).toBe('房间')
    expect(wrapper.get('[data-testid="room-name"]').text()).toBe('小周')
    expect(wrapper.find('.room-meta').exists()).toBe(false)
    expect(wrapper.find('.room-title-row').exists()).toBe(false)
    const row = wrapper.get('[data-testid="room-head-row"]')
    const status = row.get('[data-testid="room-status"]')
    expect(status.attributes('data-presence')).toBe('working')
    expect(status.attributes('data-status-icon')).toBe('status-working')
    expect(status.attributes('title')).toContain('工作中')
    expect(status.attributes('aria-label')).toContain('工作中')
    expect(row.get('[data-testid="room-head-node"]').text()).toBe('NodeA')
    expect(row.get('[data-testid="room-head-runtime"]').text().toLowerCase()).toBe('dsh')
    expect(row.get('[data-testid="room-head-model"]').text()).toBe('model-x')
    // Order in the single row: name → status → node → runtime → model.
    const html = row.html()
    const positions = ['room-name', 'room-status', 'room-head-node', 'room-head-runtime', 'room-head-model'].map((id) =>
      html.indexOf(`data-testid="${id}"`),
    )
    expect(positions.every((pos) => pos >= 0)).toBe(true)
    expect([...positions].sort((a, b) => a - b)).toEqual(positions)
    // Leader room keeps the settings entry (gear icon, 设置 semantics).
    const info = wrapper.get('[data-testid="room-info"]')
    expect(info.exists()).toBe(true)
    expect(info.attributes('title')).toBe('设置')
    expect(info.attributes('aria-label')).toBe('设置')
    expect(info.find('svg circle').exists()).toBe(true)
  })

  it('aligns the room header row with the room body padding and centers the settings gear (176)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const pageSource = readFileSync(resolve(process.cwd(), 'src/components/leader/DesktopLeaderPage.vue'), 'utf8')
    const appCss = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')
    // Header inset mirrors the message area: 14px top/bottom, 20px sides on
    // desktop (the same values as .room-body), 12px/16px on mobile.
    expect(pageSource).toMatch(/\.room-head \{ padding: var\(--space-3-5\) var\(--space-5\); \}/)
    expect(pageSource).toMatch(/\.room-head \{ padding: var\(--space-3\) var\(--space-4\); \}/)
    expect(appCss).toMatch(/\.room-body \{ padding: var\(--space-3-5\) var\(--space-5\) var\(--space-5\); \}/)
    // The gear is positioned inside the measured header column (not the card
    // edge) and vertically centered on the 24px header row.
    expect(appCss).toMatch(/\.room-head-inner \{ position: relative; \}/)
    expect(appCss).toMatch(/\.room-config-entry \{ position: absolute; right: 0; top: 50%; transform: translateY\(-50%\); \}/)
    expect(appCss).not.toMatch(/\.room-config-entry \{[^}]*top:\s*15px/)

    const { wrapper } = mountPage({ name: 'leader', leaderId: 'room-leader-1', room: 'direct' })
    await waitFor(() => wrapper.find('[data-testid="room-head-row"]').exists())
    const inner = wrapper.get('.room-head-inner')
    expect(inner.classes()).toContain('room-head-inner--with-entry')
    expect(inner.get('[data-testid="room-head-row"]').exists()).toBe(true)
    expect(inner.get('.room-config-entry[data-testid="room-info"]').exists()).toBe(true)
  })

  it('shows the nav-style left highlight bar on the active room row in list and rail (194)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const appCss = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')
    // Same copper rounded bar as .nav-item.active::before.
    expect(appCss).toMatch(/\.nav-item\.active::before \{[^}]*width:\s*2px;[^}]*border-radius:\s*var\(--radius-2\);[^}]*background:\s*var\(--copper\)/)
    expect(appCss).toMatch(
      /\.leader-row\.active::before \{[^}]*content:\s*"";[^}]*position:\s*absolute;[^}]*width:\s*2px;[^}]*border-radius:\s*var\(--radius-2\);[^}]*background:\s*var\(--copper\)/,
    )
    expect(appCss).toMatch(/\.leader-row\.active::before \{\s*left:\s*calc\(var\(--space-2-5\) \* -1\);\s*\}/)
    // The list column must not clip the bar outside the row: the scroll
    // container starts 12px left of the rows and rows keep their padding, so
    // the bar sits in the gutter and never overlaps the avatar.
    expect(appCss).toMatch(
      /\.leader-index \{\s*display:\s*flex;\s*flex-direction:\s*column;\s*min-height:\s*0;\s*overflow:\s*visible;\s*\}/,
    )
    expect(appCss).toMatch(
      /\.leader-index > \.leader-index-inner \{[^}]*margin-left: calc\(var\(--space-3\) \* -1\);[^}]*padding-left: var\(--space-3\);/,
    )

    const baseProps = {
      rooms: ROOMS,
      agents: AGENTS,
      leaders: buildLeaderViews(AGENTS, []),
      onSelectRoom: vi.fn(),
      onClickIndex: vi.fn(),
      onFocusList: vi.fn(),
      onPointerDown: vi.fn(),
    }
    for (const activeRoomId of ['room-leader-1', 'room-office-1']) {
      for (const collapsed of [false, true]) {
        const wrapper = mount(DesktopLeaderIndex, { props: { ...baseProps, activeRoomId, collapsed } })
        const active = wrapper.findAll('[data-testid="leader-row"].active')
        expect(active).toHaveLength(1)
        expect(active[0]!.attributes('aria-current')).toBe('true')
        expect(active[0]!.attributes('data-room-id')).toBe(activeRoomId)
        expect(active[0]!.classes()).toEqual(expect.arrayContaining(['leader-row', 'room-row', 'active']))
        expect(wrapper.findAll('[data-testid="leader-row"][aria-current="true"]')).toHaveLength(1)
        wrapper.unmount()
      }
    }
  })

  it('collapsed rail rows keep the room name under the avatar', () => {
    const wrapper = mount(DesktopLeaderIndex, {
      props: {
        rooms: ROOMS,
        agents: AGENTS,
        leaders: buildLeaderViews(AGENTS, []),
        activeRoomId: 'room-leader-1',
        collapsed: true,
        onSelectRoom: vi.fn(),
        onClickIndex: vi.fn(),
        onFocusList: vi.fn(),
        onPointerDown: vi.fn(),
      },
    })
    expect(wrapper.findAll('[data-testid="leader-row"] .leader-rail-meta')).toHaveLength(4)
    expect(
      wrapper.findAll('[data-testid="leader-row"] .leader-rail-name').map((name) => name.text()),
    ).toEqual(['小周', '小周 的 Office', '老王', '老王 的 Office'])
    // The first row's presence dot stays on the avatar; the rail name is hidden
    // from assistive tech because the row aria-label already carries the name.
    expect(wrapper.get('[data-testid="leader-row"] .leader-rail-meta').attributes('aria-hidden')).toBe('true')
  })

  it('collapsed rail shows only a search icon; activating it expands and focuses the search input', async () => {
    const onSearchExpand = vi.fn()
    const wrapper = mount(DesktopLeaderIndex, {
      attachTo: document.body,
      props: {
        rooms: ROOMS,
        agents: AGENTS,
        leaders: buildLeaderViews(AGENTS, []),
        activeRoomId: 'room-leader-1',
        collapsed: true,
        onSelectRoom: vi.fn(),
        onSearchExpand,
        onClickIndex: vi.fn(),
        onFocusList: vi.fn(),
        onPointerDown: vi.fn(),
      },
    })
    expect(wrapper.find('[data-testid="leader-search"]').exists()).toBe(false)
    const icon = wrapper.get('[data-testid="leader-search-expand"]')
    expect(icon.attributes('aria-label')).toBe('搜索房间')
    expect(icon.attributes('title')).toBe('搜索房间')
    expect(icon.find('svg').exists()).toBe(true)
    await icon.trigger('click')
    expect(onSearchExpand).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('prevents the search expand button from taking focus and refocuses once the input mounts later', async () => {
    const onSearchExpand = vi.fn()
    const wrapper = mount(DesktopLeaderIndex, {
      attachTo: document.body,
      props: {
        rooms: ROOMS,
        agents: AGENTS,
        leaders: buildLeaderViews(AGENTS, []),
        activeRoomId: 'room-leader-1',
        collapsed: true,
        onSelectRoom: vi.fn(),
        onSearchExpand,
        onClickIndex: vi.fn(),
        onFocusList: vi.fn(),
        onPointerDown: vi.fn(),
      },
    })
    const icon = wrapper.get('[data-testid="leader-search-expand"]')
    // The browser focuses a clicked button on mousedown; that focusin used to
    // expand the list before click and drop the search focus.
    const down = new MouseEvent('mousedown', { bubbles: true, cancelable: true })
    icon.element.dispatchEvent(down)
    expect(down.defaultPrevented).toBe(true)
    await icon.trigger('click')
    expect(wrapper.find('[data-testid="leader-search"]').exists()).toBe(false)
    // Parent expands on a later tick: focus lands once the input mounts.
    await wrapper.setProps({ collapsed: false })
    await flushPromises()
    await nextTick()
    expect(document.activeElement).toBe(wrapper.get('[data-testid="leader-search"]').element)
    wrapper.unmount()
  })

  it('aligns the avatar with the room name and keeps a stable rail animation anchor', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const appCss = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')
    // 141/142: three-line rows are top-aligned; avatar top = room name top.
    expect(appCss).toMatch(/\.leader-layout:not\(\.is-open\) \.leader-row \{[^}]*align-items:\s*flex-start/)
    expect(appCss).toMatch(/\.leader-layout:not\(\.is-open\) \.leader-row \{[^}]*padding:\s*var\(--space-3\) var\(--space-5\) var\(--space-2-5\)/)
    expect(appCss).toMatch(/\.leader-layout:not\(\.is-open\) \.leader-row \.leader-main \{[^}]*align-self:\s*flex-start/)
    // 143: collapsed rail keeps the same avatar anchor (left/top padding) and
    // fades text instead of removing it, so width transitions do not jump.
    expect(appCss).toMatch(/\.leader-layout\.is-open \.leader-row \{[^}]*padding:\s*var\(--space-3\) 0 var\(--space-2-5\) var\(--space-5\)/)
    expect(appCss).toMatch(/\.leader-layout\.is-open \.leader-row \.ui-row__leading \{[^}]*transform:\s*none/)
    expect(appCss).toMatch(/\.leader-layout\.is-open \.leader-row \.leader-main \{[^}]*display:\s*grid/)
    expect(appCss).toMatch(/\.leader-layout\.is-open \.leader-row \.leader-main \{[^}]*opacity:\s*0/)
    expect(appCss).toMatch(/\.leader-layout:not\(\.is-open\) \.leader-row \.leader-main \{[^}]*opacity:\s*1/)
    expect(appCss).toMatch(/\.leader-index \{[^}]*transition:\s*width \.32s var\(--ease\), flex-basis \.32s var\(--ease\)/)
    expect(appCss).toMatch(/\.leader-rail-name \{[^}]*top:\s*calc\(var\(--space-3\) \+ 32px \+ var\(--space-1-5\)\)/)
  })

  it('expands the collapsed rail and focuses the search input from the room page', async () => {
    const { wrapper } = mountPage({ name: 'leader', leaderId: 'room-leader-1', room: 'direct' })
    await waitFor(() => wrapper.find('[data-testid="room-head-row"]').exists())
    expect(wrapper.find('[data-testid="leader-search"]').exists()).toBe(false)
    await wrapper.get('[data-testid="leader-search-expand"]').trigger('click')
    await waitFor(() => wrapper.find('[data-testid="leader-search"]').exists())
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get('[data-testid="leader-search"]').element)
  })
})

describe('TeamAvatar fixed grid', () => {
  it('always renders four cells in a 2×2 grid, filling only the known members', () => {
    const one = mount(TeamAvatar, {
      props: { members: [{ id: 'l1', name: '小周' }], name: '小周', title: '小周 的 Office' },
    })
    expect(one.findAll('.team-avatar-cell')).toHaveLength(4)
    expect(one.findAll('.team-avatar-cell:not(.is-empty)')).toHaveLength(1)
    expect(one.findAll('.team-avatar-cell.is-empty')).toHaveLength(3)
    expect(one.classes()).not.toContain('team-avatar--single')

    const four = mount(TeamAvatar, {
      props: {
        members: [
          { id: 'l1', name: 'A' },
          { id: 'n1', name: 'B' },
          { id: 'n2', name: 'C' },
          { id: 'n3', name: 'D' },
          { id: 'n4', name: 'E' },
        ],
      },
    })
    expect(four.findAll('.team-avatar-cell')).toHaveLength(4)
    expect(four.findAll('.team-avatar-cell:not(.is-empty)')).toHaveLength(4)

    const empty = mount(TeamAvatar, { props: { members: [], name: '小周' } })
    expect(empty.findAll('.team-avatar-cell')).toHaveLength(4)
    expect(empty.findAll('.team-avatar-cell:not(.is-empty)')).toHaveLength(1)
  })

  it('constrains its 2×2 tracks so cells cannot outgrow the fixed box (feedback 135)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const sfc = readFileSync(resolve(process.cwd(), 'src/components/ui/TeamAvatar.vue'), 'utf8')
    const style = sfc.slice(sfc.indexOf('<style'))
    // The fixed-size root must pin both of its own tracks, otherwise its auto
    // row grows to the grid's content height and the rows overflow the box.
    expect(style).toMatch(/\.team-avatar\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\)/)
    expect(style).toMatch(/\.team-avatar\s*\{[^}]*grid-template-rows:\s*minmax\(0,\s*1fr\)/)
    // The 2×2 rows and columns share the inner box equally, with min 0.
    expect(style).toMatch(/\.team-avatar-grid\s*\{[^}]*grid-template-columns:\s*repeat\(2,\s*minmax\(0,\s*1fr\)\)/)
    expect(style).toMatch(/\.team-avatar-grid\s*\{[^}]*grid-template-rows:\s*repeat\(2,\s*minmax\(0,\s*1fr\)\)/)
    // Cells lay out as blocks without the inherited line-box strut, and the
    // avatar child is a block filling the cell.
    expect(style).toMatch(/\.team-avatar-cell\s*\{[^}]*line-height:\s*0/)
    expect(style).toMatch(/\.team-avatar-cell :deep\(\.avatar\)\s*\{[^}]*display:\s*block/)
  })
})

describe('room list scrollbar and overflow (issue #37)', () => {
  it('hides the list scrollbar, keeps it scrollable, and blocks horizontal overflow', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const sfc = readFileSync(
      resolve(process.cwd(), 'src/components/leader/DesktopLeaderIndex.vue'),
      'utf8',
    )
    const style = sfc.slice(sfc.indexOf('<style'))
    // Strip block comments so explanatory prose cannot satisfy or trip the
    // declaration assertions below.
    const inner = (style.match(/\.leader-index-inner\s*\{[^}]*\}/)?.[0] ?? '').replace(/\/\*[\s\S]*?\*\//g, '')
    expect(inner).toMatch(/scrollbar-width:\s*none/)
    expect(inner).toMatch(/overflow-x:\s*hidden/)
    expect(inner).toMatch(/min-width:\s*0/)
    // #96: the -12px gutter must not be re-clamped; a max-width here squeezes
    // the inner's margin box to the aside width and clips the list on the right.
    expect(inner).not.toMatch(/max-width/)
    expect(style).toMatch(/\.leader-index-inner::-webkit-scrollbar\s*\{[^}]*display:\s*none/)

    // The list still scrolls vertically (wheel / keyboard) in the desktop layout.
    const appCss = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')
    expect(appCss).toMatch(/\.leader-index > \.leader-index-inner \{[^}]*overflow-y:\s*auto/)
    // The gutter that keeps the active row's ::before bar visible stays in place.
    expect(appCss).toMatch(
      /\.leader-index > \.leader-index-inner \{[^}]*margin-left: calc\(var\(--space-3\) \* -1\);[^}]*padding-left: var\(--space-3\);/,
    )
    // Rail labels stay clipped inside the collapsed sidebar.
    expect(style).toMatch(/:global\(\.leader-layout\.is-open \.leader-rail-meta\)\s*\{[^}]*max-width:\s*100%/)
  })
})

describe('room sidebar archived toggle narrow state (issue #62)', () => {
  function props(overrides: Record<string, unknown> = {}) {
    return {
      rooms: ROOMS,
      agents: AGENTS,
      leaders: buildLeaderViews(AGENTS, []),
      activeRoomId: 'room-leader-1',
      showArchived: false,
      archivedCount: 2,
      onToggleArchived: vi.fn(),
      onSelectRoom: vi.fn(),
      onClickIndex: vi.fn(),
      onFocusList: vi.fn(),
      onPointerDown: vi.fn(),
      ...overrides,
    }
  }

  it('keeps the archived toggle in the expanded list and drops it when collapsed', async () => {
    const expandedProps = props()
    const expanded = mount(DesktopLeaderIndex, { attachTo: document.body, props: expandedProps })
    const toggle = expanded.get('[data-testid="leader-toggle-archived"]')
    expect(toggle.text()).toBe('显示已归档 (2)')
    await toggle.trigger('click')
    expect(expandedProps.onToggleArchived).toHaveBeenCalledTimes(1)
    expanded.unmount()

    const collapsed = mount(DesktopLeaderIndex, {
      attachTo: document.body,
      props: props({ collapsed: true }),
    })
    expect(collapsed.find('[data-testid="leader-toggle-archived"]').exists()).toBe(false)
    collapsed.unmount()
  })

  it('also hides the archived toggle on narrow screens (max-width: 720px)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const sfc = readFileSync(
      resolve(process.cwd(), 'src/components/leader/DesktopLeaderIndex.vue'),
      'utf8',
    )
    const style = sfc.slice(sfc.indexOf('<style'))
    expect(style).toMatch(
      /@media\s*\(max-width:\s*720px\)\s*\{\s*\.archived-toggle\s*\{\s*display:\s*none;\s*\}\s*\}/,
    )
  })
})

describe('room sidebar preferences (issue #43)', () => {
  it('defaults, clamps and rejects invalid stored sidebar widths', () => {
    expect(readRoomSidebarWidth()).toBe(ROOM_SIDEBAR_WIDTH_DEFAULT)
    expect(clampRoomSidebarWidth(10)).toBe(ROOM_SIDEBAR_WIDTH_MIN)
    expect(clampRoomSidebarWidth(9999)).toBe(ROOM_SIDEBAR_WIDTH_MAX)
    expect(clampRoomSidebarWidth(Number.NaN)).toBe(ROOM_SIDEBAR_WIDTH_DEFAULT)
    expect(parseRoomSidebarWidth(null)).toBeNull()
    expect(parseRoomSidebarWidth('  ')).toBeNull()
    expect(parseRoomSidebarWidth('abc')).toBeNull()
    expect(parseRoomSidebarWidth('9999')).toBeNull()
    expect(parseRoomSidebarWidth('300')).toBe(300)

    localStorage.setItem(ROOM_SIDEBAR_WIDTH_KEY, 'abc')
    expect(readRoomSidebarWidth()).toBe(ROOM_SIDEBAR_WIDTH_DEFAULT)
    localStorage.setItem(ROOM_SIDEBAR_WIDTH_KEY, '9999')
    expect(readRoomSidebarWidth()).toBe(ROOM_SIDEBAR_WIDTH_DEFAULT)

    writeRoomSidebarWidth(320)
    expect(localStorage.getItem(ROOM_SIDEBAR_WIDTH_KEY)).toBe('320')
    expect(readRoomSidebarWidth()).toBe(320)
    writeRoomSidebarWidth(9999)
    expect(readRoomSidebarWidth()).toBe(ROOM_SIDEBAR_WIDTH_MAX)
  })

  it('persists the room list expanded/collapsed state with an unset default', () => {
    expect(readRoomListCollapsed()).toBeNull()
    writeRoomListCollapsed(false)
    expect(localStorage.getItem(ROOM_LIST_COLLAPSED_KEY)).toBe('0')
    expect(readRoomListCollapsed()).toBe(false)
    writeRoomListCollapsed(true)
    expect(readRoomListCollapsed()).toBe(true)
    localStorage.setItem(ROOM_LIST_COLLAPSED_KEY, 'garbage')
    expect(readRoomListCollapsed()).toBeNull()
  })

  it('defaults, clamps, persists and rejects invalid global nav widths (#228)', () => {
    expect(readNavSidebarWidth()).toBe(NAV_SIDEBAR_WIDTH_DEFAULT)
    expect(clampNavSidebarWidth(10)).toBe(NAV_SIDEBAR_WIDTH_MIN)
    expect(clampNavSidebarWidth(9999)).toBe(NAV_SIDEBAR_WIDTH_MAX)
    expect(clampNavSidebarWidth(Number.NaN)).toBe(NAV_SIDEBAR_WIDTH_DEFAULT)
    expect(parseNavSidebarWidth('abc')).toBeNull()
    expect(parseNavSidebarWidth('40')).toBeNull()
    expect(parseNavSidebarWidth('400')).toBeNull()
    expect(parseNavSidebarWidth('260')).toBe(260)

    localStorage.setItem(NAV_SIDEBAR_WIDTH_KEY, 'garbage')
    expect(readNavSidebarWidth()).toBe(NAV_SIDEBAR_WIDTH_DEFAULT)
    localStorage.setItem(NAV_SIDEBAR_WIDTH_KEY, '999')
    expect(readNavSidebarWidth()).toBe(NAV_SIDEBAR_WIDTH_DEFAULT)

    writeNavSidebarWidth(264)
    expect(localStorage.getItem(NAV_SIDEBAR_WIDTH_KEY)).toBe('264')
    expect(readNavSidebarWidth()).toBe(264)
    writeNavSidebarWidth(9999)
    expect(readNavSidebarWidth()).toBe(NAV_SIDEBAR_WIDTH_MAX)
  })
})

describe('room sidebar width and expansion persistence (issue #43)', () => {
  const baseProps = () => ({
    rooms: ROOMS,
    agents: AGENTS,
    leaders: buildLeaderViews(AGENTS, []),
    activeRoomId: 'room-leader-1',
    onSelectRoom: vi.fn(),
    onClickIndex: vi.fn(),
    onFocusList: vi.fn(),
    onPointerDown: vi.fn(),
  })

  it('restores a stored width and clamps drag moves while preventing text selection', async () => {
    localStorage.setItem(ROOM_SIDEBAR_WIDTH_KEY, '360')
    const wrapper = mount(DesktopLeaderIndex, { attachTo: document.body, props: baseProps() })
    const resizer = wrapper.get('[data-testid="room-sidebar-resizer"]')
    expect(resizer.attributes('aria-valuenow')).toBe('360')
    expect(wrapper.attributes('style')).toContain('--room-sidebar-width: 360px')

    await resizer.trigger('pointerdown', { clientX: 360, button: 0 })
    expect(document.body.style.userSelect).toBe('none')
    window.dispatchEvent(new MouseEvent('pointermove', { clientX: 900 }))
    await nextTick()
    expect(wrapper.get('[data-testid="room-sidebar-resizer"]').attributes('aria-valuenow')).toBe(
      String(ROOM_SIDEBAR_WIDTH_MAX),
    )
    expect(localStorage.getItem(ROOM_SIDEBAR_WIDTH_KEY)).toBe(String(ROOM_SIDEBAR_WIDTH_MAX))
    window.dispatchEvent(new MouseEvent('pointerup'))
    expect(document.body.style.userSelect).toBe('')
    expect(document.body.style.cursor).toBe('')
    wrapper.unmount()
  })

  it('resizes with arrow keys and the width survives a remount', async () => {
    const first = mount(DesktopLeaderIndex, { attachTo: document.body, props: baseProps() })
    const resizer = first.get('[data-testid="room-sidebar-resizer"]')
    await resizer.trigger('keydown', { key: 'ArrowLeft' })
    const widened = ROOM_SIDEBAR_WIDTH_DEFAULT - 16
    expect(resizer.attributes('aria-valuenow')).toBe(String(widened))
    expect(localStorage.getItem(ROOM_SIDEBAR_WIDTH_KEY)).toBe(String(widened))
    first.unmount()

    const second = mount(DesktopLeaderIndex, { attachTo: document.body, props: baseProps() })
    expect(second.get('[data-testid="room-sidebar-resizer"]').attributes('aria-valuenow')).toBe(
      String(widened),
    )
    second.unmount()
  })

  it('persists expanded/collapsed changes and restores an expanded list after a reload', async () => {
    const onSearchExpand = vi.fn()
    const first = mount(DesktopLeaderIndex, {
      attachTo: document.body,
      props: { ...baseProps(), collapsed: true, onSearchExpand },
    })
    // First visit: nothing stored yet, so the route default (collapsed) is kept.
    await flushPromises()
    await nextTick()
    expect(onSearchExpand).not.toHaveBeenCalled()

    await first.setProps({ collapsed: false })
    expect(localStorage.getItem(ROOM_LIST_COLLAPSED_KEY)).toBe('0')
    await first.setProps({ collapsed: true })
    expect(localStorage.getItem(ROOM_LIST_COLLAPSED_KEY)).toBe('1')
    first.unmount()

    // A reload with the expanded preference asks the parent to expand the list.
    localStorage.setItem(ROOM_LIST_COLLAPSED_KEY, '0')
    const second = mount(DesktopLeaderIndex, {
      attachTo: document.body,
      props: { ...baseProps(), collapsed: true, onSearchExpand },
    })
    await flushPromises()
    await nextTick()
    expect(onSearchExpand).toHaveBeenCalledTimes(1)
    second.unmount()
  })

  it('keeps every :global() selector whole so Vue cannot mangle the scoped CSS (regression)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const sfc = readFileSync(
      resolve(process.cwd(), 'src/components/leader/DesktopLeaderIndex.vue'),
      'utf8',
    )
    const style = sfc.slice(sfc.indexOf('<style'))
    const css = style.replace(/\/\*[\s\S]*?\*\//g, '')
    // Vue's scoped compiler turns `global(A) B { ... }` into `A { ... }`,
    // dropping B; that once hid the whole leader layout. Each :global(...) must
    // wrap the complete selector, so only `{` may follow its closing paren.
    const re = /:global\(/g
    const trailing: string[] = []
    let match: RegExpExecArray | null
    while ((match = re.exec(css))) {
      let depth = 1
      let i = match.index + match[0].length
      while (i < css.length && depth > 0) {
        if (css[i] === '(') depth++
        else if (css[i] === ')') depth--
        i++
      }
      const brace = css.indexOf('{', i)
      trailing.push(css.slice(i, brace < 0 ? undefined : brace).trim())
    }
    expect(trailing.length).toBeGreaterThan(0)
    expect(trailing).toEqual(trailing.map(() => ''))
    // The resizer-hiding rule stays inside a single :global(...).
    expect(style).toMatch(
      /:global\(\.leader-layout:not\(\.is-narrow\) \.leader-index-resizer\)\s*\{\s*display:\s*none;\s*\}/,
    )
  })
})

describe('phone (<=720) room pane — T125-2a (M0/M3/M4)', () => {
  const originalWidth = window.innerWidth
  const setWidth = (value: number) =>
    Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value })

  afterEach(() => {
    setWidth(originalWidth)
  })

  it('opens /rooms/:id in the single pane: SplitLayout is collapsed, header hidden, back bar shown (M0/M3)', async () => {
    setWidth(390)
    const { wrapper, onNavigate } = mountPage({ name: 'leader', leaderId: 'room-leader-1', room: 'direct' })
    await waitFor(() => wrapper.find('[data-testid="message-item"]').exists())

    // Desktop rail rules must not hide the room: the layout is collapsed and
    // the room + composer are rendered next to it (M0).
    const layout = wrapper.get('.leader-layout')
    expect(layout.classes()).toContain('is-open')
    expect(layout.classes()).toContain('collapsed')
    expect(layout.classes()).not.toContain('is-compact')
    expect(wrapper.find('[data-testid="room-head-row"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="chat-composer"]').exists()).toBe(true)
    expect(wrapper.find('section.room').exists()).toBe(true)

    // Compact phone shell: no page header, back-to-list bar instead (M3).
    expect(wrapper.find('.page-title').exists()).toBe(false)
    expect(wrapper.find('.compact-room-bar').exists()).toBe(true)
    await wrapper.get('.compact-room-back').trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/rooms')
  })

  it('keeps the phone list page on the list: no collapsed pane, page header visible (M0/M3)', async () => {
    setWidth(390)
    const { wrapper } = mountPage({ name: 'leaders' })
    await waitFor(() => wrapper.find('[data-testid="leader-row"]').exists())
    expect(wrapper.get('.leader-layout').classes()).not.toContain('collapsed')
    expect(wrapper.get('.page-title').text()).toBe('房间')
    expect(wrapper.find('.compact-room-bar').exists()).toBe(false)
  })

  it('gives the phone room head its own name row, a title and the same meta order (M4)', async () => {
    setWidth(390)
    const { wrapper } = mountPage({ name: 'leader', leaderId: 'room-leader-1', room: 'direct' })
    await waitFor(() => wrapper.find('[data-testid="room-head-row"]').exists())

    const row = wrapper.get('[data-testid="room-head-row"]')
    const name = row.get('[data-testid="room-name"]')
    expect(name.text()).toBe('小周')
    // Truncation never loses the full name.
    expect(name.attributes('title')).toBe('小周')
    expect(row.find('.room-head-break').exists()).toBe(true)
    // Order stays name -> status -> node -> runtime -> model.
    const html = row.html()
    const positions = ['room-name', 'room-status', 'room-head-node', 'room-head-runtime', 'room-head-model'].map(
      (id) => html.indexOf(`data-testid="${id}"`),
    )
    expect(positions.every((pos) => pos >= 0)).toBe(true)
    expect([...positions].sort((a, b) => a - b)).toEqual(positions)
    // The settings entry is still there for Leader rooms.
    expect(wrapper.find('[data-testid="room-info"]').exists()).toBe(true)
  })

  it('keeps the desktop rail rules desktop-only and the phone overrides inside <=720 (source contract)', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const appCss = readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')
    const pageSfc = readFileSync(resolve(process.cwd(), 'src/components/leader/DesktopLeaderPage.vue'), 'utf8')

    // .leader-layout.is-open .leader-main{display:none} must sit inside a
    // min-width:721px block so it never hides phone rows/rooms.
    expect(appCss).toMatch(/@media \(min-width: 721px\) \{\s*\.leader-layout\.is-closed \{/)
    expect(appCss).not.toMatch(/(?:^|\n)\.leader-layout\.is-open \.leader-main \{ display: none; \}/)
    expect(appCss).toMatch(/\n  \.leader-layout\.is-open \.leader-main \{ display: none; \}/)
    // SplitLayout gets the same collapsed binding as the index rail.
    expect(pageSfc).toMatch(
      /<SplitLayout[\s\S]*?:collapsed="paneState === 'open' && !isCompact"[\s\S]*?>/,
    )
    // Phone room-head layout lives in its own <=720 block.
    expect(pageSfc).toMatch(/@media \(max-width: 720px\) \{\s*\.room-head-row \{\s*flex-wrap: wrap;/)
    expect(pageSfc).toMatch(/\.room-head-break \{ display: block; flex: 0 0 100%; height: 0; \}/)
  })
})
