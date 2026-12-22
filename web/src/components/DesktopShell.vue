<script setup lang="ts">
import { computed, ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import type { Route } from '../types'
import type { NavSection } from '../router'
import type { TeamOverview } from '../lib/teamSummary'
import AppTopbar from './AppTopbar.vue'
import GlobalNav from './GlobalNav.vue'

const props = defineProps<{
  detail: boolean
  page: Route['name']
  section: NavSection
  active: NavSection
  bossSite: string
  onSitePanel: () => void
  onTheme: () => void
  onSettings: () => void
  onSearch: () => void
  onNavigate: (path: string) => void
  connected?: boolean
  /** Leader/node counts for the bottom-left status footer. */
  summary?: TeamOverview
  /** Hub/app version shown in the footer. */
  version?: string
  /** Sections with at least one unread room (nav red dot). */
  unread?: Partial<Record<NavSection, boolean>>
}>()

const navWidth = ref(208)
const compact = computed(() => navWidth.value < 104)

let startX = 0
let startWidth = 0
let dragging = false

function onPointerMove(event: PointerEvent) {
  if (!dragging) return
  navWidth.value = Math.min(320, Math.max(56, startWidth + event.clientX - startX))
}
function onPointerUp() {
  if (!dragging) return
  dragging = false
  document.body.style.userSelect = ''
  document.body.style.cursor = ''
}
function startResize(event: PointerEvent) {
  dragging = true
  startX = event.clientX
  startWidth = navWidth.value
  document.body.style.userSelect = 'none'
  document.body.style.cursor = 'col-resize'
}
function resizeBy(delta: number) {
  navWidth.value = Math.min(320, Math.max(56, navWidth.value + delta))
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
    <AppTopbar :boss-site="props.bossSite" :connected="props.connected" :on-site-panel="props.onSitePanel" :on-theme="props.onTheme" :on-settings="props.onSettings" :on-search="props.onSearch" />
    <div class="workspace">
      <GlobalNav :active="props.active" :on-navigate="props.onNavigate" :compact="compact" :summary="props.summary" :version="props.version" :unread="props.unread" />
      <button
        type="button"
        class="nav-resizer"
        role="separator"
        aria-orientation="vertical"
        :aria-valuenow="navWidth"
        aria-valuemin="56"
        aria-valuemax="320"
        aria-label="调整侧栏宽度"
        @pointerdown="startResize"
        @keydown="onResizerKeydown"
      ></button>
      <main class="main"><slot /></main>
    </div>
  </div>
</template>
