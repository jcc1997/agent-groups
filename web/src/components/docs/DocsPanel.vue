<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { BoardEditResult, BoardOp } from '../../api/types'
import type { ProjectDocumentSession } from '../../composables/useProjectDocument'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import {
  boardToMarkdown,
  copyPlainText,
  projectDocDisplayName,
  projectDocKind,
} from '../../lib/projectDocs'
import { formatBytes } from '../../lib/status'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import MarkdownView from '../ui/MarkdownView.vue'
import BoardView from './BoardView.vue'

/**
 * Project document panel: ordinary .md read/edit (PUT whole file) and
 * .board.jsonl read view.
 *
 * Presentational layer over `useProjectDocument` (C5): the session owns file
 * loading, saves, SSE refresh, self-echo, coalescing, draft protection and
 * board conflict reload; this panel renders the markdown/board UI and keeps
 * only browser interaction state (focus, local keyboard handling).
 */
const props = withDefaults(
  defineProps<{
    session: ProjectDocumentSession
    hash?: string
    onOpenHash?: (id: string) => void
  }>(),
  {
    hash: '',
  },
)

const ui = useUiStore()
const session = props.session
const {
  path,
  fileContent,
  fileLoaded,
  fileLoading,
  fileError,
  board,
  boardLoading,
  boardError,
  editing,
  draft,
  saving,
  saveError,
  externalUpdatePending,
  dirty,
  boardHighlightIds,
  boardSaveState,
  boardSaveError,
} = session
const content = computed(() => fileContent.value?.content ?? '')
const bytes = computed(() => fileContent.value?.bytes ?? 0)
const kind = computed(() => projectDocKind(path.value))
const isBoard = computed(() => kind.value === 'board')
const isMarkdown = computed(() => kind.value === 'markdown')
const kindLabel = computed(() => (isBoard.value ? '白板' : isMarkdown.value ? 'Markdown' : '文件'))
const boardSaveLabel = computed(() =>
  boardSaveState.value === 'saving'
    ? '保存中…'
    : boardSaveState.value === 'saved'
      ? '已保存'
      : boardSaveState.value === 'error'
        ? '保存失败'
        : '',
)

/** File-URL style breadcrumb segments: 根目录 / folder… / file. */
const breadcrumbs = computed<Array<{ key: string; label: string }>>(() => {
  const segments = path.value.split('/').filter(Boolean)
  const file = segments.pop() ?? ''
  const items: Array<{ key: string; label: string }> = [{ key: 'root', label: '根目录' }]
  segments.forEach((segment, index) => {
    items.push({ key: `dir:${index}:${segment}`, label: segment })
  })
  if (file) items.push({ key: 'file', label: projectDocDisplayName(file) || file })
  return items
})

const editorRef = ref<HTMLTextAreaElement | null>(null)
const { allowLeave } = useUnsavedChanges(dirty)

const isLoading = computed(() => (isBoard.value ? boardLoading.value : fileLoading.value))
const loadError = computed(() => (isBoard.value ? boardError.value : fileError.value))

watch(
  () => [session.projectId.value, session.path.value] as const,
  () => {
    allowLeave.value = false
  },
)

function startEdit(): void {
  session.startEdit()
}

watch(
  () => editing.value,
  (value) => {
    if (!value) return
    allowLeave.value = false
    void nextTick(() => editorRef.value?.focus())
  },
)

function cancelEdit(): void {
  session.cancelEdit()
}

