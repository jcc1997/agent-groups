<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AccessGate from './components/AccessGate.vue'
import DesktopShell from './components/DesktopShell.vue'
import RouteContent from './components/RouteContent.vue'
import SearchOverlay from './components/SearchOverlay.vue'
import PwaUpdatePrompt from './components/PwaUpdatePrompt.vue'
import ConfirmHost from './components/ui/ConfirmHost.vue'
import ToastHost from './components/ui/ToastHost.vue'
import { onUnauthorized } from './api/client'
import { routeMeta, viewRouteFromRouter } from './router'
import { nodeOverview } from './lib/teamSummary'
import { useAgentsStore } from './stores/agents'
import { useEventsStore } from './stores/events'
import { useMeetingsStore } from './stores/meetings'
import { useMetaStore } from './stores/meta'
import { useNodesStore } from './stores/nodes'
import { useProjectsStore } from './stores/projects'
import { useRoomsStore } from './stores/rooms'
import { useCoSStore } from './stores/cos'
import { useSessionStore } from './stores/session'
import { useSitesStore } from './stores/sites'
import { useUiStore } from './stores/ui'
import type { Route } from './types'

const router = useRouter()
const routerRoute = useRoute()

const session = useSessionStore()
const ui = useUiStore()
const metaStore = useMetaStore()
const agents = useAgentsStore()
const rooms = useRoomsStore()
const events = useEventsStore()
const sites = useSitesStore()
const meetings = useMeetingsStore()
const cos = useCoSStore()
const projects = useProjectsStore()
const nodes = useNodesStore()

/** Service worker + update prompt only in the built app (Vite dev serves src/). */
const pwaEnabled = import.meta.env.PROD

const searchOpen = ref(false)
let shellBooted = false
let unsubscribe: (() => void) | null = null

const isSetupRoute = computed(() => routerRoute.name === 'setup')
const viewRoute = computed<Route>(() => viewRouteFromRouter(routerRoute))
const meta = computed(() => routeMeta(viewRoute.value))
const isDetail = computed(() => meta.value.view === 'detail')

const gateVisible = computed(
  () => session.phase === 'gate' || (session.phase === 'verifying' && session.verifySource === 'gate'),
)
const splashVisible = computed(
  () => session.phase === 'boot' || (session.phase === 'verifying' && session.verifySource === 'boot'),
)
const onboardingCompleted = computed(() => metaStore.meta?.onboardingCompleted)
const needsCoS = computed(() => metaStore.needsCoS)
/**
 * `/setup` only renders for a true first-run instance. A `needsCoS`
 * instance (onboarding finished earlier, cos missing) or a completed
 * instance must never see the 8-step setup again.
 */
const showSetup = computed(
  () => isSetupRoute.value && !needsCoS.value && onboardingCompleted.value !== true,
)

/** Non-revoked nodes that are not online; shown in the bottom-left footer when > 0. */
const offlineNodes = computed(() => nodeOverview(nodes.nodes).offline)
const appVersion = computed(() => metaStore.version)
const connected = computed(() => events.status === 'live' || events.status === 'connecting' || events.status === 'idle')

/* -------------------------------------------------------------------------- */
/* Boot / data                                                                 */
/* -------------------------------------------------------------------------- */

function resetAppState(): void {
  shellBooted = false
  events.reset()
  agents.reset()
  rooms.reset()
  sites.reset()
  meetings.reset()
  cos.reset()
  projects.reset()
  nodes.reset()
}

async function ensureShellData(): Promise<void> {
  if (shellBooted) return
  shellBooted = true
  events.start()
  await Promise.allSettled([
    metaStore.load(),
    agents.load(),
    sites.load(),
    meetings.load(),
    cos.load(),
    projects.loadProjects(),
    nodes.load(),
    // Room summaries carry the boss unread projection used by nav / room entries.
    rooms.loadAllRooms(),
  ])
}

function applyRouteGate(): void {
  const completed = onboardingCompleted.value
  const needs = needsCoS.value
  // Existing instance without a cos: never re-run onboarding. Land on
  // /rooms (one-time CoS entry) even when opened directly on /setup.
  if (needs) {
    if (routerRoute.name === 'setup') void router.replace('/rooms')
    return
  }
  // Only a genuinely un-onboarded instance goes to /setup. `undefined` (old
  // hub without the field) keeps the legacy behaviour: no forced redirect.
  if (completed === false && routerRoute.name !== 'setup') {
    void router.replace('/setup')
    return
  }
  if (completed === true && routerRoute.name === 'setup') {
    void router.replace('/rooms')
  }
}

