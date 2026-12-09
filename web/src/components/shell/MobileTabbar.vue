<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import Icon from '../ui/Icon.vue'

const route = useRoute()

const items = [
  { id: 'leaders', label: 'Leader', icon: 'leader', path: '/' },
  { id: 'projects', label: '项目', icon: 'projects', path: '/projects' },
  { id: 'settings', label: '设置', icon: 'settings', path: '/settings' },
]

const active = computed(() => {
  if (route.name === 'settings') return 'settings'
  if (String(route.name ?? '').startsWith('project')) return 'projects'
  return 'leaders'
})
</script>

<template>
  <nav class="mobile-tabbar" aria-label="主导航">
    <router-link
      v-for="item in items"
      :key="item.id"
      :to="item.path"
      custom
      v-slot="{ navigate }"
    >
      <button
        type="button"
        :class="{ active: active === item.id }"
        :aria-current="active === item.id ? 'page' : undefined"
        @click="navigate"
      >
        <Icon :name="item.icon" :size="18" />
        <span>{{ item.label }}</span>
      </button>
    </router-link>
  </nav>
</template>
