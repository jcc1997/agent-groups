<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import AccessGate from './components/AccessGate.vue'
import DesktopShell from './components/DesktopShell.vue'
import MobileShell from './components/MobileShell.vue'
import RouteContent from './components/RouteContent.vue'
import SearchOverlay from './components/SearchOverlay.vue'
import SitePanel from './components/SitePanel.vue'
import PwaUpdatePrompt from './components/PwaUpdatePrompt.vue'
import ConfirmHost from './components/ui/ConfirmHost.vue'
import ToastHost from './components/ui/ToastHost.vue'
import { onUnauthorized } from './api/client'
import { useViewport } from './composables/useViewport'
import { routeMeta, routePath, viewRouteFromRouter, type NavSection } from './router'
import { teamOverview } from './lib/teamSummary'
import { useAgentsStore } from './stores/agents'
import { useEventsStore } from './stores/events'
import { useMeetingsStore } from './stores/meetings'
import { useMetaStore } from './stores/meta'
import { useNodesStore } from './stores/nodes'
import { useProjectsStore } from './stores/projects'
import { useRoomsStore } from './stores/rooms'
import { useSecretaryStore } from './stores/secretary'
import { useSessionStore } from './stores/session'
import { useSitesStore } from './stores/sites'
import { useUiStore } from './stores/ui'
import type { DetailContext, Route } from './types'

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
const secretary = useSecretaryStore()
const projects = useProjectsStore()
const nodes = useNodesStore()

const { size } = useViewport()
const isMobile = computed(() => size.value === 'small')
/** Service worker + update prompt only in the built app (Vite dev serves src/). */
const pwaEnabled = import.meta.env.PROD

const searchOpen = ref(false)
const sitePanelOpen = ref(false)
const previousRoute = ref<Route | null>(null)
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
const needsSecretary = computed(() => metaStore.needsSecretary)
/**
 * `/setup` only renders for a true first-run instance. A `needsSecretary`
 * instance (onboarding finished earlier, secretary missing) or a completed
 * instance must never see the 8-step setup again.
 */
const showSetup = computed(
  () => isSetupRoute.value && !needsSecretary.value && onboardingCompleted.value !== true,
)

const bossSiteText = computed(() => sites.bossSiteText)
/** Bottom-left status bar: leaders (working/idle) + nodes (online/offline). */
const teamSummary = computed(() => teamOverview(agents.agents, nodes.nodes))
const appVersion = computed(() => metaStore.version)
const connected = computed(() => events.status === 'live' || events.status === 'connecting' || events.status === 'idle')

/**
 * Nav red dots aggregate the room unread projection: a section lights up while
 * any of its rooms still has messages after the boss read cursor.
 */
const navUnread = computed<Partial<Record<NavSection, boolean>>>(() => {
  const out: Partial<Record<NavSection, boolean>> = {}
  for (const room of Object.values(rooms.roomsById)) {
    if (rooms.unreadOf(room.id) <= 0) continue
    if (room.kind === 'meeting') out.meetings = true
    else if (room.kind !== 'office') out.leaders = true
  }
  return out
})

/* -------------------------------------------------------------------------- */
/* Mobile page-stack context                                                   */
/* -------------------------------------------------------------------------- */

function leaderOf(leaderId: string) {
  return agents.agents.find((agent) => agent.id === leaderId)
}

function roomWord(room: 'direct' | 'acceptance'): string {
  return room === 'acceptance' ? '验收' : 'Leader 房间'
}

function meetingStatusLabel(status: string | undefined): string {
  if (status === 'requested') return '待确认'
  if (status === 'open') return '进行中'
  if (status === 'cancelled') return '已取消'
  if (status === 'closed') return '已结束'
  return ''
}

const topbarTitle = computed(() => {
  const current = viewRoute.value
  if (current.name === 'leader') return leaderOf(current.leaderId)?.name || 'Leader'
  if (current.name === 'leader-config') return 'Leader 配置'
  if (current.name === 'secretary') return secretary.name || 'Secretary'
  if (current.name === 'meeting') return meetings.byId.get(current.meetingId)?.title || '会议'
  if (current.name === 'meetings') return '会议'
  if (current.name === 'projects' || current.name === 'project' || current.name === 'project-settings' || current.name === 'project-knowledge') {
    if (current.name === 'projects') return '项目'
    return projects.projects.find((item) => item.id === current.projectId)?.name || '项目'
  }
  if (current.name === 'project-requirement') return '需求'
  return meta.value.title
})

