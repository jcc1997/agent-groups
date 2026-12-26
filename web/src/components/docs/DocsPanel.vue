<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import { updateKnowledgeFile } from '../../api/knowledge'
import { boardConflictActual, editBoard } from '../../api/boards'
import type {
  BoardEditResult,
  BoardOp,
  BoardReadResult,
  KnowledgeFileWriteResult,
} from '../../api/types'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import {
  boardToMarkdown,
  copyPlainText,
  projectDocDisplayName,
  projectDocKind,
} from '../../lib/projectDocs'
import { formatBytes } from '../../lib/status'
import { useEventsStore } from '../../stores/events'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import MarkdownView from '../ui/MarkdownView.vue'
import BoardView from './BoardView.vue'

/**
 * Project document panel: ordinary .md read/edit (PUT whole file) and
 * .board.jsonl read view. Handles document `⋯` copy, live SSE refresh without
 * clobbering drafts, and board highlight events.
 */
const props = withDefaults(
  defineProps<{
    projectId: string
    path: string
    content?: string
    bytes?: number
    loading?: boolean
    error?: string
    board?: BoardReadResult | null
    boardLoading?: boolean
    boardError?: string
    hash?: string
    onRetryFile?: () => void
    onRetryBoard?: () => void
    onReloadFile?: () => void | Promise<void>
    onReloadBoard?: () => void | Promise<void>
    onRefreshTree?: () => void | Promise<void>
    onFileSaved?: (result: KnowledgeFileWriteResult) => void
    onOpenHash?: (id: string) => void
  }>(),
  {
    content: '',
    bytes: 0,
    loading: false,
    error: '',
    board: null,
    boardLoading: false,
    boardError: '',
    hash: '',
  },
)

const ui = useUiStore()
const events = useEventsStore()
const kind = computed(() => projectDocKind(props.path))
const isBoard = computed(() => kind.value === 'board')
const isMarkdown = computed(() => kind.value === 'markdown')
const kindLabel = computed(() => (isBoard.value ? '白板' : isMarkdown.value ? 'Markdown' : '文件'))

/** File-URL style breadcrumb segments: 根目录 / folder… / file. */
const breadcrumbs = computed<Array<{ key: string; label: string }>>(() => {
  const segments = props.path.split('/').filter(Boolean)
  const file = segments.pop() ?? ''
  const items: Array<{ key: string; label: string }> = [{ key: 'root', label: '根目录' }]
  segments.forEach((segment, index) => {
    items.push({ key: `dir:${index}:${segment}`, label: segment })
  })
  if (file) items.push({ key: 'file', label: projectDocDisplayName(file) || file })
  return items
})

const editing = ref(false)
const draft = ref('')
const saving = ref(false)
const saveError = ref('')
const externalUpdatePending = ref(false)
const moreOpen = ref(false)
const moreWrapRef = ref<HTMLElement | null>(null)
const editorRef = ref<HTMLTextAreaElement | null>(null)
const boardHighlightIds = ref<string[]>([])
let lastSelfEcho: { ids: string[]; revs: Record<string, number>; expires: number } | null = null

const dirty = computed(() => editing.value && draft.value !== props.content)
const { allowLeave } = useUnsavedChanges(dirty)

const isLoading = computed(() => (isBoard.value ? props.boardLoading : props.loading))
const loadError = computed(() => (isBoard.value ? props.boardError : props.error))

let alive = true

interface CoalescedRunner {
  trigger: () => void
}

function coalesced(run: () => void | Promise<void>): CoalescedRunner {
  let scheduled = false
  let running = false
  let pending = false
  const kick = (): void => {
    if (!alive) return
    if (scheduled) return
    scheduled = true
    void Promise.resolve().then(async () => {
      scheduled = false
      if (!alive) return
      running = true
      try {
        await run()
      } catch {
        // Callbacks store/report their own errors.
      } finally {
        running = false
        if (pending && alive) {
          pending = false
          kick()
        }
      }
    })
  }
  return {
    trigger: () => {
      if (running) {
        pending = true
        return
      }
      kick()
    },
  }
}

