<script setup lang="ts">
import { computed } from 'vue'
import type { LeaderPresence } from '../../lib/leader'
import { nodeById, nodeStatusMetaOf } from '../../lib/nodes'
import Avatar from '../ui/Avatar.vue'
import Icon from '../Icon.vue'
import ListRow from '../ui/ListRow.vue'
import Tag from '../ui/Tag.vue'

const props = defineProps<{
  name: string
  slug: string
  seed: string
  runtime: string
  nodeId?: string
  presence: LeaderPresence
  latestText: string
  latestTag?: string
  unread?: boolean
  active?: boolean
  onClick: () => void
}>()

const PRESENCE_META: Record<LeaderPresence, { icon: string; label: string }> = {
  idle: { icon: 'status-idle', label: '空闲' },
  working: { icon: 'status-working', label: '工作中' },
  meeting: { icon: 'status-meeting', label: '会议中' },
  stopped: { icon: 'status-stopped', label: '已停止' },
}

const ariaLabel = computed(() => {
  const parts = [props.name, props.slug, props.presence]
  if (props.latestTag) parts.push(props.latestTag)
  if (props.latestText) parts.push(props.latestText)
  if (props.unread) parts.push('有未读消息')
  return parts.join(' · ')
})

const node = computed(() => nodeById(props.nodeId))
const nodeLabel = computed(() => node.value?.name ?? '未分配')
const nodeTone = computed(() => (node.value ? nodeStatusMetaOf(node.value.status).tone : 'muted'))
const nodeTitle = computed(() => (node.value ? `执行节点：${node.value.name} · ${nodeStatusMetaOf(node.value.status).label}` : '执行节点：未分配'))
const presenceMeta = computed(() => PRESENCE_META[props.presence])
</script>

<template>
  <ListRow variant="leader" :active="props.active" :aria-label="ariaLabel" :on-click="props.onClick">
    <template #leading>
      <span class="leader-avatar-wrap">
        <Avatar :name="props.name" :seed="props.seed" size="lg" />
        <span v-if="props.unread" class="unread-badge" title="有未读消息" aria-hidden="true"></span>
      </span>
    </template>
    <span class="leader-copy">
      <span class="leader-top">
        <span class="leader-name">{{ props.name }}</span>
        <span class="leader-slug mono">{{ props.slug }}</span>
        <span
          class="leader-presence"
          :data-presence="props.presence"
          :data-status-icon="presenceMeta.icon"
          :title="`状态：${presenceMeta.label}`"
          aria-hidden="true"
        >
          <Icon :name="presenceMeta.icon" :size="15" />
        </span>
      </span>
      <span class="leader-subline">
        <span class="leader-runtime mono">{{ props.runtime }}</span>
        <span class="leader-sep" aria-hidden="true">·</span>
        <span class="leader-node mono" :class="'tone-' + nodeTone" :title="nodeTitle">{{ nodeLabel }}</span>
      </span>
      <span class="leader-latest">
        <Tag v-if="props.latestTag">{{ props.latestTag }}</Tag>
        <span class="leader-desc" :title="props.latestText">{{ props.latestText }}</span>
      </span>
    </span>
    <template #rail>
      <span class="leader-rail-meta" aria-hidden="true">
        <span class="leader-rail-name" :title="props.name">{{ props.name }}</span>
        <span
          class="leader-rail-presence"
          :data-presence="props.presence"
          :data-status-icon="presenceMeta.icon"
          :title="`状态：${presenceMeta.label}`"
        >
          <Icon :name="presenceMeta.icon" :size="12" />
        </span>
      </span>
    </template>
  </ListRow>
</template>

<style scoped>
/* Status is icon-only: shape + colour, with the state kept in the row aria-label. */
.leader-presence,
.leader-rail-presence {
  line-height: 0;
}
.leader-presence[data-presence='idle'],
.leader-rail-presence[data-presence='idle'] { color: var(--green); }
.leader-presence[data-presence='working'],
.leader-rail-presence[data-presence='working'] { color: var(--copper); }
.leader-presence[data-presence='meeting'],
.leader-rail-presence[data-presence='meeting'] { color: var(--amber); }
.leader-presence[data-presence='stopped'],
.leader-rail-presence[data-presence='stopped'] { color: var(--muted); }
.leader-presence :deep(svg),
.leader-rail-presence :deep(svg) { display: block; }
</style>
