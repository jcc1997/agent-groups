<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Agent, Room } from '../../api/types'
import type { Leader } from '../../types'
import { leaderLastMessage } from '../../lib/leader'
import type { LeaderView } from '../../lib/leaderView'
import {
  anchorActiveRow,
  buildRoomListRows,
  formatLeaderMetaLine,
  sortRoomRows,
  type RoomListRow,
} from '../../lib/roomList'
import { useWorkingStore } from '../../stores/working'
import {
  ROOM_SIDEBAR_WIDTH_MAX,
  ROOM_SIDEBAR_WIDTH_MIN,
  clampRoomSidebarWidth,
  readRoomListCollapsed,
  readRoomSidebarWidth,
  writeRoomListCollapsed,
  writeRoomSidebarWidth,
} from '../../lib/sidebarPrefs'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import Skeleton from '../ui/Skeleton.vue'
import Tag from '../ui/Tag.vue'
import TeamAvatar from '../ui/TeamAvatar.vue'
import Icon from '../ui/Icon.vue'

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
  /** Collapsed desktop rail: only a search icon, names under the avatars. */
  collapsed?: boolean
  showArchived?: boolean
  archivedCount?: number
  onToggleArchived?: () => void
  onSelect?: (leader: Leader) => void
  onSelectRoom?: (row: RoomListRow) => void
  onSelectCoS?: () => void
  onCreateCoS?: () => void
  /** Optional action from the empty list state ("＋ 创建 leader"). */
  onCreate?: () => void
  onClickIndex: (event: MouseEvent) => void
  onFocusList: (event: FocusEvent) => void
  onPointerDown: () => void
  /** Collapsed rail: expand the list (and focus the search input). */
  onSearchExpand?: () => void
}>()

defineOptions({ inheritAttrs: false })

const working = useWorkingStore()

const workingIds = computed<ReadonlySet<string>>(() => {
  const ids = new Set<string>()
  for (const id of Object.keys(working.byAgent ?? {})) ids.add(id)
  return ids
})

/* --------------------------- room sidebar prefs --------------------------- */

const rootEl = ref<HTMLElement | null>(null)
const sidebarWidth = ref<number>(readRoomSidebarWidth())
let resizing = false
let resizeStartX = 0
let resizeStartWidth = 0

/** Push the persisted width into the room layout's CSS custom property. */
function applySidebarWidth(): void {
  const px = `${sidebarWidth.value}px`
  rootEl.value?.style.setProperty('--room-sidebar-width', px)
  const layout = rootEl.value?.closest?.('.leader-layout') as HTMLElement | null | undefined
  layout?.style.setProperty('--room-sidebar-width', px)
}

function setSidebarWidth(next: number): void {
  const clamped = clampRoomSidebarWidth(next)
  if (clamped !== sidebarWidth.value) {
    sidebarWidth.value = clamped
    applySidebarWidth()
  }
  writeRoomSidebarWidth(clamped)
}

function currentRenderedWidth(): number {
  const aside = rootEl.value?.closest?.('.leader-index') as HTMLElement | null | undefined
  const rendered = aside?.getBoundingClientRect?.().width ?? 0
  return rendered > 0 ? Math.round(rendered) : sidebarWidth.value
}

function stopResizing(): void {
  if (!resizing) return
  resizing = false
  document.body.style.userSelect = ''
  document.body.style.cursor = ''
  window.removeEventListener('pointermove', onResizerPointerMove)
  window.removeEventListener('pointerup', onResizerPointerUp)
  window.removeEventListener('pointercancel', onResizerPointerUp)
  writeRoomSidebarWidth(sidebarWidth.value)
}

