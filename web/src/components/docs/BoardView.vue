<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { boardConflictActual } from '../../api/boards'
import { errorMessage } from '../../api/client'
import type {
  BoardEditResult,
  BoardNode,
  BoardOp,
  BoardReadResult,
} from '../../api/types'
import {
  boardEntries,
  boardTocItems,
  isSafeBoardImageUrl,
} from '../../lib/projectDocs'
import { useChatQuoteStore } from '../../stores/chatQuotes'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { scrollElementIntoView } from '../../lib/hashScroll'
import { useUiStore } from '../../stores/ui'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import LinkCard from '../ui/LinkCard.vue'
import MarkdownView from '../ui/MarkdownView.vue'
import BoardInsertForm, { type BoardInsertValue } from './BoardInsertForm.vue'

/**
 * Project whiteboard (.board.jsonl): ordered markdown/mermaid/image/link
 * nodes + preserved bad lines, auto TOC (anchors are node ids), hash deep links
 * and live-update highlight/scroll preservation. When `onOps` is provided
 * (Boss document page) nodes can be edited, inserted, moved and deleted via
 * board ops; rev conflicts preserve the local draft for an explicit retry.
 * Every node (and any selected text inside it) can also be quoted into the
 * shared chat quote inbox (`useChatQuoteStore`) for issue 7's CoS Chat dock.
 */
const props = withDefaults(
  defineProps<{
    board?: BoardReadResult | null
    loading?: boolean
    error?: string
    highlightIds?: string[]
    hash?: string
    onRetry?: () => void
    onReloadBoard?: () => void | Promise<void>
    onHashChange?: (id: string) => void
    onOps?: (ops: BoardOp[]) => Promise<BoardEditResult | void>
  }>(),
  {
    board: null,
    loading: false,
    error: '',
    highlightIds: () => [],
    hash: '',
  },
)

const ui = useUiStore()
const chatQuotes = useChatQuoteStore()
const rootRef = ref<HTMLElement | null>(null)
const highlightSet = ref<Set<string>>(new Set())
const flashNodeId = ref('')
const imageFailures = ref<Record<string, string>>({})
let highlightTimer: ReturnType<typeof setTimeout> | null = null
let flashTimer: ReturnType<typeof setTimeout> | null = null
let hashApplied = false

const editable = computed(() => Boolean(props.onOps))
const entries = computed(() => boardEntries(props.board))
const nodes = computed(() =>
  entries.value
    .filter(
      (entry): entry is { kind: 'node'; key: string; node: BoardNode } =>
        entry.kind === 'node',
    )
    .map((entry) => entry.node),
)
const nodeIds = computed(() => nodes.value.map((node) => node.id))
const nodeIdsKey = computed(() => nodeIds.value.join('|'))
const nodeIndexById = computed(
  () => new Map(nodeIds.value.map((id, index) => [id, index])),
)
const toc = computed(() => boardTocItems(props.board))
const tocOpen = ref(true)
const isEmpty = computed(
  () => !props.loading && !props.error && entries.value.length === 0,
)

/* ------------------------------ edit state ------------------------------- */

interface ConflictState {
  id: string
  actual: BoardNode
}

interface RemoteUpdateState {
  id: string
  rev: number
  content: string
  type: string
  deleted?: boolean
}

interface SelectedTextQuote {
  nodeId: string
  text: string
  x: number
  y: number
}

const selectedQuote = ref<SelectedTextQuote | null>(null)
const submitting = ref(false)
const actionError = ref('')
const editingId = ref('')
const editType = ref('')
const editRev = ref(0)
const editOriginalContent = ref('')
const draft = ref('')
const nodeError = ref('')
const conflict = ref<ConflictState | null>(null)
const remoteUpdate = ref<RemoteUpdateState | null>(null)
const insertTarget = ref<{ after?: string; before?: string } | null>(null)
const draggingId = ref('')
const dropTarget = ref<{ id: string; position: 'before' | 'after' } | null>(null)

/* ------------------------- shared node tool group ----------------------- */

const layoutRef = ref<HTMLElement | null>(null)
const toolsRef = ref<HTMLElement | null>(null)
const activeToolId = ref('')
const toolsStyle = ref<Record<string, string>>({})
const TOOL_GROUP_FALLBACK_WIDTH = 56
const NODE_MIN_HEIGHT = '56px'

const toolNode = computed(() => {
  if (!editable.value) return null
  const id = activeToolId.value
  if (!id || editingId.value === id) return null
  return nodeById(id) ?? null
})

function nodeElement(id: string): HTMLElement | null {
  const root = rootRef.value
  if (!root) return null
  return (
    Array.from(root.querySelectorAll<HTMLElement>('[data-testid="board-node"]')).find(
      (element) => element.dataset.nodeId === id,
    ) ?? null
  )
}

function updateToolsPosition(): void {
  const id = toolNode.value?.id
  const layout = layoutRef.value
  if (!id || !layout) return
  const element = nodeElement(id)
  if (!element) return
  const width = element.offsetWidth || toolsRef.value?.offsetWidth || TOOL_GROUP_FALLBACK_WIDTH
  const top = Math.max(0, element.offsetTop)
  const left = Math.max(0, element.offsetLeft)
  toolsStyle.value = { top: `${top}px`, left: `${left}px`, width: `${Math.max(0, width)}px` }
}

function showTools(id: string): void {
  if (!editable.value) return
  if (editingId.value === id) {
    activeToolId.value = ''
    return
  }
  activeToolId.value = id
  void nextTick(updateToolsPosition)
}

function hideTools(id: string, event?: MouseEvent | FocusEvent): void {
  if (activeToolId.value !== id) return
  const related = (event?.relatedTarget as Node | null) ?? null
  if (related && toolsRef.value?.contains(related)) return
  activeToolId.value = ''
}

function onToolsLeave(event: MouseEvent | FocusEvent): void {
  const id = activeToolId.value
  if (!id) return
  const related = (event.relatedTarget as Node | null) ?? null
  if (related && nodeElement(id)?.contains(related)) return
  activeToolId.value = ''
}

watch(
  () => [toolNode.value?.id ?? '', nodeIdsKey.value, editingId.value] as const,
  () => {
    void nextTick(updateToolsPosition)
  },
)

watch(nodeIdsKey, () => {
  if (activeToolId.value && !hasNode(activeToolId.value)) activeToolId.value = ''
})

const draftDirty = computed(
  () => Boolean(editingId.value) && draft.value !== editOriginalContent.value,
)

const KNOWN_TYPES = new Set(['markdown', 'mermaid', 'image', 'link'])

function isKnownType(type: string): boolean {
  return KNOWN_TYPES.has((type ?? '').toLowerCase())
}

function isUrlType(type: string): boolean {
  return type === 'link' || type === 'image'
}

function nodeContent(node: BoardNode): string {
  return isUrlType(node.type) ? (node.url ?? '') : (node.text ?? '')
}

function previewContent(node: BoardNode | undefined): string {
  if (!node) return '（无）'
  const content = nodeContent(node)
  return content || '（空）'
}

function nodeById(id: string): BoardNode | undefined {
  return nodes.value.find((node) => node.id === id)
}

/* ----------------------------- quote to chat ----------------------------- */

