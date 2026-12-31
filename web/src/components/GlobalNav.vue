<script setup lang="ts">
import { computed } from 'vue'
import type { NavSection } from '../router'
import { navItems } from '../lib/nav'
import { canViewDashboardRole } from '../lib/dashboardAccess'
import { useMetaStore } from '../stores/meta'
import NavItem from './ui/NavItem.vue'
import WorkingAgentsPill from './ui/WorkingAgentsPill.vue'

interface NavNodeStatus {
  id: string
  name?: string
  status: string
}

const props = defineProps<{
  active: NavSection
  compact?: boolean
  onNavigate: (path: string) => void
  /** Hub/app version shown at the bottom of the footer. */
  version?: string
  /** Non-online node count; when > 0 the footer links to /settings/nodes. */
  offline?: number
  /** Execution nodes shown in the footer (feedback 151): name + state each. */
  nodes?: readonly NavNodeStatus[]
}>()

const MAX_FOOTER_NODES = 3

const metaStore = useMetaStore()
/** Dashboard entry is Boss/CoS-only; older hubs without a viewer stay allowed. */
const visibleNavItems = computed(() =>
  navItems.filter(
    (item) => item.id !== 'dashboard' || canViewDashboardRole(metaStore.viewerRole),
  ),
)

const versionLabel = computed(() => (props.version ? `v${props.version}` : 'v—'))

const STATUS_LABELS: Record<string, string> = {
  online: '在线',
  recently_lost: '失联',
  offline: '离线',
}

const STATUS_TONES: Record<string, string> = {
  online: 'online',
  recently_lost: 'warn',
  offline: 'offline',
}

const navNodes = computed(() =>
  (props.nodes ?? [])
    .filter((node) => node.status !== 'revoked')
    .map((node) => ({
      id: node.id,
      name: (node.name ?? '').trim() || node.id,
      status: node.status,
      stateLabel: STATUS_LABELS[node.status] ?? node.status ?? '未知',
      tone: STATUS_TONES[node.status] ?? 'offline',
    })),
)

const visibleNodes = computed(() => navNodes.value.slice(0, MAX_FOOTER_NODES))
const hiddenNodes = computed(() => Math.max(0, navNodes.value.length - MAX_FOOTER_NODES))
const hiddenTitle = computed(() =>
  navNodes.value
    .slice(MAX_FOOTER_NODES)
    .map((node) => `${node.name}（${node.stateLabel}）`)
    .join('\n'),
)

/** Offline count from the loaded nodes, falling back to the explicit prop. */
const offlineCount = computed(() => {
  if (props.nodes) {
    return navNodes.value.filter((node) => node.status !== 'online').length
  }
  return props.offline ?? 0
})
</script>

<template>
  <aside class="global-nav" :class="{ compact: props.compact }">
    <div class="nav-label">工作区</div>
    <NavItem
      v-for="item in visibleNavItems"
      :key="item.id"
      :label="item.label"
      :icon="item.icon"
      :active="props.active === item.id"
      :test-id="'nav-' + item.id"
      :on-click="() => props.onNavigate(item.path)"
    />
    <WorkingAgentsPill :on-navigate="props.onNavigate" :compact="props.compact" />
    <footer class="side-foot" data-testid="side-foot">
      <div class="foot-path mono" data-testid="foot-version">{{ versionLabel }}</div>
      <ul v-if="visibleNodes.length" class="foot-nodes" data-testid="foot-nodes">
        <li
          v-for="node in visibleNodes"
          :key="node.id"
          class="foot-node"
          data-testid="foot-node"
          :data-node-id="node.id"
          :data-status="node.status"
          :title="`${node.name} · ${node.stateLabel}`"
        >
          <span class="foot-node-dot" :class="`foot-node-dot--${node.tone}`" aria-hidden="true"></span>
          <span class="foot-node-name">{{ node.name }}</span>
          <span class="foot-node-state">{{ node.stateLabel }}</span>
        </li>
        <li
          v-if="hiddenNodes > 0"
          class="foot-node foot-node-more"
          data-testid="foot-nodes-more"
          :title="hiddenTitle"
        >+{{ hiddenNodes }} 台机器</li>
      </ul>
      <button
        v-if="offlineCount > 0"
        type="button"
        class="foot-offline"
        data-testid="foot-offline"
        @click="props.onNavigate('/settings/nodes')"
      >
        {{ offlineCount }} 台机器离线
      </button>
    </footer>
  </aside>
</template>

<style scoped>
.nav-label {
  margin-bottom: var(--space-2-5);
}
.foot-nodes {
  display: grid;
  gap: var(--space-1);
  margin: 0;
  padding: 0;
  list-style: none;
  min-width: 0;
}
.foot-node {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
  font-size: var(--font-size-xs);
  line-height: var(--line-height-base);
  color: var(--ink-2);
}
.foot-node-dot {
  flex: 0 0 auto;
  width: 5px;
  height: 5px;
  border-radius: var(--radius-circle);
  background: var(--muted);
}
.foot-node-dot--online {
  background: var(--green);
}
.foot-node-dot--warn {
  background: var(--amber);
}
.foot-node-dot--offline {
  background: var(--red);
}
.foot-node-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.foot-node-state {
  flex: 0 0 auto;
  margin-left: auto;
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  color: var(--muted);
}
.foot-node-more {
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  color: var(--muted);
}
.foot-offline {
  border: 0;
  background: none;
  padding: 0;
  font-size: var(--font-size-sm);
  color: var(--copper);
  text-align: left;
}
.foot-offline:hover {
  text-decoration: underline;
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .foot-node,
  .foot-node-state,
  .foot-node-more {
    font-size: 11px;
  }
}
</style>
