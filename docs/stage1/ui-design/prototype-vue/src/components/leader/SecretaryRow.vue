<script setup lang="ts">
import type { Secretary } from '../../types'
import Avatar from '../ui/Avatar.vue'
import ListRow from '../ui/ListRow.vue'
import Tag from '../ui/Tag.vue'

const props = defineProps<{
  secretary: Secretary
  unread?: boolean
  active?: boolean
  site?: string
  onClick: () => void
}>()
</script>

<template>
  <div class="secretary-pin">
    <ListRow variant="leader" :active="props.active" :on-click="props.onClick">
      <template #leading>
        <span class="leader-avatar-wrap">
          <Avatar :name="props.secretary.name" seed="secretary" />
          <span v-if="props.unread" class="unread-badge" title="Secretary 有未读消息" aria-label="Secretary 有未读消息"></span>
        </span>
      </template>
      <span class="leader-copy">
        <span class="leader-top">
          <span class="leader-name">{{ props.secretary.name }}</span>
          <Tag>秘书</Tag>
          <Tag>全局唯一</Tag>
          <span class="leader-presence"><span class="dot idle"></span>{{ props.secretary.status === 'busy' ? '工作中' : props.secretary.status === 'sleeping' ? '已停止' : '随行' }}</span>
        </span>
        <span class="leader-subline">
          <span class="leader-slug mono">Secretary</span>
          <span class="leader-sep" aria-hidden="true">·</span>
          <span class="leader-runtime mono">{{ props.secretary.runtime }}</span>
          <span class="leader-sep" aria-hidden="true">·</span>
          <span class="leader-node mono">{{ props.site || 'boss room' }}</span>
        </span>
        <span class="leader-desc">替你对接 leader、起草 prompt、控会与纪要；只对你负责。</span>
      </span>
    </ListRow>
  </div>
</template>