const scheduleTreeReload = coalesced(() => props.onRefreshTree?.())
const scheduleFileReload = coalesced(() => props.onReloadFile?.())
const scheduleBoardReload = coalesced(() => props.onReloadBoard?.())

function resetEditorState(): void {
  editing.value = false
  draft.value = ''
  saving.value = false
  saveError.value = ''
  externalUpdatePending.value = false
  moreOpen.value = false
  allowLeave.value = false
}

watch(
  () => [props.projectId, props.path] as const,
  () => {
    resetEditorState()
  },
)

function startEdit(): void {
  if (!isMarkdown.value || props.loading || props.error || saving.value) return
  draft.value = props.content
  editing.value = true
  saveError.value = ''
  allowLeave.value = false
  void nextTick(() => editorRef.value?.focus())
}

function cancelEdit(): void {
  if (saving.value) return
  const pending = externalUpdatePending.value
  editing.value = false
  draft.value = ''
  saveError.value = ''
  externalUpdatePending.value = false
  if (pending) {
    void props.onReloadFile?.()
    void props.onRefreshTree?.()
  }
}

async function saveDoc(): Promise<void> {
  if (!isMarkdown.value || saving.value) return
  saving.value = true
  saveError.value = ''
  try {
    const result = await updateKnowledgeFile(props.projectId, props.path, draft.value)
    props.onFileSaved?.(result)
    draft.value = result.content
    editing.value = false
    externalUpdatePending.value = false
    moreOpen.value = false
    ui.toast('文档已保存')
    void props.onRefreshTree?.()
  } catch (cause) {
    saveError.value = errorMessage(cause)
    ui.toast(`保存失败：${saveError.value}`, 'error')
  } finally {
    saving.value = false
  }
}

function onEditorKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    cancelEdit()
    return
  }
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
    event.preventDefault()
    void saveDoc()
  }
}

function toggleMore(): void {
  moreOpen.value = !moreOpen.value
}

function onDocumentPointerDown(event: PointerEvent): void {
  if (!moreOpen.value) return
  const target = event.target as Node | null
  if (target && moreWrapRef.value?.contains(target)) return
  moreOpen.value = false
}

function onDocumentKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape' && moreOpen.value) moreOpen.value = false
}

async function copyMarkdown(): Promise<void> {
  moreOpen.value = false
  const text =
    isBoard.value
      ? boardToMarkdown(props.board)
      : isMarkdown.value
        ? editing.value
          ? draft.value
          : props.content
        : props.content
  const ok = await copyPlainText(text)
  if (ok) ui.toast('已复制 Markdown')
  else ui.toast('复制失败，请检查剪贴板权限', 'error')
}

function retryCurrent(): void {
  if (isBoard.value) props.onRetryBoard?.()
  else props.onRetryFile?.()
}

/**
 * T4: Boss board ops. Reloads the board before resolving so the editor sees
 * the server projection; CONFLICT reloads the list too (draft stays in
 * BoardView). Own SSE echoes that match the returned changed nodes are skipped
 * so a save neither reloads twice nor re-triggers highlight/edit state.
 */
async function runBoardOps(ops: BoardOp[]): Promise<BoardEditResult> {
  try {
    const result = await editBoard(props.projectId, props.path, ops)
    lastSelfEcho = {
      ids: result.changed.map((node) => node.id).sort(),
      revs: Object.fromEntries(result.changed.map((node) => [node.id, node.rev])),
      expires: Date.now() + 2000,
    }
    try {
      await props.onReloadBoard?.()
    } catch {
      // Reload errors are shown by the board's own error state.
    }
    return result
  } catch (cause) {
    if (boardConflictActual(cause)) {
      try {
        await props.onReloadBoard?.()
      } catch {
        // Keep the original CONFLICT error (details.actual) for BoardView.
      }
    }
    throw cause
  }
}

function isSelfEcho(event: NonNullable<typeof events.boardActivity>): boolean {
  const guard = lastSelfEcho
  if (!guard || Date.now() > guard.expires) return false
  const ids = [...event.changedIds].sort()
  if (ids.length !== guard.ids.length || ids.some((id, index) => id !== guard.ids[index])) {
    return false
  }
  if (event.changed.length) {
    return event.changed.every((node) => guard.revs[node.id] === node.rev)
  }
  return true
}

