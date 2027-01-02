<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useModalFocus } from '../../composables/useModalFocus'
import type { ChatImage } from '../../lib/chatImages'
import { chatImageKey, isInlineImageUrl, resolveChatImageSrc } from '../../lib/chatImages'

/**
 * Chat image attachments: thumbnails + click-to-enlarge viewer.
 *
 * Images are either legacy inline data URLs (rendered as-is) or Hub image-pool
 * references, which are fetched with the bearer token and turned into object
 * URLs (see lib/chatImages).
 *
 * The viewer browses all loaded images of the same message (buttons + arrow
 * keys, clamped at the ends). Thumbnails reserve a 4:3 box until the image
 * reports its natural size, then use that exact aspect ratio so the message
 * layout does not jump when the image decodes.
 */
const props = defineProps<{ images: ChatImage[] }>()

interface Row {
  key: string
  image: ChatImage
  src: string
  error: string
  width: number
  height: number
  loaded: boolean
}

const THUMB_MAX_WIDTH = 220
const THUMB_MAX_HEIGHT = 180
const THUMB_PLACEHOLDER_WIDTH = 96
const THUMB_PLACEHOLDER_RATIO = '4 / 3'

const sources = ref<Record<string, string>>({})
const errors = ref<Record<string, string>>({})
const dimensions = ref<Record<string, { width: number; height: number }>>({})
const loaded = ref<Record<string, boolean>>({})
const viewerKey = ref('')
const viewerRef = ref<HTMLElement | null>(null)
let generation = 0

const rows = computed<Row[]>(() =>
  (props.images ?? []).map((image) => {
    const key = chatImageKey(image)
    // Legacy inline data URLs need no request: render them immediately.
    const src = sources.value[key] ?? (isInlineImageUrl(image.url) ? image.url : '')
    const size = dimensions.value[key]
    return {
      key,
      image,
      src,
      error: errors.value[key] ?? '',
      width: size?.width ?? 0,
      height: size?.height ?? 0,
      loaded: loaded.value[key] === true,
    }
  }),
)

watch(
  () => props.images,
  async (images) => {
    const current = ++generation
    for (const image of images ?? []) {
      const key = chatImageKey(image)
      if (isInlineImageUrl(image.url)) continue
      if (!key || sources.value[key] || errors.value[key]) continue
      try {
        const src = await resolveChatImageSrc(image)
        if (current !== generation) return
        sources.value = { ...sources.value, [key]: src }
      } catch {
        if (current !== generation) return
        errors.value = { ...errors.value, [key]: '图片加载失败' }
      }
    }
  },
  { immediate: true, deep: true },
)

function thumbStyle(row: Row): Record<string, string> {
  if (row.width > 0 && row.height > 0) {
    const ratio = row.width / row.height
    const width = Math.min(row.width, THUMB_MAX_WIDTH, THUMB_MAX_HEIGHT * ratio)
    return {
      width: `${Math.round(width * 100) / 100}px`,
      aspectRatio: `${row.width} / ${row.height}`,
    }
  }
  return { width: `${THUMB_PLACEHOLDER_WIDTH}px`, aspectRatio: THUMB_PLACEHOLDER_RATIO }
}

function onThumbLoad(key: string, event: Event): void {
  const image = event.target as HTMLImageElement | null
  const width = image?.naturalWidth ?? 0
  const height = image?.naturalHeight ?? 0
  if (!key) return
  if (width > 0 && height > 0) {
    dimensions.value = { ...dimensions.value, [key]: { width, height } }
  }
  loaded.value = { ...loaded.value, [key]: true }
}

function onThumbError(key: string): void {
  if (!key) return
  errors.value = { ...errors.value, [key]: '图片加载失败' }
}

