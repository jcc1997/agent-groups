<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { selectWorkingAgents, type WorkingAgentItem } from '../../lib/workingAgents'
import { useAgentsStore } from '../../stores/agents'
import { useCoSStore } from '../../stores/cos'
import { useNodesStore } from '../../stores/nodes'
import { useWorkingStore } from '../../stores/working'

const props = defineProps<{
  onNavigate: (path: string) => void
  compact?: boolean
}>()

const working = useWorkingStore()
const agents = useAgentsStore()
const nodes = useNodesStore()
const cos = useCoSStore()

const rootRef = ref<HTMLElement | null>(null)
const buttonRef = ref<HTMLButtonElement | null>(null)
const expanded = ref(false)

/** Non-CoS agents currently working (role/id, status and offline filtered). */
const selection = computed(() =>
  selectWorkingAgents({
    entries: working.byAgent,
    agents: agents.byId,
    nodes: nodes.nodes,
    cosId: cos.id,
    now: Date.now(),
  }),
)
const items = computed(() => selection.value.items)
const count = computed(() => selection.value.count)

/* -------------------------------------------------------------------------- */
/* Icon-only sidebar (#141): the list flies out instead of being squeezed    */
/* -------------------------------------------------------------------------- */

// The compact sidebar is ~40px wide, so an inline list has no room for text.
// In compact mode the list becomes a fixed-position flyout anchored to the pill
// (same threshold as the icon-only nav, `COMPACT_NAV_WIDTH` in DesktopShell).
const FLYOUT_WIDTH = 232
const FLYOUT_GAP = 6
const FLYOUT_MAX_HEIGHT = 320
const FLYOUT_MIN_HEIGHT = 96
const VIEWPORT_MARGIN = 8

const showFlyout = computed(() => Boolean(props.compact) && expanded.value)
const flyoutStyle = ref<Record<string, string> | null>(null)

/** Pin the panel beside the pill without ever leaving the viewport. */
function measureFlyout(): void {
  if (!showFlyout.value) return
  const anchor = buttonRef.value
  if (!anchor) return
  const rect = anchor.getBoundingClientRect()
  const viewportWidth = document.documentElement.clientWidth || window.innerWidth
  const viewportHeight = window.innerHeight
  const width = Math.max(120, Math.min(FLYOUT_WIDTH, viewportWidth - VIEWPORT_MARGIN * 2))
  const left = Math.max(
    VIEWPORT_MARGIN,
    Math.min(rect.right + FLYOUT_GAP, viewportWidth - VIEWPORT_MARGIN - width),
  )
  const top = Math.max(
    VIEWPORT_MARGIN,
    Math.min(rect.top, viewportHeight - VIEWPORT_MARGIN - FLYOUT_MIN_HEIGHT),
  )
  const maxHeight = Math.max(
    FLYOUT_MIN_HEIGHT,
    Math.min(FLYOUT_MAX_HEIGHT, viewportHeight - top - VIEWPORT_MARGIN),
  )
  flyoutStyle.value = {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
    width: `${Math.round(width)}px`,
    maxHeight: `${Math.round(maxHeight)}px`,
  }
}

function closeList(restoreFocus = false): void {
  if (!expanded.value) return
  expanded.value = false
  if (restoreFocus) buttonRef.value?.focus()
}

function onDocumentPointerDown(event: Event): void {
  if (!expanded.value) return
  const root = rootRef.value
  if (root && event.target instanceof Node && root.contains(event.target)) return
  closeList()
}

function itemButtons(): HTMLButtonElement[] {
  const root = rootRef.value
  if (!root) return []
  return Array.from(root.querySelectorAll<HTMLButtonElement>('[data-testid="working-agent-item"]'))
}

function focusItem(index: number): void {
  const list = itemButtons()
  if (!list.length) return
  list[(index + list.length) % list.length]?.focus()
}

function onKeydown(event: KeyboardEvent): void {
  if (!expanded.value) return
  const list = itemButtons()
  const current = list.indexOf(document.activeElement as HTMLButtonElement)
  switch (event.key) {
    case 'Escape':
      event.preventDefault()
      closeList(true)
      break
    case 'ArrowDown':
      event.preventDefault()
      focusItem(current < 0 ? 0 : current + 1)
      break
    case 'ArrowUp':
      event.preventDefault()
      focusItem(current < 0 ? list.length - 1 : current - 1)
      break
    case 'Home':
      event.preventDefault()
      focusItem(0)
      break
    case 'End':
      event.preventDefault()
      focusItem(list.length - 1)
      break
    default:
  }
}

function onViewportChange(): void {
  measureFlyout()
}

watch(
  () => [expanded.value, props.compact] as const,
  async ([open, compact]) => {
    if (!open || !compact) {
      flyoutStyle.value = null
      return
    }
    await nextTick()
    measureFlyout()
  },
)

