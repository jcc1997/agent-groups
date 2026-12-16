<script setup lang="ts">
const props = defineProps<{
  title: string
  num?: string
  layout?: 'inline' | 'stacked'
  /** @deprecated layout explains itself; kept only so legacy E/F sections compile while being cleaned up. */
  description?: string
}>()
</script>

<template>
  <header class="ui-section-head" :class="{ 'ui-section-head--stacked': props.layout === 'stacked' }">
    <div class="set-head">
      <span v-if="props.num" class="set-num">{{ props.num }}</span>
      <h2 class="set-title">{{ props.title }}</h2>
    </div>
    <p v-if="props.description" class="set-desc">{{ props.description }}</p>
    <slot />
  </header>
</template>
