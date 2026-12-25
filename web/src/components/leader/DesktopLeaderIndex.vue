<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Agent, Room } from '../../api/types'
import type { Leader } from '../../types'
import { leaderLastMessage } from '../../lib/leader'
import type { LeaderView } from '../../lib/leaderView'
import {
  anchorActiveRow,
  buildRoomListRows,
  sortRoomRows,
  type RoomListRow,
} from '../../lib/roomList'
import { useWorkingStore } from '../../stores/working'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import Icon from '../Icon.vue'
import Skeleton from '../ui/Skeleton.vue'
import Tag from '../ui/Tag.vue'

const props = defineProps<{
  /** Open leader/team rooms with T7 latestMessage + members. */
  rooms?: Room[]
  agents?: Agent[]
  leaders?: Leader[]
  /** Legacy props kept for old callers/tests; not rendered in the room list. */
  leaderSites?: Record<string, string>
  cos?: unknown
  cosUnread?: boolean
  cosPresence?: unknown
  cosLatestText?: string
  cosNode?: unknown
  cosLoading?: boolean
  /** First load: show skeleton rows instead of the empty state. */
  loading?: boolean
  /** Current active room row id (room id, not leader id). */
  activeRoomId?: string
  activeId?: string
  showArchived?: boolean
  archivedCount?: number
  onToggleArchived?: () => void
  onSelect?: (leader: Leader) => void
  onSelectRoom?: (row: RoomListRow) => void
  onOpenAgent?: (leaderId: string) => void
  onSelectCoS?: () => void
  onCreateCoS?: () => void
  /** Optional action from the empty list state ("＋ 创建 leader"). */
  onCreate?: () => void
  onClickIndex: (event: MouseEvent) => void
  onFocusList: (event: FocusEvent) => void
  onPointerDown: () => void
}>()

defineOptions({ inheritAttrs: false })

const working = useWorkingStore()

const workingIds = computed<ReadonlySet<string>>(() => {
  const ids = new Set<string>()
  for (const id of Object.keys(working.byAgent ?? {})) ids.add(id)
  return ids
})

/** Legacy direct-mount callers (no rooms prop) synthesize rows from leaders. */
function legacyRows(): RoomListRow[] {
  return ((props.leaders ?? []) as LeaderView[])
    .filter((leader) => props.showArchived === true || leader.archived !== true)
    .map((leader, index) => {
    const latestText = leaderLastMessage(leader)
    return {
      roomId: leader.directRoomId || leader.id,
      roomKind: 'leader',
      leaderId: leader.id,
      leaderName: leader.name,
      name: leader.name,
      latestMessage: null,
      timeLabel: '',
      latestText: latestText && latestText !== '还没有消息' ? latestText : '',
      dotState: leader.status === 'error' ? 'error' : leader.status === 'busy' ? 'working' : 'none',
      archived: leader.archived === true,
      hasLatest: false,
      sortSeq: -1,
      sortTimeMs: 0,
      originalIndex: index,
      memberIds: [leader.id],
    }
  })
}

const sortedRows = computed<RoomListRow[]>(() => {
  if (props.rooms === undefined) return legacyRows()
  const rows = buildRoomListRows(
    props.rooms,
    (props.leaders ?? []) as LeaderView[],
    props.agents ?? [],
    {
      includeArchived: props.showArchived === true,
      workingIds: workingIds.value,
    },
  )
  return sortRoomRows(rows)
})

const activeRowId = computed(() => props.activeRoomId || '')
const anchor = ref<{ id: string; index: number } | null>(null)

watch(
  activeRowId,
  (id) => {
    if (!id) {
      anchor.value = null
      return
    }
    const index = sortedRows.value.findIndex((row) => row.roomId === id)
    anchor.value = index >= 0 ? { id, index } : null
  },
  { immediate: true },
)

watch(sortedRows, (rows) => {
  const id = activeRowId.value
  if (!id) return
  if (!rows.some((row) => row.roomId === id)) {
    anchor.value = null
    return
  }
  if (!anchor.value || anchor.value.id !== id) {
    const index = rows.findIndex((row) => row.roomId === id)
    anchor.value = { id, index }
  }
  // Same active row: keep its slot; other rows re-sort around it.
})

const displayRows = computed<RoomListRow[]>(() => {
  const id = activeRowId.value
  if (!id || !anchor.value || anchor.value.id !== id) return sortedRows.value
  return anchorActiveRow(sortedRows.value, id, anchor.value.index)
})

function isActive(row: RoomListRow): boolean {
  if (activeRowId.value) return row.roomId === activeRowId.value
  return Boolean(props.activeId && row.leaderId === props.activeId)
}

function selectRow(row: RoomListRow): void {
  if (props.onSelectRoom) {
    props.onSelectRoom(row)
    return
  }
  props.onSelect?.({ id: row.leaderId, name: row.leaderName } as Leader)
}

function openAgent(row: RoomListRow): void {
  props.onOpenAgent?.(row.leaderId)
}

function rowAria(row: RoomListRow): string {
  const parts = [row.name]
  if (row.timeLabel) parts.push(row.timeLabel)
  if (row.latestText) parts.push(row.latestText)
  if (row.archived) parts.push('已归档')
  return parts.join(' · ')
}
</script>

