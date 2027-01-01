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
  type BoardEntry,
} from '../../lib/projectDocs'
import { useChatQuoteStore } from '../../stores/chatQuotes'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { scrollElementIntoView } from '../../lib/hashScroll'
import { useUiStore } from '../../stores/ui'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import LinkCard from '../ui/LinkCard.vue'
import MarkdownView from '../ui/MarkdownView.vue'
import BoardBlockEditor from './BoardBlockEditor.vue'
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

type DisplayEntry = BoardEntry | { kind: 'pending'; key: string; anchorId: string }
/** Board entries with the local pending block placed right after its anchor;
    once inserted on the server the pending block stands in for that node. */
const displayEntries = computed<DisplayEntry[]>(() => {
  const list = entries.value
  if (!pendingAfterId.value) return list
  const out: DisplayEntry[] = []
  let placed = false
  for (const entry of list) {
    if (entry.kind === 'node' && pendingNodeId.value && entry.node.id === pendingNodeId.value) continue
    out.push(entry)
    if (!placed && entry.kind === 'node' && entry.node.id === pendingAfterId.value) {
      out.push({ kind: 'pending', key: 'pending', anchorId: pendingAfterId.value })
      placed = true
    }
  }
  if (!placed) out.push({ kind: 'pending', key: 'pending', anchorId: pendingAfterId.value })
  return out
})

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
const editFocus = ref<boolean | 'start' | 'end'>('end')
const editRev = ref(0)
const editOriginalContent = ref('')
const draft = ref('')
const editorFocusedId = ref('')
const nodeError = ref('')
const conflict = ref<ConflictState | null>(null)
const remoteUpdate = ref<RemoteUpdateState | null>(null)
const insertTarget = ref<{ after?: string; before?: string } | null>(null)
const draggingId = ref('')
const dropTarget = ref<{ id: string; position: 'before' | 'after' } | null>(null)
const dragGhostRef = ref<HTMLElement | null>(null)
const dragGhostText = ref('')

/* Notion-style new block opened by Enter at the end of a node (feedback 179/182):
   empty nodes are invalid on the server, so the fresh line lives locally
   until it has text; then it is inserted after `pendingAfterId` and later
   updates target `pendingNodeId`. */
type EnterKind = 'paragraph' | 'bullet' | 'ordered'
const PENDING_NODE_ID = 'pending-block'
const pendingAfterId = ref('')
const pendingKind = ref<EnterKind>('paragraph')
const pendingSeed = ref('')
const pendingDraft = ref('')
const pendingSavedText = ref('')
const pendingNodeId = ref('')
const pendingRev = ref(0)
const pendingKey = ref(0)
const pendingError = ref('')
let pendingTimer: ReturnType<typeof setTimeout> | null = null
let pendingSaving: Promise<boolean> | null = null

/* Notion-style auto-save (feedback 168/170): edits commit after a short idle
   delay or on blur/leave; there are no save/cancel buttons or hints. */
const AUTOSAVE_DELAY = 450
let autoSaveTimer: ReturnType<typeof setTimeout> | null = null
let closeRequested = false
let saveDone: Promise<void> | null = null
let resolveSaveDone: (() => void) | null = null

interface ContextMenuState {
  nodeId: string
  x: number
  y: number
}

const BOARD_TYPE_OPTIONS = [
  { type: 'markdown', label: '文本 · Markdown' },
  { type: 'mermaid', label: 'Mermaid 流程图' },
  { type: 'link', label: '链接' },
  { type: 'image', label: '图片' },
] as const

const contextMenu = ref<ContextMenuState | null>(null)
const contextMenuRef = ref<HTMLElement | null>(null)
const contextMenuStyle = ref<Record<string, string>>({})
const contextNode = computed(() =>
  contextMenu.value ? (nodeById(contextMenu.value.nodeId) ?? null) : null,
)

/* ------------------------- shared node tool group ----------------------- */

const layoutRef = ref<HTMLElement | null>(null)
const toolsRef = ref<HTMLElement | null>(null)
const activeToolId = ref('')
const toolsStyle = ref<Record<string, string>>({})
const TOOL_GUTTER = 60
/* The pointer briefly leaves the block while crossing the gutter gap towards
   the toolbar (feedback 206); delay the hide so entering the toolbar cancels it. */
const TOOLS_HIDE_DELAY = 160
let toolsHideTimer: ReturnType<typeof setTimeout> | null = null

function cancelToolsHide(): void {
  if (toolsHideTimer) {
    clearTimeout(toolsHideTimer)
    toolsHideTimer = null
  }
}

function scheduleToolsHide(id: string): void {
  cancelToolsHide()
  toolsHideTimer = setTimeout(() => {
    toolsHideTimer = null
    if (activeToolId.value === id && !draggingId.value) activeToolId.value = ''
  }, TOOLS_HIDE_DELAY)
}

const toolNode = computed(() => {
  if (!editable.value) return null
  const id = activeToolId.value
  if (!id || editingId.value === id || id === PENDING_NODE_ID) return null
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
  const width = element.offsetWidth || toolsRef.value?.offsetWidth || 0
  const height = element.offsetHeight
  const top = Math.max(0, element.offsetTop)
  // Sit in the left gutter: the row starts after `TOOL_GUTTER`, so the three
  // buttons stay inside the board container instead of overflowing left.
  const nodeLeft = element.offsetLeft
  const left = Math.max(0, nodeLeft - TOOL_GUTTER)
  toolsStyle.value = {
    top: `${top}px`,
    left: `${left}px`,
    width: `${Math.max(0, width + (nodeLeft - left))}px`,
    height: `${height}px`,
  }
}

function showTools(id: string): void {
  if (!editable.value) return
  // Keep the toolbar pinned to the block being dragged while pointer-move
  // crosses other rows (feedback 217).
  if (draggingId.value) return
  cancelToolsHide()
  if (editingId.value === id || editingId.value || pendingAfterId.value) {
    activeToolId.value = ''
    return
  }
  activeToolId.value = id
  void nextTick(updateToolsPosition)
}

function hideTools(id: string, event?: MouseEvent | FocusEvent): void {
  if (activeToolId.value !== id || draggingId.value) return
  const related = (event?.relatedTarget as Node | null) ?? null
  // Moving into the toolbar (or its gutter bridge) keeps the toolbar open.
  if (related && toolsRef.value?.contains(related)) return
  // Pointer movement may cross the gap between the block and the toolbar:
  // give it a moment to reach the toolbar before hiding (feedback 206).
  if (event instanceof MouseEvent && related) {
    scheduleToolsHide(id)
    return
  }
  cancelToolsHide()
  activeToolId.value = ''
}

function onToolsEnter(): void {
  cancelToolsHide()
  if (activeToolId.value) return
  const id = toolsRef.value?.dataset.nodeId ?? ''
  if (id) showTools(id)
}

function onToolsLeave(event: MouseEvent | FocusEvent): void {
  if (draggingId.value) return
  const id = activeToolId.value
  if (!id) return
  const related = (event.relatedTarget as Node | null) ?? null
  if (related && toolsRef.value?.contains(related)) return
  if (related && nodeElement(id)?.contains(related)) return
  if (event instanceof MouseEvent && related) {
    scheduleToolsHide(id)
    return
  }
  cancelToolsHide()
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

function clearAutoSave(): void {
  if (autoSaveTimer) {
    clearTimeout(autoSaveTimer)
    autoSaveTimer = null
  }
}

function editorIsActive(id: string): boolean {
  if (editorFocusedId.value === id) return true
  if (typeof document === 'undefined') return false
  const active = document.activeElement as HTMLElement | null
  if (!active || active === document.body) return false
  if (active.closest('[data-testid="board-context-menu"]')) return false
  if (active.closest('[data-testid="board-node-editor"]')) return true
  const section = nodeElement(id)
  return Boolean(section && section.contains(active))
}

function validateDraft(type: string, value: string): string {
  if (!isKnownType(type)) return '暂不支持编辑这种节点类型。'
  if (isUrlType(type)) {
    if (!value.trim()) return '请填写 URL'
  } else if (!value.trim()) {
    return '请填写节点内容'
  }
  return ''
}

function scheduleAutoSave(): void {
  clearAutoSave()
  if (!editingId.value || conflict.value?.id === editingId.value) return
  if (!draftDirty.value) return
  autoSaveTimer = setTimeout(() => {
    autoSaveTimer = null
    void flushEdit(false)
  }, AUTOSAVE_DELAY)
}

/** Clicking a block's content enters in-place editing (Notion-style). */
function onNodeClick(event: MouseEvent, node: BoardNode): void {
  if (!editable.value || submitting.value || editingId.value === node.id) return
  if (!isKnownType(node.type)) return
  const target = event.target as HTMLElement | null
  if (target?.closest('button, a, input, textarea, select, [data-testid="board-node-editor"], [contenteditable="true"]')) return
  const selection = typeof window === 'undefined' ? null : window.getSelection()
  if (selection && !selection.isCollapsed && selection.toString().trim()) return
  void startEdit(node)
}

function resetEditState(): void {
  clearAutoSave()
  closeRequested = false
  editingId.value = ''
  editorFocusedId.value = ''
  editType.value = ''
  editFocus.value = 'end'
  editRev.value = 0
  editOriginalContent.value = ''
  draft.value = ''
  nodeError.value = ''
  conflict.value = null
  remoteUpdate.value = null
}

function closeEditing(id: string): void {
  if (editingId.value !== id) return
  resetEditState()
  void nextTick(() => {
    void nextTick(() => {
      if (hasNode(id)) scrollToNode(id)
    })
  })
}

function beginEdit(
  node: BoardNode,
  typeOverride?: string,
  initialContent?: string,
  focus: 'start' | 'end' = 'end',
): void {
  clearAutoSave()
  editFocus.value = focus
  cancelToolsHide()
  activeToolId.value = ''
  closeContextMenu()
  actionError.value = ''
  nodeError.value = ''
  conflict.value = null
  remoteUpdate.value = null
  closeRequested = false
  const type = typeOverride ?? node.type
  const original = initialContent ?? nodeContent({ ...node, type })
  editingId.value = node.id
  editType.value = type
  editRev.value = node.rev
  editOriginalContent.value = original
  draft.value = original
}

async function startEdit(node: BoardNode): Promise<void> {
  if (!editable.value || submitting.value || !isKnownType(node.type)) return
  if (editingId.value === node.id) return
  if (pendingAfterId.value) {
    const okPending = await flushPending(true)
    if (!okPending || pendingAfterId.value) {
      actionError.value = '当前节点还有未保存的修改，请先重试再切换。'
      return
    }
  }
  if (editingId.value) {
    const ok = await flushEdit(true)
    if (!ok || editingId.value) {
      actionError.value = conflict.value
        ? '请先处理当前节点的冲突，再切换。'
        : '当前节点还有未保存的修改，请先重试再切换。'
      return
    }
  }
  beginEdit(node)
}

function cancelEdit(): void {
  if (submitting.value) return
  actionError.value = ''
  resetEditState()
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
    void flushEdit(true)
    return
  }
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    event.preventDefault()
    void flushEdit(true)
  }
}

