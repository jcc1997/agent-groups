<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  status: 'busy' | 'idle' | 'off' | 'stalled'
  label?: string
}>()

const state = computed(() => (props.status === 'busy' ? 'busy' : props.status === 'idle' ? '' : 'off'))
const text = computed(() => props.label || props.status)
</script>

<template>
  <span class="dot ui-status-dot" :class="state" role="img" :title="text" :aria-label="text"></span>
</template>
