<script setup lang="ts">
import { computed } from 'vue'
import type { BoardBlock as BoardBlockData } from '../../types'

/**
 * BoardBlock renders one whiteboard block. The board page and its
 * discussion sidebar are layout concerns of BoardWorkspace; this component
 * only owns block-level markup + the small Markdown subset stored in
 * `block.text` (heading / paragraph / list / table / diagram).
 */
const props = defineProps<{
  block: BoardBlockData
}>()

const listItems = computed(() => {
  return props.block.text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) => line.replace(/^\s*(?:[-*•]|\d+[.)])\s*/, ''))
})

const tableRows = computed(() => {
  const rows = props.block.text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) =>
      line
        .replace(/^\||\|$/g, '')
        .split('|')
        .map((cell) => cell.trim()),
    )
  const isDivider = (cells: string[]) =>
    cells.length > 0 && cells.every((cell) => /^:?-{2,}:?$/.test(cell))

  const [head, ...body] = rows
  if (!head) return []
  return [head, ...body.filter((cells) => !isDivider(cells))]
})

const diagramNodes = computed(() => {
  return props.block.text
    .split(/\s*(?:→|->)\s*/)
    .map((node) => node.trim())
    .filter(Boolean)
})
</script>

<template>
  <div class="board-block" :data-block="props.block.id" :data-kind="props.block.type">
    <h2 v-if="props.block.type === 'heading'" class="board-h2">{{ props.block.text }}</h2>
    <p v-else-if="props.block.type === 'paragraph'" class="board-p">{{ props.block.text }}</p>
    <ul v-else-if="props.block.type === 'list'" class="board-ul">
      <li v-for="(line, i) in listItems" :key="i" class="board-li">{{ line }}</li>
    </ul>
    <div v-else-if="props.block.type === 'table'" class="board-table-wrap">
      <table v-if="tableRows.length" class="board-table">
        <thead>
          <tr>
            <th v-for="(cell, i) in tableRows[0]" :key="i">{{ cell }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, i) in tableRows.slice(1)" :key="i">
            <td v-for="(cell, j) in row" :key="j">{{ cell }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="board-p">{{ props.block.text }}</p>
    </div>
    <div v-else-if="props.block.type === 'diagram'" class="board-diagram">
      <template v-for="(node, i) in diagramNodes" :key="i">
        <span v-if="i" class="board-arrow" aria-hidden="true">→</span>
        <span class="board-node">{{ node }}</span>
      </template>
    </div>
    <p v-else class="board-p">{{ props.block.text }}</p>
  </div>
</template>
