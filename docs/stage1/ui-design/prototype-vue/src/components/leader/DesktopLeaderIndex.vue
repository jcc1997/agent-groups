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
  activeId: string
  onSelect: (leader: Leader) => void
  onSelectSecretary: () => void
  onClickIndex: (event: MouseEvent) => void
  onFocusList: (event: FocusEvent) => void
  onPointerDown: () => void
  rail?: boolean
}>()

function presence(leader: Leader) {
  return leaderPresence(leader, props.leaderSites[leader.id])
}
</script>

<template>
  <div class="leader-index-inner" tabindex="0" @focusin="props.onFocusList" @click="props.onClickIndex" @pointerdown="props.onPointerDown">
    <SecretaryRow
      :secretary="props.secretary"
      :unread="props.secretaryUnread"
      :active="props.activeId === 'secretary'"
      :on-click="props.onSelectSecretary"
    />
    <div v-if="!props.rail" class="index-head">
      <span>Leaders</span><span>{{ String(props.leaders.length).padStart(2, '0') }}</span>
    </div>
    <div v-else class="index-rail-divider" aria-hidden="true"></div>
    <div v-if="!props.leaders.length && !props.rail" class="leader-empty">还没有 leader。用右上角「＋ 创建 leader」开始。</div>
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
