import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { normalizeRoom } from '../../src/api/rooms'
import type { Room } from '../../src/api/types'
import GlobalNav from '../../src/components/GlobalNav.vue'
import MobileTabbar from '../../src/components/MobileTabbar.vue'
import RoomTabs from '../../src/components/room/RoomTabs.vue'
import Tabs from '../../src/components/ui/Tabs.vue'
import UnreadPill from '../../src/components/ui/UnreadPill.vue'
import { useRoomsStore } from '../../src/stores/rooms'

function envelope(payload: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  } as unknown as Response
}

function okResponse(data: unknown): Response {
  return envelope({ ok: true, data })
}

function room(over: Partial<Room> = {}): Room {
  return { id: 'room-1', kind: 'meeting', status: 'open', latestSeq: 1, members: [], ...over }
}

describe('room unread projection (real Pinia store, fetch stub)', () => {
  it('reads the unread count from the room summary payload', () => {
    expect(normalizeRoom({ id: 'r1', kind: 'meeting', unreadCount: 7 }).unreadCount).toBe(7)
    expect(normalizeRoom({ id: 'r1', kind: 'meeting', unread_count: 2 }).unreadCount).toBe(2)
    expect(normalizeRoom({ id: 'r1', kind: 'meeting' }).unreadCount).toBeUndefined()
  })

  it('seeds unread from GET /rooms and keeps it live from SSE', () => {
    const fetchMock = vi.fn().mockResolvedValue(
      okResponse({
        rooms: [{ room: { id: 'room-1', kind: 'meeting', status: 'open' }, latestSeq: 5, unreadCount: 2 }],
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    return rooms.loadAllRooms().then(() => {
      expect(rooms.unreadOf('room-1')).toBe(2)

      // A new message from another member raises the entry counter.
      rooms.applyIncomingMessage({
        roomId: 'room-1',
        message: { id: 'msg-1', seq: 6, author: 'leader-a', authorKind: 'leader', kind: 'text', text: 'hi' },
      })
      expect(rooms.unreadOf('room-1')).toBe(3)

      // Replayed SSE of the same message never double counts.
      rooms.applyIncomingMessage({
        roomId: 'room-1',
        message: { id: 'msg-1', seq: 6, author: 'leader-a', authorKind: 'leader', kind: 'text', text: 'hi' },
      })
      expect(rooms.unreadOf('room-1')).toBe(3)

      // The boss's own message is already read (sending advances the cursor).
      rooms.applyIncomingMessage({
        roomId: 'room-1',
        message: { id: 'msg-2', seq: 7, author: 'boss', authorKind: 'boss', kind: 'text', text: 'mine' },
      })
      expect(rooms.unreadOf('room-1')).toBe(3)
    })
  })

  it('clears the entry when the room is read (GET messages)', async () => {
    const fetchMock = vi.fn().mockResolvedValue(okResponse({ messages: [], latestSeq: 9 }))
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()
    rooms.upsertRoom(room({ unreadCount: 4 }))
    expect(rooms.unreadOf('room-1')).toBe(4)

    await rooms.loadMessages('room-1', { limit: 100 })

    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/v1/rooms/room-1/messages?limit=100')
    expect(rooms.unreadOf('room-1')).toBe(0)
  })
})

describe('unread indicators', () => {
  it('UnreadPill renders a dot by default and a capped count with an accessible name', () => {
    const dot = mount(UnreadPill)
    expect(dot.text()).toBe('')
    expect(dot.classes()).not.toContain('is-count')
    expect(dot.attributes('aria-label')).toBe('有未读消息')

    const count = mount(UnreadPill, { props: { count: 120 } })
    expect(count.text()).toBe('99+')
    expect(count.classes()).toContain('is-count')
    expect(count.attributes('aria-label')).toBe('99+ 条未读消息')
  })

  it('GlobalNav and MobileTabbar mark only the sections with unread rooms', () => {
    const globalNav = mount(GlobalNav, {
      props: { active: 'leaders', onNavigate: vi.fn(), unread: { leaders: true } },
    })
    expect(globalNav.find('[data-testid="nav-leaders-unread"]').exists()).toBe(true)
    expect(globalNav.find('[data-testid="nav-meetings-unread"]').exists()).toBe(false)

    const tabbar = mount(MobileTabbar, {
      props: { active: 'meetings', onNavigate: vi.fn(), unread: { meetings: true } },
    })
    expect(tabbar.find('[data-testid="nav-meetings-unread"]').exists()).toBe(true)
    expect(tabbar.find('[data-testid="nav-leaders-unread"]').exists()).toBe(false)
  })

  it('RoomTabs shows unread on non-active rooms only', () => {
    const wrapper = mount(RoomTabs, {
      props: {
        rooms: [
          room({ id: 'direct-1', kind: 'direct', unreadCount: 0 }),
          room({ id: 'meeting-1', kind: 'meeting', unreadCount: 2 }),
        ],
        activeRoomId: 'direct',
        onSelect: vi.fn(),
      },
    })
    expect(wrapper.find('[data-testid="room-option-unread-meeting-1"]').text()).toBe('2')
    expect(wrapper.find('[data-testid="room-option-unread-direct"]').exists()).toBe(false)
  })

  it('Tabs exposes the unread count and its accessible label', () => {
    const wrapper = mount(Tabs, {
      props: {
        items: [
          { id: 'direct', label: 'Leader 房间' },
          { id: 'acceptance', label: '验收', badge: '3', alert: true, ariaLabel: '验收，3 条未读消息' },
        ],
        modelValue: 'direct',
        onSelect: vi.fn(),
      },
    })
    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs[0]?.attributes('aria-label')).toBeUndefined()
    expect(tabs[1]?.attributes('aria-label')).toBe('验收，3 条未读消息')
    expect(tabs[1]?.text()).toContain('3')
    expect(tabs[1]?.find('.tab-badge.alert').exists()).toBe(true)
  })
})
