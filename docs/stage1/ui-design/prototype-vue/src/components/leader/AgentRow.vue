<script setup lang="ts">
import { computed } from 'vue'
import type { LeaderOpenCard, LeaderPresence } from '../../lib/leader'
import { nodeById, nodeStatusMetaOf } from '../../lib/nodes'
import Avatar from '../ui/Avatar.vue'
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
  openCards?: LeaderOpenCard[]
  unread?: boolean
  active?: boolean
  onClick: () => void
}>()

const node = computed(() => nodeById(props.nodeId))
const nodeLabel = computed(() => node.value?.name ?? '未分配')
const nodeTone = computed(() => (node.value ? nodeStatusMetaOf(node.value.status).tone : 'muted'))
const nodeTitle = computed(() => (node.value ? `执行节点：${node.value.name} · ${nodeStatusMetaOf(node.value.status).label}` : '执行节点：未分配'))
</script>

<template>
  <ListRow variant="leader" :active="props.active" :on-click="props.onClick">
    <template #leading>
      <span class="leader-avatar-wrap">
        <Avatar :name="props.name" :seed="props.seed" />
        <span v-if="props.unread" class="unread-badge" title="有未读消息" aria-label="有未读消息"></span>
      </span>
    </template>
    <span class="leader-copy">
      <span class="leader-top">
        <span class="leader-name">{{ props.name }}</span>
        <span class="leader-slug mono">{{ props.slug }}</span>
        <span class="leader-presence" :class="props.presence">
          <span class="dot" :class="props.presence"></span>{{ props.presence }}
        </span>
      </span>
      <span class="leader-subline">
        <span class="leader-runtime mono">{{ props.runtime }}</span>
        <span class="leader-sep" aria-hidden="true">·</span>
        <span class="leader-node mono" :class="'tone-' + nodeTone" :title="nodeTitle">{{ nodeLabel }}</span>
      </span>
      <span v-if="props.openCards?.length" class="leader-cards">
        <span v-for="card in props.openCards" :key="card.id" class="leader-card-line">
          <Tag>{{ card.label }}</Tag>
          <span class="leader-desc" :title="card.text">{{ card.text }}</span>
        </span>
      </span>
      <span v-else class="leader-latest">
        <Tag v-if="props.latestTag">{{ props.latestTag }}</Tag>
        <span class="leader-desc" :title="props.latestText">{{ props.latestText }}</span>
      </span>
    </span>
  </ListRow>
</template>