watch(
  () => [session.phase, routerRoute.name, onboardingCompleted.value, needsCoS.value] as const,
  () => {
    if (session.phase !== 'ready') return
    applyRouteGate()
    const needs = needsCoS.value
    // Existing instance missing a cos → land on /rooms and load shell
    // data (agents may be empty) so C's "创建 CoS" entry is visible.
    if (needs) {
      void ensureShellData()
      return
    }
    if (routerRoute.name === 'setup' && onboardingCompleted.value !== true) return
    if (onboardingCompleted.value === false) return
    void ensureShellData()
  },
  { immediate: true },
)

watch(
  () => session.phase,
  (phase) => {
    if (phase === 'gate') resetAppState()
  },
)

// A reconnect may have missed node.health transitions: refresh the node list.
watch(
  () => events.resyncEpoch,
  (epoch) => {
    if (epoch) void nodes.load(true)
  },
)

watch(
  () => routerRoute.fullPath,
  () => {
    searchOpen.value = false
    const main = document.querySelector<HTMLElement>('.main')
    if (main) main.scrollTop = 0
  },
)

function boot(): void {
  ui.applyTheme()
  unsubscribe = onUnauthorized((error) => {
    resetAppState()
    session.handleUnauthorized(error)
  })
  void session.bootstrap()
}

onMounted(boot)

onBeforeUnmount(() => {
  unsubscribe?.()
  events.stop()
  window.removeEventListener('keydown', onSearchKeydown)
})

/* -------------------------------------------------------------------------- */
/* Navigation / chrome                                                         */
/* -------------------------------------------------------------------------- */

function go(path: string): void {
  if (router.resolve(path).fullPath === routerRoute.fullPath) return
  void router.push(path)
}

function toggleTheme(): void {
  ui.toggleTheme()
}

function onSearchKeydown(event: KeyboardEvent): void {
  if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== 'k') return
  if (session.phase !== 'ready' || routerRoute.name === 'setup') return
  event.preventDefault()
  searchOpen.value = true
}

onMounted(() => window.addEventListener('keydown', onSearchKeydown))

function openSearch(): void {
  searchOpen.value = true
}

function closeSearch(): void {
  searchOpen.value = false
}

</script>

<template>
  <div id="app-root" data-testid="app-root">
    <div v-if="splashVisible" class="boot-splash" data-testid="boot-splash">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg width="22" height="22" viewBox="0 0 28 28" fill="none">
            <path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" />
            <circle cx="10.8" cy="14" r="1.25" fill="currentColor" />
            <circle cx="14" cy="14" r="1.6" fill="currentColor" />
            <circle cx="17.2" cy="14" r="1.25" fill="currentColor" />
          </svg>
        </span>
        <span class="brand-name">Agent Groups</span>
      </div>
      <div class="boot-splash-status"><span class="boot-dot"></span>正在连接本地 hub…</div>
    </div>
    <AccessGate v-else-if="gateVisible" />
    <router-view v-else-if="showSetup" />
    <template v-else-if="session.phase === 'ready'">
      <DesktopShell
        :detail="isDetail"
        :page="viewRoute.name"
        :section="meta.section"
        :active="meta.section"
        :connected="connected"
        :connection-status="events.status"
        :offline="offlineNodes"
        :version="appVersion"
        :on-theme="toggleTheme"
        :on-search="openSearch"
        :on-navigate="go"
      >
        <RouteContent :route="viewRoute" :on-navigate="go" />
      </DesktopShell>
    </template>

    <SearchOverlay v-if="searchOpen" :on-close="closeSearch" :on-navigate="go" />
    <ConfirmHost />
    <ToastHost />
    <PwaUpdatePrompt v-if="pwaEnabled" />
  </div>
</template>

<style scoped>
.boot-splash {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-4);
  background: var(--paper);
  color: var(--ink);
}
.boot-splash-status {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-family: var(--mono);
  font-size: 10px;
  letter-spacing: .04em;
  color: var(--muted);
}
.boot-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--copper);
  animation: boot-pulse 1.2s ease-in-out infinite;
}
@keyframes boot-pulse {
  0%, 100% { opacity: .3; transform: scale(.85); }
  50% { opacity: 1; transform: scale(1); }
}
</style>