watch(
  () => events.boardActivity,
  (event) => {
    if (!alive || !event || !isBoard.value) return
    if (event.projectId !== props.projectId || event.path !== props.path) return
    if (isSelfEcho(event)) {
      lastSelfEcho = null
      return
    }
    boardHighlightIds.value = [...event.changedIds]
    scheduleBoardReload.trigger()
  },
)

watch(
  () => events.knowledgeActivity,
  (event) => {
    if (!alive || !event || event.projectId !== props.projectId) return
    // Tree metadata (files/sizes) refreshes for the current project only.
    scheduleTreeReload.trigger()
    if (event.path !== props.path || !isMarkdown.value) return
    if (editing.value) {
      // Never overwrite an unsaved draft; tell the user on next edit update.
      externalUpdatePending.value = true
      return
    }
    scheduleFileReload.trigger()
  },
)

onMounted(() => {
  alive = true
  document.addEventListener('pointerdown', onDocumentPointerDown)
  window.addEventListener('keydown', onDocumentKeydown)
})

onBeforeUnmount(() => {
  alive = false
  document.removeEventListener('pointerdown', onDocumentPointerDown)
  window.removeEventListener('keydown', onDocumentKeydown)
})
</script>

<template>
  <article
    class="knowledge-file docs-panel"
    data-testid="docs-panel"
    :data-file-path="props.path"
    :data-doc-kind="kind"
    :data-state="isLoading ? 'loading' : loadError ? 'error' : 'ready'"
  >
    <header class="docs-panel-head">
      <div class="docs-panel-meta">
        <nav class="kicker docs-kicker docs-breadcrumbs" data-testid="docs-breadcrumbs" aria-label="文档路径">
          <template v-for="(crumb, index) in breadcrumbs" :key="crumb.key">
            <span v-if="index" class="docs-breadcrumb-sep" aria-hidden="true">/</span>
            <span
              class="docs-breadcrumb-segment"
              :class="{ 'docs-breadcrumb-segment--file': index === breadcrumbs.length - 1 }"
              :title="crumb.label"
            >{{ crumb.label }}</span>
          </template>
          <span class="docs-breadcrumb-sep" aria-hidden="true">/</span>
          <span class="docs-breadcrumb-kind" data-testid="docs-kind">{{ kindLabel }}</span>
          <template v-if="!isBoard && !isLoading && !loadError">
            <span class="docs-breadcrumb-sep" aria-hidden="true">/</span>
            <span class="docs-breadcrumb-size" data-testid="docs-size">{{ formatBytes(props.bytes) }}</span>
          </template>
        </nav>
      </div>
      <div class="docs-panel-actions">
        <Button
          v-if="isMarkdown && !editing && !isLoading && !loadError"
          size="sm"
          variant="quiet"
          data-testid="doc-edit-trigger"
          :disabled="saving"
          :on-click="startEdit"
        >编辑</Button>
        <div ref="moreWrapRef" class="docs-more">
          <button
            type="button"
            class="docs-more-button"
            aria-label="文档操作"
            aria-haspopup="menu"
            :aria-expanded="moreOpen"
            data-testid="docs-more-menu"
            @click="toggleMore"
          >⋯</button>
          <div
            v-if="moreOpen"
            class="docs-more-dropdown"
            role="menu"
            data-testid="docs-more-dropdown"
          >
            <button
              type="button"
              role="menuitem"
              class="docs-more-item"
              data-testid="docs-copy-markdown"
              :disabled="isBoard && !props.board"
              @click="copyMarkdown"
            >复制成 Markdown</button>
          </div>
        </div>
      </div>
    </header>

    <!-- Whiteboard -->
    <BoardView
      v-if="isBoard"
      :board="props.board"
      :loading="props.boardLoading"
      :error="props.boardError"
      :highlight-ids="boardHighlightIds"
      :hash="props.hash"
      :on-retry="props.onRetryBoard"
      :on-reload-board="props.onReloadBoard"
      :on-hash-change="props.onOpenHash"
      :on-ops="runBoardOps"
    />

    <!-- Ordinary markdown -->
    <template v-else-if="isMarkdown">
      <div
        v-if="props.loading && !props.content"
        class="knowledge-file-skeleton"
        aria-hidden="true"
        data-testid="knowledge-file-loading"
      >
        <div class="knowledge-file-skeleton-line short"></div>
        <div class="knowledge-file-skeleton-line"></div>
        <div class="knowledge-file-skeleton-line"></div>
        <div class="knowledge-file-skeleton-line medium"></div>
      </div>

      <ErrorBanner
        v-else-if="props.error"
        message="文件加载失败，请重试。"
        :hint="props.error"
        :retrying="props.loading"
        :on-retry="props.onRetryFile"
        test-id="knowledge-file-error"
      />

      <template v-else-if="editing">
        <p
          v-if="externalUpdatePending"
          class="docs-external-hint"
          data-testid="doc-external-update-hint"
          role="status"
        >文件已在别处更新；当前草稿不会被覆盖，取消编辑后可查看最新内容，保存将覆盖远端版本。</p>
        <textarea
          ref="editorRef"
          v-model="draft"
          class="textarea ui-control docs-editor"
          data-testid="doc-editor"
          aria-label="编辑 Markdown 文档"
          spellcheck="false"
          :disabled="saving"
          @keydown="onEditorKeydown"
        ></textarea>
        <p v-if="saveError" class="docs-save-error" data-testid="doc-save-error" role="alert">
          {{ saveError }}
        </p>
        <div class="docs-edit-actions">
          <Button
            size="sm"
            variant="solid"
            data-testid="doc-save"
            :loading="saving"
            :disabled="saving"
            :on-click="saveDoc"
          >{{ saving ? '保存中…' : '保存' }}</Button>
          <Button
            size="sm"
            variant="quiet"
            data-testid="doc-cancel"
            :disabled="saving"
            :on-click="cancelEdit"
          >取消</Button>
          <span class="docs-edit-hint">⌘/Ctrl + Enter 保存 · Esc 取消</span>
        </div>
      </template>

      <EmptyState
        v-else-if="!props.content.trim()"
        title="空文件"
        description="这个文件暂时没有内容；点击编辑保存后这里会显示 Markdown。"
        data-testid="knowledge-file-empty"
      />

      <MarkdownView
        v-else
        class="knowledge-file-body docs-markdown-body"
        data-testid="knowledge-file-body"
        :source="props.content"
      />
    </template>

    <!-- Other deep-linked file: read-only raw text -->
    <template v-else>
      <div
        v-if="props.loading && !props.content"
        class="knowledge-file-skeleton"
        aria-hidden="true"
        data-testid="knowledge-file-loading"
      >
        <div class="knowledge-file-skeleton-line short"></div>
        <div class="knowledge-file-skeleton-line"></div>
      </div>
      <ErrorBanner
        v-else-if="props.error"
        message="文件加载失败，请重试。"
        :hint="props.error"
        :retrying="props.loading"
        :on-retry="retryCurrent"
        test-id="knowledge-file-error"
      />
      <pre v-else class="knowledge-file-raw" data-testid="knowledge-file-body">{{ props.content }}</pre>
    </template>
  </article>
