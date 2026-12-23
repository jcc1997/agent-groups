<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { getBoard } from '../../api/boards'
import { errorMessage } from '../../api/client'
import type { Board, BoardBlock, BoardPage, BoardWarning } from '../../api/types'
import { blockWarningsFor, boardWarningText, renderBoardBlock, resolveBoardPage } from '../../lib/boardView'
import ErrorBanner from '../ui/ErrorBanner.vue'
import PageHeader from '../ui/PageHeader.vue'
import Tabs from '../ui/Tabs.vue'

/**
 * Read-only requirement whiteboard (Stage 4 D slice).
 *
 * Reused by the meeting room (`BoardWorkspace`, `test-id="meeting-board"`) and
 * by F's project requirement view (default `test-id="board-page"`). It is
 * ALWAYS read-only: no drag reorder / copy-reference editing in Stage 4; the
 * only interactions are page tabs and jumping to a `((page#block))` reference.
 *
 * External props:
 * - `requirementId` — load via real `GET /api/v1/boards/{requirementId}`;
 * - `board` / `loading` — optional preloaded board (skips the fetch; pass
 *   `loading` while the parent is still fetching);
 * - `title` — board header title (normally the requirement title);
 * - `pageId` + `onPageChange` — optional controlled active page (uncontrolled
 *   when `pageId` is omitted);
 * - `onLoaded(board)` / `onError(message)` — data hooks for `BoardWorkspace`
 *   (page-node composer tokens);
 * - `testId` — root `data-testid` (default `board-page`).
 */
const props = withDefaults(
  defineProps<{
    requirementId?: string
    board?: Board | null
    title?: string
    pageId?: string
    /** Reference-card deep link: scroll to and flash this block once loaded. */
    focusBlockId?: string
    loading?: boolean
    readonly?: boolean
    /** Render the board's own title header (default true; set false when the host page already shows it). */
    showHeader?: boolean
    testId?: string
    onPageChange?: (pageId: string) => void
    onLoaded?: (board: Board) => void
    onError?: (message: string) => void
  }>(),
  { readonly: true, showHeader: true, testId: 'board-page' },
)

const root = ref<HTMLElement | null>(null)
const loadedBoard = ref<Board | null>(null)
const loading = ref(false)
const error = ref('')
const uncontrolledPageId = ref('')
const flashBlockId = ref('')
let flashTimer: ReturnType<typeof setTimeout> | null = null
let loadSeq = 0

const hasExternalBoard = computed(() => props.board !== undefined)
const board = computed<Board | null>(() => (hasExternalBoard.value ? (props.board ?? null) : loadedBoard.value))
const pages = computed<BoardPage[]>(() => board.value?.pages ?? [])
const warnings = computed<BoardWarning[]>(() => board.value?.warnings ?? [])
const heading = computed(() => props.title?.trim() || '需求白板')
const pageTabs = computed(() => pages.value.map((page) => ({ id: page.pageId, label: page.title || page.pageId })))
const activePageId = computed(() => {
  const preferred = props.pageId || uncontrolledPageId.value
  if (preferred && pages.value.some((page) => page.pageId === preferred)) return preferred
  return pages.value[0]?.pageId ?? ''
})
const activePage = computed(() => resolveBoardPage(pages.value, activePageId.value))
const busy = computed(() => props.loading === true || loading.value)

function pageExists(pageId: string): boolean {
  return pages.value.some((page) => page.pageId === pageId)
}

function blockExists(pageId: string, blockId: string): boolean {
  return pages.value.some(
    (page) => page.pageId === pageId && page.blocks.some((block) => block.id === blockId),
  )
}

const renderedBlocks = computed(() =>
  (activePage.value?.blocks ?? []).map((block: BoardBlock) => {
    const exists = (pageId: string, blockId: string) => blockExists(pageId, blockId)
    return {
      block,
      view: renderBoardBlock(block, exists),
      warnings: blockWarningsFor(warnings.value, activePage.value?.pageId, block.id),
    }
  }),
)

