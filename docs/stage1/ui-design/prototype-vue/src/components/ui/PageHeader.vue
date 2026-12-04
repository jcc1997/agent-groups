<script setup lang="ts">
const props = defineProps<{
  title: string
  sub?: string
  kicker?: string
  variant?: 'page' | 'board'
}>()
</script>

<template>
  <header class="ui-page-head" :class="props.variant === 'board' ? 'ui-page-head--board' : 'page-head'">
    <div class="ui-page-head__copy">
      <div v-if="props.kicker" class="kicker">{{ props.kicker }}</div>
      <h1 v-if="props.variant !== 'board'" class="page-title">{{ props.title }}</h1>
      <h2 v-else class="ui-page-head__title">{{ props.title }}</h2>
      <p v-if="props.sub" :class="props.variant === 'board' ? 'ui-page-head__sub' : 'page-sub'">{{ props.sub }}</p>
    </div>
    <div class="page-actions ui-page-head__actions"><slot name="actions" /></div>
  </header>
</template>
