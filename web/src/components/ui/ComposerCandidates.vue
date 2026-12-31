<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { ComposerCandidate } from '../../lib/composerTokens'

const props = defineProps<{
  id: string
  label: string
  items: ComposerCandidate[]
  activeIndex: number
  anchor: HTMLElement | null
  loading?: boolean
  /** Shown when the trigger accepts search but has no results (issue search). */
  emptyText?: string
  onHover: (index: number) => void
  onSelect: (item: ComposerCandidate) => void
}>()

const root = ref<HTMLElement | null>(null)
const bounds = ref({ left: 12, width: 360, bottom: 12, maxHeight: 280 })

const GAP = 6
const VIEWPORT_MARGIN = 12
const MAX_WIDTH = 560
const MAX_HEIGHT = 280

/** Stay pinned above the composer without ever leaving the viewport. */
function measure() {
  const anchor = props.anchor
  if (!anchor) return
  const rect = anchor.getBoundingClientRect()
  const viewportWidth = document.documentElement.clientWidth || window.innerWidth
  const viewportHeight = window.innerHeight
  const width = Math.max(220, Math.min(rect.width, MAX_WIDTH, viewportWidth - VIEWPORT_MARGIN * 2))
  bounds.value = {
    left: Math.max(VIEWPORT_MARGIN, Math.min(rect.left, viewportWidth - VIEWPORT_MARGIN - width)),
    width,
    bottom: Math.max(VIEWPORT_MARGIN, viewportHeight - rect.top + GAP),
    maxHeight: Math.max(88, Math.min(MAX_HEIGHT, rect.top - GAP - VIEWPORT_MARGIN)),
  }
}

function onViewportChange() {
  measure()
}

onMounted(() => {
  measure()
  requestAnimationFrame(measure)
  window.addEventListener('resize', onViewportChange)
  window.addEventListener('scroll', onViewportChange, true)
  window.visualViewport?.addEventListener('resize', onViewportChange)
  window.visualViewport?.addEventListener('scroll', onViewportChange)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', onViewportChange)
  window.removeEventListener('scroll', onViewportChange, true)
  window.visualViewport?.removeEventListener('resize', onViewportChange)
  window.visualViewport?.removeEventListener('scroll', onViewportChange)
})

/** Keep the keyboard-active row visible inside the list, never scrolling the page. */
function revealActive() {
  const list = root.value
  const option = list?.querySelector<HTMLElement>(`[data-candidate-index="${props.activeIndex}"]`)
  if (!list || !option) return
  const listRect = list.getBoundingClientRect()
  const optionRect = option.getBoundingClientRect()
  if (optionRect.top < listRect.top) list.scrollTop -= listRect.top - optionRect.top
  else if (optionRect.bottom > listRect.bottom) list.scrollTop += optionRect.bottom - listRect.bottom
}

watch(
  () => [props.activeIndex, props.items.length] as const,
  async () => {
    await nextTick()
    revealActive()
  },
)
</script>

<template>
  <Teleport to="body">
    <div
      :id="props.id"
      ref="root"
      class="composer-candidates"
      role="listbox"
      :aria-label="props.label"
      data-testid="composer-candidates"
      :style="{
        left: `${bounds.left}px`,
        width: `${bounds.width}px`,
        bottom: `${bounds.bottom}px`,
        maxHeight: `${bounds.maxHeight}px`,
      }"
    >
      <div
        v-if="props.loading"
        class="composer-candidate composer-candidate--state"
        data-testid="composer-candidates-loading"
        role="presentation"
      >
        搜索中…
      </div>
      <div
        v-else-if="!props.items.length && props.emptyText"
        class="composer-candidate composer-candidate--state"
        data-testid="composer-candidates-empty"
        role="presentation"
      >
        {{ props.emptyText }}
      </div>
      <div
        v-for="(item, index) in props.loading ? [] : props.items"
        :id="`${props.id}-option-${index}`"
        :key="item.key"
        class="composer-candidate"
        data-testid="composer-candidate"
        :class="[`composer-candidate--${item.token.type}`, { 'is-active': index === props.activeIndex }]"
        role="option"
        :aria-selected="index === props.activeIndex"
        :data-candidate-index="index"
        :data-candidate-type="item.token.type"
        :data-candidate-token="item.token.id"
        :title="item.description || item.name"
        @mouseenter="props.onHover(index)"
        @mousedown.prevent
        @click="props.onSelect(item)"
      >
        <span class="composer-candidate-name">{{ item.name }}</span>
        <span v-if="item.description" class="composer-candidate-desc">{{ item.description }}</span>
      </div>
    </div>
  </Teleport>
</template>