onMounted(() => {
  document.addEventListener('pointerdown', onDocumentPointerDown)
  window.addEventListener('resize', onViewportChange)
  window.addEventListener('scroll', onViewportChange, true)
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onDocumentPointerDown)
  window.removeEventListener('resize', onViewportChange)
  window.removeEventListener('scroll', onViewportChange, true)
})

function toggle(): void {
  expanded.value = !expanded.value
}

function openItem(item: WorkingAgentItem): void {
  if (!item.path) return
  props.onNavigate(item.path)
  expanded.value = false
}
</script>

<template>
  <div
    ref="rootRef"
    class="working-pill"
    :class="{ 'working-pill--zero': count === 0, 'working-pill--compact': props.compact }"
    data-testid="working-agents"
    @keydown="onKeydown"
  >
    <button
      ref="buttonRef"
      type="button"
      class="working-pill__button"
      data-testid="working-agents-pill"
      :aria-expanded="expanded"
      aria-controls="working-agents-list"
      :aria-haspopup="showFlyout ? 'true' : undefined"
      :aria-label="`${count} 个 Agent 工作中`"
      @click="toggle"
    >
      <span class="working-pill__dot" aria-hidden="true"></span>
      <span class="working-pill__text">{{ count }} 个 Agent 工作中</span>
      <span class="working-pill__badge" aria-hidden="true">{{ count }}</span>
    </button>
    <ul
      v-if="expanded"
      id="working-agents-list"
      class="working-pill__list"
      :class="{ 'working-pill__list--flyout': showFlyout }"
      :style="showFlyout ? flyoutStyle ?? undefined : undefined"
      data-testid="working-agents-list"
    >
      <li
        v-if="items.length === 0"
        class="working-pill__empty"
        data-testid="working-agents-empty"
      >
        当前没有 Agent 在工作
      </li>
      <li v-for="item in items" :key="item.agentId" class="working-pill__row">
        <button
          type="button"
          class="working-pill__item"
          data-testid="working-agent-item"
          :data-agent-id="item.agentId"
          :disabled="!item.path"
          :title="item.path ? item.agentName : '该 Agent 当前没有可跳转的房间'"
          @click="openItem(item)"
        >
          <span class="working-pill__name">{{ item.agentName }}</span>
          <span v-if="item.role" class="working-pill__role">{{ item.role }}</span>
        </button>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.working-pill {
  margin-top: var(--space-4);
  padding: 0 var(--space-1);
  min-width: 0;
}
.working-pill__button {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  width: 100%;
  min-width: 0;
  border: 1px solid var(--hair);
  background: var(--sheet);
  color: var(--ink);
  border-radius: var(--radius-pill);
  padding: var(--space-1-5) var(--space-2-5);
  font-size: var(--font-size-md);
  font-weight: var(--font-weight-medium);
  text-align: left;
  cursor: pointer;
}
.working-pill__button:hover {
  border-color: var(--ink-2);
}
.working-pill__dot {
  flex: 0 0 auto;
  width: 6px;
  height: 6px;
  border-radius: var(--radius-circle);
  background: var(--green);
}
.working-pill__text {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.working-pill__badge {
  display: none;
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  color: var(--ink);
}
.working-pill--zero .working-pill__button {
  border-color: transparent;
  background: transparent;
  color: var(--muted);
}
.working-pill--zero .working-pill__dot {
  background: var(--muted);
}
.working-pill--compact {
  padding: 0;
}
.working-pill--compact .working-pill__button {
  justify-content: center;
  padding: var(--space-1-5) 0;
}
.working-pill--compact .working-pill__text {
  display: none;
}
.working-pill--compact .working-pill__badge {
  display: inline;
}
.working-pill__list {
  list-style: none;
  margin: var(--space-1-5) 0 0;
  padding: 0;
  display: grid;
  gap: var(--space-0-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  padding: var(--space-1);
}
.working-pill__row {
  min-width: 0;
}
/* Icon-only sidebar: the list is a flyout anchored to the pill (#141). */
.working-pill__list--flyout {
  position: fixed;
  z-index: var(--z-popover);
  margin: 0;
  overflow: auto;
  border-color: var(--hair-strong);
  box-shadow: var(--shadow);
}
.working-pill__empty {
  padding: var(--space-1-5) var(--space-2);
  font-size: var(--font-size-sm);
  color: var(--muted);
}
.working-pill__item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-width: 0;
  border: 0;
  background: none;
  border-radius: var(--radius-md);
  padding: var(--space-1-5) var(--space-2);
  font-size: var(--font-size-md);
  color: var(--ink-2);
  text-align: left;
  cursor: pointer;
}
.working-pill__item:hover:not(:disabled) {
  background: var(--sheet-2);
  color: var(--ink);
}
.working-pill__item:disabled {
  cursor: default;
  color: var(--muted);
}
.working-pill__name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.working-pill__role {
  flex: 0 0 auto;
  margin-left: auto;
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  color: var(--muted);
}
</style>
