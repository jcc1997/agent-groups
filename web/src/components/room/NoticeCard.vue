<script setup lang="ts">
import { computed } from 'vue'
import type { ChatMessage } from '../../api/types'
import { noticeCardView } from '../../lib/cards'

const props = defineProps<{ message: ChatMessage }>()
const view = computed(() => noticeCardView(props.message))
</script>

<template>
  <div class="msg-card notice-card" data-testid="notice-card" :data-message-id="props.message.id">
    <div class="msg-card-head"><span>知会</span><span class="msg-card-status">无需处理</span></div>
    <div class="msg-card-title notice-card-title">{{ view.text }}</div>
  </div>
</template>
