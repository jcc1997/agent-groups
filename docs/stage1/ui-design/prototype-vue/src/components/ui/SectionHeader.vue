<script setup lang="ts">
const props = defineProps<{
  title: string
  num?: string
  description?: string
  layout?: 'inline' | 'stacked'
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
