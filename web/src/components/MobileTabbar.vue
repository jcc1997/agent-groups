<script setup lang="ts">
import type { NavSection } from '../router'
import { navItems } from '../lib/nav'
import Icon from './Icon.vue'
import UnreadPill from './ui/UnreadPill.vue'

const props = defineProps<{
  active: NavSection
  onNavigate: (path: string) => void
  /** Sections with at least one unread room (red dot on the tab). */
  unread?: Partial<Record<NavSection, boolean>>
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
      <UnreadPill
        v-if="props.unread?.[item.id]"
        class="tab-unread"
        :test-id="'nav-' + item.id + '-unread'"
      />
    </button>
  </nav>
</template>

<style scoped>
.tab-unread {
  position: absolute;
  top: 9px;
  left: calc(50% + 7px);
}
</style>