function selectionNodeElement(node: Node | null): HTMLElement | null {
  if (!node) return null
  const element = node.nodeType === Node.ELEMENT_NODE ? (node as HTMLElement) : node.parentElement
  if (!element) return null
  if (
    element.closest(
      '[data-testid="board-node-editor"], .docs-board-editor, .docs-board-node-tools, .docs-board-insert-slot, textarea, input, select',
    )
  ) {
    return null
  }
  const boardNode = element.closest<HTMLElement>('[data-testid="board-node"]')
  if (!boardNode || !rootRef.value?.contains(boardNode)) return null
  return boardNode
}

/** Read a non-empty text selection contained within one rendered node. */
function readTextSelection(): SelectedTextQuote | null {
  if (typeof window === 'undefined') return null
  const selection = window.getSelection()
  if (!selection || selection.rangeCount === 0 || selection.isCollapsed) return null
  const text = selection.toString().trim()
  if (!text) return null
  const anchorNode = selectionNodeElement(selection.anchorNode)
  const focusNode = selectionNodeElement(selection.focusNode)
  if (!anchorNode || !focusNode || anchorNode !== focusNode) return null
  const nodeId = anchorNode.dataset.nodeId ?? ''
  if (!nodeId || !hasNode(nodeId)) return null
  let x = 16
  let y = 16
  try {
    const rect = selection.getRangeAt(0).getBoundingClientRect()
    if (rect && (rect.width || rect.height)) {
      const maxX = Math.max(8, (window.innerWidth || 1024) - 140)
      x = Math.max(8, Math.min(rect.right + 8, maxX))
      y = Math.max(8, rect.top - 34)
    }
  } catch {
    // Synthetic/offscreen ranges may not expose a rect.
  }
  return { nodeId, text, x, y }
}

function syncSelectionQuote(): void {
  const next = readTextSelection()
  if (!next) {
    selectedQuote.value = null
    return
  }
  const current = selectedQuote.value
  if (
    current &&
    current.nodeId === next.nodeId &&
    current.text === next.text &&
    current.x === next.x &&
    current.y === next.y
  ) {
    return
  }
  selectedQuote.value = next
}

function selectedTextForNode(id: string): string {
  const live = readTextSelection()
  if (live?.nodeId === id) return live.text
  if (selectedQuote.value?.nodeId === id) return selectedQuote.value.text
  return ''
}

function quoteNode(node: BoardNode, selectedText = ''): void {
  const board = props.board
  if (!board) return
  const selected = selectedText.trim()
  chatQuotes.queueBoardQuote({
    projectId: board.projectId,
    path: board.path,
    node,
    selectedText: selected,
  })
  ui.toast('已引用到聊天')
}

function quoteNodeFromButton(node: BoardNode): void {
  quoteNode(node, selectedTextForNode(node.id))
}

function quoteSelectedText(): void {
  const selected = selectedQuote.value
  if (!selected) return
  const node = nodeById(selected.nodeId)
  if (!node) {
    selectedQuote.value = null
    return
  }
  quoteNode(node, selected.text)
}

const selectionQuoteStyle = computed(() =>
  selectedQuote.value
    ? { left: `${selectedQuote.value.x}px`, top: `${selectedQuote.value.y}px` }
    : {},
)

function autoGrow(el: HTMLTextAreaElement | null): void {
  if (!el) return
  el.style.height = 'auto'
  const next = Math.min(el.scrollHeight || 0, 420)
  el.style.height = `${Math.max(56, next)}px`
}

function focusEditor(): void {
  void nextTick(() => {
    const editor = rootRef.value?.querySelector<HTMLElement>('[data-testid="board-node-editor"]')
    if (!editor) return
    editor.focus()
    if (editor instanceof HTMLTextAreaElement) autoGrow(editor)
  })
}

/** Clicking a block's content enters in-place editing (Notion-style). */
function onNodeClick(event: MouseEvent, node: BoardNode): void {
  if (!editable.value || submitting.value || editingId.value === node.id) return
  if (!isKnownType(node.type)) return
  const target = event.target as HTMLElement | null
  if (target?.closest('button, a, input, textarea, select, [data-testid="board-node-editor"], [contenteditable="true"]')) return
  const selection = typeof window === 'undefined' ? null : window.getSelection()
  if (selection && !selection.isCollapsed && selection.toString().trim()) return
  startEdit(node)
}

function startEdit(node: BoardNode): void {
  if (!editable.value || submitting.value || !isKnownType(node.type)) return
  if (editingId.value === node.id) return
  if (editingId.value) {
    if (draftDirty.value) {
      actionError.value = '请先保存或取消当前节点的编辑。'
      return
    }
    cancelEdit()
  }
  activeToolId.value = ''
  actionError.value = ''
  nodeError.value = ''
  conflict.value = null
  remoteUpdate.value = null
  editingId.value = node.id
  editType.value = node.type
  editRev.value = node.rev
  editOriginalContent.value = nodeContent(node)
  draft.value = nodeContent(node)
  focusEditor()
}

function cancelEdit(): void {
  if (submitting.value) return
  actionError.value = ''
  editingId.value = ''
  editType.value = ''
  editRev.value = 0
  editOriginalContent.value = ''
  draft.value = ''
  nodeError.value = ''
  conflict.value = null
  remoteUpdate.value = null
}

/** Discard the local draft and show the latest server version. */
function adoptLatest(): void {
  if (submitting.value) return
  const id = editingId.value
  nodeError.value = ''
  actionError.value = ''
  cancelEdit()
  if (id && !hasNode(id)) void props.onReloadBoard?.()
}

function onNodeEditorKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    cancelEdit()
    return
  }
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    event.preventDefault()
    void saveEdit()
  }
}

async function submitUpdate(rev: number): Promise<void> {
  if (!editingId.value || submitting.value || !editable.value) return
  const id = editingId.value
  const type = editType.value
  const value = draft.value
  if (!isKnownType(type)) {
    nodeError.value = '暂不支持编辑这种节点类型。'
    return
  }
  if (isUrlType(type)) {
    if (!value.trim()) {
      nodeError.value = '请填写 URL'
      return
    }
  } else if (!value.trim()) {
    nodeError.value = '请填写节点内容'
    return
  }
  const op: BoardOp = {
    op: 'update',
    id,
    rev,
    type,
    ...(isUrlType(type) ? { url: value.trim() } : { text: value }),
  }
  submitting.value = true
  nodeError.value = ''
  actionError.value = ''
  try {
    const result = await props.onOps?.([op])
    submitting.value = false
    cancelEdit()
    await nextTick()
    await nextTick()
    const changedId = result?.changed?.find((node) => node.id === id)?.id ?? id
    if (hasNode(changedId)) scrollToNode(changedId)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    if (actual) {
      conflict.value = { id, actual }
      remoteUpdate.value = null
      nodeError.value = ''
    } else {
      nodeError.value = errorMessage(cause)
    }
  } finally {
    submitting.value = false
  }
}

async function saveEdit(): Promise<void> {
  await submitUpdate(editRev.value)
}

async function retryUpdateConflict(): Promise<void> {
  const current = conflict.value
  if (!current || submitting.value) return
  const rev = current.actual.rev
  conflict.value = null
  editRev.value = rev
  await submitUpdate(rev)
}

/* ------------------------------- insert --------------------------------- */

function clearEditForInsert(): boolean {
  if (!editingId.value) return true
  if (draftDirty.value) {
    actionError.value = '请先保存或取消当前节点的编辑。'
    return false
  }
  cancelEdit()
  return true
}