async function load(): Promise<void> {
  if (hasExternalBoard.value) return
  const requirementId = props.requirementId
  if (!requirementId) {
    loadedBoard.value = null
    error.value = ''
    loading.value = false
    return
  }
  const seq = ++loadSeq
  loading.value = true
  error.value = ''
  try {
    const result = await getBoard(requirementId)
    if (seq !== loadSeq) return
    loadedBoard.value = result
    props.onLoaded?.(result)
  } catch (cause) {
    if (seq !== loadSeq) return
    loadedBoard.value = null
    error.value = errorMessage(cause)
    props.onError?.(error.value)
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function retry(): void {
  void load()
}

function selectPage(pageId: string): void {
  if (!pageExists(pageId)) return
  if (!props.pageId) uncontrolledPageId.value = pageId
  props.onPageChange?.(pageId)
}

async function jumpToRef(pageId: string, blockId: string): Promise<void> {
  const page = pages.value.find((item) => item.pageId === pageId)
  if (!page) return
  if (activePageId.value !== pageId) {
    if (!props.pageId) uncontrolledPageId.value = pageId
    props.onPageChange?.(pageId)
    await nextTick()
  }
  if (!page.blocks.some((block) => block.id === blockId)) return
  const target = document.getElementById(`board-block-${blockId}`) ?? root.value?.querySelector<HTMLElement>(`#board-block-${blockId}`)
  target?.scrollIntoView?.({ behavior: 'smooth', block: 'center' })
  flashBlockId.value = blockId
  if (flashTimer) clearTimeout(flashTimer)
  flashTimer = setTimeout(() => {
    flashBlockId.value = ''
    flashTimer = null
  }, 1400)
}

function onBlocksClick(event: MouseEvent): void {
  const target = event.target as HTMLElement | null
  const trigger = target?.closest<HTMLElement>('[data-board-ref="true"]')
  if (!trigger) return
  const pageId = trigger.dataset.refPage || ''
  const blockId = trigger.dataset.refBlock || ''
  if (!pageId || !blockId) return
  void jumpToRef(pageId, blockId)
}

watch(
  () => [props.requirementId, hasExternalBoard.value] as const,
  ([requirementId, external]) => {
    loadSeq += 1
    loading.value = false
    error.value = ''
    loadedBoard.value = null
    uncontrolledPageId.value = ''
    if (!external && requirementId) void load()
  },
  { immediate: true },
)

watch(
  () => props.board,
  (value) => {
    if (value !== undefined && value) props.onLoaded?.(value)
  },
  { immediate: true },
)

watch(
  pages,
  (list) => {
    if (!list.length) return
    if (!props.pageId && (!uncontrolledPageId.value || !list.some((page) => page.pageId === uncontrolledPageId.value))) {
      uncontrolledPageId.value = list[0].pageId
    }
  },
  { immediate: true },
)

// A board reference card can point at one block: after the page renders, jump
// to it (same scroll + flash as an in-board ((page#block)) reference).
async function focusBlock(blockId: string): Promise<void> {
  const page = pages.value.find((item) => item.blocks.some((block) => block.id === blockId))
  if (!page) return
  await jumpToRef(page.pageId, blockId)
}

watch(
  [pages, () => props.focusBlockId],
  ([list, blockId]) => {
    if (!list.length || !blockId) return
    void focusBlock(blockId)
  },
  { immediate: true, flush: 'post' },
)

onBeforeUnmount(() => {
  loadSeq += 1
  if (flashTimer) clearTimeout(flashTimer)
  flashTimer = null
})
</script>

<template>
  <section
    ref="root"
    class="board-content"
    :data-testid="props.testId"
    :data-requirement-id="board?.requirementId || props.requirementId || ''"
    :data-read-only="'true'"
    :aria-busy="busy ? 'true' : undefined"
  >
    <PageHeader v-if="props.showHeader !== false" variant="board" :title="heading" />

    <template v-if="board && pages.length">
      <Tabs
        class="ui-page-tabs"
        :items="pageTabs"
        :model-value="activePage?.pageId || ''"
        :on-select="selectPage"
      />

      <div
        class="board-blocks"
        role="document"
        aria-label="白板正文"
        @click="onBlocksClick"
      >
        <div
          v-for="row in renderedBlocks"
          :id="`board-block-${row.block.id}`"
          :key="row.block.id"
          class="board-node-row board-block"
          :class="{ 'is-ref-target': flashBlockId === row.block.id }"
          data-testid="board-block"
          :data-block-id="row.block.id"
          :data-block-index="row.block.index"
          :data-block-kind="row.view.kind"
        >
          <div class="board-block-body" v-html="row.view.html"></div>
          <div v-if="row.warnings.length" class="board-block-warnings" role="note">
            <span v-for="(warning, index) in row.warnings" :key="index" class="board-block-warning">
              {{ boardWarningText(warning) }}
            </span>
          </div>
        </div>
      </div>

      <div v-if="warnings.length" class="board-warnings" data-testid="board-warnings" role="status">
        <div class="board-warnings-title">引用提示</div>
        <div v-for="(warning, index) in warnings" :key="index" class="board-warning" data-testid="board-warning">
          {{ boardWarningText(warning) }}
        </div>
      </div>
    </template>

    <ErrorBanner
      v-else-if="error && !board"
      message="白板加载失败，请重试。"
      :hint="error"
      :retrying="loading"
      :on-retry="retry"
      test-id="board-error"
    />

    <div v-else-if="busy" class="board-skeleton" aria-hidden="true">
      <div class="board-skeleton-tabs"></div>
      <div class="board-skeleton-line short"></div>
      <div class="board-skeleton-line"></div>
      <div class="board-skeleton-line"></div>
      <div class="board-skeleton-line medium"></div>
    </div>

    <p v-else class="board-empty-line" data-testid="board-empty">白板还没有内容。</p>
  </section>
</template>

<style scoped>
.board-content {
  min-width: 0;
}
.board-node-row {
  scroll-margin-top: var(--space-6);
}
.board-block-body {
  min-width: 0;
}
:deep(.board-ref) {
  display: inline;
  margin: 0 1px;
  padding: 1px 4px;
  border: 0;
  border-radius: 4px;
  background: var(--copper-soft);
  color: var(--copper-ink);
  font-family: var(--mono);
  font-size: 0.82em;
  line-height: inherit;
  cursor: pointer;
  overflow-wrap: anywhere;
}
:deep(.board-ref:hover) {
  text-decoration: underline;
}
:deep(.board-ref.missing) {
  background: var(--red-soft);
  color: var(--red);
  text-decoration: line-through;
}
:deep(.board-ref:focus-visible) {
  outline: 2px solid var(--copper);
  outline-offset: 1px;
}
.board-node-row.is-ref-target {
  animation: board-ref-flash 1.4s ease;
  border-radius: 6px;
}
@keyframes board-ref-flash {
  0%,
  35% {
    background: var(--copper-soft);
  }
  100% {
    background: transparent;
  }
}
.board-block-warnings {
  display: grid;
  gap: 2px;
  margin-top: var(--space-1-5);
}
.board-block-warning {
  font-size: 11px;
  line-height: 1.55;
  color: var(--amber);
}
.board-warnings {
  margin-top: var(--space-4);
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--amber);
  border-radius: 8px;
  background: var(--sheet-2);
}
.board-warnings-title {
  margin-bottom: var(--space-1);
  font-family: var(--mono);
  font-size: 9px;
  letter-spacing: 0.06em;
  color: var(--amber);
}
.board-warning {
  font-size: 11px;
  line-height: 1.6;
  color: var(--ink-2);
}
.board-empty-line {
  margin: var(--space-3) 0 0;
  padding: var(--space-3-5) var(--space-4);
  border: 1px dashed var(--hair-strong);
  border-radius: 9px;
  background: var(--sheet-2);
  font-size: 11px;
  line-height: 1.6;
  color: var(--muted);
}
.board-skeleton {
  display: grid;
  gap: var(--space-2-5);
}
.board-skeleton-tabs,
.board-skeleton-line {
  border-radius: 6px;
  background: var(--sheet-2);
  animation: board-skeleton-pulse 1.3s ease-in-out infinite;
}
.board-skeleton-tabs {
  width: 44%;
  height: 16px;
  margin-bottom: var(--space-1-5);
}
.board-skeleton-line {
  height: 14px;
}
.board-skeleton-line.short {
  width: 34%;
  height: 20px;
}
.board-skeleton-line.medium {
  width: 62%;
}
@keyframes board-skeleton-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .board-skeleton-tabs,
  .board-skeleton-line,
  .board-node-row.is-ref-target {
    animation: none;
  }
}
</style>
