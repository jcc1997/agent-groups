<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import { useFileDialog } from '@vueuse/core'
import Icon from './Icon.vue'
import { IMAGE_LIMITS, validateImageFile } from '../../api/images'
import type { ComposerPayload, ComposerToken } from '../../types'
import { resolveChatImageSrc, type ChatImage } from '../../lib/chatImages'
import { sanitizeComposerHtml } from '../../lib/composerHtml'
import type { RoomDraft } from '../../lib/drafts'
import {
  boardReferenceId,
  createTokenElement,
  hasLegacySkillCommand,
  hasLegacySkillSlug,
  parseBoardReference,
  parseComposerTrigger,
  readTokens,
  type ComposerCandidate,
  type ComposerTokenSource,
  type ComposerTriggerState,
} from '../../lib/composerTokens'
import {
  parseReferenceLink,
  referenceData,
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
  /** Accessible name for the message editor; callers pass their context. */
  inputLabel?: string
  sendLabel?: string
  replyTo?: { name: string; excerpt: string; onCancel: () => void; label?: string }
  tokenSources?: ComposerTokenSource[]
  /** True while `#` issue results are still loading (shows a loading row). */
  issueCandidatesLoading?: boolean
  /** Called when the `#` issue picker opens (parent fetches/caches candidates once). */
  onIssueRefOpen?: () => void
  /** Current `#` query (null when the issue picker is closed). */
  onIssueQuery?: (query: string | null) => void
  /** Selected skill ids for the room's agent(s); omitted = every enabled repo skill. */
  skillIds?: string[]
  /** Real shared skill repository rows (from stores/skills) — drives the `$` skill candidates. */
  skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
  /** Show the image attach/paste/drop entry (the send path must upload the files). */
  allowImages?: boolean
  /**
   * Drop the input box's own border/background so the composer can sit inside
   * a container that already draws the boundary (e.g. the thread panel).
   * Default keeps the normal bordered input box.
   */
  borderless?: boolean
  tokenRequest?: { token: ComposerToken; nonce: number }
  /** Restored draft images (already-uploaded references) for this room. */
  initialImages?: ChatImage[]
  /** Restored quoted-reference card for this room's draft. */
  initialReference?: ReferenceCard | null
  /** Identifies the room draft; changing it reloads initialImages/initialReference. */
  draftKey?: string
  /** Reports the whole draft snapshot whenever text, images or reference change. */
  onDraftChange?: (draft: RoomDraft) => void
}>()

interface ComposerAttachment {
  key: string
  file?: File
  /** Already-uploaded image reference restored from a room draft. */
  image?: ChatImage
  previewUrl: string
  name?: string
  error?: string
  /** Small local file cached as a data URL for draft persistence. */
  draftUrl?: string
}

/** Larger local files are kept in memory only; uploaded references stay as refs. */
const DRAFT_DATA_URL_MAX_BYTES = 512 * 1024

const editor = ref<HTMLElement | null>(null)
const editorLabel = computed(() => props.inputLabel || '输入消息')
const composerBox = ref<HTMLElement | null>(null)
const inputRow = ref<HTMLElement | null>(null)
const attachButton = ref<HTMLButtonElement | null>(null)
const sendButton = ref<HTMLButtonElement | null>(null)
/** Feedback 133: true once the editor content needs more than one line. */
const multiline = ref(false)
let editorResizeObserver: ResizeObserver | null = null
const attachments = ref<ComposerAttachment[]>([])
/** Quoted reference attached to the next message (sent as data.ref). */
const reference = ref<ReferenceCard | null>(null)
const attachmentError = ref('')
const dragging = ref(false)
const busy = ref(false)
let attachmentSeq = 0
const ownedPreviewUrls = new Set<string>()
let lastImagesSig: string | null = null
let lastReferenceSig: string | null = null
const trigger = ref<ComposerTriggerState | null>(null)
/** One-line nudge when the user types the old `/skill` syntax (skills moved to `$`). */
const legacySkillHint = ref('')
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
  // Prefer the room agent's selected skills when the room provides a set; an
  // absent or empty selection falls back to every enabled skill in the shared repo.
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

