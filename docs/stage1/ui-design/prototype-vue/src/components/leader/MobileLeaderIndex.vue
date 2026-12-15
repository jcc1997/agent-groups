<script setup lang="ts">
import type { Leader, Secretary } from '../../types'
import { hasUnreadMessage, leaderLastMessage, leaderLatestTag, leaderPresence } from '../../lib/leader'
import AgentRow from './AgentRow.vue'
import SecretaryRow from './SecretaryRow.vue'

const props = defineProps<{
  leaders: Leader[]
  leaderSites: Record<string, string>
  secretary: Secretary
  secretaryUnread?: boolean
  activeId?: string
  onSelect: (leader: Leader) => void
  onSelectSecretary: () => void
}>()

function presence(leader: Leader) {
  return leaderPresence(leader, props.leaderSites[leader.id])
}
</script>

<template>
  <div class="mobile-leader-index leader-index leader-index-inner">
    <SecretaryRow
      :secretary="props.secretary"
      :unread="props.secretaryUnread"
      :active="props.activeId === 'secretary'"
      :on-click="props.onSelectSecretary"
    />
    <div class="index-head">
      <span>Leaders</span><span>{{ String(props.leaders.length).padStart(2, '0') }}</span>
    </div>
    <div v-if="!props.leaders.length" class="leader-empty">还没有 leader。用右上角「＋ 创建 leader」开始。</div>
    <AgentRow
      v-for="item in props.leaders"
      :key="item.id"
      :name="item.name"
      :slug="item.slug"
      :seed="item.id"
      :runtime="item.runtime"
      :node-id="item.nodeId"
      :presence="presence(item)"
      :latest-text="leaderLastMessage(item)"
      :latest-tag="leaderLatestTag(item)"
      :unread="hasUnreadMessage(item)"
      :active="item.id === props.activeId"
      :on-click="() => props.onSelect(item)"
    />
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