</template>

<style scoped>
.docs-panel {
  min-width: 0;
}
.docs-panel-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
  margin-bottom: var(--space-4);
}
.docs-panel-meta {
  min-width: 0;
}
.docs-kicker {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  flex-wrap: wrap;
  overflow-wrap: anywhere;
}
.docs-breadcrumbs {
  font-family: var(--mono);
  font-size: 10.5px;
  line-height: 1.5;
  letter-spacing: 0.02em;
  color: var(--muted);
}
.docs-breadcrumb-sep {
  color: var(--hair-strong);
}
.docs-breadcrumb-segment--file {
  color: var(--ink);
}
.docs-breadcrumb-kind {
  padding: 0 5px;
  border: 1px solid color-mix(in srgb, var(--copper) 35%, var(--hair));
  border-radius: 4px;
  color: var(--copper-ink);
  font-size: 9.5px;
  text-transform: uppercase;
  letter-spacing: 0.06em;
}
.docs-breadcrumb-size {
  color: var(--muted);
}
.docs-panel-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex: 0 0 auto;
}
.docs-more {
  position: relative;
}
.docs-more-button {
  appearance: none;
  border: 1px solid transparent;
  background: transparent;
  color: var(--muted);
  width: 28px;
  height: 28px;
  border-radius: 6px;
  font-size: 17px;
  line-height: 1;
  cursor: pointer;
}
.docs-more-button:hover,
.docs-more-button[aria-expanded="true"] {
  background: var(--sheet-2);
  color: var(--ink);
}
.docs-more-dropdown {
  position: absolute;
  right: 0;
  top: calc(100% + 4px);
  z-index: 40;
  min-width: 156px;
  padding: var(--space-1);
  border: 1px solid var(--hair-strong);
  border-radius: 8px;
  background: var(--sheet);
  box-shadow: 0 8px 24px rgb(0 0 0 / 10%);
}
.docs-more-item {
  appearance: none;
  display: block;
  width: 100%;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--ink);
  padding: 6px 8px;
  font-family: var(--sans);
  font-size: 12.5px;
  text-align: left;
  cursor: pointer;
  white-space: nowrap;
}
.docs-more-item:hover:not(:disabled) {
  background: var(--sheet-2);
}
.docs-more-item:disabled {
  color: var(--muted);
  cursor: not-allowed;
}
.docs-editor {
  width: 100%;
  min-height: 380px;
  resize: vertical;
  font-family: var(--mono);
  font-size: 12.5px;
  line-height: 1.7;
  white-space: pre-wrap;
  tab-size: 2;
}
.docs-save-error,
.docs-external-hint {
  margin: var(--space-2) 0 0;
  font-size: 12px;
  line-height: 1.55;
  border-radius: 6px;
  padding: var(--space-2) var(--space-2-5);
  overflow-wrap: anywhere;
}
.docs-save-error {
  color: var(--red);
  background: color-mix(in srgb, var(--red) 8%, transparent);
  border: 1px solid color-mix(in srgb, var(--red) 35%, var(--hair));
}
.docs-external-hint {
  color: var(--copper-ink);
  background: color-mix(in srgb, var(--copper) 8%, transparent);
  border: 1px solid color-mix(in srgb, var(--copper) 35%, var(--hair));
}
.docs-edit-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin-top: var(--space-3);
  flex-wrap: wrap;
}
.docs-edit-hint {
  font-size: 11px;
  color: var(--muted);
}
.knowledge-file-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.knowledge-file-skeleton-line {
  height: 13px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: docs-pulse 1.3s ease-in-out infinite;
}
.knowledge-file-skeleton-line.short {
  width: 36%;
  height: 20px;
}
.knowledge-file-skeleton-line.medium {
  width: 64%;
}
@keyframes docs-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .knowledge-file-skeleton-line {
    animation: none;
  }
}
.knowledge-file-body :deep(h1),
.knowledge-file-body :deep(h2),
.knowledge-file-body :deep(h3) {
  font-family: var(--serif);
  font-size: 16px;
  font-weight: 500;
  color: var(--ink);
  margin: var(--space-4) 0 var(--space-1-5);
}
.knowledge-file-body :deep(h4),
.knowledge-file-body :deep(h5),
.knowledge-file-body :deep(h6) {
  font-size: 13px;
  font-weight: 600;
  color: var(--ink);
  margin: var(--space-3) 0 var(--space-1-5);
}
.knowledge-file-body :deep(strong) {
  color: var(--ink);
  font-weight: 600;
}
.knowledge-file-body :deep(a) {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.knowledge-file-body :deep(blockquote) {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: 6px;
  background: var(--sheet-2);
  color: var(--muted);
}
.knowledge-file-body :deep(hr) {
  border: 0;
  border-top: 1px solid var(--hair);
  margin: var(--space-4) 0;
}
.knowledge-file-raw {
  margin: 0;
  padding: var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet);
  font-family: var(--mono);
  font-size: 11.5px;
  line-height: 1.7;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