function onEditorChange(markdown: string): void {
  draft.value = markdown
  scheduleAutoSave()
}

function onEditorFocus(): void {
  if (editingId.value) editorFocusedId.value = editingId.value
}

function onFieldInput(): void {
  scheduleAutoSave()
}

/* ------------------- block-level Enter / Backspace / paste ----------------- */

function insertLinesOps(anchorId: string, lines: string[]): BoardOp[] {
  if (!lines.length) return []
  const ids = nodes.value.map((node) => node.id)
  const index = ids.indexOf(anchorId)
  const nextId = index >= 0 ? ids[index + 1] : undefined
  // `insert before next` preserves order when several ops run in one batch;
  // at the end of the board `insert after anchor` lands right after it, so
  // send those in reverse order.
  if (nextId) {
    return lines.map((text) => ({ op: 'insert', before: nextId, type: 'markdown', text }))
  }
  return [...lines].reverse().map((text) => ({ op: 'insert', after: anchorId, type: 'markdown', text }))
}

/** Enter at the end of a real block: save it, then open a fresh local block. */
async function onEditorEnterEnd(payload: { kind: EnterKind }): Promise<void> {
  if (!editingId.value || submitting.value) return
  const id = editingId.value
  const ok = await flushEdit(true)
  if (!ok || editingId.value) return
  openPending(id, payload.kind)
}

/** Enter in the middle of a real block: save the first half, insert the rest. */
async function onEditorSplitBlock(payload: { before: string; after: string; kind: EnterKind }): Promise<void> {
  if (!editingId.value || submitting.value) return
  const id = editingId.value
  const before = payload.before.trimEnd()
  const after = payload.after.trim()
  if (!before || !after) {
    await onEditorEnterEnd({ kind: payload.kind })
    return
  }
  clearAutoSave()
  const ops: BoardOp[] = [
    { op: 'update', id, rev: editRev.value, type: 'markdown', text: before },
    { op: 'insert', after: id, type: 'markdown', text: after },
  ]
  submitting.value = true
  nodeError.value = ''
  actionError.value = ''
  try {
    const result = await props.onOps?.(ops)
    const inserted = result?.changed?.find((node) => node.id !== id)
    resetEditState()
    await nextTick()
    await nextTick()
    const nextNode = inserted ? nodeById(inserted.id) : undefined
    if (nextNode && nextNode.type === 'markdown') {
      beginEdit(nextNode, undefined, undefined, 'start')
    } else if (hasNode(id)) {
      scrollToNode(id)
    }
  } catch (cause) {
    const actual = boardConflictActual(cause)
    if (actual) {
      conflict.value = { id, actual }
      draft.value = before
      nodeError.value = ''
    } else {
      nodeError.value = errorMessage(cause)
    }
  } finally {
    submitting.value = false
  }
}

/** Backspace at the start of a real paragraph: merge it into the previous block. */
async function onEditorBackspaceStart(payload: { markdown: string; empty: boolean }): Promise<void> {
  if (!editingId.value || submitting.value) return
  const id = editingId.value
  const list = nodes.value
  const index = list.findIndex((node) => node.id === id)
  if (index <= 0) return
  const current = list[index]!
  const prev = list[index - 1]!
  if (prev.type !== 'markdown') return
  const prevText = prev.text ?? ''
  const merged = payload.empty ? prevText : `${prevText}${payload.markdown}`
  const ops: BoardOp[] = [
    { op: 'update', id: prev.id, rev: prev.rev, type: 'markdown', text: merged },
    { op: 'delete', id: current.id, rev: current.rev },
  ]
  clearAutoSave()
  submitting.value = true
  nodeError.value = ''
  actionError.value = ''
  try {
    await props.onOps?.(ops)
    resetEditState()
    await nextTick()
    if (hasNode(prev.id)) scrollToNode(prev.id)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    actionError.value = actual
      ? 'CoS 刚改过这里：白板已变化，请重试。'
      : errorMessage(cause)
    void props.onReloadBoard?.()
  } finally {
    submitting.value = false
  }
}

/** Multi-line paste: first line replaces the block, the rest become new blocks. */
async function onEditorPasteLines(payload: { lines: string[] }): Promise<void> {
  if (!editingId.value || submitting.value || !payload.lines.length) return
  const id = editingId.value
  const [first, ...rest] = payload.lines
  const ops: BoardOp[] = [
    { op: 'update', id, rev: editRev.value, type: 'markdown', text: first! },
    ...insertLinesOps(id, rest),
  ]
  clearAutoSave()
  submitting.value = true
  nodeError.value = ''
  actionError.value = ''
  try {
    await props.onOps?.(ops)
    resetEditState()
    await nextTick()
    if (hasNode(id)) scrollToNode(id)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    if (actual) {
      conflict.value = { id, actual }
      nodeError.value = ''
    } else {
      nodeError.value = errorMessage(cause)
    }
  } finally {
    submitting.value = false
  }
}

/* ----------------------------- pending block ----------------------------- */

function pendingMeaningful(text: string): boolean {
  const trimmed = (text ?? '').trim()
  if (!trimmed) return false
  return !/^([-*+]|\d+[.)])$/.test(trimmed)
}

const pendingDirty = computed(
  () =>
    Boolean(pendingAfterId.value) &&
    pendingMeaningful(pendingDraft.value) &&
    pendingDraft.value !== pendingSavedText.value,
)

function clearPendingTimer(): void {
  if (pendingTimer) {
    clearTimeout(pendingTimer)
    pendingTimer = null
  }
}

function openPending(afterId: string, kind: EnterKind): void {
  clearPendingTimer()
  closeContextMenu()
  activeToolId.value = ''
  actionError.value = ''
  pendingAfterId.value = afterId
  pendingKind.value = kind
  pendingSeed.value = ''
  pendingDraft.value = pendingSeed.value
  pendingSavedText.value = ''
  pendingNodeId.value = ''
  pendingRev.value = 0
  pendingError.value = ''
  pendingKey.value += 1
}

function closePending(): void {
  clearPendingTimer()
  pendingAfterId.value = ''
  pendingNodeId.value = ''
  pendingRev.value = 0
  pendingDraft.value = ''
  pendingSavedText.value = ''
  pendingSeed.value = ''
  pendingError.value = ''
  pendingKey.value += 1
}

function schedulePendingSave(): void {
  clearPendingTimer()
  if (!pendingAfterId.value) return
  if (!pendingMeaningful(pendingDraft.value)) return
  if (pendingNodeId.value && pendingDraft.value === pendingSavedText.value) return
  pendingTimer = setTimeout(() => {
    pendingTimer = null
    void flushPending(false)
  }, AUTOSAVE_DELAY)
}

async function flushPending(close = false): Promise<boolean> {
  clearPendingTimer()
  if (!pendingAfterId.value) return true
  if (pendingSaving) await pendingSaving
  if (!pendingAfterId.value) return true
  const draft = pendingDraft.value
  if (!pendingMeaningful(draft)) {
    if (close) closePending()
    return true
  }
  if (pendingNodeId.value && draft === pendingSavedText.value) {
    if (close) closePending()
    return true
  }
  const run = (async (): Promise<boolean> => {
    submitting.value = true
    pendingError.value = ''
    actionError.value = ''
    try {
      const op: BoardOp = pendingNodeId.value
        ? { op: 'update', id: pendingNodeId.value, rev: pendingRev.value, type: 'markdown', text: draft }
        : { op: 'insert', after: pendingAfterId.value, type: 'markdown', text: draft }
      const result = await props.onOps?.([op])
      if (pendingNodeId.value) {
        const changed = result?.changed?.find((node) => node.id === pendingNodeId.value)
        pendingRev.value = changed?.rev ?? pendingRev.value + 1
      } else {
        const changed = result?.changed?.[0]
        if (!changed) throw new Error('插入节点失败')
        pendingNodeId.value = changed.id
        pendingRev.value = changed.rev
      }
      pendingSavedText.value = draft
      if (close) {
        closePending()
      } else if (pendingAfterId.value && pendingDraft.value !== pendingSavedText.value) {
        schedulePendingSave()
      }
      return true
    } catch (cause) {
      const actual = boardConflictActual(cause)
      const message = actual
        ? 'CoS 刚改过这里：白板已变化，请刷新后重试。'
        : errorMessage(cause)
      actionError.value = message
      pendingError.value = message
      return false
    } finally {
      submitting.value = false
    }
  })()
  pendingSaving = run
  const ok = await run
  if (pendingSaving === run) pendingSaving = null
  return ok
}