<template>
  <div
    class="leader-index-inner"
    data-testid="leader-index"
    tabindex="0"
    @focusin="props.onFocusList"
    @click="props.onClickIndex"
    @pointerdown="props.onPointerDown"
  >
    <div class="index-head">
      <button
        type="button"
        class="room-create-btn"
        data-testid="room-create"
        title="创建 leader"
        aria-label="创建 leader"
        @click.stop="props.onCreate?.()"
        @pointerdown.stop
      >＋</button>
      <span class="index-head-title">房间</span>
      <span class="index-head-right">
        <button
          v-if="(props.archivedCount ?? 0) > 0"
          type="button"
          class="archived-toggle"
          :class="{ 'is-on': props.showArchived }"
          :aria-pressed="props.showArchived ? 'true' : 'false'"
          data-testid="leader-toggle-archived"
          @click.stop="props.onToggleArchived?.()"
          @pointerdown.stop
        >{{ props.showArchived ? '隐藏已归档' : `显示已归档 (${props.archivedCount})` }}</button>
        <span>{{ String(displayRows.length).padStart(2, '0') }}</span>
      </span>
    </div>
    <Skeleton
      v-if="props.loading && !displayRows.length"
      variant="row"
      :count="3"
      class="leader-list-skeleton"
      test-id="leader-index-loading"
    />
    <EmptyState
      v-else-if="!displayRows.length"
      class="leader-empty"
      data-testid="leader-empty"
      :title="(props.archivedCount ?? 0) > 0 ? '没有活跃的 leader' : '还没有 leader'"
      :description="
        (props.archivedCount ?? 0) > 0
          ? '点上方「显示已归档」查看已归档项。'
          : 'Leader 负责接住目标、组织 niuma 交付。点右上角「＋ 创建 leader」开始。'
      "
    >
      <Button
        v-if="(props.archivedCount ?? 0) === 0 && props.onCreate"
        size="sm"
        variant="solid"
        data-testid="leader-empty-create"
        :on-click="props.onCreate"
      >＋ 创建 leader</Button>
    </EmptyState>
    <div
      v-for="row in displayRows"
      :key="row.roomId"
      class="leader-row room-row"
      :class="{ active: isActive(row) }"
      data-testid="leader-row"
      :data-room-id="row.roomId"
      :data-room-kind="row.roomKind"
      :data-leader-id="row.leaderId"
      :data-presence="row.dotState"
      :aria-label="rowAria(row)"
      :aria-current="isActive(row) ? 'true' : undefined"
      role="button"
      tabindex="0"
      @click="selectRow(row)"
      @keydown.enter="selectRow(row)"
      @keydown.space.prevent="selectRow(row)"
    >
      <span class="ui-row__leading">
        <span class="leader-avatar-wrap">
          <Avatar :name="row.leaderName" :seed="row.leaderId || row.roomId" size="lg" />
          <span
            v-if="row.dotState !== 'none'"
            class="room-status-dot"
            :class="'is-' + row.dotState"
            :data-state="row.dotState"
            :title="row.dotState === 'error' ? '出错' : '工作中'"
            :aria-label="row.dotState === 'error' ? '出错' : '工作中'"
          ></span>
        </span>
      </span>
      <span class="leader-main room-row-main">
        <span class="room-row-top">
          <span class="leader-name room-name-text">{{ row.name }}</span>
          <Tag v-if="row.archived" class="leader-archived" data-testid="leader-archived">已归档</Tag>
          <span v-if="row.timeLabel" class="room-row-time">{{ row.timeLabel }}</span>
        </span>
        <span v-if="row.latestText" class="leader-desc room-row-latest" :title="row.latestText">{{ row.latestText }}</span>
      </span>
      <button
        type="button"
        class="room-info-btn"
        data-testid="room-info"
        :aria-label="`查看 ${row.leaderName}`"
        title="查看 Agent"
        @click.stop="openAgent(row)"
        @pointerdown.stop
      >
        <Icon name="info" :size="15" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.index-head { display: flex; align-items: center; gap: var(--space-2); }
.index-head-title { font-family: var(--mono); font-size: 9px; letter-spacing: .08em; color: var(--muted); }
.index-head-right { margin-left: auto; display: inline-flex; align-items: center; gap: var(--space-2); font-family: var(--mono); font-size: 9px; color: var(--muted); }
.room-create-btn {
  width: 22px;
  height: 22px;
  border: 1px solid var(--hair);
  border-radius: 5px;
  background: var(--sheet);
  color: var(--ink-2);
  font-size: 14px;
  line-height: 1;
  cursor: pointer;
}
.room-create-btn:hover { border-color: var(--hair-strong); color: var(--ink); }
.leader-list-skeleton { padding: var(--space-2) 0; }
.archived-toggle {
  border: 1px solid var(--hair);
  border-radius: 3px;
  background: none;
  color: var(--muted);
  font-family: var(--mono);
  font-size: 8.5px;
  letter-spacing: .06em;
  line-height: 1.6;
  padding: 0 var(--space-1);
  cursor: pointer;
}
.archived-toggle:hover { color: var(--ink-2); border-color: var(--muted); }
.archived-toggle.is-on { color: var(--copper); border-color: currentColor; }
.room-row { display: flex; align-items: center; gap: var(--space-2-5); cursor: pointer; }
.room-row-main { display: grid; gap: var(--space-0-75); min-width: 0; flex: 1; }
.room-row-top { display: flex; align-items: baseline; gap: var(--space-1-5); min-width: 0; }
.room-name-text { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.room-row-time { margin-left: auto; flex: 0 0 auto; font-family: var(--mono); font-size: 9px; color: var(--muted); }
.room-row-latest { display: block; }
.room-status-dot {
  position: absolute;
  right: -1px;
  bottom: -1px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  border: 1.5px solid var(--sheet);
  box-sizing: border-box;
}
.room-status-dot.is-working { background: var(--copper); }
.room-status-dot.is-error { background: var(--red); }
.room-info-btn {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border: 0;
  border-radius: 5px;
  background: none;
  color: var(--muted);
  cursor: pointer;
}
.room-info-btn:hover { background: var(--sheet-2); color: var(--ink); }
</style>
