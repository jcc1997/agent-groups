<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useFileDialog } from '@vueuse/core'
import Icon from '../Icon.vue'
import type { ComposerPayload, ComposerToken } from '../../types'
import {
  IMAGE_LIMITS,
  formatBytes,
  prepareImage,
  totalImageBytes,
} from '../../lib/imageAttachments'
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
import ComposerCandidates from './ComposerCandidates.vue'

const props = withDefaults(defineProps<{
  modelValue: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
  placeholder?: string
  sendLabel?: string
  replyTo?: { name: string; excerpt: string; onCancel: () => void }
  tokenSources?: ComposerTokenSource[]
  /** Selected skill ids for the room's agent(s); omitted = every enabled repo skill. */
  skillIds?: string[]
  /** Real shared skill repository rows (from stores/skills) — drives the `/` and `/skill` candidates. */
  skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
  /**
   * Image attachments. They are sent as data URLs inside the message `data`
   * payload (the Hub has no separate upload storage), so they persist with the
   * message. Enabled unless a surface explicitly opts out.
   */
  allowImages?: boolean
  tokenRequest?: { token: ComposerToken; nonce: number }
}>(), {
  allowImages: true,
})

const editor = ref<HTMLElement | null>(null)
const composerBox = ref<HTMLElement | null>(null)
const images = ref<string[]>([])
const imageError = ref('')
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
const canSend = computed(() => hasText.value || images.value.length > 0)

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
function sync() {
  props.onUpdate(editor.value?.innerHTML ?? '')
  updateTrigger()
}
function send() {
  if (!canSend.value) return
  const tokens = readTokens(editor.value)
  props.onSend({
    html: editor.value?.innerHTML ?? '',
    text: editor.value?.innerText ?? '',
    images: [...images.value],
    tokens,
    mentions: tokens.filter((token) => token.type === 'mention').map((token) => token.id),
  })
  if (editor.value) editor.value.innerHTML = ''
  images.value = []
  imageError.value = ''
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
    send()
  }
}
function imagesAllowed(): boolean {
  return props.allowImages !== false
}
function pickFiles() {
  if (!imagesAllowed()) return
  openFileDialog()
}
async function addFiles(files: FileList | null | undefined): Promise<void> {
  if (!files?.length || !imagesAllowed()) return
  imageError.value = ''
  const errors: string[] = []
  for (const file of Array.from(files)) {
    if (images.value.length >= IMAGE_LIMITS.maxImages) {
      errors.push(`一条消息最多 ${IMAGE_LIMITS.maxImages} 张图片。`)
      break
    }
    const prepared = await prepareImage(file)
    if (prepared.error || !prepared.dataUrl) {
      if (prepared.error) errors.push(prepared.error)
      continue
    }
    if (totalImageBytes([...images.value, prepared.dataUrl]) > IMAGE_LIMITS.maxTotalEncodedBytes) {
      errors.push(`图片总大小超过 ${formatBytes(IMAGE_LIMITS.maxTotalEncodedBytes)}，请减少图片数量或换小图。`)
      continue
    }
    images.value.push(prepared.dataUrl)
  }
  imageError.value = errors.join(' ')
}
onFileDialogChange((files) => {
  void addFiles(files)
})
function onPaste(event: ClipboardEvent) {
  const files = event.clipboardData?.files
  if (files?.length) {
    event.preventDefault()
    void addFiles(files)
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
  images.value.splice(index, 1)
  imageError.value = ''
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
  document.removeEventListener('pointerdown', onDocumentPointerDown)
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
    <div ref="composerBox" class="composer-box">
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
      <p v-if="imageError" class="composer-image-error" role="alert" data-testid="composer-image-error">
        {{ imageError }}
      </p>
      <div class="composer-input-row">
        <button v-if="imagesAllowed()" class="composer-attach" type="button" aria-label="添加图片" @click="pickFiles">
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
