<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useFileDialog } from '@vueuse/core'
import Icon from '../Icon.vue'
import type { ComposerPayload, ComposerToken } from '../../types'
import { boardReferenceId, createTokenElement, parseBoardReference, readTokens, tokenText, type ComposerTokenSource } from '../../lib/composerTokens'

const props = defineProps<{
  modelValue: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
  placeholder?: string
  sendLabel?: string
  replyTo?: { name: string; excerpt: string; onCancel: () => void }
  tokenSources?: ComposerTokenSource[]
  tokenRequest?: { token: ComposerToken; nonce: number }
}>()

const editor = ref<HTMLElement | null>(null)
const images = ref<string[]>([])
const triggerQuery = ref<string | null>(null)
const tokenItems = computed(() =>
  (props.tokenSources || []).flatMap((source) =>
    source.items
      .filter((item) => !triggerQuery.value || item.label.toLowerCase().includes(triggerQuery.value.toLowerCase()))
      .map((item) => ({ ...item, sourceLabel: source.label || source.type })),
  ),
)
const { open: openFileDialog, onChange: onFileDialogChange } = useFileDialog({
  multiple: true,
  accept: 'image/*',
  reset: true,
})

const hasText = computed(() => props.modelValue.replace(/<[^>]*>/g, '').trim().length > 0)
const canSend = computed(() => hasText.value || images.value.length > 0)

onMounted(() => {
  if (editor.value) editor.value.innerHTML = props.modelValue
})
watch(
  () => props.modelValue,
  (value) => {
    if (editor.value && editor.value.innerHTML !== value) editor.value.innerHTML = value
  },
)

function sync() {
  props.onUpdate(editor.value?.innerHTML ?? '')
  const text = editor.value?.innerText ?? ''
  const match = text.match(/@([^\s@]*)$/)
  triggerQuery.value = match ? match[1] : null
}
function send() {
  if (!canSend.value) return
  props.onSend({
    html: editor.value?.innerHTML ?? '',
    text: editor.value?.innerText ?? '',
    images: [...images.value],
    tokens: readTokens(editor.value),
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
  openFileDialog()
}
function addFiles(files: FileList | null) {
  if (!files) return
  for (const file of Array.from(files)) {
    if (!file.type.startsWith('image/')) continue
    images.value.push(URL.createObjectURL(file))
  }
}
onFileDialogChange((files) => {
  addFiles(files)
})
function onPaste(event: ClipboardEvent) {
  const files = event.clipboardData?.files
  if (files?.length) {
    event.preventDefault()
    addFiles(files)
    return
  }
  const text = event.clipboardData?.getData('text/plain') || ''
  const reference = parseBoardReference(text)
  if (!reference) return
  const token = (props.tokenSources || [])
    .flatMap((source) => source.items)
    .find((item) => item.id === boardReferenceId(reference))
  if (!token) return
  event.preventDefault()
  insertToken(token)
}
function removeImage(index: number) {
  const [src] = images.value.splice(index, 1)
  if (src) URL.revokeObjectURL(src)
}
onBeforeUnmount(() => {
  for (const src of images.value) URL.revokeObjectURL(src)
})

function focusEditorAtEnd() {
  if (!editor.value) return
  editor.value.focus()
  const range = document.createRange()
  range.selectNodeContents(editor.value)
  range.collapse(false)
  const selection = window.getSelection()
  selection?.removeAllRanges()
  selection?.addRange(range)
}
function insertToken(token: ComposerToken) {
  if (!editor.value) return
  // A focused empty contenteditable can contain a stray <br>; do not let it
  // turn into a leading blank line before the inserted token.
  if (!(editor.value.innerText || '').trim()) {
    editor.value.innerHTML = ''
  }
  focusEditorAtEnd()
  const matches = (editor.value.innerText || '').match(/@([^\s@]*)$/)
  if (matches) {
    for (let i = 0; i < matches[1].length + 1; i += 1) document.execCommand('delete', false)
  }
  const selection = window.getSelection()
  if (!selection?.rangeCount) return
  const range = selection.getRangeAt(0)
  range.deleteContents()
  range.insertNode(createTokenElement(token))
  range.collapse(false)
  selection.removeAllRanges()
  selection.addRange(range)
  triggerQuery.value = null
  sync()
  triggerQuery.value = null
}
watch(
  () => props.tokenRequest?.nonce,
  () => {
    if (props.tokenRequest?.token) insertToken(props.tokenRequest.token)
  },
)
</script>

<template>
  <div class="ui-composer composer">
    <div class="composer-box">
      <div v-if="triggerQuery !== null && tokenItems.length" class="composer-tokens">
        <button
          v-for="item in tokenItems"
          :key="`${item.type}-${item.id}`"
          type="button"
          class="composer-token-option"
          :data-token-type="item.type"
          @mousedown.prevent
          @click.prevent="insertToken(item)"
        >
          <span class="composer-token-kind">{{ item.type }}</span>
          <span>{{ tokenText(item) }}</span>
        </button>
      </div>
      <div v-if="props.replyTo" class="composer-reply-chip">
        <span class="composer-reply-label">回复 Thread</span>
        <span class="composer-reply-quote">“{{ props.replyTo.excerpt }}”</span>
        <button type="button" aria-label="取消线程回复" @click="props.replyTo.onCancel">×</button>
      </div>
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
    </div>
  </div>
</template>
