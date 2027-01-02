<script setup lang="ts">
import { computed } from 'vue'
import type { NavSection } from '../router'
import { navItems } from '../lib/nav'
import { canViewDashboardRole } from '../lib/dashboardAccess'
import { useMetaStore } from '../stores/meta'
import Icon from './ui/Icon.vue'

/**
 * Mobile bottom navigation (issue #125 A-01/M1).
 *
 * The desktop sidebar is hidden at <=720px, which left phones with no way to
 * move between the primary sections. This bar reuses the same `navItems`
 * definitions + permission filter as GlobalNav and only renders at <=720px.
 */
const props = defineProps<{
  active: NavSection
  onNavigate: (path: string) => void
}>()

const metaStore = useMetaStore()
/** Dashboard entry is Boss/CoS-only; older hubs without a viewer stay allowed. */
const visibleNavItems = computed(() =>
  navItems.filter(
    (item) => item.id !== 'dashboard' || canViewDashboardRole(metaStore.viewerRole),
  ),
)
</script>

<template>
  <nav class="mobile-nav" aria-label="主导航" data-testid="mobile-nav">
    <button
      v-for="item in visibleNavItems"
      :key="item.id"
      type="button"
      class="mobile-nav-item"
      :class="{ active: props.active === item.id }"
      :data-testid="'mobile-nav-' + item.id"
      :aria-current="props.active === item.id ? 'page' : undefined"
      @click="props.onNavigate(item.path)"
    >
      <Icon :name="item.icon" :size="20" />
      <span class="mobile-nav-label">{{ item.label }}</span>
    </button>
  </nav>
</template>

<style scoped>
.mobile-nav {
  display: none;
}

@media (max-width: 720px) {
  .mobile-nav {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: var(--z-sticky);
    display: flex;
    align-items: stretch;
    height: calc(56px + var(--safe-bottom, 0px));
    padding-bottom: var(--safe-bottom, 0px);
    background: var(--sheet);
    border-top: 1px solid var(--hair);
  }
  .mobile-nav-item {
    position: relative;
    flex: 1 1 0;
    min-width: 44px;
    min-height: 44px;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 2px;
    border: 0;
    background: none;
    color: var(--muted);
    font-family: var(--sans);
    font-size: var(--font-size-sm);
    line-height: 1.2;
    cursor: pointer;
  }
  .mobile-nav-item.active {
    color: var(--copper-ink);
  }
  .mobile-nav-item.active::before {
    content: '';
    position: absolute;
    top: 0;
    left: 50%;
    width: 28px;
    height: 2px;
    transform: translateX(-50%);
    border-radius: 0 0 2px 2px;
    background: var(--copper);
  }
  .mobile-nav-item:focus-visible {
    outline: 2px solid var(--copper);
    outline-offset: -2px;
  }
  .mobile-nav-label {
    white-space: nowrap;
  }
}
</style>
