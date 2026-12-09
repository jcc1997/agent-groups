<script setup lang="ts">
import { computed } from 'vue'
import sakura from '../../assets/avatars/jelly-sakura.svg'
import mint from '../../assets/avatars/jelly-mint.svg'
import violet from '../../assets/avatars/jelly-violet.svg'
import tangerine from '../../assets/avatars/jelly-tangerine.svg'
import matcha from '../../assets/avatars/jelly-matcha.svg'
import sky from '../../assets/avatars/jelly-sky.svg'
import coral from '../../assets/avatars/jelly-coral.svg'
import honey from '../../assets/avatars/jelly-honey.svg'

const props = defineProps<{
  name: string
  seed?: string | number
  size?: 'sm' | 'md' | 'lg'
}>()

const avatars = [sakura, mint, violet, tangerine, matcha, sky, coral, honey]
const assigned = new Map<string, number>()
const used = new Set<number>()

function hashOf(value: string): number {
  let hash = 0
  for (let index = 0; index < value.length; index += 1) hash = (hash * 31 + value.charCodeAt(index)) >>> 0
  return hash
}

function variantFor(seed: string | number | undefined, name: string): number {
  const key = String(seed ?? name)
  const existing = assigned.get(key)
  if (existing !== undefined) return existing
  let index = hashOf(key) % avatars.length
  while (used.has(index) && used.size < avatars.length) index = (index + 1) % avatars.length
  assigned.set(key, index)
  used.add(index)
  return index
}

const classes = computed(() => [
  'avatar',
  'ui-avatar',
  props.size === 'sm' ? 'ui-avatar--sm' : props.size === 'lg' ? 'ui-avatar--lg' : '',
])
const src = computed(() => avatars[variantFor(props.seed, props.name)])
</script>

<template>
  <span :class="classes" :title="props.name" aria-hidden="true">
    <img class="avatar-img" :src="src" alt="" />
  </span>
</template>
