<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useFileDialog } from '@vueuse/core'
import Icon from '../Icon.vue'
import { IMAGE_LIMITS, validateImageFile } from '../../api/images'
import type { ComposerPayload, ComposerToken } from '../../types'
import {
  boardReferenceId,
  createTokenElement,
  parseBoardReference,
  parseComposerTrigger,
  readTokens,
  type ComposerCandidate,
  type ComposerTokenSource,
  type ComposerTriggerState,
} from '../../lib/composerTokens'
import {
  parseReferenceLink,
  referenceIcon,
  referenceTitle,
  type ReferenceCard,
} from '../../lib/referenceCards'
import ComposerCandidates from './ComposerCandidates.vue'

const props = defineProps<{
  modelValue: string
  onUpdate: (value: string) => void
  /**
   * Return a non-empty string (or false) to signal a failed send: the composer
   * then keeps the text and attachments so the user can retry without redoing
   * the upload. An async result is awaited.
   */
  onSend: (payload: ComposerPayload) => void | string | null | boolean | Promise<void | string | null | boolean>
  placeholder?: string
  sendLabel?: string
  replyTo?: { name: string; excerpt: string; onCancel: () => void }
  tokenSources?: ComposerTokenSource[]
  /** Selected skill ids for the room's agent(s); omitted = every enabled repo skill. */
  skillIds?: string[]
  /** Real shared skill repository rows (from stores/skills) — drives the `/` and `/skill` candidates. */
  skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
  /** Show the image attach/paste/drop entry (the send path must upload the files). */
  allowImages?: boolean
  tokenRequest?: { token: ComposerToken; nonce: number }
}>()

interface ComposerAttachment {
  key: string
  file: File
  previewUrl: string
  error?: string
}

const editor = ref<HTMLElement | null>(null)
const composerBox = ref<HTMLElement | null>(null)
const attachments = ref<ComposerAttachment[]>([])
/** Quoted reference attached to the next message (sent as data.ref). */
const reference = ref<ReferenceCard | null>(null)
const attachmentError = ref('')
const dragging = ref(false)
const busy = ref(false)
let attachmentSeq = 0
const trigger = ref<ComposerTriggerState | null>(null)
/** Escape / outside click hides the popover without erasing the typed text. */
const dismissed = ref(false)
const activeIndex = ref(0)
const listboxId = `composer-candidates-${useId().replace(/[^a-zA-Z0-9_-]/g, '')}`
const { open: openFileDialog, onChange: onFileDialogChange } = useFileDialog({
  multiple: true,
  accept: 'image/*',
  reset: true,
})

const hasText = computed(() => props.modelValue.replace(/<[^>]*>/g, '').trim().length > 0)
const validAttachments = computed(() => attachments.value.filter((item) => !item.error))
const canSend = computed(
  () => !busy.value && (hasText.value || validAttachments.value.length > 0 || reference.value !== null),
)

const skillCandidates = computed<ComposerCandidate[]>(() => {
  if (trigger.value?.kind !== 'skill') return []
  const query = trigger.value.query.trim().toLowerCase()
  // Prefer the room agent's selected skills when the room provides a set;
  // meetings pass the union of their participants' selections. An absent or
  // empty selection falls back to every enabled skill in the shared repo.
  const wanted = props.skillIds?.length ? new Set(props.skillIds) : null
  return (props.skillOptions || [])
    .filter((skill) => skill.enabled !== false && (!wanted || wanted.has(skill.id)))
    .filter((skill) => !query || [skill.id, skill.name || '', skill.description || ''].some((text) => text.toLowerCase().includes(query)))
    .map((skill) => ({
      key: `skill:${skill.id}`,
      name: skill.id,
      description: skill.description,
      token: { type: 'skill', id: skill.id, label: skill.id, description: skill.description },
    }))
})

const mentionCandidates = computed<ComposerCandidate[]>(() => {
  if (trigger.value?.kind !== 'mention') return []
  const query = trigger.value.query.toLowerCase()
  const seen = new Set<string>()
  const rows: ComposerCandidate[] = []
  for (const source of props.tokenSources || []) {
    for (const item of source.items) {
      const haystack = `${item.label}\n${item.description || ''}\n${source.label || ''}`.toLowerCase()
      if (query && !haystack.includes(query)) continue
      const key = `${item.type}:${item.id}`
      if (seen.has(key)) continue
      seen.add(key)
      rows.push({
        key,
        name: item.label,
        description: item.description || source.label || undefined,
        token: { ...item },
      })
    }
  }
  return rows
})

