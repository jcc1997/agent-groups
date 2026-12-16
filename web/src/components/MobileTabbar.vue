<script setup lang="ts">
import type { NavSection } from '../router'
import { navItems } from '../lib/nav'
import Icon from './Icon.vue'

const props = defineProps<{
  active: NavSection
  onNavigate: (path: string) => void
}>()
</script>

<template>
  <nav class="mobile-tabbar" aria-label="应用主导航">
    <button
      v-for="item in navItems"
      :key="item.id"
      type="button"
      :class="{ active: props.active === item.id }"
      :data-testid="'nav-' + item.id"
      :aria-current="props.active === item.id ? 'page' : undefined"
      @click="props.onNavigate(item.path)"
    >
      <Icon :name="item.icon" :size="18" />
      <span>{{ item.label }}</span>
    </button>
  </nav>
</template>