function openInsert(after?: string, before?: string): void {
  if (!editable.value || submitting.value) return
  if (!clearEditForInsert()) return
  actionError.value = ''
  nodeError.value = ''
  if (after) insertTarget.value = { after }
  else if (before) insertTarget.value = { before }
  else insertTarget.value = {}
}

function cancelInsert(): void {
  insertTarget.value = null
}

function isInsertingAt(after?: string, before?: string): boolean {
  const target = insertTarget.value
  if (!target) return false
  if (before !== undefined) return target.before === before && !target.after
  if (after !== undefined) return target.after === after && !target.before
  return !target.before && !target.after
}

async function submitInsert(value: BoardInsertValue): Promise<void> {
  if (submitting.value || !editable.value) return
  const type = value.type
  const urlType = isUrlType(type)
  const raw = urlType ? (value.url ?? '') : (value.text ?? '')
  if (!raw.trim()) {
    throw new Error(urlType ? '请填写 URL' : '请填写节点内容')
  }
  const op: BoardOp = {
    op: 'insert',
    type,
    ...(insertTarget.value?.after ? { after: insertTarget.value.after } : {}),
    ...(insertTarget.value?.before ? { before: insertTarget.value.before } : {}),
    ...(urlType ? { url: raw.trim() } : { text: raw }),
  }
  const knownIds = new Set(nodeIds.value)
  submitting.value = true
  actionError.value = ''
  try {
    const result = await props.onOps?.([op])
    insertTarget.value = null
    await nextTick()
    await nextTick()
    const newId =
      result?.changed?.find((node) => !knownIds.has(node.id))?.id ?? result?.changed?.[0]?.id
    if (newId && hasNode(newId)) scrollToNode(newId)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    if (actual) throw new Error('CoS 刚改过这里，白板已变化，请刷新后重试。')
    throw cause
  } finally {
    submitting.value = false
  }
}

/* -------------------------------- move ---------------------------------- */

function clearDrag(): void {
  draggingId.value = ''
  dropTarget.value = null
}

function canDrag(): boolean {
  return editable.value && !submitting.value && !editingId.value && !insertTarget.value
}

function dragHandleAllowed(target: EventTarget | null): boolean {
  if (!target || !(target instanceof Element)) return true
  if (target.closest('[data-board-drag-handle]')) return true
  return !target.closest('button, a, input, textarea, select, [role="button"]')
}

function onDragStart(event: DragEvent, node: BoardNode): void {
  if (!canDrag() || !dragHandleAllowed(event.target)) {
    event.preventDefault()
    return
  }
  draggingId.value = node.id
  dropTarget.value = null
  actionError.value = ''
  try {
    event.dataTransfer?.setData?.('text/plain', node.id)
    if (event.dataTransfer) event.dataTransfer.effectAllowed = 'move'
  } catch {
    // Synthetic test events may not implement dataTransfer.
  }
}

function resolveDropPosition(event: DragEvent, target: BoardNode): 'before' | 'after' {
  const current = event.currentTarget as HTMLElement | null
  const rect = current?.getBoundingClientRect?.()
  const y = typeof event.clientY === 'number' && Number.isFinite(event.clientY) ? event.clientY : NaN
  if (rect && rect.height > 0 && Number.isFinite(y)) {
    return y < rect.top + rect.height / 2 ? 'before' : 'after'
  }
  const source = nodeIndexById.value.get(draggingId.value)
  const targetIndex = nodeIndexById.value.get(target.id)
  if (source === undefined || targetIndex === undefined || source === targetIndex) return 'after'
  return source < targetIndex ? 'after' : 'before'
}

function onDragOver(event: DragEvent, node: BoardNode): void {
  if (!canDrag() || !draggingId.value) return
  if (draggingId.value === node.id) {
    dropTarget.value = null
    return
  }
  event.preventDefault()
  try {
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'move'
  } catch {
    // ignore synthetic events
  }
  dropTarget.value = { id: node.id, position: resolveDropPosition(event, node) }
}

function onDragLeave(event: DragEvent, node: BoardNode): void {
  if (dropTarget.value?.id !== node.id) return
  const current = event.currentTarget as HTMLElement | null
  const related = event.relatedTarget as Node | null
  if (current && related && current.contains(related)) return
  dropTarget.value = null
}

function onDrop(event: DragEvent, node: BoardNode): void {
  event.preventDefault()
  const sourceId = draggingId.value
  if (!sourceId || !canDrag()) {
    clearDrag()
    return
  }
  const position =
    dropTarget.value?.id === node.id
      ? dropTarget.value.position
      : resolveDropPosition(event, node)
  clearDrag()
  if (sourceId === node.id) return
  const sourceIndex = nodeIndexById.value.get(sourceId)
  const targetIndex = nodeIndexById.value.get(node.id)
  if (sourceIndex === undefined || targetIndex === undefined) return
  if (position === 'before' && sourceIndex === targetIndex - 1) return
  if (position === 'after' && sourceIndex === targetIndex + 1) return
  const op: BoardOp =
    position === 'before'
      ? { op: 'move', id: sourceId, before: node.id }
      : { op: 'move', id: sourceId, after: node.id }
  void submitMove(op, sourceId)
}

function onDragEnd(): void {
  clearDrag()
}

async function submitMove(op: BoardOp, movedId: string): Promise<void> {
  if (submitting.value || !editable.value) return
  submitting.value = true
  actionError.value = ''
  nodeError.value = ''
  try {
    await props.onOps?.([op])
    await nextTick()
    await nextTick()
    if (hasNode(movedId)) scrollToNode(movedId)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    actionError.value = actual
      ? 'CoS 刚改过这里：白板已变化，已保留原顺序。'
      : errorMessage(cause)
    void props.onReloadBoard?.()
  } finally {
    submitting.value = false
  }
}

function canMove(node: BoardNode, where: 'up' | 'down' | 'top' | 'bottom'): boolean {
  if (!editable.value || submitting.value) return false
  const index = nodeIndexById.value.get(node.id)
  if (index === undefined) return false
  const last = nodes.value.length - 1
  if (where === 'up' || where === 'top') return index > 0
  return index < last
}

function moveNode(node: BoardNode, where: 'up' | 'down' | 'top' | 'bottom'): void {
  if (!canMove(node, where)) return
  const list = nodes.value
  const index = nodeIndexById.value.get(node.id)
  if (index === undefined) return
  let op: BoardOp
  if (where === 'up') op = { op: 'move', id: node.id, before: list[index - 1]!.id }
  else if (where === 'down') op = { op: 'move', id: node.id, after: list[index + 1]!.id }
  else if (where === 'top') op = { op: 'move', id: node.id, before: list[0]!.id }
  else op = { op: 'move', id: node.id }
  void submitMove(op, node.id)
}

/* --------------------------- append empty line -------------------------- */

const appendDraft = ref('')
const appendType = ref('markdown')
const appendError = ref('')
const appendFocused = ref(false)
const appendInputRef = ref<HTMLTextAreaElement | null>(null)
const appendIsUrl = computed(() => isUrlType(appendType.value))
// Board edit drafts (inline editor + bottom empty line) join the shared
// unsaved-changes registry/route guard.
useUnsavedChanges(computed(() => draftDirty.value || appendDraft.value.trim() !== ''))
const appendPlaceholder = computed(() =>
  appendIsUrl.value ? '粘贴链接或图片地址，Enter 添加' : '输入内容，Enter 添加节点',
)

