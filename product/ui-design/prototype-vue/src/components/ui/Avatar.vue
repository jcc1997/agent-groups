<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  name: string
  size?: 'sm' | 'md' | 'lg'
}>()

const initial = computed(() => props.name.slice(0, 1))
const classes = computed(() => [
  'avatar',
  'ui-avatar',
  props.size === 'sm' ? 'ui-avatar--sm' : props.size === 'lg' ? 'ui-avatar--lg' : '',
])
</script>

<template>
  <span :class="classes" :title="props.name" aria-hidden="true">{{ initial }}</span>
</template>
