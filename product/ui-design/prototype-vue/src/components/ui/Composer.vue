<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import Icon from '../Icon.vue'
import type { ComposerPayload } from '../../types'

const props = defineProps<{
  modelValue: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
  placeholder?: string
  sendLabel?: string
}>()

const editor = ref<HTMLElement | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
const images = ref<string[]>([])

const hasText = computed(() => props.modelValue.replace(/<[^>]*>/g, '').trim().length > 0)
const canSend = computed(() => hasText.value || images.value.length > 0)

onMounted(() => {
  if (editor.value) editor.value.innerHTML = props.modelValue
})

function sync() {
  props.onUpdate(editor.value?.innerHTML ?? '')
}
function send() {
  if (!canSend.value) return
  props.onSend({
    html: editor.value?.innerHTML ?? '',
    text: editor.value?.innerText ?? '',
    images: [...images.value],
  })
  if (editor.value) editor.value.innerHTML = ''
  images.value = []
  props.onUpdate('')
}
function onKeydown(event: KeyboardEvent) {
  if (event.isComposing) return
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    send()
  }
}
function pickFiles() {
  fileInput.value?.click()
}
function addFiles(files: FileList | null) {
  if (!files) return
  for (const file of Array.from(files)) {
    if (!file.type.startsWith('image/')) continue
    images.value.push(URL.createObjectURL(file))
  }
}
function onFileChange(event: Event) {
  addFiles((event.target as HTMLInputElement).files)
  ;(event.target as HTMLInputElement).value = ''
}
function onPaste(event: ClipboardEvent) {
  const files = event.clipboardData?.files
  if (files?.length) {
    event.preventDefault()
    addFiles(files)
  }
}
function removeImage(index: number) {
  const [src] = images.value.splice(index, 1)
  if (src) URL.revokeObjectURL(src)
}
onBeforeUnmount(() => {
  // Sent previews were handed to the message list and must stay alive; only
  // the still-unsent ones are unreachable once the composer unmounts.
  for (const src of images.value) URL.revokeObjectURL(src)
})
</script>

<template>
  <div class="ui-composer composer">
    <div class="composer-box">
      <div v-if="images.length" class="composer-attachments">
        <div v-for="(src, index) in images" :key="src" class="composer-attachment">
          <img :src="src" alt="附件图片" />
          <button type="button" aria-label="移除图片" @click="removeImage(index)">×</button>
        </div>
      </div>
      <div class="composer-input-row">
        <button class="composer-attach" type="button" aria-label="添加图片" @click="pickFiles">
          <Icon name="plus" :size="17" />
        </button>
        <div
          ref="editor"
          class="composer-editor"
          contenteditable="true"
          role="textbox"
          aria-multiline="true"
          :data-placeholder="props.placeholder || '说点什么…'"
          @input="sync"
          @keydown="onKeydown"
          @paste="onPaste"
        ></div>
        <button
          class="composer-send"
          type="button"
          :aria-label="props.sendLabel || '发送'"
          :disabled="!canSend"
          @click="send"
        >
          <Icon name="arrow-up" :size="15" />
        </button>
      </div>
      <input ref="fileInput" class="composer-file" type="file" accept="image/*" multiple @change="onFileChange" />
    </div>
  </div>
</template>