function onAppendKeydown(event: KeyboardEvent): void {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
    event.preventDefault()
    void submitAppend()
  }
}

function onAppendInput(): void {
  if (appendError.value) appendError.value = ''
  autoGrow(appendInputRef.value)
}

async function submitAppend(): Promise<void> {
  if (submitting.value || !editable.value) return
  const raw = appendDraft.value
  if (!raw.trim()) return
  const type = appendType.value
  const urlType = isUrlType(type)
  const op: BoardOp = {
    op: 'insert',
    type,
    ...(urlType ? { url: raw.trim() } : { text: raw }),
  }
  const knownIds = new Set(nodeIds.value)
  submitting.value = true
  actionError.value = ''
  appendError.value = ''
  try {
    const result = await props.onOps?.([op])
    appendDraft.value = ''
    await nextTick()
    if (appendInputRef.value) autoGrow(appendInputRef.value)
    await nextTick()
    const newId =
      result?.changed?.find((node) => !knownIds.has(node.id))?.id ?? result?.changed?.[0]?.id
    if (newId && hasNode(newId)) scrollToNode(newId)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    appendError.value = actual
      ? 'CoS 刚改过这里，白板已变化，请重试。'
      : errorMessage(cause)
  } finally {
    submitting.value = false
  }
}

/* ------------------------------ rendering ------------------------------- */

function mermaidSource(text: string): string {
  const source = text ?? ''
  const fence = source.includes('```') ? '````' : '```'
  return `${fence}mermaid\n${source}\n${fence}`
}

function imageAlt(node: BoardNode): string {
  return (node.text ?? '').trim() || '图片'
}

function imageFailed(node: BoardNode): boolean {
  return imageFailures.value[node.id] === (node.url ?? '').trim()
}

function onImageError(node: BoardNode): void {
  imageFailures.value = { ...imageFailures.value, [node.id]: (node.url ?? '').trim() }
}

function findNodeElement(id: string): HTMLElement | null {
  const root = rootRef.value
  if (!root) return document.getElementById(id)
  const direct = document.getElementById(id)
  if (direct) return direct
  return (
    Array.from(root.querySelectorAll<HTMLElement>('[data-node-id]')).find(
      (element) => element.dataset.nodeId === id,
    ) ?? null
  )
}

function hasNode(id: string): boolean {
  return nodeIds.value.includes(id)
}