function candidatesFromSources(query: string, sources: ComposerTokenSource[]): ComposerCandidate[] {
  const lowered = query.toLowerCase()
  const seen = new Set<string>()
  const rows: ComposerCandidate[] = []
  for (const source of sources) {
    for (const item of source.items) {
      const sourceLabel = item.type === 'issue' ? '' : source.label || ''
      const haystack = `${item.label}\n${item.description || ''}\n${sourceLabel}`.toLowerCase()
      if (lowered && !haystack.includes(lowered)) continue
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
}

// `@` opens mention/person-reference sources (any source that is not '#');
// `#` opens issue-search sources that declare trigger '#'. The two never mix.
const mentionCandidates = computed<ComposerCandidate[]>(() => {
  if (trigger.value?.kind !== 'mention') return []
  return candidatesFromSources(
    trigger.value.query,
    (props.tokenSources || []).filter((source) => source.trigger !== '#'),
  )
})

const issueRefCandidates = computed<ComposerCandidate[]>(() => {
  if (trigger.value?.kind !== 'issue-ref') return []
  return candidatesFromSources(
    trigger.value.query,
    (props.tokenSources || []).filter((source) => source.trigger === '#'),
  )
})
const hasIssueSource = computed(() =>
  (props.tokenSources || []).some((source) => source.trigger === '#'),
)

const candidates = computed<ComposerCandidate[]>(() => {
  const kind = trigger.value?.kind
  if (kind === 'skill') return skillCandidates.value
  if (kind === 'mention') return mentionCandidates.value
  if (kind === 'issue-ref') return issueRefCandidates.value
  return []
})
const popoverOpen = computed(() => {
  if (trigger.value === null || dismissed.value) return false
  // Issue search keeps the popover open to show loading / no-result states, but
  // only when the composer actually provides a '#' source (regular rooms have no
  // issue picker and should leave a typed `#` silent).
  if (trigger.value.kind === 'issue-ref' && hasIssueSource.value) return true
  return candidates.value.length > 0
})
const activeOptionId = computed(() => (popoverOpen.value ? `${listboxId}-option-${activeIndex.value}` : undefined))
const candidatesLabel = computed(() => {
  if (trigger.value?.kind === 'skill') return 'Skill 候选'
  if (trigger.value?.kind === 'issue-ref') return 'Issue 候选'
  if (mentionCandidates.value.some((candidate) => candidate.token.type === 'person-ref')) {
    return '成员候选'
  }
  return '提及候选'
})

watch(
  () => candidates.value.length,
  (length) => {
    if (activeIndex.value >= length) activeIndex.value = 0
  },
)

/* -------------------------------------------------------------------------- */
/* Adaptive layout: single-line compact vs two-row multiline (feedback 133)   */
/* -------------------------------------------------------------------------- */

function numericStyle(style: CSSStyleDeclaration | null | undefined, property: string, fallback: number): number {
  const raw = style?.getPropertyValue?.(property) ?? ''
  const parsed = Number.parseFloat(raw)
  return Number.isFinite(parsed) ? parsed : fallback
}

/** Height of one editor line: line box + vertical padding, never below min-height. */
function oneLineEditorHeight(el: HTMLElement): number {
  const style =
    typeof window !== 'undefined' && typeof window.getComputedStyle === 'function'
      ? window.getComputedStyle(el)
      : null
  const lineHeight = numericStyle(style, 'line-height', 19.5)
  const padding = numericStyle(style, 'padding-top', 4) + numericStyle(style, 'padding-bottom', 4)
  const minHeight = numericStyle(style, 'min-height', 30)
  return Math.max(lineHeight + padding, minHeight)
}

function editorHasExplicitLines(el: HTMLElement): boolean {
  const text = typeof el.innerText === 'string' ? el.innerText : el.textContent ?? ''
  return /[\r\n]/.test(text) || /<br\b/i.test(el.innerHTML)
}

function editorOverflowsOneLine(el: HTMLElement): boolean {
  const scrollHeight = Number(el.scrollHeight) || 0
  if (scrollHeight > 0) return scrollHeight > oneLineEditorHeight(el) + 1
  // No layout engine (jsdom/SSR): explicit line breaks still mean multiple lines.
  return editorHasExplicitLines(el)
}

/** Editor width in single-line mode: the row minus the + and send buttons. */
function singleLineEditorWidth(): number {
  const row = inputRow.value
  if (!row) return 0
  const rowWidth = Number(row.clientWidth) || 0
  if (rowWidth <= 0) return 0
  const style =
    typeof window !== 'undefined' && typeof window.getComputedStyle === 'function'
      ? window.getComputedStyle(row)
      : null
  const gap = numericStyle(style, 'column-gap', 4)
  const attachWidth = attachButton.value ? Number(attachButton.value.offsetWidth) || 30 : 0
  const sendWidth = Number(sendButton.value?.offsetWidth) || 30
  return Math.max(0, rowWidth - attachWidth - sendWidth - gap * 2)
}

function needsMultilineLayout(): boolean {
  const el = editor.value
  if (!el) return false
  if (editorOverflowsOneLine(el)) return true
  if (!multiline.value) return false
  // The two-row editor spans the full row; re-measure at the narrower
  // single-line width so text that only fits because of that extra width does
  // not bounce between the two layouts.
  const singleWidth = singleLineEditorWidth()
  if (singleWidth <= 0) return false
  const previous = el.style.width
  el.style.width = `${singleWidth}px`
  const overflows = editorOverflowsOneLine(el)
  el.style.width = previous
  return overflows
}

function syncMultiline(): void {
  const next = needsMultilineLayout()
  if (next !== multiline.value) multiline.value = next
}

/* -------------------------------------------------------------------------- */
/* Feedback 139: keep the caret visible inside the scrolling editor           */
/* -------------------------------------------------------------------------- */

interface CaretRect {
  top: number
  bottom: number
}

function hasCaretGeometry(rect: { top?: number; bottom?: number; height?: number } | null | undefined): rect is CaretRect {
  if (!rect) return false
  const height = Number(rect.height)
  const top = Number(rect.top)
  const bottom = Number(rect.bottom)
  if (!Number.isFinite(top) || !Number.isFinite(bottom)) return false
  return (Number.isFinite(height) && height > 0) || top !== 0 || bottom !== 0 || Math.abs(bottom - top) > 0
}

/** Collapsed ranges in some engines report no rects: probe with a zero-width marker. */
function probeCaretRect(range: Range, selection: Selection): CaretRect | null {
  if (typeof document === 'undefined' || typeof document.createElement !== 'function') return null
  const probe = document.createElement('span')
  probe.textContent = '\u200b'
  const anchor = range.cloneRange()
  try {
    anchor.insertNode(probe)
  } catch {
    return null
  }
  const measured = typeof probe.getBoundingClientRect === 'function' ? probe.getBoundingClientRect() : null
  const parent = probe.parentNode
  if (parent) {
    const restore = document.createRange()
    restore.setStartBefore(probe)
    restore.collapse(true)
    parent.removeChild(probe)
    parent.normalize?.()
    selection.removeAllRanges()
    selection.addRange(restore)
  }
  return hasCaretGeometry(measured) ? measured : null
}

function caretRectInEditor(el: HTMLElement): CaretRect | null {
  if (typeof window === 'undefined' || typeof window.getSelection !== 'function') return null
  const selection = window.getSelection()
  if (!selection || !selection.rangeCount) return null
  const range = selection.getRangeAt(0)
  if (!range.collapsed || !el.contains(range.startContainer)) return null
  if (typeof range.getBoundingClientRect === 'function') {
    const direct = range.getBoundingClientRect()
    if (hasCaretGeometry(direct)) return direct
  }
  if (typeof range.getClientRects === 'function') {
    const rects = range.getClientRects()
    for (let index = rects.length - 1; index >= 0; index -= 1) {
      const rect = rects[index]
      if (hasCaretGeometry(rect)) return rect
    }
  }
  return probeCaretRect(range, selection)
}

/** Paste / input scroll: bring the caret (e.g. the end of a long paste) back into view. */
function revealCaret(): void {
  const el = editor.value
  if (!el || typeof el.getBoundingClientRect !== 'function') return
  const caret = caretRectInEditor(el)
  if (!caret) return
  const box = el.getBoundingClientRect()
  if (!box || (box.height === 0 && box.width === 0)) return
  let delta = 0
  if (caret.bottom > box.bottom) delta = caret.bottom - box.bottom
  else if (caret.top < box.top) delta = caret.top - box.top
  if (!delta) return
  el.scrollTop = Math.max(0, el.scrollTop + delta)
}

function onWindowResize(): void {
  syncMultiline()
}

/** Restore draft HTML through the DOM whitelist; never assign innerHTML. */
function setEditorHtml(element: HTMLElement | null, html: string): void {
  if (!element) return
  element.replaceChildren(sanitizeComposerHtml(html))
}

onMounted(() => {
  if (editor.value) setEditorHtml(editor.value, props.modelValue)
  syncMultiline()
  document.addEventListener('pointerdown', onDocumentPointerDown)
  if (typeof window !== 'undefined') window.addEventListener('resize', onWindowResize)
  if (typeof ResizeObserver !== 'undefined' && inputRow.value) {
    editorResizeObserver = new ResizeObserver(() => syncMultiline())
    editorResizeObserver.observe(inputRow.value)
  }
})
watch(
  () => props.modelValue,
  (value) => {
    if (editor.value && editor.value.innerHTML !== value) {
      setEditorHtml(editor.value, value)
      updateTrigger()
      syncMultiline()
    }
  },
)

let lastIssueQuery: string | null = null
function syncIssueQuery(next: string | null) {
  if (next === lastIssueQuery) return
  lastIssueQuery = next
  props.onIssueQuery?.(next)
}
function updateTrigger() {
  const text = editor.value?.innerText ?? ''
  trigger.value = parseComposerTrigger(text)
  updateLegacySkillHint(text)
  dismissed.value = false
  activeIndex.value = 0
  const issueQuery = trigger.value?.kind === 'issue-ref' ? trigger.value.query : null
  syncIssueQuery(issueQuery)
  if (trigger.value?.kind === 'issue-ref') props.onIssueRefOpen?.()
}

function updateLegacySkillHint(text: string) {
  const skillIds = (props.skillOptions || []).map((skill) => skill.id)
  if (!hasLegacySkillCommand(text) && !hasLegacySkillSlug(text, skillIds)) {
    legacySkillHint.value = ''
    return
  }
  const example = (props.skillOptions || []).find((skill) => skill.enabled !== false)?.id || 'grill-requirements'
  legacySkillHint.value = `skill 触发已改为 $，例：$${example}`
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
  if (props.onDraftChange) emitDraft()
  syncMultiline()
  revealCaret()
}
async function send(): Promise<void> {
  if (!canSend.value) return
  const tokens = readTokens(editor.value)
  const valid = validAttachments.value
  const imageRefs = valid
    .map((item) => item.image)
    .filter((image): image is ChatImage => Boolean(image))
  const payload: ComposerPayload = {
    html: editor.value?.innerHTML ?? '',
    text: editorText(),
    images: valid
      .map((item) => item.file)
      .filter((file): file is File => Boolean(file)),
    ...(imageRefs.length ? { imageRefs } : {}),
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
  if (editor.value) editor.value.replaceChildren()
  trigger.value = null
  legacySkillHint.value = ''
  dismissed.value = false
  activeIndex.value = 0
  props.onUpdate('')
  emitDraft()
  syncMultiline()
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
    const attachment: ComposerAttachment = {
      key: `att_${++attachmentSeq}`,
      file,
      previewUrl: previewFor(file),
      name: file.name,
      error: error ?? undefined,
    }
    attachments.value.push(attachment)
    rememberAttachmentDraftUrl(attachment)
  }
  if (props.onDraftChange) emitDraft()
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
    const url = URL.createObjectURL(file)
    if (url) ownedPreviewUrls.add(url)
    return url
  } catch {
    return ''
  }
}
function revokePreview(url: string): void {
  if (!url || !ownedPreviewUrls.has(url)) return
  ownedPreviewUrls.delete(url)
  if (typeof URL.revokeObjectURL !== 'function') return
  try {
    URL.revokeObjectURL(url)
  } catch {
    // The preview was never a real object URL in this environment.
  }
}

/* ------------------------------ room drafts ------------------------------ */

function imageSignature(images: ChatImage[]): string {
  return images
    .map((image) =>
      [image.id ?? '', image.url, image.sha256 ?? '', image.size ?? '', image.contentType ?? ''].join(':'),
    )
    .join('|')
}
function referenceSignature(card: ReferenceCard | null): string {
  return card ? JSON.stringify(referenceData(card)) : ''
}
function fileFromDataUrl(url: string, image: ChatImage, index: number): File | null {
  try {
    const comma = url.indexOf(',')
    if (comma < 0) return null
    const meta = url.slice(5, comma)
    const binary = /;base64/i.test(meta) ? atob(url.slice(comma + 1)) : decodeURIComponent(url.slice(comma + 1))
    const bytes = new Uint8Array(binary.length)
    for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index)
    const mime = /^data:([^;,]+)/i.exec(url)?.[1]
    const type = image.contentType || mime || 'image/png'
    const ext = type.split('/')[1]?.replace('jpeg', 'jpg') || 'png'
    return new File([bytes], `draft-image-${index + 1}.${ext}`, { type })
  } catch {
    return null
  }
}
function attachmentFromImage(image: ChatImage, index: number): ComposerAttachment {
  const key = `att_${++attachmentSeq}`
  if (image.url.startsWith('data:')) {
    const file = fileFromDataUrl(image.url, image, index)
    if (file) {
      return {
        key,
        file,
        previewUrl: image.url,
        name: file.name,
        error: validateImageFile(file) ?? undefined,
        draftUrl: image.url,
      }
    }
  }
  const direct =
    image.url.startsWith('data:') || image.url.startsWith('blob:') || /^https?:\/\//i.test(image.url)
      ? image.url
      : ''
  const attachment: ComposerAttachment = { key, image, previewUrl: direct, name: image.id || image.url }
  if (!attachment.previewUrl) {
    void resolveChatImageSrc(image)
      .then((src) => {
        const current = attachments.value.find((item) => item.key === key)
        if (current) current.previewUrl = src
      })
      .catch(() => {})
  }
  return attachment
}
function applyInitialImages(images: ChatImage[] | undefined): void {
  clearAttachments()
  for (const [index, image] of (images ?? []).entries()) {
    if (!image?.url) continue
    attachments.value.push(attachmentFromImage(image, index))
  }
}
watch(
  () => props.initialImages,
  (images) => {
    const list = images ?? []
    const sig = imageSignature(list)
    if (sig === lastImagesSig) return
    lastImagesSig = sig
    applyInitialImages(list)
  },
  { immediate: true },
)
watch(
  () => props.initialReference,
  (card) => {
    const next = card ?? null
    const sig = referenceSignature(next)
    if (sig === lastReferenceSig) return
    lastReferenceSig = sig
    reference.value = next
  },
  { immediate: true },
)
watch(
  () => props.draftKey,
  (next, previous) => {
    if (next === previous) return
    lastImagesSig = imageSignature(props.initialImages ?? [])
    applyInitialImages(props.initialImages)
    const card = props.initialReference ?? null
    lastReferenceSig = referenceSignature(card)
    reference.value = card
    syncMultiline()
  },
)
function draftSnapshot(): RoomDraft {
  const images: ChatImage[] = []
  for (const item of attachments.value) {
    if (item.error) continue
    if (item.image) {
      images.push({ ...item.image })
    } else if (item.file && item.draftUrl) {
      const image: ChatImage = { url: item.draftUrl }
      if (item.file.type) image.contentType = item.file.type
      if (item.file.size) image.size = item.file.size
      images.push(image)
    }
  }
  const draft: RoomDraft = {
    html: editor.value?.innerHTML ?? props.modelValue ?? '',
    images,
    reference: reference.value ? { ...reference.value } : null,
  }
  const tokens = readTokens(editor.value)
  const mentions = tokens.filter((token) => token.type === 'mention').map((token) => token.id)
  if (mentions.length) draft.mentions = mentions
  return draft
}
function emitDraft(): void {
  const draft = draftSnapshot()
  lastImagesSig = imageSignature(draft.images)
  lastReferenceSig = referenceSignature(draft.reference)
  props.onDraftChange?.(draft)
}
function rememberAttachmentDraftUrl(attachment: ComposerAttachment): void {
  if (!props.onDraftChange) return
  const file = attachment.file
  if (!file || attachment.draftUrl) return
  if (file.size > DRAFT_DATA_URL_MAX_BYTES || typeof FileReader === 'undefined') return
  try {
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result !== 'string') return
      const current = attachments.value.find((item) => item.key === attachment.key)
      if (!current) return
      current.draftUrl = reader.result
      emitDraft()
    }
    reader.onerror = () => {}
    reader.readAsDataURL(file)
  } catch {
    // FileReader unavailable: the local file stays in memory only.
  }
}
function removeAttachment(index: number) {
  const [removed] = attachments.value.splice(index, 1)
  if (removed?.previewUrl) revokePreview(removed.previewUrl)
  if (!attachments.value.length) attachmentError.value = ''
  emitDraft()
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
  if (typeof window !== 'undefined') window.removeEventListener('resize', onWindowResize)
  editorResizeObserver?.disconnect()
  editorResizeObserver = null
})

