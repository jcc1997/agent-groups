<script setup lang="ts">
const props = defineProps<{
  active: 'leaders' | 'projects' | 'settings'
  onNavigate: (path: string) => void
}>()
const items = [
  { id: 'leaders', label: 'Leader', path: '#/leaders' },
  { id: 'projects', label: '项目', path: '#/projects' },
  { id: 'settings', label: '设置', path: '#/settings' },
] as const
</script>

<template>
  <aside class="global-nav">
    <div class="nav-label">工作区</div>
    <button
      v-for="item in items"
      :key="item.id"
      class="nav-item"
      :class="{ active: props.active === item.id }"
      @click="props.onNavigate(item.path)"
    >
      <span>{{ item.label.slice(0, 1) }}</span><span>{{ item.label }}</span>
    </button>
  </aside>
</template>