function decodeHash(raw: string): string {
  const value = (raw ?? '').trim().replace(/^#/, '')
  if (!value) return ''
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

function setFlash(id: string): void {
  flashNodeId.value = id
  if (flashTimer) clearTimeout(flashTimer)
  flashTimer = setTimeout(() => {
    flashNodeId.value = ''
    flashTimer = null
  }, 2000)
}

function scrollToNode(id: string): boolean {
  if (!hasNode(id)) return false
  setFlash(id)
  void nextTick(() => {
    const target = findNodeElement(id)
    if (target) scrollElementIntoView(target, { behavior: 'smooth', block: 'start' })
  })
  return true
}

function applyHash(raw: string): void {
  const id = decodeHash(raw)
  if (!id) return
  if (!hasNode(id)) {
    // Unknown hash: stay at top without an error; wait until a board exists.
    if (entries.value.length > 0) hashApplied = true
    return
  }
  hashApplied = true
  void nextTick(() => {
    const target = findNodeElement(id)
    if (!target) return
    setFlash(id)
    scrollElementIntoView(target, { behavior: 'smooth', block: 'start' })
  })
}

function writeHash(id: string): void {
  try {
    const base = `${window.location.pathname}${window.location.search}`
    window.history.replaceState(window.history.state, '', `${base}#${encodeURIComponent(id)}`)
  } catch {
    // URL update is best-effort in non-browser mounts.
  }
  // Deliberately do NOT call `props.onHashChange`: in the project page that
  // callback performs a router navigation, which reloads the doc and makes a
  // TOC jump feel like a hard refresh. A same-document hash update is enough.
}

function focusNode(id: string, updateHash = false): void {
  const ok = scrollToNode(id)
  if (!ok) return
  hashApplied = true
  if (updateHash) writeHash(id)
}

function onTocClick(id: string): void {
  focusNode(id, true)
}

function onWindowHashChange(): void {
  hashApplied = false
  applyHash(window.location.hash)
}

function onHighlight(ids: string[] | undefined): void {
  const next = new Set((ids ?? []).map((id) => String(id)).filter(Boolean))
  if (!next.size) return
  highlightSet.value = next
  if (highlightTimer) clearTimeout(highlightTimer)
  highlightTimer = setTimeout(() => {
    highlightSet.value = new Set()
    highlightTimer = null
  }, 2000)
}

watch(
  () => props.highlightIds,
  (ids) => onHighlight(ids),
  { deep: true },
)

watch(
  () => props.hash,
  (hash) => {
    hashApplied = false
    void nextTick(() =>
      applyHash(hash || (typeof window !== 'undefined' ? window.location.hash : '')),
    )
  },
)

watch(
  () => [nodeIdsKey.value, props.loading] as const,
  () => {
    if (!hashApplied && entries.value.length > 0) {
      void nextTick(() =>
        applyHash(props.hash || (typeof window !== 'undefined' ? window.location.hash : '')),
      )
    }
  },
)

watch(
  () => nodeIdsKey.value,
  () => {
    if (selectedQuote.value && !hasNode(selectedQuote.value.nodeId)) {
      selectedQuote.value = null
    }
  },
)

// Editing draft safety: incoming board updates (CoS SSE or own save) never
// clear the draft; a change to the edited node surfaces a remote hint while
// keeping the original rev for saving so the server can detect the conflict.
watch(
  () => props.board,
  () => {
    if (!editingId.value) return
    if (submitting.value) return
    const current = nodeById(editingId.value)
    if (!current) {
      if (
        !remoteUpdate.value ||
        remoteUpdate.value.id !== editingId.value ||
        !remoteUpdate.value.deleted
      ) {
        remoteUpdate.value = {
          id: editingId.value,
          rev: 0,
          content: '',
          type: editType.value,
          deleted: true,
        }
      }
      return
    }
    const content = nodeContent(current)
    if (current.rev !== editRev.value || content !== editOriginalContent.value) {
      if (
        remoteUpdate.value &&
        remoteUpdate.value.id === current.id &&
        !remoteUpdate.value.deleted &&
        remoteUpdate.value.rev === current.rev &&
        remoteUpdate.value.content === content &&
        remoteUpdate.value.type === current.type
      ) {
        return
      }
      remoteUpdate.value = {
        id: current.id,
        rev: current.rev,
        content,
        type: current.type,
      }
    } else if (remoteUpdate.value?.id === current.id) {
      remoteUpdate.value = null
    }
  },
  { flush: 'pre' },
)

/** Preserve page/container scroll position across SSE board reloads. */
function scrollParent(): HTMLElement | null {
  let element = rootRef.value?.parentElement ?? null
  while (element && element !== document.body && element !== document.documentElement) {
    const overflow = window.getComputedStyle(element).overflowY
    if (/(auto|scroll|overlay)/.test(overflow)) return element
    element = element.parentElement
  }
  return null
}

watch(
  () => props.board,
  () => {
    if (typeof window === 'undefined') return
    const scrollY = window.scrollY ?? document.documentElement.scrollTop ?? 0
    const scrollX = window.scrollX ?? 0
    const container = scrollParent()
    const containerTop = container?.scrollTop ?? 0
    const containerLeft = container?.scrollLeft ?? 0
    void nextTick(() => {
      if (container) {
        container.scrollTop = containerTop
        container.scrollLeft = containerLeft
      }
      const currentY = window.scrollY ?? document.documentElement.scrollTop ?? 0
      if (Math.abs(currentY - scrollY) > 0.5 || Math.abs(scrollX - (window.scrollX ?? 0)) > 0.5) {
        try {
          window.scrollTo(scrollX, scrollY)
        } catch {
          // jsdom / sandbox scrollTo may be unavailable.
        }
        document.documentElement.scrollTop = scrollY
        document.body.scrollTop = scrollY
      }
      if (props.highlightIds?.length) onHighlight(props.highlightIds)
    })
  },
)

onMounted(() => {
  window.addEventListener('hashchange', onWindowHashChange)
  window.addEventListener('resize', updateToolsPosition)
  document.addEventListener('selectionchange', syncSelectionQuote)
  void nextTick(() => {
    if (!hashApplied) {
      applyHash(props.hash || window.location.hash)
    }
  })
})

onBeforeUnmount(() => {
  window.removeEventListener('hashchange', onWindowHashChange)
  window.removeEventListener('resize', updateToolsPosition)
  document.removeEventListener('selectionchange', syncSelectionQuote)
  selectedQuote.value = null
  activeToolId.value = ''
  if (highlightTimer) clearTimeout(highlightTimer)
  if (flashTimer) clearTimeout(flashTimer)
})
</script>

<template>
  <div
    ref="rootRef"
    class="board-view"
    data-testid="board-view"
    @mouseup="syncSelectionQuote"
    @keyup="syncSelectionQuote"
  >
    <div v-if="props.loading && !props.board" class="board-skeleton" aria-hidden="true" data-testid="board-loading">
      <div class="board-skeleton-line short"></div>
      <div class="board-skeleton-line"></div>
      <div class="board-skeleton-line"></div>
      <div class="board-skeleton-line medium"></div>
    </div>

    <ErrorBanner
      v-else-if="props.error"
      class="board-error"
      message="白板加载失败，请重试。"
      :hint="props.error"
      :retrying="props.loading"
      :on-retry="props.onRetry"
      test-id="board-error"
    />

    <div
      v-else-if="isEmpty"
      class="docs-board-empty"
      data-testid="board-empty"
    >
      <b>还没有内容</b>
      <p>CoS 可以用 board_edit 写入节点，或新建白板。</p>
      <div v-if="editable" class="docs-board-empty-action">
        <BoardInsertForm
          v-if="isInsertingAt()"
          :on-cancel="cancelInsert"
          :on-submit="submitInsert"
        />
        <button
          v-else
          type="button"
          class="docs-board-btn docs-board-btn--primary"
          data-testid="board-insert-empty"
          :disabled="submitting"
          @click="openInsert()"
        >新建节点</button>
      </div>
    </div>

    <div
      v-else
      ref="layoutRef"
      class="docs-board-layout"
      :class="{ 'docs-board-layout--editable': editable }"
    >
      <div v-if="toc.length" class="board-toc-dock">
        <aside
          class="board-toc"
          :class="{ 'is-collapsed': !tocOpen }"
          data-testid="board-toc"
          aria-label="白板目录"
        >
          <button
            type="button"
            class="board-toc-toggle"
            data-testid="board-toc-toggle"
            :aria-expanded="tocOpen"
            aria-controls="board-toc-nav"
            :title="tocOpen ? '收起目录' : '展开目录'"
            @click="tocOpen = !tocOpen"
          >
            <span class="board-toc-toggle-label">目录</span>
            <span class="board-toc-toggle-icon" aria-hidden="true">{{ tocOpen ? '›' : '‹' }}</span>
          </button>
          <nav v-show="tocOpen" id="board-toc-nav" class="board-toc-nav">
            <button
              v-for="item in toc"
              :key="item.key"
              type="button"
              class="board-toc-item"
              :class="{ 'is-current': flashNodeId === item.nodeId }"
              :style="{ paddingLeft: `calc(var(--space-1) + ${(item.level - 1) * 10}px)` }"
              data-testid="board-toc-item"
              :data-node-id="item.nodeId"
              :data-toc-level="item.level"
              :title="item.label"
              @click="onTocClick(item.nodeId)"
            >
              {{ item.label }}
            </button>
          </nav>
        </aside>
      </div>

      <div
        v-if="editable && toolNode"
        ref="toolsRef"
        class="docs-board-node-tools"
        :style="toolsStyle"
        :data-node-id="toolNode.id"
        data-testid="board-node-tools"
        role="toolbar"
        :aria-label="`节点 ${toolNode.id} 工具条`"
        @mouseleave="onToolsLeave"
        @focusout="onToolsLeave"
      >
        <div class="docs-board-tool-group docs-board-tool-group--left" data-testid="board-node-handlers">
          <button
            v-for="handler in [
              { where: 'up', testid: 'board-node-move-up', label: '上移', icon: 'arrow-up', flip: false, turn: '' },
              { where: 'down', testid: 'board-node-move-down', label: '下移', icon: 'arrow-up', flip: true, turn: '' },
              { where: 'top', testid: 'board-node-move-top', label: '移到最前', icon: 'chevron-right', flip: false, turn: 'docs-board-icon-turn-up' },
              { where: 'bottom', testid: 'board-node-move-bottom', label: '移到最后', icon: 'chevron-right', flip: false, turn: 'docs-board-icon-turn-down' },
            ] as const"
            :key="handler.testid"
            type="button"
            class="docs-board-tool-btn"
            :class="{ 'docs-board-icon-flip': handler.flip }"
            :data-testid="handler.testid"
            :aria-label="`${handler.label}节点 ${toolNode.id}`"
            :title="handler.label"
            :disabled="!canMove(toolNode, handler.where)"
            @mousedown.prevent
            @click.stop="moveNode(toolNode, handler.where)"
          >
            <Icon :name="handler.icon" :size="14" :class="handler.turn || undefined" />
          </button>
        </div>
        <div class="docs-board-tool-group docs-board-tool-group--right" data-testid="board-node-side-actions">
          <button
            type="button"
            class="docs-board-tool-btn"
            data-testid="board-insert-before"
            :data-before="toolNode.id"
            :aria-label="`在节点 ${toolNode.id} 之前插入`"
            title="向上插入"
            :disabled="submitting"
            @mousedown.prevent
            @click.stop="openInsert(undefined, toolNode.id)"
          >
            <Icon name="arrow-up" :size="14" />
          </button>
          <button
            type="button"
            class="docs-board-tool-btn"
            data-testid="board-node-quote"
            :aria-label="`引用节点 ${toolNode.id} 到聊天`"
            title="引用到聊天"
            @mousedown.prevent
            @click.stop="quoteNodeFromButton(toolNode)"
          >
            <Icon name="link" :size="14" />
          </button>
        </div>
      </div>

      <div class="docs-board-main" data-testid="board-nodes">
        <div v-if="actionError" class="docs-board-action-error" data-testid="board-action-error" role="alert">
          {{ actionError }}
        </div>

        <template v-for="entry in entries" :key="entry.kind === 'node' ? entry.node.id : entry.key">
          <template v-if="entry.kind === 'node'">
            <div
              v-if="editable && isInsertingAt(undefined, entry.node.id)"
              class="docs-board-insert-slot docs-board-insert-slot--before"
            >
              <BoardInsertForm
                :on-cancel="cancelInsert"
                :on-submit="submitInsert"
              />
            </div>
            <section
              :id="entry.node.id"
              class="docs-board-node"
              :class="[
                `docs-board-node--${entry.node.type}`,
                {
                  'is-board-highlight':
                    highlightSet.has(entry.node.id) || flashNodeId === entry.node.id,
                  'is-drop-before':
                    dropTarget?.id === entry.node.id && dropTarget.position === 'before',
                  'is-drop-after':
                    dropTarget?.id === entry.node.id && dropTarget.position === 'after',
                },
              ]"
              :data-testid="'board-node'"
              :data-node-id="entry.node.id"
              :data-node-type="entry.node.type"
              :data-drop-position="
                dropTarget?.id === entry.node.id ? dropTarget.position : undefined
              "
              :draggable="canDrag()"
              :tabindex="-1"
              :style="editable ? { minHeight: NODE_MIN_HEIGHT } : undefined"
              @mouseenter="showTools(entry.node.id)"
              @mouseleave="hideTools(entry.node.id, $event)"
              @focusin="showTools(entry.node.id)"
              @focusout="hideTools(entry.node.id, $event)"
              @click="onNodeClick($event, entry.node)"
              @dblclick="editable && startEdit(entry.node)"
              @dragstart="onDragStart($event, entry.node)"
              @dragover="onDragOver($event, entry.node)"
              @dragleave="onDragLeave($event, entry.node)"
              @drop="onDrop($event, entry.node)"
              @dragend="onDragEnd"
            >
              <div v-if="editingId === entry.node.id" class="docs-board-inline-edit">
                <textarea
                  v-if="!isUrlType(editType)"
                  v-model="draft"
                  class="docs-board-inline-editor"
                  :class="{ 'is-mono': editType === 'mermaid' }"
                  data-testid="board-node-editor"
                  :aria-label="`编辑节点 ${entry.node.id}`"
                  :disabled="submitting"
                  rows="1"
                  @input="autoGrow($event.target as HTMLTextAreaElement)"
                  @keydown="onNodeEditorKeydown"
                ></textarea>
                <input
                  v-else
                  v-model="draft"
                  type="text"
                  class="docs-board-inline-editor docs-board-inline-editor--url"
                  data-testid="board-node-editor"
                  :aria-label="`编辑节点 ${entry.node.id} URL`"
                  :disabled="submitting"
                  @keydown="onNodeEditorKeydown"
                />
                <p v-if="nodeError" class="docs-board-node-error" data-testid="board-node-error" role="alert">
                  {{ nodeError }}
                </p>
                <div class="docs-board-edit-actions">
                  <button
                    type="button"
                    class="docs-board-edit-icon-btn"
                    data-testid="board-node-save"
                    :aria-label="submitting ? '保存中…' : `保存节点 ${entry.node.id}`"
                    :title="submitting ? '保存中…' : '保存'"
                    :disabled="submitting"
                    @click.stop="saveEdit"
                  >
                    <Icon name="check" :size="14" />
                  </button>
                  <button
                    type="button"
                    class="docs-board-edit-icon-btn"
                    data-testid="board-node-cancel"
                    :aria-label="`取消编辑节点 ${entry.node.id}`"
                    title="取消"
                    :disabled="submitting"
                    @click.stop="cancelEdit"
                  >
                    <Icon name="close" :size="14" />
                  </button>
                  <span class="docs-board-edit-hint">⌘/Ctrl + Enter 保存 · Esc 取消</span>
                </div>
              </div>

              <template v-else>
                <template v-if="entry.node.type === 'markdown'">
                  <MarkdownView class="board-markdown" :source="entry.node.text ?? ''" />
                </template>

                <template v-else-if="entry.node.type === 'mermaid'">
                  <MarkdownView class="board-mermaid" :source="mermaidSource(entry.node.text ?? '')" />
                </template>

                <template v-else-if="entry.node.type === 'image'">
                  <template v-if="isSafeBoardImageUrl(entry.node.url ?? '')">
                    <div v-if="imageFailed(entry.node)" class="board-image-fallback" data-testid="board-image-fallback">
                      <b>图片加载失败</b>
                      <code>{{ entry.node.url }}</code>
                    </div>
                    <img
                      v-else
                      class="board-image"
                      data-testid="board-image"
                      :src="(entry.node.url ?? '').trim()"
                      :alt="imageAlt(entry.node)"
                      loading="lazy"
                      @error="onImageError(entry.node)"
                    />
                  </template>
                  <div v-else class="board-image-unsafe" data-testid="board-image-unsafe">
                    <b>不安全的图片地址，未加载</b>
                    <code>{{ entry.node.url ?? '' }}</code>
                  </div>
                </template>

                <template v-else-if="entry.node.type === 'link'">
                  <LinkCard v-if="(entry.node.url ?? '').trim()" :url="(entry.node.url ?? '').trim()" />
                  <div v-else class="board-unknown" data-testid="board-unknown-node">
                    链接节点缺少地址
                  </div>
                </template>

                <template v-else>
                  <div class="board-unknown" data-testid="board-unknown-node">
                    未知节点类型：{{ entry.node.type || 'unknown' }}
                    <code v-if="entry.node.text || entry.node.url">{{ entry.node.text || entry.node.url }}</code>
                  </div>
                </template>
              </template>

              <div
                v-if="
                  editingId === entry.node.id &&
                  remoteUpdate?.id === entry.node.id &&
                  conflict?.id !== entry.node.id
                "
                class="docs-board-remote-hint"
                data-testid="board-node-remote-hint"
                role="status"
              >
                <b>CoS 刚改过这里</b>
                <p v-if="remoteUpdate.deleted">远端节点已被删除；你的本地草稿仍保留在编辑框中。</p>
                <template v-else>
                  <p>远端已有新版本（rev {{ remoteUpdate.rev }}）：</p>
                  <pre data-testid="board-node-remote-actual">{{ remoteUpdate.content }}</pre>
                </template>
                <button
                  type="button"
                  class="docs-board-btn"
                  data-testid="board-node-adopt"
                  :disabled="submitting"
                  @click="adoptLatest"
                >采用最新内容</button>
              </div>

              <div
                v-if="conflict?.id === entry.node.id"
                class="docs-board-conflict"
                data-testid="board-conflict"
                role="alert"
              >
                <b>CoS 刚改过这里</b>
                <p>
                  最新版本（rev {{ conflict.actual.rev }} · {{ conflict.actual.type || '节点' }}）：
                </p>
                <pre data-testid="board-conflict-actual">{{ previewContent(conflict.actual) }}</pre>
                <div class="docs-board-edit-actions">
                  <button
                    type="button"
                    class="docs-board-btn docs-board-btn--primary"
                    data-testid="board-conflict-retry"
                    :disabled="submitting"
                    @click="retryUpdateConflict"
                  >用最新版本再保存</button>
                  <button
                    type="button"
                    class="docs-board-btn"
                    data-testid="board-conflict-cancel"
                    :disabled="submitting"
                    @click="adoptLatest"
                  >放弃草稿，采用最新内容</button>
                </div>
              </div>
            </section>

          </template>

          <div
            v-else
            class="board-bad-line"
            data-testid="board-bad-line"
            :data-line="entry.bad.line"
            :data-kind="entry.bad.kind || undefined"
          >
            <b class="board-bad-line-title">
              第 {{ entry.bad.line }} 行无法显示{{ entry.bad.error ? `：${entry.bad.error}` : '' }}
            </b>
            <details class="board-bad-line-details">
              <summary>原始内容</summary>
              <pre data-testid="board-bad-line-raw">{{ entry.bad.raw }}</pre>
            </details>
          </div>
        </template>

        <div v-if="editable" class="docs-board-append" data-testid="board-append">
          <textarea
            ref="appendInputRef"
            v-model="appendDraft"
            class="docs-board-append-input"
            data-testid="board-append-input"
            aria-label="在末尾添加节点"
            :placeholder="appendPlaceholder"
            :disabled="submitting || Boolean(editingId)"
            rows="1"
            @keydown="onAppendKeydown"
            @input="onAppendInput"
            @focus="appendFocused = true"
            @blur="appendFocused = false"
          ></textarea>
          <select
            v-if="appendFocused || appendDraft.trim()"
            v-model="appendType"
            class="select ui-control docs-board-append-type"
            data-testid="board-append-type"
            aria-label="新节点类型"
            :disabled="submitting"
          >
            <option value="markdown">Markdown</option>
            <option value="mermaid">Mermaid</option>
            <option value="link">链接</option>
            <option value="image">图片</option>
          </select>
          <p v-if="appendError" class="docs-board-node-error docs-board-append-error" data-testid="board-append-error" role="alert">
            {{ appendError }}
          </p>
        </div>
      </div>
    </div>

    <button
      v-if="selectedQuote"
      type="button"
      class="docs-board-selection-quote"
      data-testid="board-selection-quote"
      :style="selectionQuoteStyle"
      :aria-label="`引用选中文字到聊天：${selectedQuote.text}`"
      @mousedown.prevent
      @click.stop="quoteSelectedText"
    >引用到聊天</button>
  </div>
