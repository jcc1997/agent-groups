<script setup lang="ts">
const props = defineProps<{
  title: string
  description?: string
  /** Tight, muted variant for small in-card / in-chart empties. */
  compact?: boolean
}>()
</script>

<template>
  <div class="ui-empty" :class="{ 'ui-empty--compact': props.compact }">
    <p class="ui-empty__title">{{ props.title }}</p>
    <p v-if="props.description" class="ui-empty__desc">{{ props.description }}</p>
    <div class="ui-empty__actions"><slot /></div>
  </div>
</template>