function saveDoc(): Promise<void> {
  return session.saveDoc()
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

async function copyMarkdown(): Promise<void> {
  const text =
    isBoard.value
      ? boardToMarkdown(board.value)
      : isMarkdown.value
        ? editing.value
          ? draft.value
          : content.value
        : content.value
  const ok = await copyPlainText(text)
  if (ok) ui.toast('已复制 Markdown')
  else ui.toast('复制失败，请检查剪贴板权限', 'error')
}

function retryCurrent(): void {
  if (isBoard.value) void session.reloadBoard()
  else void session.reloadFile()
}

function reloadFile(): Promise<void> {
  return session.reloadFile()
}

function reloadBoard(): Promise<void> {
  return session.reloadBoard()
}

function runBoardOps(ops: BoardOp[]): Promise<BoardEditResult> {
  return session.runBoardOps(ops)
}
</script>

<template>
  <article
    class="knowledge-file docs-panel"
    data-testid="docs-panel"
    :data-file-path="path"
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
            <span class="docs-breadcrumb-size" data-testid="docs-size">{{ formatBytes(bytes) }}</span>
          </template>
        </nav>
        <span
          v-if="isBoard && boardSaveState !== 'idle'"
          class="docs-save-state"
          :class="`docs-save-state--${boardSaveState}`"
          :title="boardSaveState === 'error' ? boardSaveError : undefined"
          :data-save-state="boardSaveState"
          data-testid="docs-save-state"
          role="status"
          aria-live="polite"
        >
          <Icon
            v-if="boardSaveState === 'saving'"
            name="spinner"
            :size="12"
            class="docs-save-spinner"
          />
          <Icon v-else-if="boardSaveState === 'saved'" name="check" :size="12" />
          <Icon v-else name="warning" :size="12" />
          <span>{{ boardSaveLabel }}</span>
        </span>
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
        <!-- 188: only one action exists, so it is a direct copy icon button. -->
        <button
          type="button"
          class="docs-copy-button"
          aria-label="复制成 Markdown"
          title="复制成 Markdown"
          data-testid="docs-copy-markdown"
          :disabled="isBoard && !board"
          @click="copyMarkdown"
        >
          <Icon name="copy" :size="16" />
        </button>
      </div>
    </header>

    <!-- Whiteboard -->
    <BoardView
      v-if="isBoard"
      :board="board"
      :loading="boardLoading"
      :error="boardError"
      :highlight-ids="boardHighlightIds"
      :hash="props.hash"
      :on-retry="reloadBoard"
      :on-reload-board="reloadBoard"
      :on-hash-change="props.onOpenHash"
      :on-ops="runBoardOps"
    />

    <!-- Ordinary markdown -->
    <template v-else-if="isMarkdown">
      <div
        v-if="fileLoading && !content && !fileLoaded"
        class="knowledge-file-skeleton"
        aria-hidden="true"
        data-testid="knowledge-file-loading"
      >
        <div class="knowledge-file-skeleton-line short"></div>
        <div class="knowledge-file-skeleton-line"></div>
        <div class="knowledge-file-skeleton-line"></div>
        <div class="knowledge-file-skeleton-line medium"></div>
      </div>

      <template v-else>
        <ErrorBanner
          v-if="fileError"
          class="docs-refresh-error"
          :message="content ? '刷新失败，当前显示上次内容。' : '文件加载失败，请重试。'"
          :hint="fileError"
          :retrying="fileLoading"
          :on-retry="reloadFile"
          test-id="knowledge-file-error"
        />

        <template v-if="editing">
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
          v-else-if="!fileError && !content.trim()"
          title="空文件"
          description="这个文件暂时没有内容；点击编辑保存后这里会显示 Markdown。"
          data-testid="knowledge-file-empty"
        />

        <MarkdownView
          v-else-if="content"
          class="knowledge-file-body docs-markdown-body"
          data-testid="knowledge-file-body"
          :document-images="true"
          :source="content"
        />
      </template>
    </template>

    <!-- Other deep-linked file: read-only raw text -->
    <template v-else>
      <div
        v-if="fileLoading && !content && !fileLoaded"
        class="knowledge-file-skeleton"
        aria-hidden="true"
        data-testid="knowledge-file-loading"
      >
        <div class="knowledge-file-skeleton-line short"></div>
        <div class="knowledge-file-skeleton-line"></div>
      </div>
      <template v-else>
        <ErrorBanner
          v-if="fileError"
          class="docs-refresh-error"
          :message="content ? '刷新失败，当前显示上次内容。' : '文件加载失败，请重试。'"
          :hint="fileError"
          :retrying="fileLoading"
          :on-retry="retryCurrent"
          test-id="knowledge-file-error"
        />
        <pre v-if="content || !fileError" class="knowledge-file-raw" data-testid="knowledge-file-body">{{ content }}</pre>
      </template>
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
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-wrap: wrap;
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
  font-size: var(--font-size-10-5);
  line-height: var(--line-height-base);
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
  padding: 0 var(--space-1-25);
  border: 1px solid color-mix(in srgb, var(--copper) 35%, var(--hair));
  border-radius: var(--radius-4);
  color: var(--copper-ink);
  font-size: var(--font-size-9-5);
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
/* Board auto-save feedback (feedback 218): saving → saved (or failed). */
.docs-save-state {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-2);
  color: var(--muted);
  white-space: nowrap;
}
.docs-save-state--saved {
  color: var(--copper-ink);
}
.docs-save-state--error {
  color: var(--red);
}
.docs-save-spinner {
  animation: docs-save-spin 0.8s linear infinite;
}
@keyframes docs-save-spin {
  to {
    transform: rotate(360deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .docs-save-spinner {
    animation: none;
  }
}
/* 188: circular ghost copy button (hover shows the fill). */
.docs-copy-button {
  appearance: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid transparent;
  background: transparent;
  color: var(--muted);
  width: 32px;
  height: 32px;
  padding: 0;
  border-radius: var(--radius-pill);
  cursor: pointer;
  transition: background 0.15s var(--ease), color 0.15s var(--ease);
}
.docs-copy-button:hover:not(:disabled) {
  background: var(--sheet-2);
  color: var(--ink);
}
.docs-copy-button:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.docs-copy-button:disabled {
  color: var(--hair-strong);
  cursor: not-allowed;
}
.docs-editor {
  width: 100%;
  min-height: 380px;
  resize: vertical;
  font-family: var(--mono);
  font-size: var(--font-size-12-5);
  line-height: var(--line-height-loose);
  white-space: pre-wrap;
  tab-size: 2;
}
.docs-refresh-error {
  margin-bottom: var(--space-3);
}
.docs-save-error,
.docs-external-hint {
  margin: var(--space-2) 0 0;
  font-size: var(--font-size-md);
  line-height: var(--line-height-1-55);
  border-radius: var(--radius-md);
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
  font-size: var(--font-size-sm);
  color: var(--muted);
}
.knowledge-file-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.knowledge-file-skeleton-line {
  height: 13px;
  border-radius: var(--radius-sm);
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
  font-size: var(--font-size-2xl);
  font-weight: var(--font-weight-medium);
  color: var(--ink);
  margin: var(--space-4) 0 var(--space-1-5);
}
.knowledge-file-body :deep(h4),
.knowledge-file-body :deep(h5),
.knowledge-file-body :deep(h6) {
  font-size: var(--font-size-lg);
  font-weight: var(--font-weight-semibold);
  color: var(--ink);
  margin: var(--space-3) 0 var(--space-1-5);
}
.knowledge-file-body :deep(strong) {
  color: var(--ink);
  font-weight: var(--font-weight-semibold);
}
.knowledge-file-body :deep(a) {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.knowledge-file-body :deep(blockquote) {
  margin: 0 0 var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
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
  border-radius: var(--radius-lg);
  background: var(--sheet);
  font-family: var(--mono);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-loose);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .docs-breadcrumbs,
  .docs-breadcrumb-kind {
    font-size: 11px;
  }
}
/* issue #136 (<=720): doc header copy button matches the phone control height. */
@media (max-width: 720px) {
  .docs-copy-button { width: var(--control-height); height: var(--control-height); }
}
</style>
