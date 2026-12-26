<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { KnowledgeFile } from '../../api/types'
import { projectDocDisplayName } from '../../lib/projectDocs'
import {
  buildKnowledgeTree,
  filterKnowledgeFiles,
  flattenKnowledgeTree,
  knowledgeAncestorFolderPaths,
  type KnowledgeTreeNode,
} from '../../lib/projectView'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'

/**
 * Real project knowledge tree (F slice).
 *
 * Visuals follow the prototype `KnowledgeTree`: flat hairline rows, chevron +
 * folder/file glyph, selection tint, no single-side border. The data comes
 * from the real flat list returned by `GET /projects/{id}/knowledge/tree`;
 * folders are derived from path segments, and the optional search box filters
 * the real file list client-side (the hub has no boss knowledge-search API).
 */
const props = withDefaults(
  defineProps<{
    files: KnowledgeFile[]
    selectedPath?: string
    loading?: boolean
    error?: string
    searchable?: boolean
    defaultExpanded?: boolean
    emptyTitle?: string
    emptyDescription?: string
    onSelect: (path: string) => void
    onRetry?: () => void
  }>(),
  {
    selectedPath: '',
    loading: false,
    error: '',
    searchable: false,
    defaultExpanded: true,
    emptyTitle: '还没有知识文件',
    emptyDescription: '知识库用来放项目文档；在项目里保存文档或让 Leader 整理后会出现在这里。',
  },
)

const query = ref('')
const expanded = ref<Record<string, boolean>>({})

const searching = computed(() => query.value.trim().length > 0)
const filteredFiles = computed(() => filterKnowledgeFiles(props.files, query.value))
const tree = computed(() => buildKnowledgeTree(filteredFiles.value))

function folderIds(nodes: KnowledgeTreeNode[]): string[] {
  const ids: string[] = []
  const walk = (items: KnowledgeTreeNode[]): void => {
    for (const node of items) {
      if (node.kind !== 'folder') continue
      ids.push(node.id)
      walk(node.children)
    }
  }
  walk(nodes)
  return ids
}

function isOpen(node: KnowledgeTreeNode): boolean {
  return searching.value || expanded.value[node.id] !== false
}

const visibleNodes = computed(() => flattenKnowledgeTree(tree.value, isOpen))

function nodeStyle(node: KnowledgeTreeNode): Record<string, string> {
  return {
    paddingLeft: `calc(var(--space-2) + ${node.depth} * var(--space-5))`,
    '--knowledge-line-left': `calc(var(--space-2) + ${node.depth} * var(--space-5) + var(--space-4-5))`,
  }
}

function toggleFolder(node: KnowledgeTreeNode): void {
  expanded.value = { ...expanded.value, [node.id]: !isOpen(node) }
}

function selectNode(node: KnowledgeTreeNode): void {
  if (node.kind === 'folder') toggleFolder(node)
  else props.onSelect(node.path)
}

function nodeLabel(node: KnowledgeTreeNode): string {
  return node.kind === 'file' ? projectDocDisplayName(node.path) : node.name
}

function fileKind(path: string): 'board' | 'markdown' | 'other' {
  if (/\.board\.jsonl$/i.test(path)) return 'board'
  if (/\.(md|markdown)$/i.test(path)) return 'markdown'
  return 'other'
}

function openAncestors(path: string): void {
  if (!path) return
  const next = { ...expanded.value }
  for (const dir of knowledgeAncestorFolderPaths(path)) next[`dir:${dir}`] = true
  expanded.value = next
}

/** New/real folders default open (files are the point of the tree). */
watch(
  () => props.files,
  (files) => {
    const ids = folderIds(buildKnowledgeTree(files))
    const next = { ...expanded.value }
    let changed = false
    for (const id of ids) {
      if (!(id in next)) {
        next[id] = props.defaultExpanded
        changed = true
      }
    }
    if (changed) expanded.value = next
    openAncestors(props.selectedPath)
  },
  { immediate: true },
)

watch(
  () => props.selectedPath,
  (path) => openAncestors(path),
)
</script>

