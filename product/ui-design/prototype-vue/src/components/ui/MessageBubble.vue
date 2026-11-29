<script setup lang="ts">
import Avatar from './Avatar.vue'

const props = defineProps<{
  name: string
  seed?: string | number
  text: string
  html?: string
  images?: string[]
  role?: string
  tone?: 'leader' | 'boss'
  variant?: 'timeline' | 'compact'
}>()
</script>

<template>
  <article
    v-if="props.variant !== 'compact'"
    class="msg ui-message"
    :class="{ boss: props.tone === 'boss' }"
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
    </div>
  </article>
  <article v-else class="discussion-msg ui-message ui-message--compact">
    <div class="discussion-who">{{ props.name }}</div>
    <div class="ui-message__text">{{ props.text }}</div>
  </article>
</template>
