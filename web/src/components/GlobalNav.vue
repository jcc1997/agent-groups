<script setup lang="ts">
import type { NavSection } from '../router'
import { navItems } from '../lib/nav'
import NavItem from './ui/NavItem.vue'
const props = defineProps<{
  active: NavSection
  compact?: boolean
  onNavigate: (path: string) => void
  runtimeSummary?: string
  dataDir?: string
  /** Sections with at least one unread room (red dot on the nav entry). */
  unread?: Partial<Record<NavSection, boolean>>
}>()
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
      :unread="props.unread?.[item.id]"
      :test-id="'nav-' + item.id"
      :on-click="() => props.onNavigate(item.path)"
    />
    <footer class="side-foot">
      <div class="foot-kicker">Runtime</div>
      <div class="foot-row"><span>可用</span><b class="mono">{{ props.runtimeSummary || '— / —' }}</b></div>
      <div class="foot-row"><span>数据</span><b class="mono">{{ props.dataDir || '—' }}</b></div>
      <div class="foot-path">本地模式 · 127.0.0.1</div>
    </footer>
  </aside>
</template>
