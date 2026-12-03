<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useFileDialog } from '@vueuse/core'
import Icon from '../Icon.vue'
import type { ComposerPayload } from '../../types'

const props = defineProps<{
  modelValue: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
  placeholder?: string
  sendLabel?: string
  replyTo?: { name: string; excerpt: string; onCancel: () => void }
  members?: string[]
  mentionRequest?: { name: string; token: number }
}>()

const editor = ref<HTMLElement | null>(null)
const images = ref<string[]>([])
const mentionQuery = ref<string | null>(null)
const mentionMembers = computed(() =>
  (props.members || [])
    .filter((member) => member !== '你')
    .filter((member) => !mentionQuery.value || member.toLowerCase().includes(mentionQuery.value.toLowerCase())),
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

function sync() {
  props.onUpdate(editor.value?.innerHTML ?? '')
  const text = editor.value?.innerText ?? ''
  const match = text.match(/@([^\s@]*)$/)
  mentionQuery.value = match ? match[1] : null
}
function send() {
  if (!canSend.value) return
  const mentions = editor.value
    ? [...editor.value.querySelectorAll<HTMLElement>('[data-mention]')].map((node) => node.dataset.mention || '')
    : []
  props.onSend({
    html: editor.value?.innerHTML ?? '',
    text: editor.value?.innerText ?? '',
    images: [...images.value],
    mentions: mentions.filter(Boolean),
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
function insertMention(name: string) {
  if (!editor.value) return
  focusEditorAtEnd()
  const matches = (editor.value.innerText || '').match(/@([^\s@]*)$/)
  if (matches) {
    for (let i = 0; i < matches[1].length + 1; i += 1) document.execCommand('delete', false)
  }
  const span = document.createElement('span')
  span.className = 'composer-mention'
  span.contentEditable = 'false'
  span.dataset.mention = name
  span.textContent = `@${name} `
  const selection = window.getSelection()
  if (!selection?.rangeCount) return
  const range = selection.getRangeAt(0)
  range.deleteContents()
  range.insertNode(span)
  range.setStartAfter(span)
  range.collapse(true)
  selection.removeAllRanges()
  selection.addRange(range)
  mentionQuery.value = null
  sync()
  mentionQuery.value = null
}
watch(
  () => props.mentionRequest?.token,
  () => {
    if (props.mentionRequest?.name) insertMention(props.mentionRequest.name)
  },
)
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
      <div v-if="mentionQuery !== null && mentionMembers.length" class="composer-mentions">
        <button
          v-for="member in mentionMembers"
          :key="member"
          type="button"
          @mousedown.prevent
          @click.prevent="insertMention(member)"
        >@{{ member }}</button>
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