/** Loaded thumbnails the viewer can browse (failed/loading rows are skipped). */
const viewableRows = computed(() => rows.value.filter((row) => row.src && !row.error))
const viewerIndex = computed(() => viewableRows.value.findIndex((row) => row.key === viewerKey.value))
const viewerRow = computed(() => (viewerIndex.value >= 0 ? (viewableRows.value[viewerIndex.value] ?? null) : null))
const viewerOpen = computed(() => viewerRow.value !== null)
const viewerCount = computed(() => viewableRows.value.length)
const viewerPosition = computed(() => (viewerIndex.value >= 0 ? viewerIndex.value + 1 : 0))
const viewerAlt = computed(() =>
  viewerCount.value > 1 ? `附件图片大图（${viewerPosition.value}/${viewerCount.value}）` : '附件图片大图',
)

function open(key: string): void {
  viewerKey.value = key
}

function close(): void {
  viewerKey.value = ''
}

function step(delta: number): void {
  const next = viewerIndex.value + delta
  const list = viewableRows.value
  if (next < 0 || next >= list.length) return
  viewerKey.value = list[next]!.key
}

const { dialogAttrs } = useModalFocus({
  container: viewerRef,
  titleId: 'msg-image-viewer-title',
  open: () => viewerOpen.value,
  onEscape: close,
  initialFocus: '.msg-image-viewer-close',
})

function onViewerKeydown(event: KeyboardEvent): void {
  if (!viewerOpen.value) return
  if (event.key === 'ArrowLeft') {
    event.preventDefault()
    step(-1)
  } else if (event.key === 'ArrowRight') {
    event.preventDefault()
    step(1)
  }
}

watch(viewerOpen, (open) => {
  if (typeof document === 'undefined') return
  if (open) document.addEventListener('keydown', onViewerKeydown)
  else document.removeEventListener('keydown', onViewerKeydown)
})

onBeforeUnmount(() => {
  if (typeof document !== 'undefined') document.removeEventListener('keydown', onViewerKeydown)
})
</script>

<template>
  <div v-if="rows.length" class="msg-images" data-testid="msg-images">
    <template v-for="row in rows" :key="row.key">
      <span
        v-if="row.error"
        class="msg-image-error"
        data-testid="msg-image-error"
        role="img"
        :aria-label="row.error"
      >{{ row.error }}</span>
      <button
        v-else-if="row.src"
        type="button"
        class="msg-image-button"
        data-testid="msg-image"
        aria-label="查看大图"
        :style="thumbStyle(row)"
        @click.stop="open(row.key)"
      >
        <img
          :src="row.src"
          alt="附件图片"
          :class="{ 'msg-image-thumb-loaded': row.loaded }"
          @load="onThumbLoad(row.key, $event)"
          @error="onThumbError(row.key)"
        />
      </button>
      <span v-else class="msg-image-loading" data-testid="msg-image-loading" aria-hidden="true"></span>
    </template>
  </div>
  <Teleport to="body">
    <div
      v-if="viewerRow"
      ref="viewerRef"
      v-bind="dialogAttrs"
      class="msg-image-viewer"
      data-testid="msg-image-viewer"
      tabindex="-1"
      @click="close"
    >
      <h2 id="msg-image-viewer-title" class="msg-image-viewer-title">图片预览</h2>
      <img
        :src="viewerRow.src"
        :alt="viewerAlt"
        data-testid="msg-image-viewer-image"
      />
      <div v-if="viewerCount > 1" class="msg-image-viewer-nav">
        <button
          type="button"
          class="msg-image-viewer-step"
          data-testid="msg-image-viewer-prev"
          aria-label="上一张"
          :disabled="viewerIndex <= 0"
          @click.stop="step(-1)"
        >‹</button>
        <span class="msg-image-viewer-count" data-testid="msg-image-viewer-count" aria-live="polite">
          {{ viewerPosition }} / {{ viewerCount }}
        </span>
        <button
          type="button"
          class="msg-image-viewer-step"
          data-testid="msg-image-viewer-next"
          aria-label="下一张"
          :disabled="viewerIndex >= viewerCount - 1"
          @click.stop="step(1)"
        >›</button>
      </div>
      <button type="button" class="msg-image-viewer-close" aria-label="关闭预览" @click.stop="close">×</button>
    </div>
  </Teleport>