const topbarSubtitle = computed(() => {
  const current = viewRoute.value
  if (current.name === 'leader') {
    const leader = leaderOf(current.leaderId)
    if (!leader) return roomWord(current.room)
    const site = sites.byAgentId.get(leader.id)
    const meeting = site?.room?.kind === 'meeting' ? ' · 会议中' : ''
    return `${roomWord(current.room)} · ${leader.runtime}${meeting}`
  }
  if (current.name === 'leader-config') return leaderOf(current.leaderId)?.name || ''
  if (current.name === 'secretary') return 'Secretary'
  if (current.name === 'meeting') {
    const meeting = meetings.byId.get(current.meetingId)
    if (!meeting) return ''
    const count = meeting.participants.length
    return `${meetingStatusLabel(meeting.status)}${count ? ` · ${count} 人` : ''}`
  }
  if (current.name === 'project-knowledge') return '知识库'
  if (current.name === 'project-requirement') {
    const project = projects.projects.find((item) => item.id === current.projectId)
    return project ? project.name : ''
  }
  return ''
})

const context = computed<DetailContext>(() => {
  const current = viewRoute.value
  const leaderId = current.name === 'leader' || current.name === 'leader-config' ? current.leaderId : ''
  const isProjectRoot = current.name === 'project'
  return {
    title: topbarTitle.value,
    subtitle: topbarSubtitle.value,
    site:
      current.name === 'leader' || current.name === 'secretary' || current.name === 'meeting'
        ? bossSiteText.value
        : undefined,
    backLabel: meta.value.backLabel,
    onBack: goBack,
    onConfig:
      current.name === 'leader'
        ? () => go(routePath({ name: 'leader-config', leaderId: leaderId }))
        : isProjectRoot
          ? () => go(routePath({ name: 'project-settings', projectId: current.projectId }))
          : undefined,
    actionLabel: isProjectRoot ? '项目设置' : current.name === 'leader' ? 'Leader 配置' : '设置',
  }
})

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
  secretary.reset()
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
    secretary.load(),
    projects.loadProjects(),
    nodes.load(),
    // Room summaries carry the boss unread projection used by nav / room entries.
    rooms.loadAllRooms(),
  ])
}

function applyRouteGate(): void {
  const completed = onboardingCompleted.value
  const needs = needsSecretary.value
  // Existing instance without a secretary: never re-run onboarding. Land on
  // /leaders (one-time Secretary entry) even when opened directly on /setup.
  if (needs) {
    if (routerRoute.name === 'setup') void router.replace('/leaders')
    return
  }
  // Only a genuinely un-onboarded instance goes to /setup. `undefined` (old
  // hub without the field) keeps the legacy behaviour: no forced redirect.
  if (completed === false && routerRoute.name !== 'setup') {
    void router.replace('/setup')
    return
  }
  if (completed === true && routerRoute.name === 'setup') {
    void router.replace('/leaders')
  }
}

watch(
  () => [session.phase, routerRoute.name, onboardingCompleted.value, needsSecretary.value] as const,
  () => {
    if (session.phase !== 'ready') return
    applyRouteGate()
    const needs = needsSecretary.value
    // Existing instance missing a secretary → land on /leaders and load shell
    // data (agents may be empty) so C's "创建秘书" entry is visible.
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
    sitePanelOpen.value = false
    const main = document.querySelector<HTMLElement>('.main')
    if (main) main.scrollTop = 0
  },
)

watch(
  viewRoute,
  (next, prev) => {
    if (prev) previousRoute.value = prev
    void next
  },
  { flush: 'sync' },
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

function goBack(): void {
  if (isMobile.value && previousRoute.value?.name === 'project-requirement') {
    go(routePath(previousRoute.value))
    return
  }
  const parent = meta.value.backPath
  if (parent) go(parent)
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

function openSitePanel(): void {
  sitePanelOpen.value = true
}

function closeSitePanel(): void {
  sitePanelOpen.value = false
}

function openSettings(): void {
  go('/settings')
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
        v-if="!isMobile"
        :detail="isDetail"
        :page="viewRoute.name"
        :section="meta.section"
        :active="meta.section"
        :boss-site="bossSiteText"
        :connected="connected"
        :summary="teamSummary"
        :version="appVersion"
        :unread="navUnread"
        :on-site-panel="openSitePanel"
        :on-theme="toggleTheme"
        :on-settings="openSettings"
        :on-search="openSearch"
        :on-navigate="go"
      >
        <RouteContent :route="viewRoute" :mobile="false" :on-navigate="go" />
      </DesktopShell>
      <MobileShell
        v-else
        :detail="isDetail"
        :page="viewRoute.name"
        :section="meta.section"
        :active="meta.section"
        :context="context"
        :boss-site="bossSiteText"
        :connected="connected"
        :on-site-panel="openSitePanel"
        :on-theme="toggleTheme"
        :on-search="openSearch"
        :on-navigate="go"
        :dark="ui.dark"
        :unread="navUnread"
      >
        <RouteContent :route="viewRoute" :mobile="true" :on-navigate="go" />
      </MobileShell>
    </template>

    <SearchOverlay v-if="searchOpen" :mobile="isMobile" :on-close="closeSearch" :on-navigate="go" />
    <SitePanel
      v-if="sitePanelOpen"
      :entries="sites.entries"
      :secretary="{ status: secretary.status }"
      :on-close="closeSitePanel"
    />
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