function onResizerPointerDown(event: PointerEvent): void {
  if (typeof event.button === 'number' && event.button !== 0) return
  event.preventDefault()
  resizing = true
  resizeStartX = event.clientX
  resizeStartWidth = currentRenderedWidth()
  document.body.style.userSelect = 'none'
  document.body.style.cursor = 'col-resize'
  window.addEventListener('pointermove', onResizerPointerMove)
  window.addEventListener('pointerup', onResizerPointerUp)
  window.addEventListener('pointercancel', onResizerPointerUp)
}

function onResizerPointerMove(event: PointerEvent): void {
  if (!resizing) return
  setSidebarWidth(resizeStartWidth + (event.clientX - resizeStartX))
}

function onResizerPointerUp(): void {
  stopResizing()
}

function onResizerKeydown(event: KeyboardEvent): void {
  if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
  event.preventDefault()
  const delta = event.key === 'ArrowRight' ? 16 : -16
  setSidebarWidth(sidebarWidth.value + delta)
}

onMounted(() => {
  applySidebarWidth()
  // The parent owns the pane state and defaults to a collapsed rail on a room
  // route. After a reload, expand it again when the user's last choice was
  // expanded; wait a tick so the parent's own mount pass cannot undo it.
  void nextTick(() => {
    if (readRoomListCollapsed() === false && props.collapsed) props.onSearchExpand?.()
  })
})

onBeforeUnmount(() => stopResizing())

// Only changes are stored: first-time visitors keep the route default.
watch(
  () => props.collapsed,
  (collapsed) => writeRoomListCollapsed(collapsed),
)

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
      metaLine: formatLeaderMetaLine(leader),
      subagentCount: 0,
      dotState: leader.status === 'error' ? 'error' : leader.status === 'busy' ? 'working' : 'none',
      archived: leader.archived === true,
      hasLatest: false,
      sortSeq: -1,
      sortTimeMs: 0,
      originalIndex: index,
      memberIds: [leader.id],
      members: [{ id: leader.id, name: leader.name }],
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

/** Room search: filter by room name or Leader name (case-insensitive). */
const query = ref('')
const trimmedQuery = computed(() => query.value.trim())
const visibleRows = computed<RoomListRow[]>(() => {
  const needle = trimmedQuery.value.toLowerCase()
  if (!needle) return displayRows.value
  return displayRows.value.filter(
    (row) =>
      row.name.toLowerCase().includes(needle) ||
      row.leaderName.toLowerCase().includes(needle),
  )
})

function clearSearch(): void {
  query.value = ''
}

const searchInput = ref<HTMLInputElement | null>(null)
/** Set while a collapsed-rail search icon click is waiting for the input. */
let pendingSearchFocus = false

function focusSearchInput(): void {
  if (!pendingSearchFocus) return
  const input = searchInput.value
  if (!input) return
  input.focus()
  if (document.activeElement === input) pendingSearchFocus = false
}

/**
 * Collapsed rail: expand the list, then focus the real search input. The
 * parent may flip `collapsed` on a later tick, so the watcher below retries
 * once the input actually mounts.
 */
async function expandSearch(): Promise<void> {
  pendingSearchFocus = true
  props.onSearchExpand?.()
  await nextTick()
  focusSearchInput()
  if (pendingSearchFocus) {
    await nextTick()
    focusSearchInput()
  }
  if (pendingSearchFocus && typeof requestAnimationFrame === 'function') {
    requestAnimationFrame(() => focusSearchInput())
  }
}

watch(
  () => props.collapsed,
  (collapsed) => {
    if (collapsed || !pendingSearchFocus) return
    void nextTick(() => focusSearchInput())
  },
)

