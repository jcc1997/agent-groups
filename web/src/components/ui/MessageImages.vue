<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import type { ChatImage } from '../../lib/chatImages'
import { chatImageKey, isInlineImageUrl, resolveChatImageSrc } from '../../lib/chatImages'

/**
 * Chat image attachments: thumbnails + click-to-enlarge viewer.
 *
 * Images are either legacy inline data URLs (rendered as-is) or Hub image-pool
 * references, which are fetched with the bearer token and turned into object
 * URLs (see lib/chatImages).
 */
const props = defineProps<{ images: ChatImage[] }>()

interface Row {
  key: string
  image: ChatImage
  src: string
  error: string
}

const sources = ref<Record<string, string>>({})
const errors = ref<Record<string, string>>({})
const preview = ref('')
let generation = 0

const rows = computed<Row[]>(() =>
  (props.images ?? []).map((image) => {
    const key = chatImageKey(image)
    // Legacy inline data URLs need no request: render them immediately.
    const src = sources.value[key] ?? (isInlineImageUrl(image.url) ? image.url : '')
    return { key, image, src, error: errors.value[key] ?? '' }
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

function open(src: string): void {
  preview.value = src
}

function close(): void {
  preview.value = ''
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') close()
}

watch(preview, (value) => {
  if (typeof document === 'undefined') return
  if (value) document.addEventListener('keydown', onKeydown)
  else document.removeEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => document.removeEventListener('keydown', onKeydown))
</script>

<template>
  <div v-if="rows.length" class="msg-images" data-testid="msg-images">
    <template v-for="row in rows" :key="row.key">
      <button
        v-if="row.src"
        type="button"
        class="msg-image-button"
        data-testid="msg-image"
        aria-label="查看大图"
        @click.stop="open(row.src)"
      >
        <img :src="row.src" alt="附件图片" />
      </button>
      <span
        v-else-if="row.error"
        class="msg-image-error"
        data-testid="msg-image-error"
        role="img"
        :aria-label="row.error"
      >{{ row.error }}</span>
      <span v-else class="msg-image-loading" data-testid="msg-image-loading" aria-hidden="true"></span>
    </template>
  </div>
  <Teleport to="body">
    <div
      v-if="preview"
      class="msg-image-viewer"
      data-testid="msg-image-viewer"
      role="dialog"
      aria-modal="true"
      aria-label="图片预览"
      @click="close"
    >
      <img :src="preview" alt="附件图片大图" />
      <button type="button" class="msg-image-viewer-close" aria-label="关闭预览" @click.stop="close">×</button>
    </div>
  </Teleport>
</template>

<style scoped>
.msg-image-button {
  padding: 0;
  border: 0;
  background: none;
  cursor: zoom-in;
  border-radius: 8px;
  overflow: hidden;
}
.msg-image-button:focus-visible { outline: 2px solid var(--accent, #6b8afd); outline-offset: 2px; }
.msg-image-loading {
  display: block;
  width: 96px;
  height: 72px;
  border-radius: 8px;
  border: 1px dashed var(--hair, #d5d7dd);
  background: linear-gradient(90deg, transparent, rgba(0, 0, 0, 0.04), transparent);
}
.msg-image-error {
  display: inline-flex;
  align-items: center;
  min-height: 40px;
  padding: 0 var(--space-2, 8px);
  border-radius: 8px;
  border: 1px dashed var(--red, #c0392b);
  color: var(--red, #c0392b);
  font-size: 11px;
}
.msg-image-viewer {
  position: fixed;
  inset: 0;
  z-index: 1000;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: rgba(12, 14, 20, 0.82);
  cursor: zoom-out;
}
.msg-image-viewer img {
  max-width: min(92vw, 1400px);
  max-height: 90vh;
  border-radius: 10px;
  box-shadow: 0 16px 48px rgba(0, 0, 0, 0.45);
}
.msg-image-viewer-close {
  position: absolute;
  top: 14px;
  right: 18px;
  width: 34px;
  height: 34px;
  border-radius: 50%;
  border: 1px solid rgba(255, 255, 255, 0.35);
  background: rgba(0, 0, 0, 0.35);
  color: #fff;
  font-size: 20px;
  line-height: 1;
  cursor: pointer;
}
</style>