function onPendingChange(markdown: string): void {
  pendingDraft.value = markdown
  if (pendingError.value) pendingError.value = ''
  schedulePendingSave()
}

function pendingElement(): HTMLElement | null {
  return rootRef.value?.querySelector<HTMLElement>('[data-testid="board-node-pending"]') ?? null
}

function onPendingBlur(event: FocusEvent): void {
  const related = event.relatedTarget as Node | null
  const section = pendingElement()
  if (related && section?.contains(related)) return
  window.setTimeout(() => {
    if (!pendingAfterId.value || submitting.value) return
    const active = document.activeElement
    if (active && active !== document.body && section?.contains(active)) return
    void flushPending(true)
  }, 0)
}

function onPendingKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    void flushPending(true)
    return
  }
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    event.preventDefault()
    void flushPending(true)
  }
}

async function finishPendingEnterEnd(kind: EnterKind): Promise<void> {
  if (!pendingAfterId.value || submitting.value) return
  if (!pendingMeaningful(pendingDraft.value)) return
  const ok = await flushPending(false)
  if (!ok) return
  const anchor = pendingNodeId.value
  if (!anchor) return
  closePending()
  await nextTick()
  openPending(anchor, kind)
}

async function onPendingEnterEnd(payload: { kind: EnterKind }): Promise<void> {
  await finishPendingEnterEnd(payload.kind)
}

async function onPendingSplitBlock(payload: {
  before: string
  after: string
  kind: EnterKind
}): Promise<void> {
  if (!pendingAfterId.value || submitting.value) return
  if (!pendingMeaningful(pendingDraft.value)) return
  const before = payload.before.trimEnd()
  const after = payload.after.trim()
  if (!before || !after) {
    await finishPendingEnterEnd(payload.kind)
    return
  }
  const ok = await flushPending(false)
  if (!ok) return
  const nodeId = pendingNodeId.value
  if (!nodeId) return
  const rev = pendingRev.value
  clearPendingTimer()
  submitting.value = true
  pendingError.value = ''
  actionError.value = ''
  try {
    const result = await props.onOps?.([
      { op: 'update', id: nodeId, rev, type: 'markdown', text: before },
      { op: 'insert', after: nodeId, type: 'markdown', text: after },
    ])
    const inserted = result?.changed?.find((node) => node.id !== nodeId)
    closePending()
    await nextTick()
    await nextTick()
    const nextNode = inserted ? nodeById(inserted.id) : undefined
    if (nextNode && nextNode.type === 'markdown') {
      beginEdit(nextNode, undefined, undefined, 'start')
    } else if (hasNode(nodeId)) {
      scrollToNode(nodeId)
    }
  } catch (cause) {
    const actual = boardConflictActual(cause)
    const message = actual
      ? 'CoS 刚改过这里：白板已变化，请刷新后重试。'
      : errorMessage(cause)
    actionError.value = message
    pendingError.value = message
    void props.onReloadBoard?.()
  } finally {
    submitting.value = false
  }
}

async function onPendingPasteLines(payload: { lines: string[] }): Promise<void> {
  if (!pendingAfterId.value || submitting.value || !payload.lines.length) return
  const lines = payload.lines
  const ops: BoardOp[] = []
  const serverId = pendingNodeId.value
  let anchorId = pendingAfterId.value
  if (serverId) {
    ops.push({ op: 'update', id: serverId, rev: pendingRev.value, type: 'markdown', text: lines[0]! })
    anchorId = serverId
    ops.push(...insertLinesOps(serverId, lines.slice(1)))
  } else {
    ops.push(...insertLinesOps(anchorId, lines))
  }
  clearPendingTimer()
  submitting.value = true
  pendingError.value = ''
  actionError.value = ''
  try {
    await props.onOps?.(ops)
    closePending()
    await nextTick()
    if (hasNode(anchorId)) scrollToNode(anchorId)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    const message = actual
      ? 'CoS 刚改过这里：白板已变化，请刷新后重试。'
      : errorMessage(cause)
    actionError.value = message
    pendingError.value = message
    void props.onReloadBoard?.()
  } finally {
    submitting.value = false
  }
}

async function onPendingBackspaceStart(payload: { markdown: string; empty: boolean }): Promise<void> {
  if (!pendingAfterId.value || submitting.value) return
  const anchorId = pendingAfterId.value
  const prev = nodeById(anchorId)
  const pendingMarkdown = payload.markdown.trim()
  const serverId = pendingNodeId.value
  if (!pendingMeaningful(pendingMarkdown)) {
    if (!serverId) {
      closePending()
      if (prev && prev.type === 'markdown') await startEdit(prev)
      return
    }
    if (!prev || prev.type !== 'markdown') {
      closePending()
      return
    }
    const ops: BoardOp[] = [
      { op: 'update', id: prev.id, rev: prev.rev, type: 'markdown', text: prev.text ?? '' },
      { op: 'delete', id: serverId, rev: pendingRev.value },
    ]
    await submitPendingMerge(ops, prev.id)
    return
  }
  if (!prev || prev.type !== 'markdown') return
  const merged = `${prev.text ?? ''}${pendingMarkdown}`
  const ops: BoardOp[] = [{ op: 'update', id: prev.id, rev: prev.rev, type: 'markdown', text: merged }]
  if (serverId) {
    ops.push({ op: 'delete', id: serverId, rev: pendingRev.value })
  }
  await submitPendingMerge(ops, prev.id)
}

async function submitPendingMerge(ops: BoardOp[], anchorId: string): Promise<void> {
  clearPendingTimer()
  submitting.value = true
  pendingError.value = ''
  actionError.value = ''
  try {
    await props.onOps?.(ops)
    closePending()
    await nextTick()
    if (hasNode(anchorId)) scrollToNode(anchorId)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    const message = actual
      ? 'CoS 刚改过这里：白板已变化，请刷新后重试。'
      : errorMessage(cause)
    actionError.value = message
    pendingError.value = message
    void props.onReloadBoard?.()
  } finally {
    submitting.value = false
  }
}

function onEditorBlur(event: FocusEvent): void {
  const id = editingId.value
  if (!id) return
  const related = event.relatedTarget as Node | null
  const section = nodeElement(id)
  if (related && section?.contains(related)) return
  editorFocusedId.value = ''
  window.setTimeout(() => {
    if (editingId.value !== id || submitting.value) return
    if (conflict.value?.id === id) return
    const active = document.activeElement
    if (active && active !== document.body && section?.contains(active)) return
    void flushEdit(true)
  }, 0)
}

async function submitUpdate(rev: number, value: string, close = false): Promise<boolean> {
  if (!editingId.value || submitting.value || !editable.value) {
    if (close && submitting.value) closeRequested = true
    return false
  }
  const id = editingId.value
  const type = editType.value
  const invalid = validateDraft(type, value)
  if (invalid) {
    nodeError.value = invalid
    return false
  }
  const op: BoardOp = {
    op: 'update',
    id,
    rev,
    type,
    ...(isUrlType(type) ? { url: value.trim() } : { text: value }),
  }
  submitting.value = true
  saveDone = new Promise<void>((resolve) => {
    resolveSaveDone = resolve
  })
  nodeError.value = ''
  actionError.value = ''
  let saved = false
  try {
    const result = await props.onOps?.([op])
    saved = true
    const changed = result?.changed?.find((node) => node.id === id)
    editRev.value = changed?.rev ?? rev + 1
    editOriginalContent.value = value
    if (conflict.value?.id === id) conflict.value = null
    if (remoteUpdate.value?.id === id) remoteUpdate.value = null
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
    if (saved && editingId.value === id) {
      if (close || closeRequested || !editorIsActive(id)) {
        closeRequested = false
        closeEditing(id)
      } else if (draftDirty.value && !conflict.value) {
        scheduleAutoSave()
      }
    }
    closeRequested = false
    resolveSaveDone?.()
    resolveSaveDone = null
    saveDone = null
  }
  return saved
}

async function flushEdit(close = false): Promise<boolean> {
  clearAutoSave()
  if (!editingId.value) return true
  const id = editingId.value
  if (conflict.value?.id === id) {
    if (close) closeRequested = false
    return false
  }
  if (submitting.value) {
    // A save is already in flight (idle timer or previous blur): wait for it
    // so leaving/switching never reports a false "unsaved" error.
    if (close) closeRequested = true
    const wait = saveDone
    if (wait) await wait
    if (editingId.value !== id) return true
    if (conflict.value?.id === id || nodeError.value) return false
  }
  if (!draftDirty.value) {
    if (close) closeEditing(id)
    return true
  }
  return submitUpdate(editRev.value, draft.value, close)
}