function selectRow(row: RoomListRow): void {
  if (props.onSelectRoom) {
    props.onSelectRoom(row)
    return
  }
  props.onSelect?.({ id: row.leaderId, name: row.leaderName } as Leader)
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
    ref="rootEl"
    class="leader-index-inner"
    :class="{ 'is-collapsed': props.collapsed }"
    data-testid="leader-index"
    tabindex="0"
    @focusin="props.onFocusList"
    @click="props.onClickIndex"
    @pointerdown="props.onPointerDown"
  >
    <div class="index-head">
      <span class="index-head-title">房间</span>
      <span class="index-head-right">
        <button
          v-if="!props.collapsed && (props.archivedCount ?? 0) > 0"
          type="button"
          class="archived-toggle"
          :class="{ 'is-on': props.showArchived }"
          :aria-pressed="props.showArchived ? 'true' : 'false'"
          data-testid="leader-toggle-archived"
          @click.stop="props.onToggleArchived?.()"
          @pointerdown.stop
        >{{ props.showArchived ? '隐藏已归档' : `显示已归档 (${props.archivedCount})` }}</button>
        <span>{{ String(visibleRows.length).padStart(2, '0') }}</span>
      </span>
    </div>
    <div v-if="props.collapsed" class="index-search-rail">
      <button
        type="button"
        class="index-search-expand"
        data-testid="leader-search-expand"
        aria-label="搜索房间"
        title="搜索房间"
        @click.stop="expandSearch"
        @mousedown.prevent.stop
        @pointerdown.stop
      ><Icon name="search" :size="12" /></button>
    </div>
    <div v-else class="index-search">
      <Icon name="search" :size="12" class="index-search-icon" />
      <input
        ref="searchInput"
        v-model="query"
        type="search"
        class="index-search-input"
        data-testid="leader-search"
        placeholder="搜索房间"
        aria-label="搜索房间"
        autocomplete="off"
        @click.stop
        @pointerdown.stop
        @keydown.escape="clearSearch"
      />
      <button
        v-if="query"
        type="button"
        class="index-search-clear"
        data-testid="leader-search-clear"
        aria-label="清除搜索"
        title="清除搜索"
        @click.stop="clearSearch"
        @pointerdown.stop
      >×</button>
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
      :title="(props.archivedCount ?? 0) > 0 ? '没有活跃的房间' : '还没有房间'"
      :description="
        (props.archivedCount ?? 0) > 0
          ? '点上方「显示已归档」查看已归档项。'
          : '点击右上角「＋ 创建 leader」，创建后你和它的房间会出现在这里。'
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
    <EmptyState
      v-else-if="!visibleRows.length"
      class="leader-empty"
      data-testid="leader-search-empty"
      title="没有匹配的房间"
      :description="`没有找到与「${trimmedQuery}」匹配的房间，换个关键词试试。`"
    >
      <Button size="sm" variant="quiet" data-testid="leader-search-reset" :on-click="clearSearch">清除搜索</Button>
    </EmptyState>
    <div
      v-for="row in visibleRows"
      :key="row.roomId"
      class="leader-row room-row"
      :class="{ active: isActive(row) }"
      data-testid="leader-row"
      :data-room-id="row.roomId"
      :data-room-kind="row.roomKind"
      :data-leader-id="row.leaderId"
      :data-presence="row.dotState"
      :aria-label="rowAria(row)"
      :title="row.name"
      :aria-current="isActive(row) ? 'true' : undefined"
      role="button"
      tabindex="0"
      @click="selectRow(row)"
      @keydown.enter="selectRow(row)"
      @keydown.space.prevent="selectRow(row)"
    >
      <span class="ui-row__leading">
        <span class="leader-avatar-wrap">
          <TeamAvatar
            v-if="row.roomKind === 'office'"
            :members="row.members"
            :name="row.leaderName"
            :seed="row.leaderId || row.roomId"
            :title="row.name"
            size="lg"
          />
          <Avatar v-else :name="row.name" :seed="row.leaderId || row.roomId" size="lg" />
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
        </span>
        <span v-if="row.metaLine" class="room-row-meta" data-testid="room-row-meta" :title="row.metaLine">{{ row.metaLine }}</span>
        <span
          v-if="row.latestText || row.timeLabel"
          class="room-row-latest"
          data-testid="room-row-latest"
          :title="row.latestText"
        >
          <span v-if="row.timeLabel" class="room-row-time" data-testid="room-row-time">{{ row.timeLabel }}</span>
          <span v-if="row.latestText" class="leader-desc room-row-latest-text" data-testid="room-row-latest-text">{{ row.latestText }}</span>
        </span>
      </span>
      <span class="leader-rail-meta" aria-hidden="true">
        <span class="leader-rail-name" :title="row.name">{{ row.name }}</span>
      </span>
    </div>
    <button
      v-if="!props.collapsed"
      type="button"
      class="leader-index-resizer"
      role="separator"
      aria-orientation="vertical"
      aria-label="调整房间列表宽度"
      data-testid="room-sidebar-resizer"
      :aria-valuenow="sidebarWidth"
      :aria-valuemin="ROOM_SIDEBAR_WIDTH_MIN"
      :aria-valuemax="ROOM_SIDEBAR_WIDTH_MAX"
      @pointerdown.stop="onResizerPointerDown"
      @keydown="onResizerKeydown"
      @click.stop
    ></button>
  </div>
</template>

<style scoped>
.index-head { display: flex; align-items: center; gap: var(--space-2); }
.index-head-title { font-family: var(--mono); font-size: var(--font-size-2xs); letter-spacing: .08em; color: var(--muted); }
.index-head-right { margin-left: auto; display: inline-flex; align-items: center; gap: var(--space-2); font-family: var(--mono); font-size: var(--font-size-2xs); color: var(--muted); }
.leader-index-inner {
  min-width: 0;
  grid-template-columns: minmax(0, 1fr);
  /* Room list scrolls without showing the system scrollbar (issue #37): a
     classic scrollbar would steal width from the narrow rail and force a
     horizontal scrollbar over the room names. Do not clamp max-width here
     (issue #96): app.css pulls the scrollport 12px left with a -12px
     margin-left + 12px padding-left gutter so the active row's ::before bar
     stays visible; clamping the margin box to the aside width left the inner
     12px short on the right and clipped rows and the rail meta. */
  overflow-x: hidden;
  scrollbar-width: none;
  -ms-overflow-style: none;
}
.leader-index-inner::-webkit-scrollbar { display: none; width: 0; height: 0; }
/* Rail labels must never widen the sidebar; keep them clipped with ellipsis. */
:global(.leader-layout.is-open .leader-rail-meta) { max-width: 100%; }
.leader-list-skeleton { padding: var(--space-2) 0; }
.index-head, .index-search { flex: 0 0 auto; }
.index-search {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  margin: var(--space-1-5) 0 var(--space-2);
  padding: 0 var(--space-2);
  border: 1px solid var(--hair);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
  transition: border-color .15s var(--ease), background .15s var(--ease);
}
.index-search:focus-within { border-color: var(--copper); background: var(--sheet); }
/* Collapsed rail: only the search icon stays; clicking it expands the list. */
.index-search-rail {
  display: flex;
  align-items: center;
  justify-content: center;
  margin: var(--space-1-5) 0 var(--space-2);
}
.index-search-expand {
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--muted);
  cursor: pointer;
}
.index-search-expand:hover { color: var(--ink); background: var(--sheet-2); }
.index-search-expand:focus-visible { outline: 2px solid var(--copper); outline-offset: 1px; }
.index-search-icon { flex: 0 0 auto; color: var(--muted); }
.index-search-input {
  flex: 1 1 auto;
  min-width: 0;
  border: 0;
  background: transparent;
  padding: var(--space-1-5) 0;
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
  color: var(--ink);
  outline: none;
}
.index-search-input::placeholder { color: var(--muted); }
.index-search-input::-webkit-search-cancel-button { display: none; }
.index-search-clear {
  flex: 0 0 auto;
  border: 0;
  background: none;
  color: var(--muted);
  font-size: var(--font-size-xl);
  line-height: var(--line-height-1);
  padding: 0 var(--space-0-5);
  cursor: pointer;
}
.index-search-clear:hover { color: var(--ink); }
.archived-toggle {
  border: 1px solid var(--hair);
  border-radius: var(--radius-xs);
  background: none;
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-8-5);
  letter-spacing: .06em;
  line-height: var(--line-height-relaxed);
  padding: 0 var(--space-1);
  cursor: pointer;
}
.archived-toggle:hover { color: var(--ink-2); border-color: var(--muted); }
.archived-toggle.is-on { color: var(--copper); border-color: currentColor; }
/* Narrow sidebar: in the collapsed rail the toggle squeezes into a vertical
   sliver and breaks the header, so drop it instead (issue #62, feedback #235). */