/** Feedback 137: does the composer hold anything the outside click must keep? */
function hasContent(): boolean {
  return Boolean(editorText().trim() || hasText.value) || attachments.value.length > 0 || reference.value !== null
}

defineExpose({ addFiles, insertReference, getDraft: draftSnapshot, hasContent })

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
  emitDraft()
}
function removeReference(): void {
  reference.value = null
  emitDraft()
}
function insertToken(token: ComposerToken) {
  if (!editor.value) return
  // A focused empty contenteditable can contain a stray <br>; do not let it
  // turn into a leading blank line before the inserted token.
  if (!(editor.value.innerText || '').trim()) {
    editor.value.replaceChildren()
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
  <div
    class="ui-composer composer"
    :class="{ 'composer--borderless': props.borderless, 'composer--multiline': multiline }"
  >
    <div
      ref="composerBox"
      class="composer-box"
      :class="{ 'is-dragging': dragging }"
      @dragover="onDragOver"
      @dragleave="onDragLeave"
      @drop="onDrop"
    >
      <div
        v-if="props.replyTo"
        class="composer-reply-chip"
        :data-testid="props.replyTo.label === '引用' ? 'composer-quote' : undefined"
      >
        <span class="composer-reply-label">{{ props.replyTo.label ? `${props.replyTo.label} ${props.replyTo.name}` : '回复 Thread' }}</span>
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
          @click="removeReference"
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
          <img
            v-if="attachment.previewUrl"
            :src="attachment.previewUrl"
            :alt="attachment.name || attachment.file?.name || '附件图片'"
          />
          <span v-else class="composer-attachment-name">{{ attachment.name || attachment.file?.name || '文件' }}</span>
          <button
            type="button"
            aria-label="移除图片"
            data-testid="composer-attachment-remove"
            @click="removeAttachment(index)"
          ><svg viewBox="0 0 12 12" width="10" height="10" fill="none" aria-hidden="true"><path d="M3 3l6 6M9 3l-6 6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" /></svg></button>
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
      <div ref="inputRow" class="composer-input-row">
        <div
          ref="editor"
          class="composer-editor"
          data-testid="chat-composer"
          contenteditable="true"
          role="textbox"
          :aria-label="editorLabel"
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
        <div class="composer-toolbar">
          <button
            v-if="props.allowImages"
            ref="attachButton"
            class="composer-attach"
            type="button"
            aria-label="添加图片"
            data-testid="composer-attach"
            @click="pickFiles"
          >
            <Icon name="plus" :size="17" />
          </button>
          <button
            ref="sendButton"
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
    </div>
    <p
      v-if="legacySkillHint"
      class="composer-skill-hint"
      role="status"
      data-testid="composer-skill-hint"
    >{{ legacySkillHint }}</p>
    <ComposerCandidates
      v-if="popoverOpen"
      :id="listboxId"
      :label="candidatesLabel"
      :items="candidates"
      :active-index="activeIndex"
      :anchor="composerBox"
      :loading="trigger?.kind === 'issue-ref' && hasIssueSource && props.issueCandidatesLoading === true"
      :empty-text="trigger?.kind === 'issue-ref' && hasIssueSource ? '没有匹配的 issue' : ''"
      :on-hover="setActive"
      :on-select="selectCandidate"
    />
  </div>
</template>