const candidates = computed<ComposerCandidate[]>(() =>
  trigger.value?.kind === 'skill' ? skillCandidates.value : trigger.value?.kind === 'mention' ? mentionCandidates.value : [],
)
const popoverOpen = computed(() => trigger.value !== null && !dismissed.value && candidates.value.length > 0)
const activeOptionId = computed(() => (popoverOpen.value ? `${listboxId}-option-${activeIndex.value}` : undefined))
const candidatesLabel = computed(() => (trigger.value?.kind === 'skill' ? 'Skill 候选' : '提及候选'))

watch(
  () => candidates.value.length,
  (length) => {
    if (activeIndex.value >= length) activeIndex.value = 0
  },
)

onMounted(() => {
  if (editor.value) editor.value.innerHTML = props.modelValue
  document.addEventListener('pointerdown', onDocumentPointerDown)
})
watch(
  () => props.modelValue,
  (value) => {
    if (editor.value && editor.value.innerHTML !== value) {
      editor.value.innerHTML = value
      updateTrigger()
    }
  },
)

function updateTrigger() {
  trigger.value = parseComposerTrigger(editor.value?.innerText ?? '')
  dismissed.value = false
  activeIndex.value = 0
}
/**
 * Plain text of the editor. `innerText` keeps the user's line breaks (a
 * contenteditable line break becomes `\n`); only the trailing newline the
 * browser leaves behind is dropped. Internal newlines are never trimmed.
 */
