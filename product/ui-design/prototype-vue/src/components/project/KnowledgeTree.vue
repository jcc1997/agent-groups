<script setup lang="ts">
import { ref } from 'vue'
import Icon from '../Icon.vue'

interface KnowledgeItem {
  id: string
  name: string
  type: 'folder' | 'file'
  depth: number
  meta?: string
  parent?: string
}

const items: KnowledgeItem[] = [
  { id: 'docs', name: 'docs', type: 'folder', depth: 0 },
  { id: 'readme', name: 'README.md', type: 'file', depth: 1, parent: 'docs', meta: '项目说明与运行方式' },
  { id: 'decisions', name: '决策记录.md', type: 'file', depth: 1, parent: 'docs', meta: '预算/导入相关决策' },
  { id: 'requirements', name: 'requirements', type: 'folder', depth: 1, parent: 'docs' },
  { id: 'r2', name: 'R2-预算与月报.md', type: 'file', depth: 2, parent: 'requirements' },
  { id: 'r3', name: 'R3-家庭共享.md', type: 'file', depth: 2, parent: 'requirements' },
  { id: 'data', name: 'data', type: 'folder', depth: 0 },
  { id: 'import-map', name: '导入字段映射.csv', type: 'file', depth: 1, parent: 'data' },
  { id: 'acceptance', name: 'acceptance', type: 'folder', depth: 0 },
  { id: 'qa-report', name: 'R2-QA报告.pdf', type: 'file', depth: 1, parent: 'acceptance' },
]

const expanded = ref<Record<string, boolean>>({ docs: true, requirements: true })
const selected = ref('')

function toggle(item: KnowledgeItem) {
  expanded.value[item.id] = !expanded.value[item.id]
}
function selectFile(item: KnowledgeItem) {
  if (item.type === 'file') selected.value = item.id
}
function visible(item: KnowledgeItem) {
  return !item.parent || (expanded.value[item.parent] && (item.depth < 2 || expanded.value['requirements']))
}
</script>

<template>
  <div class="knowledge-tree">
    <button
      v-for="item in items.filter(visible)"
      :key="item.id"
      type="button"
      class="knowledge-node"
      :class="{ folder: item.type === 'folder', selected: selected === item.id }"
      :style="{ paddingLeft: `calc(var(--space-2) + ${item.depth} * var(--space-5))` }"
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
