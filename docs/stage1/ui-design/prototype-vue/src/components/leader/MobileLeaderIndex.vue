<script setup lang="ts">
import type { Leader, Secretary } from '../../types'
import { hasUnreadMessage, leaderLastMessage, leaderPresence, leaderTag } from '../../lib/leader'
import { nodeById, nodeStatusMetaOf } from '../../lib/nodes'
import Avatar from '../ui/Avatar.vue'
import ListRow from '../ui/ListRow.vue'
import Tag from '../ui/Tag.vue'
import SecretaryRow from './SecretaryRow.vue'

const props = defineProps<{
  leaders: Leader[]
  secretary: Secretary
  secretaryUnread?: boolean
  secretarySite?: string
  activeId?: string
  onSelect: (leader: Leader) => void
  onSelectSecretary: () => void
}>()

function nodeLabel(leader: Leader): string {
  return nodeById(leader.nodeId)?.name ?? '未分配'
}
function nodeTone(leader: Leader): string {
  const node = nodeById(leader.nodeId)
  return node ? nodeStatusMetaOf(node.status).tone : 'muted'
}
function nodeTitle(leader: Leader): string {
  const node = nodeById(leader.nodeId)
  return node ? `执行节点：${node.name} · ${nodeStatusMetaOf(node.status).label}` : '执行节点：未分配'
}
</script>

<template>
  <div class="mobile-leader-index leader-index leader-index-inner">
    <SecretaryRow
      :secretary="props.secretary"
      :unread="props.secretaryUnread"
      :site="props.secretarySite"
      :active="props.activeId === 'secretary'"
      :on-click="props.onSelectSecretary"
    />
    <div class="index-head">
      <span>Leaders</span><span>{{ String(props.leaders.length).padStart(2, '0') }}</span>
    </div>
    <ListRow
      v-for="item in props.leaders"
      :key="item.id"
      variant="leader"
      :active="item.id === props.activeId"
      :on-click="() => props.onSelect(item)"
    >
      <template #leading>
        <span class="leader-avatar-wrap">
          <Avatar :name="item.name" :seed="item.id" />
          <span v-if="hasUnreadMessage(item)" class="unread-badge" title="有未读消息" aria-label="有未读消息"></span>
        </span>
      </template>
      <span class="leader-copy">
        <span class="leader-top">
          <span class="leader-name">{{ item.name }}</span>
          <Tag v-if="leaderTag(item)">{{ leaderTag(item) }}</Tag>
          <span class="leader-presence" :class="leaderPresence(item)">
            <span class="dot" :class="leaderPresence(item) === 'idle' ? 'idle' : 'busy'"></span>{{ leaderPresence(item) }}
          </span>
        </span>
        <span class="leader-subline">
          <span class="leader-slug mono">{{ item.slug }}</span>
          <span class="leader-sep" aria-hidden="true">·</span>
          <span class="leader-runtime mono">{{ item.runtime }}</span>
          <span class="leader-sep" aria-hidden="true">·</span>
          <span class="leader-node mono" :class="'tone-' + nodeTone(item)" :title="nodeTitle(item)">{{ nodeLabel(item) }}</span>
        </span>
        <span class="leader-desc" :title="leaderLastMessage(item)">{{ leaderLastMessage(item) }}</span>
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
