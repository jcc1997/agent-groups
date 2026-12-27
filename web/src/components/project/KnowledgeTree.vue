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
 * Rendered as a tinted, bordered tree container so folder depth, group rows,
 * connecting guides and the selected file are easy to scan. The data comes
 * from the real flat list returned by `GET /projects/{id}/knowledge/tree`;
 * folders are derived from path segments and the search text is owned by the
 * knowledge browser bar above the tree.
 */
const props = withDefaults(
  defineProps<{
    files: KnowledgeFile[]
    selectedPath?: string
    loading?: boolean
    error?: string
    query?: string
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
    query: '',
    defaultExpanded: true,
    emptyTitle: '还没有知识文件',
    emptyDescription: '知识库用来放项目文档；在项目里保存文档或让 Leader 整理后会出现在这里。',
  },
)

const expanded = ref<Record<string, boolean>>({})

const searching = computed(() => props.query.trim().length > 0)
const filteredFiles = computed(() => filterKnowledgeFiles(props.files, props.query))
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

const ROOT_ID = 'dir:'
const ROOT_NODE: KnowledgeTreeNode = {
  id: ROOT_ID,
  kind: 'folder',
  name: '根目录',
  path: '',
  depth: 0,
  children: [],
}

/** Every project tree hangs off an explicit expandable 根目录 folder. */
const visibleNodes = computed<KnowledgeTreeNode[]>(() => {
  if (!filteredFiles.value.length) return []
  const root: KnowledgeTreeNode = {
    ...ROOT_NODE,
    meta: `${filteredFiles.value.length} 个文件`,
  }
  if (!isOpen(root)) return [root]
  return [root, ...flattenKnowledgeTree(tree.value, isOpen)]
})

const TREE_INDENT = 10
const TREE_DEPTH_STEP = 18
const TREE_ICON_SIZE = 15

function displayDepth(node: KnowledgeTreeNode): number {
  return node.id === ROOT_ID ? 0 : node.depth + 1
}

function indentForDepth(depth: number): number {
  return TREE_INDENT + depth * TREE_DEPTH_STEP
}

/** 199: guide x for a folder at `level` (display depth), at its icon centre. */
function guideLeftForLevel(level: number): number {
  return indentForDepth(level) + TREE_ICON_SIZE / 2
}

/** One guide per ancestor level so nested trees keep continuous aligned rails. */
function ancestorLevels(node: KnowledgeTreeNode): number[] {
  return Array.from({ length: displayDepth(node) }, (_, level) => level)
}

function nodeStyle(node: KnowledgeTreeNode): Record<string, string> {
  const depth = displayDepth(node)
  const style: Record<string, string> = {
    paddingLeft: `${indentForDepth(depth)}px`,
  }
  if (depth > 0) {
    style['--knowledge-guide-left'] = `${guideLeftForLevel(depth - 1)}px`
  }
  return style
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
    <div class="knowledge-tree-panel" data-testid="knowledge-tree-container">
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
            'root-folder': node.id === ROOT_ID,
            nested: displayDepth(node) > 0,
            selected: node.kind === 'file' && node.path === props.selectedPath,
            'board-file': node.kind === 'file' && fileKind(node.path) === 'board',
          }"
          :data-file-kind="node.kind === 'file' ? fileKind(node.path) : undefined"
          :data-depth="displayDepth(node)"
          :style="nodeStyle(node)"
          role="treeitem"
          :aria-expanded="node.kind === 'folder' ? isOpen(node) : undefined"
          :aria-selected="node.kind === 'file' ? node.path === props.selectedPath : undefined"
          :data-testid="node.id === ROOT_ID ? 'knowledge-root' : node.kind === 'folder' ? 'knowledge-folder' : 'knowledge-file-link'"
          :data-file-path="node.kind === 'file' ? node.path : undefined"
          :data-folder-path="node.kind === 'folder' && node.id !== ROOT_ID ? node.path : undefined"
          :data-root="node.id === ROOT_ID ? 'true' : undefined"
          :title="node.kind === 'file' ? node.path : node.id === ROOT_ID ? '根目录' : undefined"
          @click="selectNode(node)"
        >
          <span
            v-for="level in ancestorLevels(node)"
            :key="level"
            class="knowledge-guide"
            :style="{ left: `${guideLeftForLevel(level)}px` }"
            aria-hidden="true"
          ></span>
          <template v-if="node.kind === 'folder'">
            <Icon
              :name="isOpen(node) ? 'folder-open' : 'folder'"
              :size="15"
              class="knowledge-icon knowledge-folder-icon"
            />
          </template>
          <template v-else>
            <span v-if="fileKind(node.path) === 'board'" class="knowledge-board-glyph" aria-hidden="true">▦</span>
            <Icon v-else name="file" :size="15" class="knowledge-icon" />
          </template>
          <span class="knowledge-name">{{ nodeLabel(node) }}</span>
          <span v-if="node.kind === 'file' && fileKind(node.path) === 'board'" class="knowledge-kind">白板</span>
          <span v-if="node.kind === 'folder' && node.meta" class="knowledge-meta">{{ node.meta }}</span>
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.knowledge-widget {
  min-width: 0;
}
.knowledge-tree-panel {
  position: relative;
  min-width: 0;
  padding: 4px;
  border: 1px solid var(--hair);
  border-radius: 10px;
  background: var(--sheet);
  box-shadow: 0 1px 2px rgba(20, 18, 14, 0.04);
}
.knowledge-tree {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-height: 40px;
  margin-top: 0;
  border-top: 0;
}
.knowledge-node {
  position: relative;
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  min-height: 32px;
  padding-top: 4px;
  padding-bottom: 4px;
  padding-right: var(--space-2);
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--ink-2);
  text-align: left;
  font-size: 12px;
  line-height: 1.35;
  cursor: pointer;
  transition: background 0.12s ease, color 0.12s ease;
}
.knowledge-node::after {
  display: none;
}
.knowledge-node:hover {
  background: var(--sheet-2);
  color: var(--ink);
}
.knowledge-node:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -2px;
}
.knowledge-node.folder {
  color: var(--ink);
  font-weight: 500;
}
/* 184: selected rows use a rounded tinted fill, never a left highlight bar. */
.knowledge-node.selected {
  background: color-mix(in srgb, var(--copper) 12%, var(--sheet));
  color: var(--ink);
  font-weight: 500;
}
/* 199: guides start under the parent folder's icon centre and run through
   every row so nested levels stay continuous; folder-open/folder icons carry
   the open/collapsed state instead of a chevron. */
.knowledge-guide {
  position: absolute;
  top: -1px;
  bottom: -1px;
  width: 1px;
  border-radius: 1px;
  background: var(--hair-strong);
  pointer-events: none;
}
.knowledge-icon {
  flex: 0 0 auto;
  color: var(--copper);
}
.knowledge-node:not(.folder) .knowledge-icon {
  color: var(--muted);
}
.knowledge-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.knowledge-meta {
  margin-left: auto;
  padding-left: var(--space-2);
  color: var(--muted);
  font-family: var(--mono);
  font-size: 8.5px;
  white-space: nowrap;
}
.knowledge-error {
  margin-bottom: var(--space-2);
}
.knowledge-skeleton {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-1);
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
  margin-left: auto;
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