@media (max-width: 720px) {
  .archived-toggle { display: none; }
}
.room-row { display: flex; align-items: flex-start; gap: var(--space-2-75); cursor: pointer; min-width: 0; }
.room-row-main { display: grid; gap: var(--space-0-5); min-width: 0; flex: 1 1 auto; overflow: hidden; align-self: flex-start; }
.room-row-top { display: flex; align-items: center; gap: var(--space-1-5); min-width: 0; }
.room-name-text { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; line-height: 18px; }
.room-row-meta { display: block; min-width: 0; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: var(--mono); font-size: var(--font-size-2xs); line-height: 14px; color: var(--muted); }
.room-row-latest { display: flex; align-items: baseline; gap: var(--space-1-5); min-width: 0; max-width: 100%; overflow: hidden; }
.room-row-time { flex: 0 0 auto; font-family: var(--mono); font-size: var(--font-size-2xs); line-height: 16px; color: var(--muted); }
.room-row-latest-text { flex: 1 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: var(--font-size-sm); line-height: 16px; color: var(--muted); }
.room-status-dot {
  position: absolute;
  right: -1px;
  bottom: -1px;
  width: 8px;
  height: 8px;
  border-radius: var(--radius-circle);
  border: 1.5px solid var(--sheet);
  box-sizing: border-box;
}
.room-status-dot.is-working { background: var(--copper); }
.room-status-dot.is-error { background: var(--red); }