</template>

<style scoped>
.board-view {
  min-width: 0;
}
.docs-board-layout {
  position: relative;
  display: block;
  min-width: 0;
  --board-tools-size: 56px;
  --board-tools-gutter: 72px;
}
.docs-board-main {
  display: grid;
  gap: var(--space-2);
  min-width: 0;
}
/* Blocks sit flush with the page margins (feedback 126); the hover
   handlers float in the gutters instead of pushing content right. */
.docs-board-node {
  position: relative;
  min-width: 0;
  min-height: var(--board-tools-size);
  user-select: text;
  scroll-margin-top: 84px;
  padding: 0;
  margin: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  transition: background 0.2s ease, box-shadow 0.2s ease;
  overflow-wrap: anywhere;
  cursor: text;
}
.docs-board-node:hover {
  background: color-mix(in srgb, var(--ink) 2.5%, transparent);
}
.docs-board-node.is-board-highlight {
  background: color-mix(in srgb, var(--copper) 12%, transparent);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--copper) 45%, transparent);
}
.docs-board-node.is-drop-before {
  box-shadow: 0 -2px 0 0 var(--copper);
}
.docs-board-node.is-drop-after {
  box-shadow: 0 2px 0 0 var(--copper);
}
.docs-board-node:focus {
  outline: none;
}
/* One shared toolbar, split into a 4-button handler grid on the left and a
   vertical 2-button column on the right; no background chrome (feedback 122). */
