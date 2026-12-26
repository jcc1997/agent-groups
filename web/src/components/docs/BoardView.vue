<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { BoardNode, BoardReadResult } from '../../api/types'
import {
  boardEntries,
  boardTocItems,
  isSafeBoardImageUrl,
} from '../../lib/projectDocs'
import ErrorBanner from '../ui/ErrorBanner.vue'
import LinkCard from '../ui/LinkCard.vue'
import MarkdownView from '../ui/MarkdownView.vue'

/**
 * Project whiteboard reader (.board.jsonl): ordered markdown/mermaid/image/link
 * nodes + preserved bad lines, auto TOC (anchors are node ids), hash deep links
 * and live-update highlight/scroll preservation.
 */
const props = withDefaults(
  defineProps<{
    board?: BoardReadResult | null
    loading?: boolean
    error?: string
    highlightIds?: string[]
    hash?: string
    onRetry?: () => void
    onHashChange?: (id: string) => void
  }>(),
  {
    board: null,
    loading: false,
    error: '',
    highlightIds: () => [],
    hash: '',
  },
)

const rootRef = ref<HTMLElement | null>(null)
const highlightSet = ref<Set<string>>(new Set())
const flashNodeId = ref('')
const imageFailures = ref<Record<string, string>>({})
let highlightTimer: ReturnType<typeof setTimeout> | null = null
let flashTimer: ReturnType<typeof setTimeout> | null = null
let hashApplied = false

const entries = computed(() => boardEntries(props.board))
const nodeIds = computed(() =>
  entries.value
    .filter((entry): entry is { kind: 'node'; key: string; node: BoardNode } => entry.kind === 'node')
    .map((entry) => entry.node.id),
)
const nodeIdsKey = computed(() => nodeIds.value.join('|'))
const toc = computed(() => boardTocItems(props.board))
const isEmpty = computed(() => !props.loading && !props.error && entries.value.length === 0)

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
    target?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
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
    target.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
  })
}

function writeHash(id: string): void {
  try {
    const base = `${window.location.pathname}${window.location.search}`
    window.history.replaceState(window.history.state, '', `${base}#${encodeURIComponent(id)}`)
  } catch {
    // URL update is best-effort in non-browser mounts.
  }
  props.onHashChange?.(id)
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
    void nextTick(() => applyHash(hash || (typeof window !== 'undefined' ? window.location.hash : '')))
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
  void nextTick(() => {
    if (!hashApplied) {
      applyHash(props.hash || window.location.hash)
    }
  })
})

onBeforeUnmount(() => {
  window.removeEventListener('hashchange', onWindowHashChange)
  if (highlightTimer) clearTimeout(highlightTimer)
  if (flashTimer) clearTimeout(flashTimer)
})
</script>

<template>
  <div ref="rootRef" class="board-view" data-testid="board-view">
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
    </div>

    <div v-else class="docs-board-layout">
      <div class="docs-board-main" data-testid="board-nodes">
        <template v-for="entry in entries" :key="entry.kind === 'node' ? entry.node.id : entry.key">
          <section
            v-if="entry.kind === 'node'"
            :id="entry.node.id"
            class="docs-board-node"
            :class="[
              `docs-board-node--${entry.node.type}`,
              {
                'is-board-highlight': highlightSet.has(entry.node.id) || flashNodeId === entry.node.id,
              },
            ]"
            :data-testid="'board-node'"
            :data-node-id="entry.node.id"
            :data-node-type="entry.node.type"
            :tabindex="-1"
          >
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
      </div>

      <aside v-if="toc.length" class="board-toc" data-testid="board-toc" aria-label="白板目录">
        <div class="board-toc-heading">目录</div>
        <nav class="board-toc-nav">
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
  </div>
</template>

<style scoped>
.board-view {
  min-width: 0;
}
.docs-board-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 208px;
  gap: var(--space-6);
  align-items: start;
}
.docs-board-main {
  display: grid;
  gap: var(--space-5);
  min-width: 0;
}
.docs-board-node {
  min-width: 0;
  scroll-margin-top: 84px;
  padding: var(--space-2);
  margin: calc(var(--space-2) * -1);
  border-radius: 8px;
  transition: background 0.35s ease, box-shadow 0.35s ease;
  overflow-wrap: anywhere;
}
.docs-board-node.is-board-highlight {
  background: color-mix(in srgb, var(--copper) 12%, transparent);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--copper) 45%, transparent);
}
.docs-board-node:focus {
  outline: none;
}
.board-toc {
  position: sticky;
  top: var(--space-5);
  min-width: 0;
  padding-left: var(--space-4);
  border-left: 1px solid var(--hair);
  max-height: calc(100vh - 160px);
  overflow-y: auto;
}
.board-toc-heading {
  font-size: 10px;
  letter-spacing: 0.12em;
  text-transform: uppercase;
  color: var(--muted);
  margin-bottom: var(--space-2);
}
.board-toc-nav {
  display: grid;
  gap: 2px;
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
  .docs-board-layout {
    grid-template-columns: minmax(0, 1fr) 172px;
    gap: var(--space-4);
  }
}
@media (max-width: 900px) {
  .docs-board-layout {
    grid-template-columns: minmax(0, 1fr);
  }
  .board-toc {
    position: static;
    order: -1;
    max-height: none;
    padding: 0 0 var(--space-3);
    border-left: 0;
    border-bottom: 1px solid var(--hair);
  }
}
</style>
