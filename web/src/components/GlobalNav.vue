<script setup lang="ts">
import { computed } from 'vue'
import type { NavSection } from '../router'
import { navItems } from '../lib/nav'
import type { TeamOverview } from '../lib/teamSummary'
import NavItem from './ui/NavItem.vue'

const props = defineProps<{
  active: NavSection
  compact?: boolean
  onNavigate: (path: string) => void
  /** Leader/node counts for the status footer (empty data renders as zeros). */
  summary?: TeamOverview
  /** Hub/app version shown at the bottom of the footer. */
  version?: string
  /** Sections with at least one unread room (red dot on the nav entry). */
  unread?: Partial<Record<NavSection, boolean>>
}>()

const leaders = computed(
  () => props.summary?.leaders ?? { total: 0, working: 0, idle: 0 },
)
const nodes = computed(() => props.summary?.nodes ?? { total: 0, online: 0, offline: 0 })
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
      :unread="props.unread?.[item.id]"
      :test-id="'nav-' + item.id"
      :on-click="() => props.onNavigate(item.path)"
    />
    <footer class="side-foot" data-testid="side-foot">
      <div class="foot-kicker">团队</div>
      <div class="foot-row" data-testid="foot-leaders">
        <span>Leader</span><b class="mono">{{ leaders.total }}</b>
      </div>
      <div class="foot-row foot-row-sub" data-testid="foot-leaders-state">
        <span>working / idle</span><b class="mono">{{ leaders.working }} / {{ leaders.idle }}</b>
      </div>
      <div class="foot-row" data-testid="foot-nodes">
        <span>Node</span><b class="mono">{{ nodes.total }}</b>
      </div>
      <div class="foot-row foot-row-sub" data-testid="foot-nodes-state">
        <span>在线 / 离线</span><b class="mono">{{ nodes.online }} / {{ nodes.offline }}</b>
      </div>
      <div class="foot-path mono" data-testid="foot-version">{{ versionLabel }}</div>
    </footer>
  </aside>
</template>