/* Resizable room list (issue #43). The handle sits on the column's right
   edge and is anchored to `.leader-index` (not the scrolling inner list) so
   it stays visible while the list scrolls. */
:global(.leader-index) { position: relative; }
@media (min-width: 721px) {
  :global(.leader-layout.is-narrow > aside.leader-index) {
    width: min(var(--room-sidebar-width, 420px), 42%);
    flex-basis: min(var(--room-sidebar-width, 420px), 42%);
  }
}
.leader-index-resizer {
  position: absolute;
  z-index: 4;
  top: 0;
  bottom: 0;
  right: -4px;
  width: 8px;
  padding: 0;
  border: 0;
  background: none;
  cursor: col-resize;
  touch-action: none;
}
.leader-index-resizer::after {
  content: "";
  position: absolute;
  inset: 0 3px;
  background: transparent;
  transition: background .12s var(--ease);
}
.leader-index-resizer:hover::after,
.leader-index-resizer:focus-visible::after { background: var(--copper); }
/* Hide the handle outside the list-focused desktop state. The whole selector
   must sit inside :global(...): Vue's scoped compiler mangles `:global(A) B`
   into `A { ... }` (dropping B), which once hid the entire leader layout. */
:global(.leader-layout:not(.is-narrow) .leader-index-resizer) { display: none; }
@media (max-width: 720px) {
  .leader-index-resizer { display: none; }
}
/* issue #125 T125-3d (M7): phone search controls get a 44px hit area. */
@media (max-width: 720px) {
  .index-search { min-height: 44px; }
  .index-search-input { min-height: 44px; padding: 0; }
  .index-search-expand { width: 44px; height: 44px; }
  .index-search-clear { min-width: 44px; min-height: 44px; }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .archived-toggle {
    font-size: 11px;
  }
}
</style>
