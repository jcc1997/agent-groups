<script setup lang="ts">
import type { Leader } from '../../types'
import Avatar from '../ui/Avatar.vue'
import ListRow from '../ui/ListRow.vue'
import Tag from '../ui/Tag.vue'

const props = defineProps<{
  leaders: Leader[]
  activeId?: string
  onSelect: (leader: Leader) => void
}>()

function unread(item: Leader) {
  return item.messages.some((m) => m.unread)
}
function approvalPending(item: Leader) {
  return item.messages.some((m) => m.card?.kind === 'approval' && m.card.status === 'pending')
}
function noticeUnread(item: Leader) {
  return item.messages.some((m) => m.card?.kind === 'notice' && m.unread)
}
function tagOf(item: Leader) {
  if (item.pending) return item.pending.type === 'meeting' ? '会议' : '验收'
  if (approvalPending(item)) return '审批'
  if (noticeUnread(item)) return '知会'
  return ''
}
function tagAlert(item: Leader) {
  return approvalPending(item) || noticeUnread(item)
}
function summaryOf(item: Leader) {
  if (item.pending) return item.pending.summary
  const card = item.messages.find((m) => m.card)?.card
  if (card?.kind === 'approval') return card.title
  if (card?.kind === 'notice') return card.text
  return '直接消息'
}
</script>

<template>
  <div class="mobile-leader-index leader-index leader-index-inner">
    <div class="index-head">
      <span>列表</span><span>{{ String(props.leaders.length).padStart(2, '0') }}</span>
    </div>
    <ListRow
      v-for="item in props.leaders"
      :key="item.id"
      variant="leader"
      :active="item.id === props.activeId"
      :on-click="() => props.onSelect(item)"
    >
      <template #leading><Avatar :name="item.name" :seed="item.id" /></template>
      <span class="leader-top">
        <span class="leader-name">{{ item.name }}</span>
        <span v-if="unread(item)" class="unread-dot"></span>
        <Tag v-if="tagOf(item)" :alert="tagAlert(item)">{{ tagOf(item) }}</Tag>
      </span>
      <span class="leader-desc">{{ summaryOf(item) }}</span>
      <span class="leader-meta">
        {{ item.runtime }} · <span class="dot" :class="item.status"></span>{{ item.status }}
      </span>
    </ListRow>
  </div>
</template>

<style scoped>
/* Touch list: rows are separated by a hairline and never depend on hover. */
.mobile-leader-index :deep(.leader-row) {
  display: grid;
  grid-template-columns: 30px minmax(0, 1fr);
  align-items: center;
  height: auto;
  padding: var(--space-3-5) var(--space-2) var(--space-3-5) var(--space-3);
  border-bottom: 1px solid var(--hair);
  border-radius: 0;
  background: transparent;
  -webkit-tap-highlight-color: transparent;
}
.mobile-leader-index :deep(.leader-row:last-child) {
  border-bottom: 0;
}
.mobile-leader-index :deep(.leader-row:hover) {
  background: transparent;
}
.mobile-leader-index :deep(.leader-row:active) {
  background: var(--sheet-2);
}
</style>