<template>
  <div class="knowledge-widget" data-testid="knowledge-widget">
    <div v-if="props.searchable" class="knowledge-search-row">
      <Icon name="search" :size="13" class="knowledge-search-icon" />
      <input
        v-model="query"
        class="input knowledge-filter"
        type="search"
        data-testid="knowledge-search"
        placeholder="搜索文件路径"
        aria-label="搜索知识库文件"
        autocomplete="off"
      />
    </div>

    <ErrorBanner
      v-if="props.error"
      class="knowledge-error"
      message="知识库加载失败，请重试。"
      :hint="props.error"
      :retrying="props.loading"
      :on-retry="props.onRetry"
      test-id="knowledge-error"
    />

    <div v-if="props.loading && !props.files.length" class="knowledge-skeleton" aria-hidden="true" data-testid="knowledge-loading">
      <div v-for="index in 4" :key="index" class="knowledge-skeleton-row" :class="{ short: index === 2 }"></div>
    </div>

    <EmptyState
      v-else-if="!props.files.length && !props.error"
      :title="props.emptyTitle"
      :description="props.emptyDescription"
      data-testid="knowledge-empty"
    />

    <EmptyState
      v-else-if="props.files.length && !filteredFiles.length"
      title="没有匹配的文件"
      description="换个关键词，或清空搜索查看全部知识文件。"
      data-testid="knowledge-empty"
    />

    <div v-else-if="visibleNodes.length" class="knowledge-tree" role="tree" aria-label="知识库文件" data-testid="knowledge-tree">
      <button
        v-for="node in visibleNodes"
        :key="node.id"
        type="button"
        class="knowledge-node"
        :class="{
          folder: node.kind === 'folder',
          selected: node.kind === 'file' && node.path === props.selectedPath,
          'board-file': node.kind === 'file' && fileKind(node.path) === 'board',
        }"
        :data-file-kind="node.kind === 'file' ? fileKind(node.path) : undefined"
        :style="nodeStyle(node)"
        role="treeitem"
        :aria-expanded="node.kind === 'folder' ? isOpen(node) : undefined"
        :aria-selected="node.kind === 'file' ? node.path === props.selectedPath : undefined"
        :data-testid="node.kind === 'folder' ? 'knowledge-folder' : 'knowledge-file-link'"
        :data-file-path="node.kind === 'file' ? node.path : undefined"
        :data-folder-path="node.kind === 'folder' ? node.path : undefined"
        :title="node.kind === 'file' ? node.path : undefined"
        @click="selectNode(node)"
      >
        <template v-if="node.kind === 'folder'">
          <Icon name="chevron-right" :size="12" class="knowledge-chevron" :class="{ open: isOpen(node) }" />
          <Icon name="projects" :size="15" class="knowledge-icon" />
        </template>
        <template v-else>
          <span class="knowledge-chevron-placeholder"></span>
          <span v-if="fileKind(node.path) === 'board'" class="knowledge-board-glyph" aria-hidden="true">▦</span>
          <Icon v-else name="file" :size="15" class="knowledge-icon" />
        </template>
        <span class="knowledge-name">{{ nodeLabel(node) }}</span>
        <span v-if="node.kind === 'file' && fileKind(node.path) === 'board'" class="knowledge-kind">白板</span>
        <span v-if="node.kind === 'folder' && node.meta" class="knowledge-meta">{{ node.meta }}</span>
      </button>
    </div>
  </div>
</template>

<style scoped>
.knowledge-widget {
  min-width: 0;
}
.knowledge-search-row {
  position: relative;
  display: flex;
  align-items: center;
}
.knowledge-search-icon {
  position: absolute;
  left: var(--space-2-5);
  color: var(--muted);
  pointer-events: none;
}
.knowledge-filter {
  width: 100%;
  padding-left: calc(var(--space-2-5) + 19px);
  font-size: 11.5px;
}
.knowledge-error {
  margin-bottom: var(--space-3);
}
.knowledge-skeleton {
  display: grid;
  gap: var(--space-2);
  margin-top: var(--space-2);
}
.knowledge-skeleton-row {
  height: 26px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: knowledge-pulse 1.3s ease-in-out infinite;
}
.knowledge-skeleton-row.short {
  width: 62%;
}
@keyframes knowledge-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
.knowledge-board-glyph {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 15px;
  height: 15px;
  font-size: 13px;
  line-height: 1;
  color: var(--copper-ink);
  flex: 0 0 auto;
}
.knowledge-kind {
  flex: 0 0 auto;
  padding: 0 4px;
  border: 1px solid color-mix(in srgb, var(--copper) 35%, var(--hair));
  border-radius: 4px;
  font-size: 9px;
  line-height: 1.5;
  color: var(--copper-ink);
}
@media (prefers-reduced-motion: reduce) {
  .knowledge-skeleton-row {
    animation: none;
  }
}
</style>