async function retryUpdateConflict(): Promise<void> {
  const current = conflict.value
  if (!current || submitting.value) return
  const rev = current.actual.rev
  conflict.value = null
  editRev.value = rev
  await submitUpdate(rev, draft.value, true)
}

async function ensureEditFlushed(): Promise<boolean> {
  if (pendingAfterId.value) {
    const okPending = await flushPending(true)
    if (!okPending || pendingAfterId.value) {
      actionError.value = '当前节点还有未保存的修改，请先重试。'
      return false
    }
  }
  if (!editingId.value) return true
  const ok = await flushEdit(true)
  if (ok && !editingId.value) return true
  actionError.value = conflict.value
    ? '请先处理当前节点的冲突。'
    : '当前节点还有未保存的修改，请先重试。'
  return false
}

/* ------------------------------- insert --------------------------------- */

async function openInsert(after?: string, before?: string): Promise<void> {
  if (!editable.value || submitting.value) return
  closeContextMenu()
  if (!(await ensureEditFlushed())) return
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
  return (
    editable.value &&
    !submitting.value &&
    !editingId.value &&
    !pendingAfterId.value &&
    !insertTarget.value
  )
}

/** Only the drag handle starts a drag (feedback 182); the row is not draggable. */
function dragHandleAllowed(target: EventTarget | null): boolean {
  if (!target || !(target instanceof Element)) return false
  return Boolean(target.closest('[data-board-drag-handle]'))
}

/* Pointer drag (feedback 217): press the handler, cross a small threshold, follow
   the pointer with a lifted ghost + before/after drop line, then commit one
   `move` board op on release. The HTML5 dragstart/drop handlers below stay for
   synthetic/keyboard-shaped events so existing unit flows keep working. */
const DRAG_THRESHOLD = 4
interface PointerDragState {
  id: string
  startX: number
  startY: number
  active: boolean
}
let pointerDrag: PointerDragState | null = null
let dragLastX = 0
let dragLastY = 0
let dragScrollRaf = 0
let dragScrollDir = 0

function setGhostPosition(x: number, y: number): void {
  const el = dragGhostRef.value
  if (!el) return
  el.style.transform = `translate3d(${Math.round(x + 18)}px, ${Math.round(y - 18)}px, 0)`
}

function stopDragAutoScroll(): void {
  dragScrollDir = 0
  if (dragScrollRaf && typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(dragScrollRaf)
  }
  dragScrollRaf = 0
}

function resolveDropAtPoint(x: number, y: number): { id: string; position: 'before' | 'after' } | null {
  const root = rootRef.value
  if (!root) return null
  const board = root.getBoundingClientRect?.()
  if (board && board.width > 0 && (x < board.left - 48 || x > board.right + 48)) return null
  const dragged = draggingId.value
  const sections = Array.from(
    root.querySelectorAll<HTMLElement>('[data-testid="board-node"]'),
  ).filter((el) => {
    const id = el.dataset.nodeId ?? ''
    return Boolean(id) && id !== dragged
  })
  if (!sections.length) return null
  for (const el of sections) {
    const rect = el.getBoundingClientRect()
    if (y < rect.top + rect.height / 2) {
      return { id: el.dataset.nodeId as string, position: 'before' }
    }
  }
  const last = sections[sections.length - 1] as HTMLElement
  return { id: last.dataset.nodeId as string, position: 'after' }
}

function applyDropTarget(next: { id: string; position: 'before' | 'after' } | null): void {
  if (!next) {
    if (dropTarget.value) dropTarget.value = null
    return
  }
  if (dropTarget.value?.id === next.id && dropTarget.value.position === next.position) return
  dropTarget.value = next
}

function dragScrollStep(): void {
  const dir = dragScrollDir
  if (!dir) {
    dragScrollRaf = 0
    return
  }
  const container = scrollParent()
  if (container) {
    const max = container.scrollHeight - container.clientHeight
    const next = Math.min(Math.max(0, container.scrollTop + dir * 14), Math.max(0, max))
    if (next !== container.scrollTop) {
      container.scrollTop = next
      applyDropTarget(resolveDropAtPoint(dragLastX, dragLastY))
    }
  }
  if (typeof requestAnimationFrame === 'function' && dragScrollDir) {
    dragScrollRaf = requestAnimationFrame(dragScrollStep)
  } else {
    dragScrollRaf = 0
  }
}

function updateDragAutoScroll(y: number): void {
  const height = typeof window === 'undefined' ? 0 : window.innerHeight
  const edge = 80
  dragScrollDir = y < edge ? -1 : y > height - edge ? 1 : 0
  if (dragScrollDir && !dragScrollRaf && typeof requestAnimationFrame === 'function') {
    dragScrollRaf = requestAnimationFrame(dragScrollStep)
  } else if (!dragScrollDir) {
    stopDragAutoScroll()
  }
}

function beginPointerDrag(): void {
  const state = pointerDrag
  if (!state || state.active) return
  state.active = true
  draggingId.value = state.id
  activeToolId.value = state.id
  actionError.value = ''
  dragGhostText.value = (nodeElement(state.id)?.textContent ?? '')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, 220)
  setGhostPosition(dragLastX, dragLastY)
}

function commitDrop(sourceId: string, targetId: string, position: 'before' | 'after'): void {
  if (!sourceId || !targetId || sourceId === targetId) return
  const sourceIndex = nodeIndexById.value.get(sourceId)
  const targetIndex = nodeIndexById.value.get(targetId)
  if (sourceIndex === undefined || targetIndex === undefined) return
  if (position === 'before' && sourceIndex === targetIndex - 1) return
  if (position === 'after' && sourceIndex === targetIndex + 1) return
  const op: BoardOp =
    position === 'before'
      ? { op: 'move', id: sourceId, before: targetId }
      : { op: 'move', id: sourceId, after: targetId }
  void submitMove(op, sourceId)
}

function detachPointerDragListeners(): void {
  window.removeEventListener('pointermove', onPointerDragMove)
  window.removeEventListener('pointerup', onPointerDragUp)
  window.removeEventListener('pointercancel', onPointerDragCancel)
  window.removeEventListener('keydown', onPointerDragKeydown, true)
}

function finishPointerDrag(): void {
  stopDragAutoScroll()
  detachPointerDragListeners()
  pointerDrag = null
  clearDrag()
  activeToolId.value = ''
}

function onPointerDragMove(event: PointerEvent): void {
  const state = pointerDrag
  if (!state) return
  dragLastX = event.clientX
  dragLastY = event.clientY
  if (!state.active) {
    const distance = Math.hypot(event.clientX - state.startX, event.clientY - state.startY)
    if (distance < DRAG_THRESHOLD) return
    beginPointerDrag()
  }
  event.preventDefault()
  setGhostPosition(event.clientX, event.clientY)
  applyDropTarget(resolveDropAtPoint(event.clientX, event.clientY))
  updateDragAutoScroll(event.clientY)
}

function onPointerDragUp(): void {
  const state = pointerDrag
  if (!state) return
  const active = state.active
  const sourceId = state.id
  const target = dropTarget.value
  if (!active) {
    // Plain press/release on the handler is not a drag: keep the toolbar open.
    detachPointerDragListeners()
    pointerDrag = null
    return
  }
  finishPointerDrag()
  if (!target) return
  commitDrop(sourceId, target.id, target.position)
}

function onPointerDragCancel(): void {
  if (!pointerDrag) return
  finishPointerDrag()
}

function onPointerDragKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  event.preventDefault()
  event.stopPropagation()
  onPointerDragCancel()
}

/**
 * Pressing the handler starts a pointer drag (real mouse/pen/touch). The native
 * HTML5 drag is prevented so one predictable gesture drives the reorder.
 */
function onHandlePointerDown(event: PointerEvent, node: BoardNode): void {
  if (!canDrag() || !dragHandleAllowed(event.target)) return
  if (event.pointerType === 'mouse' && event.button !== 0) return
  if (pointerDrag) return
  event.preventDefault()
  pointerDrag = { id: node.id, startX: event.clientX, startY: event.clientY, active: false }
  window.addEventListener('pointermove', onPointerDragMove)
  window.addEventListener('pointerup', onPointerDragUp)
  window.addEventListener('pointercancel', onPointerDragCancel)
  window.addEventListener('keydown', onPointerDragKeydown, true)
}

function onDragStart(event: DragEvent, node: BoardNode): void {
  // A pointer drag already owns this gesture: cancel the native HTML5 drag.
  if (pointerDrag) {
    event.preventDefault()
    return
  }
  if (!canDrag() || !dragHandleAllowed(event.target)) {
    event.preventDefault()
    return
  }
  draggingId.value = node.id
  activeToolId.value = node.id
  dropTarget.value = null
  actionError.value = ''
  dragGhostText.value = (nodeElement(node.id)?.textContent ?? '')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, 220)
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
  commitDrop(sourceId, node.id, position)
}

