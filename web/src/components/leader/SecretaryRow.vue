<script setup lang="ts">
import { computed } from 'vue'
import type { LeaderPresence } from '../../lib/leader'
import type { SecretaryView } from '../../lib/leaderView'
import AgentRow from './AgentRow.vue'

const props = defineProps<{
  secretary: SecretaryView | null
  presence: LeaderPresence
  latestText?: string
  unread?: boolean
  active?: boolean
  loading?: boolean
  nodeLabel?: string
  nodeTone?: 'ok' | 'warn' | 'bad' | 'muted'
  nodeTitle?: string
  onClick: () => void
  onCreate?: () => void
}>()

const isUnread = computed(() => props.unread ?? (props.secretary?.unreadCount ?? 0) > 0)
</script>

<template>
  <div class="secretary-pin">
    <AgentRow
      v-if="props.secretary"
      data-testid="secretary-row"
      :data-agent-id="props.secretary.id"
      :data-presence="props.presence"
      :data-unread="isUnread ? 'true' : undefined"
      :name="props.secretary.name"
      slug="secretary"
      seed="secretary"
      :runtime="props.secretary.runtime"
      :node-label="props.nodeLabel"
      :node-tone="props.nodeTone"
      :node-title="props.nodeTitle"
      :presence="props.presence"
      :latest-text="props.latestText || '还没有消息'"
      :unread="isUnread"
      unread-label="Secretary 有未读消息"
      unread-test-id="secretary-unread"
      :active="props.active"
      :on-click="props.onClick"
    />
    <div v-else-if="props.loading" class="secretary-missing" aria-hidden="true">
      <span class="secretary-missing-title">正在加载 Secretary…</span>
    </div>
    <div v-else class="secretary-missing" data-testid="secretary-missing">
      <span class="secretary-missing-title">还没有秘书</span>
      <button
        type="button"
        class="secretary-missing-create"
        data-testid="secretary-create"
        @click="props.onCreate?.()"
      >创建秘书</button>
    </div>
  </div>
</template>

<style scoped>
.secretary-missing {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  min-height: 56px;
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--hair);
  font-size: 11px;
  color: var(--muted);
}
.secretary-missing-title { font-size: 12px; color: var(--ink-2); }
.secretary-missing-create {
  border: 1px solid var(--hair-strong);
  border-radius: 5px;
  background: var(--sheet);
  color: var(--ink);
  font-size: 11px;
  padding: var(--space-1) var(--space-2);
  cursor: pointer;
}
.secretary-missing-create:hover { background: var(--sheet-2); }
</style>
