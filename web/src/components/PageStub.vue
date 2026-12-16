<script setup lang="ts">
import EmptyState from './ui/EmptyState.vue'
import PageHeader from './ui/PageHeader.vue'

/** Temporary page shell used by the A slice; B–F overwrite the real page files. */
const props = defineProps<{
  title: string
  description?: string
  testId?: string
}>()
</script>

<template>
  <div class="page page-stub" :data-testid="props.testId || 'page-stub'">
    <PageHeader :title="props.title" />
    <EmptyState :title="props.description || '页面正在接入。'" />
  </div>
</template>