</template>

<style scoped>
.msg-image-button {
  position: relative;
  display: block;
  max-width: 100%;
  padding: 0;
  border: 0;
  background: none;
  cursor: zoom-in;
  border-radius: var(--radius-lg);
  overflow: hidden;
}
.msg-image-button:focus-visible { outline: var(--focus-outline); outline-offset: 2px; }
.msg-image-button img {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
  opacity: 0;
  transition: opacity var(--duration-fast) ease;
}
.msg-image-button img.msg-image-thumb-loaded { opacity: 1; }
.msg-image-loading {
  display: block;
  width: 96px;
  height: 72px;
  border-radius: var(--radius-lg);
  border: 1px dashed var(--hair, #d5d7dd);
  background: linear-gradient(90deg, transparent, rgba(0, 0, 0, 0.04), transparent);
}
.msg-image-error {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 96px;
  height: 72px;
  box-sizing: border-box;
  padding: 0 var(--space-1-5);
  text-align: center;
  border-radius: var(--radius-lg);
  border: 1px dashed var(--red, #c0392b);
  color: var(--red, #c0392b);
  font-size: var(--font-size-sm);
}
.msg-image-viewer {
  position: fixed;
  inset: 0;
  z-index: var(--z-lightbox);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-6);
  background: rgba(12, 14, 20, 0.82);
  cursor: zoom-out;
}
.msg-image-viewer img {
  max-width: min(92vw, 1400px);
  max-height: 90vh;
  border-radius: var(--radius-xl);
  box-shadow: 0 16px 48px rgba(0, 0, 0, 0.45);
}
.msg-image-viewer-title {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: calc(var(--space-0-25) * -1);
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}
.msg-image-viewer-nav {
  position: absolute;
  bottom: 22px;
  left: 50%;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-1) var(--space-2-5);
  border-radius: var(--radius-pill);
  background: rgba(0, 0, 0, 0.45);
  transform: translateX(-50%);
  cursor: default;
}
.msg-image-viewer-step {
  width: 34px;
  height: 34px;
  border-radius: var(--radius-circle);
  border: 1px solid rgba(255, 255, 255, 0.35);
  background: rgba(0, 0, 0, 0.35);
  color: #fff;
  font-size: var(--font-size-22);
  line-height: var(--line-height-1);
  cursor: pointer;
}
.msg-image-viewer-step:disabled {
  opacity: 0.32;
  cursor: default;
}
.msg-image-viewer-step:focus-visible,
.msg-image-viewer-close:focus-visible {
  outline: var(--focus-outline);
  outline-offset: 2px;
}
.msg-image-viewer-count {
  min-width: 44px;
  color: #fff;
  font-size: var(--font-size-md);
  font-variant-numeric: tabular-nums;
  text-align: center;
}
.msg-image-viewer-close {
  position: absolute;
  top: 14px;
  right: 18px;
  width: 34px;
  height: 34px;
  border-radius: var(--radius-circle);
  border: 1px solid rgba(255, 255, 255, 0.35);
  background: rgba(0, 0, 0, 0.35);
  color: #fff;
  font-size: var(--font-size-20);
  line-height: var(--line-height-1);
  cursor: pointer;
}
/* issue #125 T125-3d (M7): phone lightbox controls get a 44px hit area. */
@media (max-width: 720px) {
  .msg-image-viewer-close,
  .msg-image-viewer-step {
    width: 44px;
    height: 44px;
  }
}

/* #125 M10: keep the close button clear of the topbar theme toggle on phones. */
@media (max-width: 720px) {
  .msg-image-viewer-close { top: calc(48px + var(--safe-top, 0px) + 8px); right: 12px; }
}
</style>
