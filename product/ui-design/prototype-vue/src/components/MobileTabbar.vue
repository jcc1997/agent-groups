<script setup lang="ts">
import Icon from './Icon.vue'

const props = defineProps<{
  active: 'leaders' | 'projects' | 'settings'
  onNavigate: (path: string) => void
}>()

const items = [
  { id: 'leaders', label: 'Leader', icon: 'leader', path: '#/leaders' },
  { id: 'projects', label: '项目', icon: 'projects', path: '#/projects' },
  { id: 'settings', label: '设置', icon: 'settings', path: '#/settings' },
] as const
</script>

<template>
  <nav class="mobile-tabbar" aria-label="应用主导航">
    <button
      v-for="item in items"
      :key="item.id"
      type="button"
      :class="{ active: props.active === item.id }"
      :aria-current="props.active === item.id ? 'page' : undefined"
      @click="props.onNavigate(item.path)"
    >
      <Icon :name="item.icon" :size="18" />
      <span>{{ item.label }}</span>
    </button>
  </nav>
</template>
