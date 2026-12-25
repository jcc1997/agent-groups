<script setup lang="ts">
import { computed } from 'vue'
import type { NavSection } from '../router'
import { navItems } from '../lib/nav'
import NavItem from './ui/NavItem.vue'

const props = defineProps<{
  active: NavSection
  compact?: boolean
  onNavigate: (path: string) => void
  /** Hub/app version shown at the bottom of the footer. */
  version?: string
  /** Non-online node count; when > 0 the footer links to /settings/nodes. */
  offline?: number
}>()

const versionLabel = computed(() => (props.version ? `v${props.version}` : 'v—'))
</script>

<template>
  <aside class="global-nav" :class="{ compact: props.compact }">
    <div class="nav-label">工作区</div>
    <NavItem
      v-for="item in navItems"
      :key="item.id"
      :label="item.label"
      :icon="item.icon"
      :active="props.active === item.id"
      :test-id="'nav-' + item.id"
      :on-click="() => props.onNavigate(item.path)"
    />
    <footer class="side-foot" data-testid="side-foot">
      <div class="foot-path mono" data-testid="foot-version">{{ versionLabel }}</div>
      <button
        v-if="(props.offline ?? 0) > 0"
        type="button"
        class="foot-offline"
        data-testid="foot-offline"
        @click="props.onNavigate('/settings/nodes')"
      >
        {{ props.offline }} 台机器离线
      </button>
    </footer>
  </aside>
</template>

<style scoped>
.foot-offline {
  border: 0;
  background: none;
  padding: 0;
  font-size: 11px;
  color: var(--copper);
  text-align: left;
}
.foot-offline:hover {
  text-decoration: underline;
}
</style>
