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
import secretary from '../../assets/avatars/jelly-secretary.svg'

const props = defineProps<{
  name: string
  seed?: string | number
  /** sm = 24 (threads/member rows), md = 28 (default identity), lg = 32 (leader rows + chat messages). */
  size?: 'sm' | 'md' | 'lg'
}>()

const avatars = [sakura, mint, violet, tangerine, matcha, sky, coral, honey]

function hashOf(value: string) {
  let hash = 0
  for (let i = 0; i < value.length; i++) hash = (hash * 31 + value.charCodeAt(i)) >>> 0
  return hash
}

/**
 * The secretary always gets its dedicated avatar. Seed is the contract; the
 * name fallback covers callers that only have a display name (e.g. replies).
 */
function isSecretaryAvatar(seed: string | number | undefined, name: string) {
  const seedKey = String(seed ?? '').trim().toLowerCase()
  if (seedKey === 'secretary') return true
  const nameKey = String(name ?? '').trim().toLowerCase()
  const secretaryName = nameKey === 'old humpy' || nameKey === 'secretary'
  // Some callers (e.g. thread replies) pass the display name as both seed and name.
  return secretaryName && (!seedKey || seedKey === nameKey)
}

function avatarFor(seed: string | number | undefined, name: string) {
  // The secretary asset never joins the leader pool, so leaders cannot collide with it.
  if (isSecretaryAvatar(seed, name)) return secretary
  const key = String(seed ?? name)
  return avatars[hashOf(key) % avatars.length]
}

const classes = computed(() => [
  'avatar',
  'ui-avatar',
  props.size === 'sm' ? 'ui-avatar--sm' : props.size === 'lg' ? 'ui-avatar--lg' : '',
])
const src = computed(() => avatarFor(props.seed, props.name))
</script>

<template>
  <span :class="classes" :title="props.name" aria-hidden="true">
    <img class="avatar-img" :src="src" alt="" />
  </span>
</template>