function onDragEnd(): void {
  if (pointerDrag) return
  clearDrag()
  activeToolId.value = ''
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

/* --------------------------- append empty line -------------------------- */

const appendDraft = ref('')
const appendError = ref('')
const appendInputRef = ref<HTMLTextAreaElement | null>(null)
const APPEND_PLACEHOLDER = '输入内容，Enter 添加节点'
// Board edit drafts (inline editor + bottom empty line) join the shared
// unsaved-changes registry/route guard.
useUnsavedChanges(computed(() => draftDirty.value || pendingDirty.value || appendDraft.value.trim() !== ''))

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
  if (editingId.value) {
    const ok = await flushEdit(true)
    if (!ok || editingId.value) {
      appendError.value = '当前节点还有未保存的修改，请先处理。'
      return
    }
  }
  const raw = appendDraft.value
  if (!raw.trim()) return
  // Feedback 167: new nodes default to markdown (type changes happen through
  // the node context menu, not a dropdown next to the append line).
  const op: BoardOp = { op: 'insert', type: 'markdown', text: raw }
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

/* -------------------------- node context menu --------------------------- */

function typeLabel(type: string): string {
  return BOARD_TYPE_OPTIONS.find((option) => option.type === type)?.label ?? type
}

function positionContextMenu(x: number, y: number): void {
  void nextTick(() => {
    const element = contextMenuRef.value
    const width = element?.offsetWidth || 210
    const height = element?.offsetHeight || 300
    const viewportW = typeof window === 'undefined' ? 1024 : window.innerWidth || 1024
    const viewportH = typeof window === 'undefined' ? 768 : window.innerHeight || 768
    const left = Math.max(8, Math.min(x, Math.max(8, viewportW - width - 8)))
    const top = Math.max(8, Math.min(y, Math.max(8, viewportH - height - 8)))
    contextMenuStyle.value = { left: `${left}px`, top: `${top}px` }
  })
}

function openContextMenu(event: MouseEvent, node: BoardNode): void {
  if (!editable.value || submitting.value) return
  const target = event.target as HTMLElement | null
  // Keep the native menu inside plain form fields (URL/mermaid editors).
  if (target?.closest('textarea, input, select')) return
  event.preventDefault()
  activeToolId.value = ''
  const x = Number.isFinite(event.clientX) ? event.clientX : 0
  const y = Number.isFinite(event.clientY) ? event.clientY : 0
  contextMenuStyle.value = { left: `${x}px`, top: `${y}px` }
  contextMenu.value = { nodeId: node.id, x, y }
  positionContextMenu(x, y)
  void nextTick(() => {
    const first = contextMenuRef.value?.querySelector<HTMLElement>(
      '[role="menuitem"]:not(:disabled), [role="menuitemradio"]:not(:disabled)',
    )
    first?.focus()
  })
}

function closeContextMenu(restoreFocus = false): void {
  const current = contextMenu.value
  if (!current) return
  contextMenu.value = null
  if (restoreFocus) nodeElement(current.nodeId)?.focus()
}

function onDocumentPointerDown(event: Event): void {
  if (!contextMenu.value) return
  const target = event.target as Node | null
  if (target && contextMenuRef.value?.contains(target)) return
  closeContextMenu()
}

function onDocumentKeydown(event: KeyboardEvent): void {
  if (!contextMenu.value || event.key !== 'Escape') return
  event.preventDefault()
  event.stopPropagation()
  closeContextMenu(true)
}

function onContextMenuKeydown(event: KeyboardEvent): void {
  if (!contextMenu.value) return
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    closeContextMenu(true)
    return
  }
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
  event.preventDefault()
  const items = Array.from(
    contextMenuRef.value?.querySelectorAll<HTMLElement>(
      'button:not(:disabled)',
    ) ?? [],
  )
  if (!items.length) return
  const active = document.activeElement as HTMLElement | null
  const index = active ? items.indexOf(active) : -1
  const nextIndex =
    event.key === 'ArrowDown'
      ? (index + 1 + items.length) % items.length
      : (index - 1 + items.length) % items.length
  items[nextIndex]?.focus()
}

function extractUrlCandidate(text: string): string {
  for (const line of (text ?? '').split('\n')) {
    const value = line.trim()
    if (!value || /\s/.test(value)) continue
    if (/^(https?:\/\/|mailto:|\/(?!\/))\S+$/i.test(value)) return value
  }
  return ''
}

function normalizeTextForType(text: string, nextType: string): string {
  const value = text ?? ''
  if (nextType !== 'mermaid') return value
  const fenced = /^\s*```(?:mermaid)?\s*\n([\s\S]*?)\n```\s*$/.exec(value)
  return fenced ? fenced[1]! : value
}

async function submitConversion(
  node: BoardNode,
  nextType: string,
  fields: { text?: string; url?: string },
): Promise<void> {
  if (submitting.value || !editable.value) return
  const op: BoardOp = {
    op: 'update',
    id: node.id,
    rev: node.rev,
    type: nextType,
    ...fields,
  }
  submitting.value = true
  actionError.value = ''
  nodeError.value = ''
  try {
    await props.onOps?.([op])
    await nextTick()
    await nextTick()
    if (hasNode(node.id)) scrollToNode(node.id)
  } catch (cause) {
    const actual = boardConflictActual(cause)
    actionError.value = actual
      ? 'CoS 刚改过这里：节点已变化，请重新选择格式。'
      : errorMessage(cause)
    void props.onReloadBoard?.()
  } finally {
    submitting.value = false
  }
}

async function convertNodeType(node: BoardNode, nextType: string): Promise<void> {
  closeContextMenu()
  if (!editable.value || submitting.value || node.type === nextType) return
  if (!isKnownType(nextType)) return
  if (!(await ensureEditFlushed())) return
  const current = nodeById(node.id)
  if (!current || current.type === nextType) return
  if (isUrlType(nextType)) {
    if (isUrlType(current.type)) {
      await submitConversion(current, nextType, { url: current.url ?? '' })
      return
    }
    const candidate = extractUrlCandidate(current.text ?? '')
    if (candidate) {
      await submitConversion(current, nextType, { url: candidate })
      return
    }
    // No URL in the text: switch the block into the inline URL editor; the
    // first non-empty URL auto-saves with the new type.
    beginEdit(current, nextType, '')
    return
  }
  const nextText = isUrlType(current.type)
    ? (current.url ?? '')
    : normalizeTextForType(current.text ?? '', nextType)
  await submitConversion(current, nextType, { text: nextText })
}

function contextInsertBefore(): void {
  const node = contextNode.value
  closeContextMenu()
  if (node) void openInsert(undefined, node.id)
}

function contextQuote(): void {
  const node = contextNode.value
  closeContextMenu()
  if (node) quoteNodeFromButton(node)
}

async function contextCopyLink(): Promise<void> {
  const node = contextNode.value
  closeContextMenu()
  if (!node || typeof window === 'undefined') return
  const base = `${window.location.origin}${window.location.pathname}${window.location.search}`
  const url = `${base}#${encodeURIComponent(node.id)}`
  try {
    const writeText = navigator.clipboard?.writeText
    if (!writeText) throw new Error('clipboard unavailable')
    await writeText.call(navigator.clipboard, url)
    ui.toast('已复制节点链接')
  } catch {
    ui.toast('复制失败，请手动复制节点地址')
  }
}

