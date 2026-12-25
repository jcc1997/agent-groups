<script setup lang="ts">
import type { Leader } from '../../types'
import { hasUnreadMessage, leaderLastMessage, leaderLatestTag, leaderPresence } from '../../lib/leader'
import type { LeaderView, NodeMeta, CoSView } from '../../lib/leaderView'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import Skeleton from '../ui/Skeleton.vue'
import AgentRow from './AgentRow.vue'
import CoSRow from './CoSRow.vue'

const props = defineProps<{
  leaders: Leader[]
  leaderSites: Record<string, string>
  cos: CoSView | null
  cosUnread?: boolean
  cosPresence?: 'idle' | 'working' | 'meeting' | 'stopped'
  cosLatestText?: string
  cosNode?: NodeMeta
  cosLoading?: boolean
  /** First load: show skeleton rows instead of the empty state. */
  loading?: boolean
  activeId: string
  /** Show soft-archived leaders in the list (toggle in the list header). */
  showArchived?: boolean
  archivedCount?: number
  onToggleArchived?: () => void
  onSelect: (leader: Leader) => void
  onSelectCoS: () => void
  onCreateCoS?: () => void
  /** Optional action from the empty list state ("＋ 创建 leader"). */
  onCreate?: () => void
  onClickIndex: (event: MouseEvent) => void
  onFocusList: (event: FocusEvent) => void
  onPointerDown: () => void
}>()

function presence(leader: Leader) {
  return leaderPresence(leader.status, props.leaderSites[leader.id])
}

function viewOf(leader: Leader): Partial<LeaderView> {
  return leader as LeaderView
}

/** The archived badge belongs to the filtered Leader list; other indexes keep their rows unchanged. */
function archivedOf(leader: Leader): boolean {
  return props.showArchived === true && viewOf(leader).archived === true
}
</script>

<template>
  <div
    class="leader-index-inner"
    data-testid="leader-index"
    tabindex="0"
    @focusin="props.onFocusList"
    @click="props.onClickIndex"
    @pointerdown="props.onPointerDown"
  >
    <CoSRow
      :cos="props.cos"
      :presence="props.cosPresence || 'idle'"
      :latest-text="props.cosLatestText"
      :unread="props.cosUnread"
      :active="props.activeId === 'cos'"
      :loading="props.cosLoading"
      :node-label="props.cosNode?.label"
      :node-tone="props.cosNode?.tone"
      :node-title="props.cosNode?.title"
      :on-click="props.onSelectCoS"
      :on-create="props.onCreateCoS"
    />
    <div class="index-head">
      <span>Leaders</span>
      <span class="index-head-right">
        <button
          v-if="(props.archivedCount ?? 0) > 0"
          type="button"
          class="archived-toggle"
          :class="{ 'is-on': props.showArchived }"
          :aria-pressed="props.showArchived ? 'true' : 'false'"
          data-testid="leader-toggle-archived"
          @click.stop="props.onToggleArchived?.()"
          @pointerdown.stop
        >{{ props.showArchived ? '隐藏已归档' : `显示已归档 (${props.archivedCount})` }}</button>
        <span>{{ String(props.leaders.length).padStart(2, '0') }}</span>
      </span>
    </div>
    <Skeleton
      v-if="props.loading && !props.leaders.length"
      variant="row"
      :count="3"
      class="leader-list-skeleton"
      test-id="leader-index-loading"
    />
    <EmptyState
      v-else-if="!props.leaders.length"
      class="leader-empty"
      data-testid="leader-empty"
      :title="(props.archivedCount ?? 0) > 0 ? '没有活跃的 leader' : '还没有 leader'"
      :description="
        (props.archivedCount ?? 0) > 0
          ? '点上方「显示已归档」查看已归档项。'
          : 'Leader 负责接住目标、组织 niuma 交付。点右上角「＋ 创建 leader」开始。'
      "
    >
      <Button
        v-if="(props.archivedCount ?? 0) === 0 && props.onCreate"
        size="sm"
        variant="solid"
        data-testid="leader-empty-create"
        :on-click="props.onCreate"
      >＋ 创建 leader</Button>
    </EmptyState>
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
      :archived="archivedOf(item)"
      :unread="hasUnreadMessage(item)"
      unread-test-id="leader-unread"
      unread-label="有未读消息"
      :active="item.id === props.activeId"
      :on-click="() => props.onSelect(item)"
    />
  </div>
</template>

<style scoped>
.index-head-right { display: inline-flex; align-items: center; gap: var(--space-2); }
.leader-list-skeleton { padding: var(--space-2) 0; }
.archived-toggle {
  border: 1px solid var(--hair);
  border-radius: 3px;
  background: none;
  color: var(--muted);
  font-family: var(--mono);
  font-size: 8.5px;
  letter-spacing: .06em;
  line-height: 1.6;
  padding: 0 var(--space-1);
  cursor: pointer;
}
.archived-toggle:hover { color: var(--ink-2); border-color: var(--muted); }
.archived-toggle.is-on { color: var(--copper); border-color: currentColor; }
</style>
