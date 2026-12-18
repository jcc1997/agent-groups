<script setup lang="ts">
import { computed } from 'vue'
import type { LeaderPresence } from '../../lib/leader'
import { LEADER_PRESENCE_ICON, LEADER_PRESENCE_LABEL } from '../../lib/leader'
import Avatar from '../ui/Avatar.vue'
import Icon from '../Icon.vue'
import ListRow from '../ui/ListRow.vue'
import Tag from '../ui/Tag.vue'

const props = defineProps<{
  name: string
  slug: string
  seed: string
  runtime: string
  nodeLabel?: string
  nodeTone?: 'ok' | 'warn' | 'bad' | 'muted'
  nodeTitle?: string
  presence: LeaderPresence
  latestText: string
  latestTag?: string
  /** Soft-archived agent: shown only when the archived filter is on. */
  archived?: boolean
  unread?: boolean
  unreadLabel?: string
  unreadTestId?: string
  active?: boolean
  onClick: () => void
}>()

defineOptions({ inheritAttrs: false })

const ariaLabel = computed(() => {
  const parts = [props.name, props.slug, LEADER_PRESENCE_LABEL[props.presence]]
  if (props.archived) parts.push('已归档')
  if (props.latestTag) parts.push(props.latestTag)
  if (props.latestText) parts.push(props.latestText)
  if (props.unread) parts.push('有未读消息')
  return parts.join(' · ')
})

const presenceIcon = computed(() => LEADER_PRESENCE_ICON[props.presence])
const presenceLabel = computed(() => LEADER_PRESENCE_LABEL[props.presence])
const nodeLabel = computed(() => props.nodeLabel || '未分配')
const nodeTone = computed(() => props.nodeTone || 'muted')
const nodeTitle = computed(() => props.nodeTitle || `执行节点：${nodeLabel.value}`)
</script>

<template>
  <ListRow
    v-bind="$attrs"
    variant="leader"
    :active="props.active"
    :aria-label="ariaLabel"
    :on-click="props.onClick"
  >
    <template #leading>
      <span class="leader-avatar-wrap">
        <Avatar :name="props.name" :seed="props.seed" size="lg" />
        <span
          v-if="props.unread"
          class="unread-badge"
          :data-testid="props.unreadTestId"
          :title="props.unreadLabel || '有未读消息'"
          :aria-label="props.unreadLabel || '有未读消息'"
        ></span>
      </span>
    </template>
    <span class="leader-copy">
      <span class="leader-top">
        <span class="leader-name">{{ props.name }}</span>
        <span class="leader-slug mono" data-testid="leader-slug">{{ props.slug }}</span>
        <Tag v-if="props.archived" class="leader-archived" data-testid="leader-archived">已归档</Tag>
        <span
          class="leader-presence"
          :data-presence="props.presence"
          :data-status-icon="presenceIcon"
          :title="`状态：${presenceLabel}`"
          aria-hidden="true"
        >
          <Icon :name="presenceIcon" :size="15" />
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
          :data-status-icon="presenceIcon"
          :title="`状态：${presenceLabel}`"
        >
          <Icon :name="presenceIcon" :size="12" />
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
