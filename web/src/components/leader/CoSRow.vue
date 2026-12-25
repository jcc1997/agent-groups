<script setup lang="ts">
import { computed } from 'vue'
import type { LeaderPresence } from '../../lib/leader'
import type { CoSView } from '../../lib/leaderView'
import Skeleton from '../ui/Skeleton.vue'
import AgentRow from './AgentRow.vue'

const props = defineProps<{
  cos: CoSView | null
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

const isUnread = computed(() => props.unread ?? (props.cos?.unreadCount ?? 0) > 0)
</script>

<template>
  <div class="cos-pin">
    <AgentRow
      v-if="props.cos"
      data-testid="cos-row"
      :data-agent-id="props.cos.id"
      :data-presence="props.presence"
      :data-unread="isUnread ? 'true' : undefined"
      :name="props.cos.name"
      slug="cos"
      seed="cos"
      :runtime="props.cos.runtime"
      :node-label="props.nodeLabel"
      :node-tone="props.nodeTone"
      :node-title="props.nodeTitle"
      :presence="props.presence"
      :latest-text="props.latestText || '还没有消息'"
      :unread="isUnread"
      unread-label="CoS 有未读消息"
      unread-test-id="cos-unread"
      :active="props.active"
      :on-click="props.onClick"
    />
    <div v-else-if="props.loading" class="cos-missing cos-loading">
      <Skeleton variant="row" :count="1" test-id="cos-row-loading" />
    </div>
    <div v-else class="cos-missing" data-testid="cos-missing">
      <span class="cos-missing-title">还没有 CoS</span>
      <button
        type="button"
        class="cos-missing-create"
        data-testid="cos-create"
        @click="props.onCreate?.()"
      >创建 CoS</button>
    </div>
  </div>
</template>

<style scoped>
.cos-missing {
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
.cos-missing-title { font-size: 12px; color: var(--ink-2); }
.cos-loading { padding: 0 var(--space-3); }
.cos-missing-create {
  border: 1px solid var(--hair-strong);
  border-radius: 5px;
  background: var(--sheet);
  color: var(--ink);
  font-size: 11px;
  padding: var(--space-1) var(--space-2);
  cursor: pointer;
}
.cos-missing-create:hover { background: var(--sheet-2); }
</style>
