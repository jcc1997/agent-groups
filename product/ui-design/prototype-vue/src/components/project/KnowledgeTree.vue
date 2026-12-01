<script setup lang="ts">
import { ref } from 'vue'
import Icon from '../Icon.vue'
import { knowledgeTree, type KnowledgeNode } from '../../lib/knowledge'

const props = defineProps<{
  selectedId?: string
  onSelectFile: (id: string) => void
}>()

const expanded = ref<Record<string, boolean>>({ docs: true, requirements: true })
const byId = new Map(knowledgeTree.map((item) => [item.id, item]))

function ancestorsExpanded(item: KnowledgeNode): boolean {
  let parentId = item.parent
  while (parentId) {
    if (!expanded.value[parentId]) return false
    parentId = byId.get(parentId)?.parent
  }
  return true
}

function collapseDescendants(id: string) {
  for (const item of knowledgeTree) {
    if (item.parent === id) {
      expanded.value[item.id] = false
      collapseDescendants(item.id)
    }
  }
}

function toggle(item: KnowledgeNode) {
  if (expanded.value[item.id]) {
    expanded.value[item.id] = false
    collapseDescendants(item.id)
  } else {
    expanded.value[item.id] = true
  }
}
function selectFile(item: KnowledgeNode) {
  if (item.type === 'file') props.onSelectFile(item.id)
}
function visible(item: KnowledgeNode) {
  return ancestorsExpanded(item)
}
</script>

<template>
  <div class="knowledge-tree">
    <button
      v-for="item in knowledgeTree.filter(visible)"
      :key="item.id"
      type="button"
      class="knowledge-node"
      :class="{ folder: item.type === 'folder', selected: props.selectedId === item.id }"
      :style="{
        paddingLeft: `calc(var(--space-2) + ${item.depth} * var(--space-5))`,
        '--knowledge-line-left': `calc(var(--space-2) + ${item.depth} * var(--space-5) + var(--space-4-5))`,
      }"
      :aria-expanded="item.type === 'folder' ? Boolean(expanded[item.id]) : undefined"
      @click="item.type === 'folder' ? toggle(item) : selectFile(item)"
    >
      <Icon
        v-if="item.type === 'folder'"
        name="chevron-right"
        :size="12"
        class="knowledge-chevron"
        :class="{ open: expanded[item.id] }"
      />
      <span v-else class="knowledge-chevron-placeholder"></span>
      <Icon :name="item.type === 'folder' ? 'projects' : 'file'" :size="15" class="knowledge-icon" />
      <span class="knowledge-name">{{ item.name }}</span>
      <span v-if="item.meta" class="knowledge-meta">{{ item.meta }}</span>
    </button>
  </div>
</template>
