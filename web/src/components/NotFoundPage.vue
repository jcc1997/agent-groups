<script setup lang="ts">
import Button from './ui/Button.vue'
import PageHeader from './ui/PageHeader.vue'
import { usePageSettled } from '../lib/pageSettled'
import { routePath } from '../lib/routeTable'

const props = defineProps<{
  onNavigate: (path: string) => void
}>()

const projectsPath = routePath({ name: 'projects' })
const roomsPath = routePath({ name: 'leaders' })

// Unknown paths render this page; report the settled not_found result (T5).
usePageSettled(() => 'not_found')
</script>

<template>
  <section class="page not-found-page" data-testid="not-found-page">
    <PageHeader title="没有这一页" sub="这个地址打不开，可能已经删除，或者从来没有这一页。" />
    <div class="not-found-actions">
      <Button variant="solid" data-testid="not-found-projects" :on-click="() => props.onNavigate(projectsPath)">回项目</Button>
      <Button data-testid="not-found-rooms" :on-click="() => props.onNavigate(roomsPath)">回房间</Button>
    </div>
  </section>
</template>

<style scoped>
.not-found-actions {
  display: flex;
  gap: var(--space-1-75);
}
</style>
