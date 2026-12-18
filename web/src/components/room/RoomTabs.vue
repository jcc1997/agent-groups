<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Room } from '../../api/types'
import { isRoomClosed, roomKindLabel } from '../../lib/agent'
import UnreadPill from '../ui/UnreadPill.vue'

/**
 * RoomTabs (D6 §7.6 component boundary): every boss-visible room of the selected
 * leader in one control. `kind=work` is hidden entirely (lead ruling Q4: boss is
 * not a member; backend excludes it from boss room lists). Direct stays on the
 * leader page; meeting/acceptance navigate to their room page.
 */
const props = defineProps<{
  rooms: Room[]
  activeRoomId: string
  onSelect: (target: Room | 'direct') => void
  /** Live unread lookup (store-backed); falls back to the room summary field. */
  unreadOf?: (roomId: string) => number
}>()

const order: Record<string, number> = { direct: 0, meeting: 1, acceptance: 2 }

// Boss-visible rooms only: work rooms are reserved for agents (lead ruling Q4).
const visibleRooms = computed(() => props.rooms.filter((room) => room.kind !== 'work'))

const items = computed(() => {
  const unreadFor = (room?: Room): number => (room ? props.unreadOf?.(room.id) ?? room.unreadCount ?? 0 : 0)
  // The hub calls the boss↔leader room `leader` (legacy payloads: `direct`).
  const isDirect = (room: Room): boolean => room.kind === 'direct' || room.kind === 'leader'
  const direct = visibleRooms.value.find(isDirect)
  const rest = visibleRooms.value
    .filter((room) => !isDirect(room))
    .slice()
    .sort((a, b) => {
      const kind = (order[a.kind] ?? 9) - (order[b.kind] ?? 9)
      if (kind !== 0) return kind
      if (a.status !== b.status) return a.status === 'open' ? -1 : 1
      return (a.title || a.id).localeCompare(b.title || b.id)
    })
  const sameKindCount = new Map<string, number>()
  for (const room of visibleRooms.value) sameKindCount.set(room.kind, (sameKindCount.get(room.kind) ?? 0) + 1)
  return [
    {
      id: 'direct',
      room: direct,
      label: '直聊',
      badge: '',
      closed: false,
      unread: unreadFor(direct),
      active: props.activeRoomId === 'direct' || !props.activeRoomId,
    },
    ...rest.map((room) => {
      const closed = isRoomClosed(room)
      const multiple = (sameKindCount.get(room.kind) ?? 0) > 1
      return {
        id: room.id,
        room,
        label: roomKindLabel(room.kind),
        badge: multiple && room.title ? room.title : closed ? '已结束' : room.kind === 'acceptance' ? '待处理' : '',
        closed,
        unread: unreadFor(room),
        active: props.activeRoomId === room.id,
      }
    }),
  ]
})

const openCount = computed(() => visibleRooms.value.filter((room) => room.kind !== 'direct' && !isRoomClosed(room)).length)

function select(id: string): void {
  if (id === 'direct') {
    props.onSelect('direct')
    return
  }
  const room = visibleRooms.value.find((item) => item.id === id)
  if (room) props.onSelect(room)
}

const expanded = ref(false)
const visible = computed(() => (expanded.value ? items.value : items.value.slice(0, 4)))
</script>

<template>
  <div class="room-tabs" data-testid="room-tabs" role="tablist" aria-label="房间切换">
    <button
      v-for="item in visible"
      :key="item.id"
      type="button"
      class="room-switch-pill"
      :class="{ active: item.active, closed: item.closed }"
      data-testid="room-option"
      :data-room-id="item.room?.id || 'direct'"
      :data-room-kind="item.id === 'direct' ? 'direct' : item.room?.kind"
      role="tab"
      :aria-selected="item.active"
      :aria-label="!item.active && item.unread > 0 ? `${item.label}，${item.unread} 条未读消息` : undefined"
      @click="select(item.id)"
    >
      <span class="room-switch-kind">{{ item.label }}</span>
      <span v-if="item.badge" class="room-switch-badge">{{ item.badge }}</span>
      <UnreadPill
        v-if="!item.active && item.unread > 0"
        :count="item.unread"
        :test-id="`room-option-unread-${item.id}`"
      />
    </button>
    <button
      v-if="items.length > 4 && !expanded"
      type="button"
      class="room-switch-more"
      data-testid="room-switcher-more"
      @click="expanded = true"
    >+{{ items.length - 4 }}</button>
    <span v-if="openCount > 0" class="room-switch-hint" data-testid="room-switcher-open-count">
      {{ openCount }} 个进行中房间
    </span>
  </div>
</template>

<style scoped>
.room-tabs {
  display: flex;
  align-items: center;
  gap: var(--space-5-5);
  margin-top: var(--space-3);
  overflow-x: auto;
  padding-bottom: 0;
}
.room-switch-pill {
  display: inline-flex;
  align-items: baseline;
  gap: var(--space-1);
  border: 0;
  border-bottom: 2px solid transparent;
  border-radius: 0;
  background: none;
  color: var(--muted);
  font-size: 12px;
  padding: var(--space-1-75) 0 var(--space-2-5);
  white-space: nowrap;
}
.room-switch-pill:hover { color: var(--ink); }
.room-switch-pill.active { color: var(--ink); border-color: var(--copper); }
.room-switch-pill.closed { opacity: .62; }
.room-switch-kind { font-size: 12px; }
.room-switch-badge { font-family: var(--mono); font-size: 8px; color: var(--muted); }
.room-switch-pill.active .room-switch-badge { color: var(--copper); }
.room-switch-more,
.room-switch-hint { font-family: var(--mono); font-size: 8.5px; color: var(--muted); white-space: nowrap; }
.room-switch-more { border: 0; background: none; padding: 0 var(--space-1); }
.room-switch-hint { margin-left: auto; }
</style>