async function contextDelete(): Promise<void> {
  const node = contextNode.value
  closeContextMenu()
  if (!node || submitting.value || !editable.value) return
  if (!(await ensureEditFlushed())) return
  const current = nodeById(node.id)
  if (!current) return
  submitting.value = true
  actionError.value = ''
  try {
    await props.onOps?.([{ op: 'delete', id: current.id, rev: current.rev }])
    if (activeToolId.value === current.id) activeToolId.value = ''
  } catch (cause) {
    const actual = boardConflictActual(cause)
    actionError.value = actual
      ? 'CoS 刚改过这里：白板已变化，未删除节点。'
      : errorMessage(cause)
    void props.onReloadBoard?.()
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

function scrollToNode(id: string, flash = false): boolean {
  if (!hasNode(id)) return false
  if (flash) setFlash(id)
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
  const ok = scrollToNode(id, true)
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
  window.addEventListener('resize', onContextMenuViewportChange)
  window.addEventListener('scroll', onContextMenuViewportChange, true)
  document.addEventListener('selectionchange', syncSelectionQuote)
  document.addEventListener('pointerdown', onDocumentPointerDown, true)
  document.addEventListener('mousedown', onDocumentPointerDown, true)
  document.addEventListener('keydown', onDocumentKeydown, true)
  void nextTick(() => {
    if (!hashApplied) {
      applyHash(props.hash || window.location.hash)
    }
  })
})

function onContextMenuViewportChange(): void {
  if (contextMenu.value) closeContextMenu()
}

onBeforeUnmount(() => {
  window.removeEventListener('hashchange', onWindowHashChange)
  window.removeEventListener('resize', updateToolsPosition)
  window.removeEventListener('resize', onContextMenuViewportChange)
  window.removeEventListener('scroll', onContextMenuViewportChange, true)
  document.removeEventListener('selectionchange', syncSelectionQuote)
  document.removeEventListener('pointerdown', onDocumentPointerDown, true)
  document.removeEventListener('mousedown', onDocumentPointerDown, true)
  document.removeEventListener('keydown', onDocumentKeydown, true)
  clearAutoSave()
  cancelToolsHide()
  stopDragAutoScroll()
  detachPointerDragListeners()
  pointerDrag = null
  selectedQuote.value = null
  activeToolId.value = ''
  contextMenu.value = null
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
      :class="{
        'docs-board-layout--editable': editable,
        'docs-board-layout--with-toc': toc.length > 0,
      }"
    >
      <div
        v-if="editable && toolNode"
        ref="toolsRef"
        class="docs-board-node-tools"
        :style="toolsStyle"
        :data-node-id="toolNode.id"
        data-testid="board-node-tools"
        role="toolbar"
        :aria-label="`节点 ${toolNode.id} 工具条`"
        @mouseenter="onToolsEnter"
        @mouseleave="onToolsLeave"
        @focusout="onToolsLeave"
      >
        <div class="docs-board-tool-group docs-board-tool-group--left" data-testid="board-node-handlers">
          <button
            type="button"
            class="docs-board-tool-btn docs-board-drag-handle"
            data-testid="board-node-handler"
            data-board-drag-handle
            :draggable="canDrag()"
            :aria-label="`拖动节点 ${toolNode.id}`"
            title="拖动"
            @pointerdown="onHandlePointerDown($event, toolNode)"
            @dragstart.stop="onDragStart($event, toolNode)"
            @dragend="onDragEnd"
          >
            <Icon name="grip" :size="14" />
          </button>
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
            <Icon name="plus" :size="14" />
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

        <template
          v-for="entry in displayEntries"
          :key="entry.kind === 'node' ? entry.node.id : entry.kind === 'pending' ? entry.key : entry.key"
        >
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
                  'is-dragging': draggingId === entry.node.id,
                  'is-drop-before':
                    dropTarget?.id === entry.node.id && dropTarget.position === 'before',
                  'is-drop-after':
                    dropTarget?.id === entry.node.id && dropTarget.position === 'after',
                  'is-editing': editingId === entry.node.id,
                },
              ]"
              :data-testid="'board-node'"
              :data-node-id="entry.node.id"
              :data-node-type="entry.node.type"
              :data-drop-position="
                dropTarget?.id === entry.node.id ? dropTarget.position : undefined
              "
              :tabindex="-1"
              @mouseenter="showTools(entry.node.id)"
              @mouseleave="hideTools(entry.node.id, $event)"
              @focusin="showTools(entry.node.id)"
              @focusout="hideTools(entry.node.id, $event)"
              @click="onNodeClick($event, entry.node)"
              @dblclick="editable && startEdit(entry.node)"
              @contextmenu="openContextMenu($event, entry.node)"
              @dragover="onDragOver($event, entry.node)"
              @dragleave="onDragLeave($event, entry.node)"
              @drop="onDrop($event, entry.node)"
              @dragend="onDragEnd"
            >
              <div
                v-if="editingId === entry.node.id"
                class="docs-board-inline-edit"
                :class="{ 'docs-board-inline-edit--rich': editType === 'markdown' }"
                @keydown="onNodeEditorKeydown"
              >
                <BoardBlockEditor
                  v-if="editType === 'markdown'"
                  :node-id="entry.node.id"
                  :content="editOriginalContent"
                  :autofocus="editFocus"
                  @change="onEditorChange"
                  @focus="onEditorFocus"
                  @blur="onEditorBlur"
                  @submit="flushEdit(true)"
                  @enter-end="onEditorEnterEnd"
                  @split-block="onEditorSplitBlock"
                  @backspace-start="onEditorBackspaceStart"
                  @paste-lines="onEditorPasteLines"
                />
                <textarea
                  v-else-if="editType === 'mermaid'"
                  v-model="draft"
                  class="docs-board-inline-editor is-mono"
                  data-testid="board-node-editor"
                  :aria-label="`编辑节点 ${entry.node.id}`"
                  rows="1"
                  @input="onFieldInput(); autoGrow($event.target as HTMLTextAreaElement)"
                  @focus="onEditorFocus"
                  @blur="onEditorBlur"
                ></textarea>
                <input
                  v-else
                  v-model="draft"
                  type="text"
                  class="docs-board-inline-editor docs-board-inline-editor--url"
                  data-testid="board-node-editor"
                  :aria-label="`编辑节点 ${entry.node.id} URL`"
                  placeholder="粘贴链接地址，Enter 确认"
                  @input="onFieldInput"
                  @focus="onEditorFocus"
                  @blur="onEditorBlur"
                />
                <div v-if="nodeError" class="docs-board-inline-status">
                  <p class="docs-board-node-error" data-testid="board-node-error" role="alert">
                    {{ nodeError }}
                  </p>
                  <button
                    type="button"
                    class="docs-board-btn"
                    data-testid="board-node-retry"
                    :disabled="submitting"
                    @mousedown.prevent
                    @click.stop="flushEdit(false)"
                  >重试</button>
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

          <section
            v-else-if="entry.kind === 'pending'"
            class="docs-board-node docs-board-node--markdown docs-board-node--pending is-editing"
            data-testid="board-node-pending"
            :key="pendingKey"
          >
            <div
              class="docs-board-inline-edit docs-board-inline-edit--rich"
              @keydown="onPendingKeydown"
            >
              <BoardBlockEditor
                :key="`pending-editor-${pendingKey}`"
                :node-id="PENDING_NODE_ID"
                :content="pendingSeed"
                :seed-kind="pendingKind"
                autofocus="start"
                @change="onPendingChange"
                @blur="onPendingBlur"
                @submit="flushPending(true)"
                @enter-end="onPendingEnterEnd"
                @split-block="onPendingSplitBlock"
                @backspace-start="onPendingBackspaceStart"
                @paste-lines="onPendingPasteLines"
              />
              <div v-if="pendingError" class="docs-board-inline-status">
                <p class="docs-board-node-error" data-testid="board-pending-error" role="alert">
                  {{ pendingError }}
                </p>
                <button
                  type="button"
                  class="docs-board-btn"
                  data-testid="board-pending-retry"
                  :disabled="submitting"
                  @mousedown.prevent
                  @click.stop="flushPending(true)"
                >重试</button>
              </div>
            </div>
          </section>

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
            :placeholder="APPEND_PLACEHOLDER"
            :disabled="submitting"
            rows="1"
            @keydown="onAppendKeydown"
            @input="onAppendInput"
          ></textarea>
          <p v-if="appendError" class="docs-board-node-error docs-board-append-error" data-testid="board-append-error" role="alert">
            {{ appendError }}
          </p>
        </div>
      </div>

      <aside
        v-if="toc.length"
        class="board-toc"
        :class="{ 'is-collapsed': !tocOpen }"
        data-testid="board-toc"
        aria-label="白板目录"
      >
        <div class="board-toc-head" :class="{ 'board-toc-head--collapsed': !tocOpen }">
          <span v-if="tocOpen" class="board-toc-title" data-testid="board-toc-title">目录</span>
          <button
            type="button"
            class="board-toc-toggle"
            data-testid="board-toc-toggle"
            :aria-label="tocOpen ? '收起目录' : '展开目录'"
            :aria-expanded="tocOpen"
            aria-controls="board-toc-nav"
            :title="tocOpen ? '收起目录' : '展开目录'"
            @click="tocOpen = !tocOpen"
          >
            <span v-if="!tocOpen" class="board-toc-toggle-label">目录</span>
            <Icon :name="tocOpen ? 'chevron-left' : 'chevron-right'" :size="16" />
          </button>
        </div>
        <nav v-show="tocOpen" id="board-toc-nav" class="board-toc-nav">
          <button
            v-for="item in toc"
            :key="item.key"
            type="button"
            class="board-toc-item"
            :class="{ 'is-current': flashNodeId === item.nodeId }"
            :style="{ paddingLeft: `calc(var(--space-2) + ${(item.level - 1) * 10}px)` }"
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

    <div
      v-if="contextMenu && contextNode"
      ref="contextMenuRef"
      class="docs-board-context-menu"
      data-testid="board-context-menu"
      role="menu"
      :aria-label="`节点 ${contextNode.id} 菜单`"
      :style="contextMenuStyle"
      @contextmenu.prevent
      @keydown="onContextMenuKeydown"
    >
      <div class="docs-board-context-head">
        <span class="docs-board-context-id">节点 {{ contextNode.id }}</span>
        <span class="docs-board-context-type">{{ typeLabel(contextNode.type) }}</span>
      </div>
      <div class="docs-board-context-section" role="group" aria-label="修改格式">
        <span class="docs-board-context-label">修改格式</span>
        <button
          v-for="option in BOARD_TYPE_OPTIONS"
          :key="option.type"
          type="button"
          class="docs-board-context-item"
          :class="{ 'is-current': contextNode.type === option.type }"
          role="menuitemradio"
          :aria-checked="contextNode.type === option.type"
          :data-testid="`board-context-format-${option.type}`"
          :disabled="submitting || contextNode.type === option.type"
          @click="convertNodeType(contextNode, option.type)"
        >{{ option.label }}</button>
      </div>
      <div class="docs-board-context-sep" role="separator"></div>
      <button
        type="button"
        class="docs-board-context-item"
        role="menuitem"
        data-testid="board-context-insert-before"
        :disabled="submitting"
        @click="contextInsertBefore"
      >在上方插入节点</button>
      <button
        type="button"
        class="docs-board-context-item"
        role="menuitem"
        data-testid="board-context-quote"
        @click="contextQuote"
      >引用到聊天</button>
      <button
        type="button"
        class="docs-board-context-item"
        role="menuitem"
        data-testid="board-context-copy-link"
        @click="contextCopyLink"
      >复制节点链接</button>
      <div class="docs-board-context-sep" role="separator"></div>
      <button
        type="button"
        class="docs-board-context-item docs-board-context-item--danger"
        role="menuitem"
        data-testid="board-context-delete"
        :disabled="submitting"
        @click="contextDelete"
      >删除节点</button>
    </div>
  </div>

  <div
    v-show="Boolean(draggingId)"
    ref="dragGhostRef"
    class="docs-board-drag-ghost"
    aria-hidden="true"
  >{{ dragGhostText }}</div>
