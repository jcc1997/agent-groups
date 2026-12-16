<script setup lang="ts">
import type { Leader } from '../../types'
import { hasUnreadMessage, leaderLastMessage, leaderLatestTag, leaderPresence } from '../../lib/leader'
import type { LeaderView, NodeMeta, SecretaryView } from '../../lib/leaderView'
import AgentRow from './AgentRow.vue'
import SecretaryRow from './SecretaryRow.vue'

const props = defineProps<{
  leaders: Leader[]
  leaderSites: Record<string, string>
  secretary: SecretaryView | null
  secretaryUnread?: boolean
  secretaryPresence?: 'idle' | 'working' | 'meeting' | 'stopped'
  secretaryLatestText?: string
  secretaryNode?: NodeMeta
  secretaryLoading?: boolean
  activeId?: string
  onSelect: (leader: Leader) => void
  onSelectSecretary: () => void
  onCreateSecretary?: () => void
}>()

function presence(leader: Leader) {
  return leaderPresence(leader.status, props.leaderSites[leader.id])
}

function viewOf(leader: Leader): Partial<LeaderView> {
  return leader as LeaderView
}
</script>

<template>
  <div class="mobile-leader-index leader-index leader-index-inner" data-testid="leader-index">
    <SecretaryRow
      :secretary="props.secretary"
      :presence="props.secretaryPresence || 'idle'"
      :latest-text="props.secretaryLatestText"
      :unread="props.secretaryUnread"
      :active="props.activeId === 'secretary'"
      :loading="props.secretaryLoading"
      :node-label="props.secretaryNode?.label"
      :node-tone="props.secretaryNode?.tone"
      :node-title="props.secretaryNode?.title"
      :on-click="props.onSelectSecretary"
      :on-create="props.onCreateSecretary"
    />
    <div class="index-head">
      <span>Leaders</span><span>{{ String(props.leaders.length).padStart(2, '0') }}</span>
    </div>
    <div v-if="!props.leaders.length" class="leader-empty">还没有 leader。用右上角「＋ 创建 leader」开始。</div>
    <AgentRow
      v-for="item in props.leaders"
      :key="item.id"
      data-testid="leader-row"
      :data-agent-id="item.id"
      :data-agent-slug="item.id"
      :data-presence="presence(item)"
      :data-unread="hasUnreadMessage(item) ? 'true' : undefined"
      :name="item.name"
      :slug="item.slug"
      :seed="item.id"
      :runtime="item.runtime"
      :node-label="viewOf(item).nodeLabel || item.nodeId || '未分配'"
      :node-tone="viewOf(item).nodeTone || 'muted'"
      :node-title="viewOf(item).nodeTitle"
      :presence="presence(item)"
      :latest-text="leaderLastMessage(item)"
      :latest-tag="leaderLatestTag(item)"
      :unread="hasUnreadMessage(item)"
      unread-test-id="leader-unread"
      unread-label="有未读消息"
      :active="item.id === props.activeId"
      :on-click="() => props.onSelect(item)"
    />
  </div>
</template>

<style scoped>
/* Touch list: rows are separated by a hairline and never depend on hover. */
.mobile-leader-index :deep(.leader-row) {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr);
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
