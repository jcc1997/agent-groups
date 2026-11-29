<script setup lang="ts">
import { computed } from 'vue'
import PageHeader from '../ui/PageHeader.vue'
import Tabs from '../ui/Tabs.vue'
import BoardBlock from '../domain/BoardBlock.vue'
import { boardPages } from '../../data'

const props = defineProps<{
  pageId: string
  onPageChange: (id: string) => void
}>()

const page = computed(() => boardPages.find((p) => p.id === props.pageId) || boardPages[0])
const pageTabs = computed(() => boardPages.map((p) => ({ id: p.id, label: p.title })))
</script>

<template>
  <section class="board-content" aria-label="需求白板">
    <PageHeader variant="board" kicker="需求决议白板" title="支付对账" sub="所有会议共用 · 当前最新结论" />
    <Tabs class="ui-page-tabs" :items="pageTabs" :model-value="props.pageId" :on-select="props.onPageChange" />
    <div class="board-blocks" role="document" aria-label="白板正文">
      <BoardBlock v-for="block in page.blocks" :key="block.id" :block="block" />
    </div>
  </section>
</template>
