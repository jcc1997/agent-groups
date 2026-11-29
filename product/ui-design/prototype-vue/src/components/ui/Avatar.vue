<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  name: string
  seed?: string | number
  size?: 'sm' | 'md' | 'lg'
}>()

const initial = computed(() => props.name.slice(0, 1))
const classes = computed(() => [
  'avatar',
  'ui-avatar',
  props.size === 'sm' ? 'ui-avatar--sm' : props.size === 'lg' ? 'ui-avatar--lg' : '',
])

const palettes = [
  ['#efe4d4', '#8c3f23'],
  ['#e3e9e4', '#2c5e49'],
  ['#e8e2ee', '#5d4770'],
  ['#e4e8ef', '#3d5875'],
  ['#f0e5e2', '#7b4038'],
  ['#e9e8dc', '#5d5b36'],
  ['#e2ebec', '#2e5f63'],
  ['#eee4e8', '#704154'],
] as const

const style = computed(() => {
  const raw = String(props.seed ?? props.name)
  let hash = 0
  for (let i = 0; i < raw.length; i++) hash = (hash * 31 + raw.charCodeAt(i)) >>> 0
  const [background, color] = palettes[hash % palettes.length]
  return { background, color, borderColor: color }
})
</script>

<template>
  <span :class="classes" :style="style" :title="props.name" aria-hidden="true">{{ initial }}</span>
</template>