function editorText(): string {
  const element = editor.value
  if (!element) return ''
  const raw = typeof element.innerText === 'string' ? element.innerText : element.textContent ?? ''
  return raw.replace(/\r\n?/g, '\n').replace(/\n+$/, '')
}
function sync() {
  props.onUpdate(editor.value?.innerHTML ?? '')
  updateTrigger()
}
async function send(): Promise<void> {
  if (!canSend.value) return
  const tokens = readTokens(editor.value)
  const payload: ComposerPayload = {
    html: editor.value?.innerHTML ?? '',
    text: editorText(),
    images: validAttachments.value.map((item) => item.file),
    tokens,
    mentions: tokens.filter((token) => token.type === 'mention').map((token) => token.id),
    reference: reference.value ?? undefined,
  }
  busy.value = true
  let result: void | string | null | boolean
  try {
    result = await props.onSend(payload)
  } catch {
    // A consumer that throws still gets the retry-friendly behaviour: keep
    // the text/attachments instead of losing them to an unhandled rejection.
    attachmentError.value = '发送失败，请重试。'
    return
  } finally {
    busy.value = false
  }
  // Failed send: keep the text and attachments so retry does not redo the upload.
  if (typeof result === 'string' && result) return
  if (result === false) return
  clearAttachments()
  reference.value = null
  if (editor.value) editor.value.innerHTML = ''
  trigger.value = null
  dismissed.value = false
  activeIndex.value = 0
  props.onUpdate('')
}
function moveActive(delta: number) {
  const length = candidates.value.length
  if (!length) return
  activeIndex.value = (activeIndex.value + delta + length) % length
}
function setActive(index: number) {
  activeIndex.value = index
}
function selectCandidate(candidate: ComposerCandidate) {
  insertToken(candidate.token)
}
function onKeydown(event: KeyboardEvent) {
  if (event.isComposing) return
  if (popoverOpen.value) {
    if (event.key === 'ArrowDown') {
      event.preventDefault()
      moveActive(1)
      return
    }
    if (event.key === 'ArrowUp') {
      event.preventDefault()
      moveActive(-1)
      return
    }
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault()
      const candidate = candidates.value[activeIndex.value]
      if (candidate) selectCandidate(candidate)
      return
    }
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      trigger.value = null
      dismissed.value = true
      return
    }
    if (event.key === 'Tab') {
      trigger.value = null
      return
    }
  }
  if (event.key === 'Enter' && !event.shiftKey) {
    event.preventDefault()
    void send()
  }
}
function pickFiles() {
  if (!props.allowImages) return
  openFileDialog()
}
function addFiles(files: FileList | File[] | null | undefined) {
  if (!files || !props.allowImages) return
  attachmentError.value = ''
  for (const file of Array.from(files)) {
    if (attachments.value.length >= IMAGE_LIMITS.maxPerMessage) {
      attachmentError.value = `一条消息最多 ${IMAGE_LIMITS.maxPerMessage} 张图片。`
      break
    }
    const error = validateImageFile(file)
    attachments.value.push({
      key: `att_${++attachmentSeq}`,
      file,
      previewUrl: previewFor(file),
      error: error ?? undefined,
    })
  }
}
onFileDialogChange((files) => {
  addFiles(files)
})
function clipboardFiles(event: ClipboardEvent): File[] {
  const clipboard = event.clipboardData
  if (!clipboard) return []
  if (clipboard.files?.length) return Array.from(clipboard.files)
  // Some browsers expose pasted images only as DataTransfer items.
  const items = clipboard.items ? Array.from(clipboard.items) : []
  return items
    .filter((item) => item.kind === 'file')
    .map((item) => item.getAsFile())
    .filter((file): file is File => Boolean(file))
}
/** Inserts pasted text as one plain text node (never the clipboard's HTML). */
function insertPlainText(text: string): void {
  const selection = window.getSelection()
  if (!selection?.rangeCount) return
  const range = selection.getRangeAt(0)
  range.deleteContents()
  const node = document.createTextNode(text)
  range.insertNode(node)
  range.setStartAfter(node)
  range.collapse(true)
  selection.removeAllRanges()
  selection.addRange(range)
  sync()
}
function onPaste(event: ClipboardEvent) {
  const files = clipboardFiles(event)
  if (files.length) {
    // Without the image entry, leave the paste to the browser.
    if (!props.allowImages) return
    event.preventDefault()
    addFiles(files)
    return
  }
  const text = event.clipboardData?.getData('text/plain') || ''
  // Internal board/knowledge/file links become a quoted-reference card.
  const quoted = parseReferenceLink(text)
  if (quoted) {
    event.preventDefault()
    insertReference(quoted)
    return
  }
  const boardRef = parseBoardReference(text)
  if (boardRef) {
    const token = (props.tokenSources || [])
      .flatMap((source) => source.items)
      .find((item) => item.id === boardReferenceId(boardRef))
    if (token) {
      event.preventDefault()
      insertToken(token)
      return
    }
  }
  if (!text) return
  // The composer stays plain text: strip any rich formatting from the paste.
  event.preventDefault()
  insertPlainText(text)
}
function previewFor(file: File): string {
  if (!file.type.startsWith('image/') || typeof URL.createObjectURL !== 'function') return ''
  // Some test/SSR environments expose createObjectURL but cannot read a Blob.
  try {
    return URL.createObjectURL(file)
  } catch {
    return ''
  }
}
function revokePreview(url: string): void {
  if (!url || typeof URL.revokeObjectURL !== 'function') return
  try {
    URL.revokeObjectURL(url)
  } catch {
    // The preview was never a real object URL in this environment.
  }
}
function removeAttachment(index: number) {
  const [removed] = attachments.value.splice(index, 1)
  if (removed?.previewUrl) revokePreview(removed.previewUrl)
  if (!attachments.value.length) attachmentError.value = ''
}
function clearAttachments() {
  for (const attachment of attachments.value) revokePreview(attachment.previewUrl)
  attachments.value = []
  attachmentError.value = ''
}
function onDragOver(event: DragEvent) {
  if (!props.allowImages) return
  event.preventDefault()
  dragging.value = true
}
function onDragLeave(event: DragEvent) {
  if (!props.allowImages) return
  const related = event.relatedTarget as Node | null
  if (related && composerBox.value?.contains(related)) return
  dragging.value = false
}
function onDrop(event: DragEvent) {
  if (!props.allowImages) return
  event.preventDefault()
  dragging.value = false
  addFiles(event.dataTransfer?.files ?? null)
}
function onDocumentPointerDown(event: PointerEvent) {
  if (!popoverOpen.value) return
  const target = event.target as Element | null
  if (!target) return
  if (composerBox.value?.contains(target)) return
  if (target.closest?.('.composer-candidates')) return
  trigger.value = null
  dismissed.value = true
}
onBeforeUnmount(() => {
  clearAttachments()
  document.removeEventListener('pointerdown', onDocumentPointerDown)
})

