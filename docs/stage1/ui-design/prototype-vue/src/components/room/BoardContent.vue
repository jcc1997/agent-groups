<script setup lang="ts">
import { computed, ref } from 'vue'
import { useClipboard, useEventListener } from '@vueuse/core'
import PageHeader from '../ui/PageHeader.vue'
import Tabs from '../ui/Tabs.vue'
import Icon from '../Icon.vue'
import BoardBlock from '../domain/BoardBlock.vue'
import { boardPages } from '../../data'
import type { BoardBlock as BoardBlockData } from '../../types'

const props = defineProps<{
  pageId: string
  onPageChange: (id: string) => void
  title?: string
  readonly?: boolean
}>()

const page = computed(() => boardPages.find((p) => p.id === props.pageId) || boardPages[0])
const pageTabs = computed(() => boardPages.map((p) => ({ id: p.id, label: p.title })))
const blocksByPage = ref<Record<string, BoardBlockData[]>>(
  Object.fromEntries(boardPages.map((p) => [p.id, p.blocks.map((block) => ({ ...block }))])),
)
const blocks = computed(() => blocksByPage.value[page.value.id] || [])
const draggingId = ref('')
const dropTargetId = ref('')
const dragOffset = ref(0)
let dragStartY = 0
const copiedId = ref('')
const { copy } = useClipboard()

function finishDrag() {
  const list = blocksByPage.value[page.value.id]
  if (!list || !draggingId.value || !dropTargetId.value || draggingId.value === dropTargetId.value) {
    draggingId.value = ''
    dropTargetId.value = ''
    document.body.style.userSelect = ''
    dragOffset.value = 0
    return
  }
  const [moved] = list.splice(list.findIndex((block) => block.id === draggingId.value), 1)
  const targetIndex = list.findIndex((block) => block.id === dropTargetId.value)
  list.splice(targetIndex < 0 ? list.length : targetIndex, 0, moved)
  draggingId.value = ''
  dropTargetId.value = ''
  dragOffset.value = 0
  document.body.style.userSelect = ''
}
function startDrag(block: BoardBlockData, event: PointerEvent) {
  if (props.readonly) return
  if (event.pointerType === 'mouse' && event.button !== 0) return
  event.preventDefault()
  draggingId.value = block.id
  dropTargetId.value = ''
  dragOffset.value = 0
  dragStartY = event.clientY
  document.body.style.userSelect = 'none'
  ;(event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId)
}
function onPointerMove(event: PointerEvent) {
  if (!draggingId.value) return
  dragOffset.value = event.clientY - dragStartY
  const rows = [...document.querySelectorAll<HTMLElement>('.board-node-row')]
  const target = rows.find((row) => {
    if (row.dataset.nodeId === draggingId.value) return false
    const rect = row.getBoundingClientRect()
    return event.clientY >= rect.top && event.clientY <= rect.bottom
  })
  if (target?.dataset.nodeId) dropTargetId.value = target.dataset.nodeId
}
useEventListener(window, 'pointermove', onPointerMove, { passive: true })
useEventListener(window, 'pointerup', finishDrag)
useEventListener(window, 'pointercancel', finishDrag)

async function copyReference(block: BoardBlockData) {
  const reference = `[[白板#${page.value.id}#^${block.id}]]`.trim()
  try {
    await copy(reference)
    copiedId.value = block.id
    window.setTimeout(() => { copiedId.value = '' }, 1200)
  } catch {
    copiedId.value = ''
  }
}
</script>

<template>
  <section class="board-content" aria-label="需求白板">
    <PageHeader variant="board" :title="props.title || '支付对账'" />
    <Tabs class="ui-page-tabs" :items="pageTabs" :model-value="props.pageId" :on-select="props.onPageChange" />
    <div class="board-blocks" role="document" aria-label="白板正文">
      <div
        v-for="block in blocks"
        :key="block.id"
        class="board-node-row"
        :class="{ 'is-copied': copiedId === block.id, 'is-dragging': draggingId === block.id, 'is-drop-target': dropTargetId === block.id }"
        :style="draggingId === block.id ? { transform: `translateY(${dragOffset}px)` } : undefined"
        :data-node-id="block.id"
      >
        <div v-if="!props.readonly" class="board-node-gutter">
          <button
            type="button"
            class="board-node-handle"
            title="拖拽排序"
            aria-label="拖拽排序"
            @pointerdown="(event) => startDrag(block, event)"
          ><Icon name="grip" :size="14" /></button>
          <button
            type="button"
            class="board-node-copy"
            title="复制节点引用"
            aria-label="复制节点引用"
            @click="copyReference(block)"
          ><Icon name="link" :size="14" /></button>
        </div>
        <BoardBlock :block="block" />
        <span v-if="copiedId === block.id" class="board-node-copied">已复制引用</span>
      </div>
    </div>
  </section>
</template>
