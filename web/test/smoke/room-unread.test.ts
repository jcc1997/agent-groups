import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { normalizeRoom } from '../../src/api/rooms'
import type { Room } from '../../src/api/types'
import GlobalNav from '../../src/components/GlobalNav.vue'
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
  return { id: 'room-1', kind: 'leader', status: 'open', latestSeq: 1, members: [], ...over }
}

describe('room unread projection (real Pinia store, fetch stub)', () => {
  it('reads the unread count from the room summary payload', () => {
    expect(normalizeRoom({ id: 'r1', kind: 'leader', unreadCount: 7 }).unreadCount).toBe(7)
    expect(normalizeRoom({ id: 'r1', kind: 'leader', unread_count: 2 }).unreadCount).toBe(2)
    expect(normalizeRoom({ id: 'r1', kind: 'leader' }).unreadCount).toBeUndefined()
  })

  it('seeds unread from GET /rooms and keeps it live from SSE', () => {
    const fetchMock = vi.fn().mockResolvedValue(
      okResponse({
        rooms: [{ room: { id: 'room-1', kind: 'leader', status: 'open' }, latestSeq: 5, unreadCount: 2 }],
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const rooms = useRoomsStore()

    return rooms.loadAllRooms().then(() => {
      expect(rooms.unreadOf('room-1')).toBe(2)

      // A new message from another member raises the entry counter.
      rooms.applyIncomingMessage({
        roomId: 'room-1',
        message: { id: 'msg-1', seq: 6, author: 'leader-a', authorKind: 'leader', kind: 'text', content: ['hi'] },
      })
      expect(rooms.unreadOf('room-1')).toBe(3)

      // Replayed SSE of the same message never double counts.
      rooms.applyIncomingMessage({
        roomId: 'room-1',
        message: { id: 'msg-1', seq: 6, author: 'leader-a', authorKind: 'leader', kind: 'text', content: ['hi'] },
      })
      expect(rooms.unreadOf('room-1')).toBe(3)

      // The boss's own message is already read (sending advances the cursor).
      rooms.applyIncomingMessage({
        roomId: 'room-1',
        message: { id: 'msg-2', seq: 7, author: 'boss', authorKind: 'boss', kind: 'text', content: ['mine'] },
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

  it('keeps unread when a room closes', () => {
    const rooms = useRoomsStore()
    rooms.upsertRoom(room({ id: 'room-closed-1', kind: 'office', unreadCount: 2 }))
    rooms.setUnread('room-closed-1', 2)

    rooms.applyRoomClosed({ room: { id: 'room-closed-1', kind: 'office', status: 'open' } })

    expect(rooms.unreadOf('room-closed-1')).toBe(2)
  })

  it('does not raise unread for a late message update in a closed room', () => {
    const rooms = useRoomsStore()
    rooms.upsertRoom(room({ id: 'room-closed-2', kind: 'office', status: 'closed', unreadCount: 0 }))
    rooms.setUnread('room-closed-2', 0)

    // A late message.updated for a message not loaded locally looks "new".
    rooms.applyIncomingMessage({
      roomId: 'room-closed-2',
      message: { id: 'msg-update', seq: 1, author: 'leader-a', authorKind: 'leader', kind: 'text', content: ['edited'] },
    })

    expect(rooms.unreadOf('room-closed-2')).toBe(0)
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

  it('GlobalNav shows no unread red dots', () => {
    const globalNav = mount(GlobalNav, {
      props: { active: 'leaders', onNavigate: vi.fn(), version: '1.2.3' },
    })
    expect(globalNav.find('[data-testid="nav-leaders-unread"]').exists()).toBe(false)
    expect(globalNav.find('.unread-pill').exists()).toBe(false)
  })

  it('Tabs exposes the unread count and its accessible label', () => {
    const wrapper = mount(Tabs, {
      props: {
        items: [
          { id: 'direct', label: 'Leader 房间' },
          { id: 'projects', label: '项目', badge: '3', alert: true, ariaLabel: '项目，3 条未读消息' },
        ],
        modelValue: 'direct',
        onSelect: vi.fn(),
      },
    })
    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs[0]?.attributes('aria-label')).toBeUndefined()
    expect(tabs[1]?.attributes('aria-label')).toBe('项目，3 条未读消息')
    expect(tabs[1]?.text()).toContain('3')
    expect(tabs[1]?.find('.tab-badge.alert').exists()).toBe(true)
  })
})
