<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'

const props = defineProps<{ images: string[] }>()

const preview = ref('')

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
  if (value) document.addEventListener('keydown', onKeydown)
  else document.removeEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => document.removeEventListener('keydown', onKeydown))
</script>

<template>
  <div class="msg-images">
    <button
      v-for="src in props.images"
      :key="src"
      type="button"
      class="msg-image-button"
      data-testid="msg-image"
      aria-label="查看大图"
      @click="open(src)"
    >
      <img :src="src" alt="附件图片" />
    </button>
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
      <button type="button" class="msg-image-viewer-close" aria-label="关闭预览" @click="close">×</button>
    </div>
  </Teleport>
</template>