</template>

<style scoped>
.board-view {
  min-width: 0;
}
.docs-board-layout {
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-items: start;
  min-width: 0;
  padding-left: var(--board-tools-gutter);
  --board-tools-gutter: 60px;
  --board-toc-width: 172px;
}
/* The TOC floats over the right side; it never reserves a column, so the
   board content grows into the available width (feedback 205). */
.docs-board-main {
  grid-column: 1;
  grid-row: 1;
  display: grid;
  gap: var(--space-2);
  min-width: 0;
  padding-right: var(--space-5);
}
/* Fixed floating outline on the right (feedback 189/190/200). */
.board-toc {
  position: fixed;
  top: 132px;
  right: 16px;
  z-index: 30;
  width: var(--board-toc-width);
  max-height: calc(100vh - 156px);
  display: flex;
  flex-direction: column;
  gap: var(--space-0-5);
  padding: var(--space-2) var(--space-2) var(--space-2-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-2xl);
  background: var(--sheet);
  box-shadow: 0 14px 34px -20px rgba(20, 18, 14, 0.42), 0 1px 2px rgba(20, 18, 14, 0.04);
  overflow: hidden;
}
.board-toc.is-collapsed {
  width: auto;
  padding: 0;
  border: 0;
  background: transparent;
  box-shadow: none;
  overflow: visible;
}
.board-toc-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-1);
  padding: var(--space-0-5) 0 var(--space-1) var(--space-2);
  border-bottom: 1px solid var(--hair);
}
.board-toc-head--collapsed {
  padding: 0;
  border-bottom: 0;
}
.board-toc-title {
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  letter-spacing: 0.1em;
  color: var(--muted);
}
/* Every block is one compact row; blocks sit after the toolbar gutter
   (feedback 180/203). No min-height and no box change while editing (202). */
.docs-board-node {
  position: relative;
  display: flex;
  align-items: center;
  min-width: 0;
  user-select: text;
  scroll-margin-top: 84px;
  padding: var(--space-0-5) 0;
  margin: 0;
  border: 0;
  border-radius: var(--radius-md);
  background: transparent;
  transition: background 0.2s ease, box-shadow 0.2s ease;
  overflow-wrap: anywhere;
  cursor: text;
}
.docs-board-node > * {
  min-width: 0;
}
.docs-board-node > .board-markdown {
  flex: 1 1 auto;
}
.docs-board-node > .board-mermaid {
  flex: 1 1 auto;
  width: 100%;
}
.docs-board-node > .docs-board-inline-edit {
  flex: 1 1 auto;
}
.docs-board-node:hover {
  background: color-mix(in srgb, var(--ink) 2.5%, transparent);
}
.docs-board-node.is-editing {
  background: color-mix(in srgb, var(--ink) 2.5%, transparent);
}
.docs-board-node.is-board-highlight {
  background: color-mix(in srgb, var(--copper) 12%, transparent);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--copper) 45%, transparent);
}
.docs-board-node.is-dragging {
  opacity: 0.45;
  background: color-mix(in srgb, var(--copper) 10%, transparent);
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
/* Floating block preview that follows the pointer while dragging. */
.docs-board-drag-ghost {
  position: fixed;
  top: 0;
  left: 0;
  z-index: 60;
  max-width: 360px;
  padding: var(--space-1-5) var(--space-2-5);
  border: 1px solid color-mix(in srgb, var(--copper) 45%, var(--hair));
  border-radius: var(--radius-lg);
  background: var(--sheet);
  color: var(--ink);
  font-size: var(--font-size-lg);
  line-height: var(--line-height-1-45);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  box-shadow: 0 14px 34px -16px rgba(20, 18, 14, 0.45), 0 2px 6px rgba(20, 18, 14, 0.08);
  pointer-events: none;
  transform: translate3d(-9999px, -9999px, 0);
  will-change: transform;
}
/* Left toolbar: a handler column plus a stacked column with insert-above (+)
   on top and quote/link below (feedback 201). The group fills the gutter so
   the pointer stays inside the hover chain when moving from the block to the
   buttons; the block layout itself is not affected (feedback 206). */
.docs-board-node-tools {
  position: absolute;
  z-index: 8;
  user-select: none;
  pointer-events: none;
}
.docs-board-tool-group {
  display: inline-flex;
  align-items: center;
  gap: var(--space-0-5);
  pointer-events: auto;
}
.docs-board-tool-group--left {
  position: absolute;
  inset: 0 auto 0 0;
  box-sizing: border-box;
  width: var(--board-tools-gutter);
  display: grid;
  grid-template-columns: 24px 24px;
  grid-template-rows: 24px 24px;
  column-gap: var(--space-0-5);
  row-gap: var(--space-0-5);
  align-content: center;
  justify-content: end;
  align-items: center;
  justify-items: center;
  padding-right: var(--space-2);
}
.docs-board-tool-group--left [data-testid='board-node-handler'] {
  grid-column: 1;
  grid-row: 1 / span 2;
}
.docs-board-tool-group--left [data-testid='board-insert-before'] {
  grid-column: 2;
  grid-row: 1;
}
.docs-board-tool-group--left [data-testid='board-node-quote'] {
  grid-column: 2;
  grid-row: 2;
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
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--muted);
  cursor: pointer;
  transition: background var(--duration-fast) ease, color var(--duration-fast) ease;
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
.docs-board-drag-handle {
  cursor: grab;
  touch-action: none;
}
.docs-board-drag-handle:active {
  cursor: grabbing;
}
.docs-board-selection-quote {
  position: fixed;
  z-index: 45;
  padding: var(--space-1) var(--space-2-5);
  border: 1px solid var(--copper);
  border-radius: var(--radius-pill);
  background: var(--sheet);
  color: var(--copper-ink);
  font-family: var(--sans);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-35);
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
  border-radius: var(--radius-sm);
  background: var(--sheet);
  color: var(--ink-2);
  font-family: var(--sans);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-35);
  padding: var(--space-0-5) var(--space-1-75);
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
  color: var(--on-copper);
}
.docs-board-btn--primary:hover:not(:disabled) {
  background: var(--copper-ink);
  border-color: var(--copper-ink);
  color: var(--on-copper);
}
.docs-board-insert-slot {
  padding: var(--space-0-25) 0;
}
.docs-board-append {
  display: flex;
  align-items: flex-start;
  flex-wrap: wrap;
  gap: var(--space-1);
  margin-top: 0;
}
.docs-board-append-input {
  flex: 1 1 240px;
  min-width: 0;
  min-height: 24px;
  margin: 0;
  padding: var(--space-0-5) 0;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--ink);
  font-family: var(--sans);
  font-size: var(--font-size-xl);
  line-height: var(--line-height-1-55);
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
.docs-board-append-error {
  flex: 1 1 100%;
}
.docs-board-inline-edit {
  display: grid;
  gap: var(--space-1);
  min-width: 0;
}
.docs-board-inline-status {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
}
.docs-board-inline-status .docs-board-node-error {
  flex: 1 1 200px;
}
/* Shared block typography: WYSIWYG edit and read-only render match exactly
   (headings, list dots, bold, quotes) with no raw markdown syntax shown. */