defineExpose({ addFiles, insertReference })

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
function insertReference(card: ReferenceCard): void {
  reference.value = card
}
function insertToken(token: ComposerToken) {
  if (!editor.value) return
  // A focused empty contenteditable can contain a stray <br>; do not let it
  // turn into a leading blank line before the inserted token.
  if (!(editor.value.innerText || '').trim()) {
    editor.value.innerHTML = ''
  }
  focusEditorAtEnd()
  const pending = parseComposerTrigger(editor.value.innerText || '')
  if (pending) {
    for (let i = 0; i < pending.raw.length; i += 1) document.execCommand('delete', false)
  }
  const selection = window.getSelection()
  if (!selection?.rangeCount) return
  const range = selection.getRangeAt(0)
  range.deleteContents()
  range.insertNode(createTokenElement(token))
  range.collapse(false)
  selection.removeAllRanges()
  selection.addRange(range)
  trigger.value = null
  dismissed.value = false
  activeIndex.value = 0
  sync()
  trigger.value = null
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
    <div
      ref="composerBox"
      class="composer-box"
      :class="{ 'is-dragging': dragging }"
      @dragover="onDragOver"
      @dragleave="onDragLeave"
      @drop="onDrop"
    >
      <div v-if="props.replyTo" class="composer-reply-chip">
        <span class="composer-reply-label">回复 Thread</span>
        <span class="composer-reply-quote">“{{ props.replyTo.excerpt }}”</span>
        <button type="button" aria-label="取消线程回复" @click="props.replyTo.onCancel">×</button>
      </div>
      <div v-if="reference" class="composer-reference" data-testid="composer-reference">
        <Icon :name="referenceIcon(reference)" :size="13" />
        <span class="composer-reference-label" data-testid="composer-reference-label">{{ referenceTitle(reference) }}</span>
        <button
          type="button"
          aria-label="移除引用"
          data-testid="composer-reference-remove"
          @click="reference = null"
        >×</button>
      </div>
      <div v-if="attachments.length" class="composer-attachments" data-testid="composer-attachments">
        <div
          v-for="(attachment, index) in attachments"
          :key="attachment.key"
          class="composer-attachment"
          :class="{ 'has-error': attachment.error }"
          data-testid="composer-attachment"
        >
          <img v-if="attachment.previewUrl" :src="attachment.previewUrl" :alt="attachment.file.name || '附件图片'" />
          <span v-else class="composer-attachment-name">{{ attachment.file.name || '文件' }}</span>
          <button
            type="button"
            aria-label="移除图片"
            data-testid="composer-attachment-remove"
            @click="removeAttachment(index)"
          >×</button>
          <span
            v-if="attachment.error"
            class="composer-attachment-error"
            data-testid="composer-attachment-error"
          >{{ attachment.error }}</span>
        </div>
      </div>
      <p v-if="attachmentError" class="composer-attachment-error" role="alert" data-testid="composer-error">
        {{ attachmentError }}
      </p>
      <div class="composer-input-row">
        <button
          v-if="props.allowImages"
          class="composer-attach"
          type="button"
          aria-label="添加图片"
          data-testid="composer-attach"
          @click="pickFiles"
        >
          <Icon name="plus" :size="17" />
        </button>
        <div
          ref="editor"
          class="composer-editor"
          data-testid="chat-composer"
          contenteditable="true"
          role="textbox"
          aria-multiline="true"
          aria-autocomplete="list"
          aria-haspopup="listbox"
          :aria-expanded="popoverOpen ? 'true' : 'false'"
          :aria-controls="popoverOpen ? listboxId : undefined"
          :aria-activedescendant="activeOptionId"
          :data-placeholder="props.placeholder || '说点什么…'"
          @input="sync"
          @keydown="onKeydown"
          @paste="onPaste"
        ></div>
        <button
          class="composer-send"
          type="button"
          data-testid="chat-send"
          :aria-label="props.sendLabel || '发送'"
          :disabled="!canSend"
          @click="send"
        >
          <Icon name="arrow-up" :size="15" />
        </button>
      </div>
    </div>
    <ComposerCandidates
      v-if="popoverOpen"
      :id="listboxId"
      :label="candidatesLabel"
      :items="candidates"
      :active-index="activeIndex"
      :anchor="composerBox"
      :on-hover="setActive"
      :on-select="selectCandidate"
    />
  </div>
</template>