.docs-board-node-tools {
  position: absolute;
  z-index: 8;
  height: 0;
  user-select: none;
  pointer-events: none;
}
.docs-board-tool-group {
  position: absolute;
  top: 0;
  display: grid;
  gap: 1px;
  pointer-events: auto;
}
.docs-board-tool-group--left {
  right: 100%;
  padding-right: 4px;
  grid-template-columns: repeat(2, 24px);
  grid-auto-rows: 24px;
  justify-content: end;
}
.docs-board-tool-group--right {
  left: 100%;
  padding-left: 4px;
  grid-template-columns: 24px;
  grid-auto-rows: 24px;
}
.docs-board-tool-btn {
  appearance: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--muted);
  cursor: pointer;
  transition: background 0.12s ease, color 0.12s ease;
}
.docs-board-tool-btn:hover:not(:disabled) {
  background: color-mix(in srgb, var(--ink) 10%, transparent);
  color: var(--ink);
}
.docs-board-tool-btn:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -2px;
}
.docs-board-tool-btn:disabled {
  opacity: 0.3;
  cursor: not-allowed;
}
.docs-board-icon-flip {
  transform: rotate(180deg);
}
.docs-board-icon-turn-up {
  transform: rotate(-90deg);
}
.docs-board-icon-turn-down {
  transform: rotate(90deg);
}
.docs-board-selection-quote {
  position: fixed;
  z-index: 45;
  padding: 4px 10px;
  border: 1px solid var(--copper);
  border-radius: 999px;
  background: var(--sheet);
  color: var(--copper-ink);
  font-family: var(--sans);
  font-size: 11px;
  line-height: 1.35;
  box-shadow: 0 4px 14px rgba(20, 18, 14, 0.14);
  cursor: pointer;
  user-select: none;
}
.docs-board-selection-quote:hover {
  background: var(--copper-soft);
}
.docs-board-selection-quote:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.docs-board-btn {
  appearance: none;
  border: 1px solid var(--hair);
  border-radius: 5px;
  background: var(--sheet);
  color: var(--ink-2);
  font-family: var(--sans);
  font-size: 11px;
  line-height: 1.35;
  padding: 2px 7px;
  cursor: pointer;
  white-space: nowrap;
}
.docs-board-btn:hover:not(:disabled) {
  background: var(--sheet-2);
  color: var(--ink);
  border-color: var(--hair-strong);
}
.docs-board-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.docs-board-btn--danger {
  color: var(--red);
  border-color: color-mix(in srgb, var(--red) 40%, var(--hair));
}
.docs-board-btn--primary {
  background: var(--copper);
  border-color: var(--copper);
  color: #fff;
}
.docs-board-btn--primary:hover:not(:disabled) {
  background: var(--copper-ink);
  border-color: var(--copper-ink);
  color: #fff;
}
.docs-board-insert-slot {
  padding: 1px 0;
}
.docs-board-append {
  display: flex;
  align-items: flex-start;
  flex-wrap: wrap;
  gap: var(--space-1);
  margin-top: var(--space-1);
}
.docs-board-append-input {
  flex: 1 1 240px;
  min-width: 0;
  min-height: 24px;
  margin: 0;
  padding: 4px 0;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--ink);
  font-family: var(--sans);
  font-size: 13px;
  line-height: 1.65;
  resize: none;
  overflow: hidden;
}
.docs-board-append-input::placeholder {
  color: var(--muted);
  opacity: 0.7;
}
.docs-board-append-input:disabled {
  opacity: 0.6;
}
.docs-board-append-type {
  flex: 0 0 auto;
  width: auto;
  font-size: 11px;
}
.docs-board-append-error {
  flex: 1 1 100%;
}
.docs-board-inline-edit {
  display: grid;
  gap: var(--space-1);
}
.docs-board-inline-editor {
  display: block;
  width: 100%;
  min-height: 56px;
  margin: 0;
  padding: 0;
  border: 0;
  outline: none;
  background: transparent;
  color: inherit;
  font-family: var(--sans);
  font-size: 13px;
  line-height: 1.65;
  resize: none;
  overflow: hidden;
}
.docs-board-inline-editor:focus {
  outline: none;
}
.docs-board-inline-editor.is-mono {
  font-family: var(--mono);
  font-size: 12px;
  line-height: 1.6;
}
.docs-board-inline-editor--url {
  min-height: 24px;
  overflow: visible;
}
.docs-board-edit-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-1);
  flex-wrap: wrap;
}
.docs-board-edit-icon-btn {
  appearance: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--muted);
  cursor: pointer;
}
.docs-board-edit-icon-btn:hover:not(:disabled) {
  background: color-mix(in srgb, var(--ink) 10%, transparent);
  color: var(--ink);
}
.docs-board-edit-icon-btn:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -2px;
}
.docs-board-edit-icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}
.docs-board-edit-hint {
  font-size: 11px;
  color: var(--muted);
}
.docs-board-node-error,
.docs-board-action-error,
.docs-board-remote-hint,
.docs-board-conflict {
  font-size: 12px;
  line-height: 1.55;
  border-radius: 6px;
  padding: var(--space-2) var(--space-2-5);
  overflow-wrap: anywhere;
}
.docs-board-node-error,
.docs-board-action-error {
  color: var(--red);
  background: color-mix(in srgb, var(--red) 8%, transparent);
  border: 1px solid color-mix(in srgb, var(--red) 35%, var(--hair));
}
.docs-board-node-error {
  margin: 0;
}
.docs-board-remote-hint,
.docs-board-conflict {
  color: var(--ink);
  background: color-mix(in srgb, var(--copper) 9%, var(--sheet));
  border: 1px solid color-mix(in srgb, var(--copper) 45%, var(--hair));
  display: grid;
  gap: var(--space-1-5);
}
.docs-board-remote-hint p,
.docs-board-conflict p {
  margin: 0;
  color: var(--muted);
}
.docs-board-remote-hint pre,
.docs-board-conflict pre {
  margin: 0;
  padding: var(--space-2);
  border-radius: 5px;
  background: var(--sheet);
  border: 1px solid var(--hair);
  font-family: var(--mono);
  font-size: 11px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 160px;
  overflow: auto;
}
.docs-board-empty-action {
  margin-top: var(--space-3);
  display: grid;
  gap: var(--space-2);
  max-width: 520px;
  margin-left: auto;
  margin-right: auto;
  text-align: left;
}
.board-toc-dock {
  position: sticky;
  top: var(--space-5);
  z-index: 30;
  height: 0;
  display: flex;
  align-items: flex-start;
  justify-content: flex-end;
  pointer-events: none;
}
.board-toc {
  pointer-events: auto;
  flex: 0 0 auto;
  width: 232px;
  max-height: calc(100vh - 140px);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-2);
  border: 1px solid var(--hair);
  border-radius: 10px;
  background: color-mix(in srgb, var(--sheet) 96%, transparent);
  box-shadow: 0 8px 24px rgba(20, 18, 14, 0.12);
  overflow: hidden;
}
.board-toc.is-collapsed {
  width: auto;
  padding: 0;
  border-color: transparent;
  background: transparent;
  box-shadow: none;
  overflow: visible;
}
.board-toc-toggle {
  appearance: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  width: 100%;
  padding: 2px 4px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--muted);
  font-family: var(--sans);
  font-size: 10px;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  cursor: pointer;
}
.board-toc-toggle:hover {
  color: var(--ink);
}
.board-toc-toggle-icon {
  font-size: 13px;
  line-height: 1;
  letter-spacing: 0;
}
.board-toc.is-collapsed .board-toc-toggle {
  width: auto;
  padding: 5px 10px;
  border: 1px solid var(--hair);
  border-radius: 999px;
  background: var(--sheet);
  box-shadow: 0 2px 10px rgba(20, 18, 14, 0.12);
  color: var(--ink-2);
  font-size: 12px;
  letter-spacing: 0;
  text-transform: none;
}
.board-toc-nav {
  display: grid;
  gap: 2px;
  min-height: 0;
  overflow-y: auto;
}
.board-toc-item {
  appearance: none;
  border: 0;
  background: transparent;
  color: var(--ink-2);
  font-family: var(--sans);
  font-size: 12px;
  line-height: 1.45;
  text-align: left;
  padding: 3px var(--space-2) 3px var(--space-1);
  border-radius: 5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
}
.board-toc-item:hover {
  background: var(--sheet-2);
  color: var(--ink);
}
.board-toc-item.is-current {
  background: var(--sheet-2);
  color: var(--copper-ink);
}
.board-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.board-skeleton-line {
  height: 13px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: board-pulse 1.3s ease-in-out infinite;
}
.board-skeleton-line.short {
  width: 34%;
  height: 20px;
}
.board-skeleton-line.medium {
  width: 66%;
}
@keyframes board-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .board-skeleton-line {
    animation: none;
  }
}
.docs-board-empty {
  padding: var(--space-6) var(--space-4);
  border: 1px dashed var(--hair-strong);
  border-radius: 8px;
  text-align: center;
  color: var(--muted);
}
.docs-board-empty b {
  display: block;
  font-family: var(--serif);
  font-size: 15px;
  font-weight: 500;
  color: var(--ink);
  margin-bottom: var(--space-1);
}
.docs-board-empty p {
  margin: 0;
  font-size: 12.5px;
}
.board-bad-line {
  padding: var(--space-3);
  border: 1px solid color-mix(in srgb, var(--red) 40%, var(--hair));
  border-radius: 8px;
  background: color-mix(in srgb, var(--red) 6%, var(--sheet));
  font-size: 12.5px;
}
.board-bad-line-title {
  display: block;
  color: var(--red);
  overflow-wrap: anywhere;
}
.board-bad-line-details {
  margin-top: var(--space-1-5);
  color: var(--muted);
}
.board-bad-line-details summary {
  cursor: pointer;
  font-size: 11px;
}
.board-bad-line-details pre {
  margin: var(--space-1-5) 0 0;
  padding: var(--space-2);
  border-radius: 6px;
  background: var(--sheet-2);
  font-family: var(--mono);
  font-size: 11px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.board-image {
  display: block;
  max-width: 100%;
  height: auto;
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet);
}
.board-image-fallback,
.board-image-unsafe,
.board-unknown {
  padding: var(--space-3);
  border: 1px solid var(--hair-strong);
  border-radius: 8px;
  background: var(--sheet);
  font-size: 12px;
  color: var(--muted);
  display: grid;
  gap: var(--space-1);
}
.board-image-fallback b,
.board-image-unsafe b {
  color: var(--red);
}
.board-image-fallback code,
.board-image-unsafe code,
.board-unknown code {
  font-family: var(--mono);
  font-size: 11px;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
:global(.md-mermaid-error) {
  display: block;
  margin-top: var(--space-1-5);
  font-family: var(--sans);
  font-size: 11.5px;
  color: var(--red);
  white-space: normal;
}
@media (max-width: 1100px) {
  .board-toc {
    width: 204px;
  }
}
@media (max-width: 900px) {
  .board-toc-dock {
    top: var(--space-3);
  }
  .board-toc {
    max-height: calc(100vh - 120px);
  }
}
</style>