.board-markdown :deep(h1),
.docs-board-rich-editor :deep(.docs-board-prosemirror h1) {
  font-size: var(--font-size-4xl);
  font-weight: var(--font-weight-bold);
  line-height: var(--line-height-1-55);
  color: var(--ink);
  margin: 0;
}
.board-markdown :deep(h2),
.docs-board-rich-editor :deep(.docs-board-prosemirror h2) {
  font-size: var(--font-size-3xl);
  font-weight: var(--font-weight-bold);
  line-height: var(--line-height-1-55);
  color: var(--ink);
  margin: 0;
}
.board-markdown :deep(h3),
.docs-board-rich-editor :deep(.docs-board-prosemirror h3) {
  font-size: 16.5px;
  font-weight: var(--font-weight-bold);
  line-height: var(--line-height-1-55);
  color: var(--ink);
  margin: 0;
}
.board-markdown :deep(h4),
.board-markdown :deep(h5),
.board-markdown :deep(h6),
.docs-board-rich-editor :deep(.docs-board-prosemirror h4),
.docs-board-rich-editor :deep(.docs-board-prosemirror h5),
.docs-board-rich-editor :deep(.docs-board-prosemirror h6) {
  font-size: var(--font-size-xl);
  font-weight: var(--font-weight-bold);
  line-height: var(--line-height-1-55);
  color: var(--ink);
  margin: 0;
}
.board-markdown :deep(p),
.docs-board-rich-editor :deep(.docs-board-prosemirror p) {
  font-size: var(--font-size-xl);
  line-height: var(--line-height-1-55);
  margin: 0;
}
.board-markdown :deep(ul),
.board-markdown :deep(ol),
.docs-board-rich-editor :deep(.docs-board-prosemirror ul),
.docs-board-rich-editor :deep(.docs-board-prosemirror ol) {
  margin: 0;
  padding-left: var(--space-6);
}
.board-markdown :deep(li),
.docs-board-rich-editor :deep(.docs-board-prosemirror li) {
  font-size: var(--font-size-xl);
  line-height: var(--line-height-1-55);
  margin: 0;
}
.docs-board-rich-editor :deep(.docs-board-prosemirror li p) {
  margin: 0;
}
.board-markdown :deep(strong),
.docs-board-rich-editor :deep(.docs-board-prosemirror strong) {
  font-weight: var(--font-weight-semibold);
  color: var(--ink);
}
.board-markdown :deep(blockquote),
.docs-board-rich-editor :deep(.docs-board-prosemirror blockquote) {
  margin: 0;
  padding-left: var(--space-3);
  border-left: 2px solid var(--hair-strong);
  color: var(--muted);
}
.board-markdown :deep(code),
.docs-board-rich-editor :deep(.docs-board-prosemirror code) {
  font-family: var(--mono);
  font-size: 0.92em;
}
.board-markdown :deep(pre),
.docs-board-rich-editor :deep(.docs-board-prosemirror pre) {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
  font-family: var(--mono);
  font-size: var(--font-size-md);
  overflow-x: auto;
}
.board-markdown :deep(a),
.docs-board-rich-editor :deep(.docs-board-prosemirror a) {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.board-markdown :deep(hr),
.docs-board-rich-editor :deep(.docs-board-prosemirror hr) {
  border: 0;
  border-top: 1px solid var(--hair);
  margin: var(--space-2) 0;
}
.board-markdown :deep(table) {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--font-size-md);
}
.board-markdown :deep(img) {
  max-width: 100%;
  height: auto;
}
.docs-board-rich-editor {
  flex: 1 1 auto;
  min-width: 0;
}
.docs-board-rich-editor :deep(.docs-board-prosemirror) {
  min-height: 0;
  outline: none;
  color: inherit;
  font-family: var(--sans);
  font-size: var(--font-size-xl);
  line-height: var(--line-height-1-55);
  overflow-wrap: anywhere;
  white-space: pre-wrap;
  caret-color: var(--copper);
}
.docs-board-rich-editor :deep(.docs-board-prosemirror:focus) {
  outline: none;
}
.docs-board-rich-editor :deep(.docs-board-prosemirror > :first-child) {
  margin-top: 0;
}
.docs-board-rich-editor :deep(.docs-board-prosemirror > :last-child) {
  margin-bottom: 0;
}
.docs-board-inline-edit {
  display: grid;
  gap: var(--space-1);
  min-width: 0;
}
.docs-board-inline-status {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
}
.docs-board-inline-status .docs-board-node-error {
  flex: 1 1 200px;
}
.docs-board-inline-editor {
  display: block;
  width: 100%;
  min-height: 24px;
  margin: 0;
  padding: 0;
  border: 0;
  outline: none;
  background: transparent;
  color: inherit;
  font-family: var(--sans);
  font-size: var(--font-size-xl);
  line-height: var(--line-height-1-55);
  resize: none;
  overflow: hidden;
}
.docs-board-inline-editor:focus {
  outline: none;
}
.docs-board-inline-editor.is-mono {
  font-family: var(--mono);
  font-size: var(--font-size-md);
  line-height: var(--line-height-relaxed);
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
  border-radius: var(--radius-sm);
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
  font-size: var(--font-size-sm);
  color: var(--muted);
}
.docs-board-node-error,
.docs-board-action-error,
.docs-board-remote-hint,
.docs-board-conflict {  font-size: var(--font-size-md);
  line-height: var(--line-height-1-55);
  border-radius: var(--radius-md);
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
  border-radius: var(--radius-sm);
  background: var(--sheet);
  border: 1px solid var(--hair);
  font-family: var(--mono);
  font-size: var(--font-size-sm);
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
.docs-board-context-menu {
  position: fixed;
  z-index: 60;
  display: grid;
  gap: var(--space-0-25);
  min-width: 196px;
  padding: var(--space-1-5);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-9);
  background: var(--sheet);
  box-shadow: 0 12px 32px rgba(20, 18, 14, 0.22);
  font-family: var(--sans);
  font-size: var(--font-size-md);
  color: var(--ink);
}
.docs-board-context-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-0-5) var(--space-2) var(--space-1-25);
  color: var(--muted);
  font-size: var(--font-size-10-5);
}
.docs-board-context-id {
  font-family: var(--mono);
}
.docs-board-context-type {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.docs-board-context-section {
  display: grid;
  gap: var(--space-0-25);
}
.docs-board-context-label {
  padding: var(--space-1) var(--space-2) var(--space-0-5);
  color: var(--muted);
  font-size: var(--font-size-xs);
  letter-spacing: 0.08em;
  text-transform: uppercase;
}
.docs-board-context-sep {
  height: 1px;
  margin: var(--space-1) var(--space-0-5);
  background: var(--hair);
}
.docs-board-context-item {
  appearance: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  width: 100%;
  padding: var(--space-1-25) var(--space-2);
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--ink-2);
  font-family: inherit;
  font-size: var(--font-size-md);
  line-height: var(--line-height-snug);
  text-align: left;
  cursor: pointer;
}
.docs-board-context-item:hover:not(:disabled),
.docs-board-context-item:focus-visible {
  background: var(--sheet-2);
  color: var(--ink);
  outline: none;
}
.docs-board-context-item:focus-visible {
  box-shadow: inset 0 0 0 2px var(--copper);
}
.docs-board-context-item.is-current,
.docs-board-context-item:disabled {
  color: var(--muted);
  cursor: default;
}
.docs-board-context-item.is-current::after {
  content: '✓';
  color: var(--copper-ink);
}
.docs-board-context-item--danger {
  color: var(--red);
}
.docs-board-context-item--danger:hover:not(:disabled),
.docs-board-context-item--danger:focus-visible {
  color: var(--red);
  background: color-mix(in srgb, var(--red) 10%, transparent);
}
/* Round ghost icon button, matching the project header controls. */
.board-toc-toggle {
  appearance: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-1);
  flex: 0 0 auto;
  width: 36px;
  height: 36px;
  padding: 0;
  border: 1px solid transparent;
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--muted);
  font-family: var(--sans);
  font-size: var(--font-size-md);
  line-height: var(--line-height-1);
  cursor: pointer;
  transition: background var(--duration-fast) ease, color var(--duration-fast) ease;
}
.board-toc-toggle:hover {
  background: var(--sheet-2);
  color: var(--ink);
}
.board-toc-toggle:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 1px;
}
/* Collapsed: a clear pill with "目录" + chevron instead of a lone square. */
.board-toc.is-collapsed .board-toc-toggle {
  width: auto;
  height: 36px;
  padding: 0 var(--space-3) 0 var(--space-3-5);
  border-color: var(--hair);
  background: var(--sheet);
  color: var(--ink-2);
  box-shadow: 0 8px 22px -14px rgba(20, 18, 14, 0.45), 0 1px 2px rgba(20, 18, 14, 0.04);
}
.board-toc.is-collapsed .board-toc-toggle:hover {
  border-color: var(--hair-strong);
  background: var(--sheet-2);
  color: var(--ink);
}
.board-toc-nav {
  display: grid;
  gap: 0;
  min-height: 0;
  overflow-y: auto;
  padding-top: var(--space-1);
}
.board-toc-item {
  appearance: none;
  border: 0;
  background: transparent;
  color: var(--ink-2);
  font-family: var(--sans);
  font-size: var(--font-size-md);
  line-height: var(--line-height-1-45);
  text-align: left;
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-sm);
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
  background: color-mix(in srgb, var(--copper) 12%, var(--sheet));
  color: var(--copper-ink);
  font-weight: var(--font-weight-medium);
}
.board-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.board-skeleton-line {
  height: 13px;
  border-radius: var(--radius-sm);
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
  border-radius: var(--radius-lg);
  text-align: center;
  color: var(--muted);
}
.docs-board-empty b {
  display: block;
  font-family: var(--serif);
  font-size: var(--font-size-15);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
  margin-bottom: var(--space-1);
}
.docs-board-empty p {
  margin: 0;
  font-size: var(--font-size-12-5);
}
.board-bad-line {
  padding: var(--space-3);
  border: 1px solid color-mix(in srgb, var(--red) 40%, var(--hair));
  border-radius: var(--radius-lg);
  background: color-mix(in srgb, var(--red) 6%, var(--sheet));
  font-size: var(--font-size-12-5);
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
  font-size: var(--font-size-sm);
}
.board-bad-line-details pre {
  margin: var(--space-1-5) 0 0;
  padding: var(--space-2);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.board-image {
  display: block;
  max-width: 100%;
  height: auto;
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
}
.board-image-fallback,
.board-image-unsafe,
.board-unknown {
  padding: var(--space-3);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  font-size: var(--font-size-md);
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
  font-size: var(--font-size-sm);
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
:global(.md-mermaid-error) {
  display: block;
  margin-top: var(--space-1-5);
  font-family: var(--sans);
  font-size: var(--font-size-11-5);
  color: var(--red);
  white-space: normal;
}
/* Mermaid diagrams scale to the full content width (feedback 204). */
.docs-board-node .board-mermaid :deep(.md-mermaid-diagram) {
  margin: 0;
}
.docs-board-node .board-mermaid :deep(.md-mermaid-diagram svg) {
  display: block;
  width: 100% !important;
  max-width: none !important;
  height: auto;
}
@media (max-width: 1000px) {
  .board-toc {
    position: static;
    width: auto;
    max-height: none;
    padding: var(--space-2) 0 0;
    border: 0;
    border-top: 1px solid var(--hair);
    border-radius: 0;
    background: transparent;
    box-shadow: none;
  }
  .board-toc.is-collapsed {
    padding: 0;
  }
  .board-toc-nav {
    max-height: 180px;
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .docs-board-context-head {
    font-size: 11px;
  }
}
</style>
