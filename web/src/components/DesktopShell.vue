<script lang="ts">
/** Below this width the nav labels no longer fit, so switch to icon-only. */
export const COMPACT_NAV_WIDTH = 140
</script>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import type { SseState } from '../api/sse'
import type { Route } from '../types'
import type { NavSection } from '../router'
import {
  NAV_SIDEBAR_WIDTH_MAX,
  NAV_SIDEBAR_WIDTH_MIN,
  clampNavSidebarWidth,
  readNavSidebarWidth,
  writeNavSidebarWidth,
} from '../lib/sidebarPrefs'
import AppTopbar from './AppTopbar.vue'
import ConnectionBanner from './ConnectionBanner.vue'
import CoSChat from './CoSChat.vue'
import CosAlert from './CosAlert.vue'
import GlobalNav from './GlobalNav.vue'
import MobileNav from './MobileNav.vue'

const props = defineProps<{
  detail: boolean
  page: Route['name']
  section: NavSection
  active: NavSection
  onTheme: () => void
  onNavigate: (path: string) => void
  connected?: boolean
  /** Event-stream state driving the non-blocking reconnect strip. */
  connectionStatus?: SseState
  /** Manual retry for the connection banner (events.restart()). */
  onRetry?: () => void
  /** Non-online node count shown in the bottom-left footer when > 0. */
  offline?: number
  /** Hub/app version shown in the footer. */
  version?: string
  /** Execution nodes shown in the sidebar footer (name + state). */
  nodes?: readonly { id: string; name?: string; status: string }[]
}>()

const navWidth = ref(readNavSidebarWidth())
// Feedback 152: icon-only as soon as the text would not fit instead of truncating.
const compact = computed(() => navWidth.value < COMPACT_NAV_WIDTH)

let startX = 0
let startWidth = 0
let dragging = false

function onPointerMove(event: PointerEvent) {
  if (!dragging) return
  navWidth.value = clampNavSidebarWidth(startWidth + event.clientX - startX)
}
function onPointerUp() {
  if (!dragging) return
  dragging = false
  document.body.style.userSelect = ''
  document.body.style.cursor = ''
  writeNavSidebarWidth(navWidth.value)
}
function startResize(event: PointerEvent) {
  dragging = true
  startX = event.clientX
  startWidth = navWidth.value
  document.body.style.userSelect = 'none'
  document.body.style.cursor = 'col-resize'
}
function resizeBy(delta: number) {
  navWidth.value = clampNavSidebarWidth(navWidth.value + delta)
  writeNavSidebarWidth(navWidth.value)
}
function onResizerKeydown(event: KeyboardEvent) {
  if (event.key === 'ArrowLeft') { event.preventDefault(); resizeBy(-16) }
  if (event.key === 'ArrowRight') { event.preventDefault(); resizeBy(16) }
}
useEventListener(window, 'pointermove', onPointerMove, { passive: true })
useEventListener(window, 'pointerup', onPointerUp)
useEventListener(window, 'blur', onPointerUp)
</script>

<template>
  <div
    class="app app-desktop"
    :class="{ 'nav-compact': compact }"
    :style="{ '--layout-sidebar': navWidth + 'px' }"
    :data-view="props.detail ? 'detail' : 'root'"
    :data-section="props.section"
    :data-page="props.page"
    data-testid="app-shell"
  >
    <AppTopbar :connected="props.connected" :status="props.connectionStatus" :on-theme="props.onTheme" :on-navigate="props.onNavigate" />
    <ConnectionBanner :status="props.connectionStatus" :on-retry="props.onRetry" />
    <CosAlert />
    <div class="workspace">
      <GlobalNav :active="props.active" :on-navigate="props.onNavigate" :compact="compact" :version="props.version" :offline="props.offline" :nodes="props.nodes" />
      <button
        type="button"
        class="nav-resizer"
        role="separator"
        aria-orientation="vertical"
        :aria-valuenow="navWidth"
        :aria-valuemin="NAV_SIDEBAR_WIDTH_MIN"
        :aria-valuemax="NAV_SIDEBAR_WIDTH_MAX"
        aria-label="调整侧栏宽度"
        @pointerdown="startResize"
        @keydown="onResizerKeydown"
      ></button>
      <main class="main"><slot /></main>
    </div>
    <MobileNav :active="props.active" :on-navigate="props.onNavigate" />
    <CoSChat :on-navigate="props.onNavigate" />
  </div>
</template>
