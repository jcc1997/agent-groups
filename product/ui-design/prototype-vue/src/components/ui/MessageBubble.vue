<script setup lang="ts">
import { ref } from 'vue'
import type { ThreadReply } from '../../types'
import Avatar from './Avatar.vue'
import Icon from '../Icon.vue'
import MessageThread from './MessageThread.vue'

const props = defineProps<{
  name: string
  seed?: string | number
  text: string
  html?: string
  images?: string[]
  role?: string
  tone?: 'leader' | 'boss'
  variant?: 'timeline' | 'compact'
  replies?: ThreadReply[]
}>()

const threadOpen = ref(false)
function toggleThread() {
  if (props.replies?.length) threadOpen.value = !threadOpen.value
}
</script>

<template>
  <article
    v-if="props.variant !== 'compact'"
    class="msg ui-message"
    :class="{ boss: props.tone === 'boss', 'has-thread': Boolean(props.replies?.length), 'thread-open': threadOpen }"
    @click="toggleThread"
  >
    <Avatar :name="props.name" :seed="props.seed ?? props.name" size="sm" class="msg-avatar" />
    <div class="ui-message__body">
      <div class="msg-meta">
        <span>{{ props.name }}</span><span v-if="props.role">{{ props.role }}</span>
      </div>
      <div v-if="props.html" class="msg-text-rich" v-html="props.html"></div>
      <div v-else class="msg-text">{{ props.text }}</div>
      <div v-if="props.images?.length" class="msg-images">
        <img v-for="src in props.images" :key="src" :src="src" alt="附件图片" />
      </div>
      <slot />
      <button
        v-if="props.replies?.length"
        type="button"
        class="msg-thread-toggle"
        :aria-expanded="threadOpen"
        @click.stop="toggleThread"
      >
        {{ threadOpen ? '收起回复' : `${props.replies.length} 条回复` }}
        <Icon name="chevron-right" :size="12" />
      </button>
      <MessageThread v-if="threadOpen && props.replies?.length" :replies="props.replies" />
    </div>
  </article>
  <article v-else class="discussion-msg ui-message ui-message--compact">
    <div class="discussion-who">{{ props.name }}</div>
    <div class="ui-message__text">{{ props.text }}</div>
  </article>
</template>
