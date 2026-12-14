<script setup lang="ts">
import { computed, reactive, ref, watchEffect } from 'vue'
import type { Leader, MeetingState, Project, Route } from './types'
import { leaders as initialLeaders, meetingMessages, projects as initialProjects } from './data'
import { navigate, parseRoute, routeMeta, routePath } from './router'
import { useEventListener, useRafFn, useToggle } from '@vueuse/core'
import { useViewport } from './composables/useViewport'
import { generateAgentName } from './lib/agentNames'
import { leaderPresence, roomLabel } from './lib/leader'
import AccessGate from './components/AccessGate.vue'
import Onboarding from './components/Onboarding.vue'
import DesktopShell from './components/DesktopShell.vue'
import MobileShell from './components/MobileShell.vue'
import RouteContent from './components/RouteContent.vue'
import SearchOverlay from './components/SearchOverlay.vue'
import { getNotificationPermission, notifyNewMessage, requestNotificationPermission, type NotificationPermissionState } from './lib/browserNotifications'
import { agentSkills, defaultSkillIds } from './lib/skills'
import { defaultNode } from './lib/nodes'

const params = new URLSearchParams(location.search)
// Base entry always shows the gate. Deep links for review/diff can pass ?token=demo-token.
const token = params.get('token') || ''
const skipOnboarding = params.get('skipOnboarding') === '1'
const entered = ref(Boolean(token))
// In-memory prototype flow, but the current step is carried by the URL so a
// refresh/deep link can restore the same screen. No localStorage.
const onboarded = ref(Boolean(token) && (skipOnboarding || params.get('onboarded') === '1'))
const [dark, toggleDark] = useToggle(false)
const route = ref<Route>(parseRoute())
const previousRoute = ref<Route | null>(null)
const searchOpen = ref(false)
const notificationPermission = ref<NotificationPermissionState>(getNotificationPermission())
const leaders = ref<Leader[]>(initialLeaders)
const projects = ref<Project[]>(initialProjects)
const meetingStates = reactive<Record<string, MeetingState>>({})
for (const leader of initialLeaders) {
  meetingStates[leader.id] = { pageId: 'p1', messages: [...meetingMessages], draft: '', chatOpen: false }
}

const { size } = useViewport()
const isMobile = computed(() => size.value === 'small')
const meta = computed(() => routeMeta(route.value))
const isDetail = computed(() => meta.value.view === 'detail')
const activeNav = computed(() => meta.value.section)

const activeLeader = computed(() => {
  const current = route.value
  if (current.name === 'leader' || current.name === 'leader-config') {
    return leaders.value.find((item) => item.id === current.leaderId) ?? null
  }
  return null
})
const activeRequirement = computed(() => {
  const current = route.value
  if (current.name !== 'project-requirement') return null
  const project = projects.value.find((item) => item.id === current.projectId)
  return project?.requirements.find((item) => item.id === current.requirementId) ?? null
})
const activeProject = computed(() => {
  const current = route.value
  if (current.name === 'project' || current.name === 'project-settings' || current.name === 'project-knowledge' || current.name === 'project-requirement') {
    return projects.value.find((item) => item.id === current.projectId) ?? null
  }
  return null
})

/** Mobile page-stack topbar: one contextual header, no duplicate room header. */
const topbarTitle = computed(() => {
  if (route.value.name === 'project-requirement') return '需求'
  const current = route.value
  if (current.name === 'leader') return activeLeader.value?.name || 'Leader'
  if (current.name === 'leader-config') return 'Leader 配置'
  if (current.name === 'project' || current.name === 'project-settings' || current.name === 'project-knowledge') return activeProject.value?.name || '项目'
  return meta.value.title
})
const topbarSubtitle = computed(() => {
  const current = route.value
  if (current.name === 'leader') {
    const leader = activeLeader.value
    if (!leader) return ''
    return `${roomLabel(current.room)} · ${leader.runtime} · ${leaderPresence(leader)}`
  }
  if (current.name === 'leader-config') return activeLeader.value?.name || ''
  if (current.name === 'project-knowledge') return '知识库'
  if (current.name === 'project-requirement') {
    return activeProject.value && activeRequirement.value
      ? `${activeProject.value.name} / ${activeRequirement.value.title}`
      : ''
  }
  if (current.name === 'project' || current.name === 'project-settings') return ''
  return ''
})
function openLeaderConfig() {
  if (activeLeader.value) go(routePath({ name: 'leader-config', leaderId: activeLeader.value.id }))
}
function openProjectSettings() {
  const current = route.value
  if (current.name === 'project') go(routePath({ name: 'project-settings', projectId: current.projectId }))
}

const { resume: scheduleScrollReset, pause: pauseScrollReset } = useRafFn(
  () => {
    const main = document.querySelector<HTMLElement>('.main')
    if (main) main.scrollTop = 0
    pauseScrollReset()
  },
  { immediate: false },
)

function syncRoute() {
  const next = parseRoute()
  if (routePath(route.value) !== routePath(next)) previousRoute.value = route.value
  route.value = next
  scheduleScrollReset()
}
function go(path: string) {
  navigate(path)
}
async function requestNotifications() {
  notificationPermission.value = await requestNotificationPermission()
}
async function simulateIncomingMessage() {
  if (notificationPermission.value === 'default') await requestNotifications()
  const leader = leaders.value.find((item) => item.id === 'l1')
  if (!leader) return
  const text = '跨零点方案我补了一版，放在会议讨论里，请你确认。'
  meetingStates.l1.messages.push({ id: `sim-${Date.now()}`, name: leader.name, text, at: '现在' })
  notifyNewMessage({ title: `${leader.name} · 会议`, body: text, path: '#/leaders/l1/meeting/chat' })
}
function openSearch() {
  searchOpen.value = true
}
function closeSearch() {
  searchOpen.value = false
}
function onSearchKeydown(event: KeyboardEvent) {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
    event.preventDefault()
    openSearch()
  }
}
useEventListener(window, 'keydown', onSearchKeydown)
function goBack() {
  if (isMobile.value && previousRoute.value?.name === 'project-requirement') {
    go(routePath(previousRoute.value))
    return
  }
  const parent = meta.value.backPath
  if (parent) go(parent)
}
function decideCard(id: string, status: 'approved' | 'rejected') {
  for (const leader of leaders.value) {
    const message = leader.messages.find((m) => m.card?.kind === 'approval' && m.card.id === id)
    if (message?.card?.kind === 'approval') {
      message.card.status = status
      message.unread = false
    }
  }
}

function replaceQuery(updates: Record<string, string>) {
  const url = new URL(location.href)
  for (const [key, value] of Object.entries(updates)) url.searchParams.set(key, value)
  history.replaceState(null, '', url)
}
function onEnter(value: string) {
  if (!value.trim()) return
  entered.value = true
  replaceQuery({ token: value.trim() })
}
function toggleTheme() {
  toggleDark()
}
function createLeader(value: { name: string; runtime: string; model?: string; nodeId?: string; prompt?: string; skills?: string[] }) {
  const id = `l${Date.now()}`
  const slug = generateAgentName().slug
  leaders.value.push({
    id,
    slug,
    name: value.name,
    runtime: value.runtime,
    model: value.model,
    prompt: value.prompt,
    nodeId: value.nodeId ?? defaultNode()?.id,
    status: 'idle',
    messages: [],
  })
  agentSkills[id] = [...(value.skills ?? defaultSkillIds())]
  meetingStates[id] = { pageId: 'p1', messages: [...meetingMessages], draft: '', chatOpen: false }
  go(routePath({ name: 'leader', leaderId: id, room: 'direct' }))
}
function createProject(value: { name: string }) {
  const id = `p${Date.now()}`
  projects.value.push({ id, name: value.name, description: '', requirements: [] })
  go(routePath({ name: 'project', projectId: id }))
}
function onFinishOnboarding() {
  onboarded.value = true
  replaceQuery({ onboarded: '1' })
  if (!location.hash) navigate(routePath({ name: 'leaders' }))
}

watchEffect(() => {
  document.documentElement.dataset.theme = dark.value ? 'dark' : 'light'
})

useEventListener(window, 'hashchange', syncRoute)
</script>

<template>
  <AccessGate v-if="!entered" :on-enter="onEnter" />
  <Onboarding v-else-if="!onboarded" :on-finish="onFinishOnboarding" />
  <DesktopShell
    v-else-if="!isMobile"
    :detail="isDetail"
    :page="route.name"
    :section="meta.section"
    :active="activeNav"
    :on-theme="toggleTheme"
    :on-settings="() => go(routePath({ name: 'settings', section: 'access' }))"
    :on-search="openSearch"
    :on-navigate="go"
  >
    <RouteContent
      :route="route"
      :leaders="leaders"
      :projects="projects"
      :meeting-states="meetingStates"
      :mobile="isMobile"
      :on-navigate="go"
      :on-decide="decideCard"
      :on-create-leader="createLeader"
      :on-create-project="createProject"
      :notification-permission="notificationPermission"
      :on-request-notifications="requestNotifications"
      :on-simulate-message="simulateIncomingMessage"
    />
  </DesktopShell>

  <MobileShell
    v-else
    :detail="isDetail"
    :page="route.name"
    :section="meta.section"
    :active="activeNav"
    :context="{
      title: topbarTitle,
      subtitle: topbarSubtitle,
      backLabel: meta.backLabel,
      avatarName: activeLeader && route.name === 'leader' ? activeLeader.name : '',
      avatarSeed: activeLeader?.id,
      onBack: goBack,
      onConfig: route.name === 'leader'
        ? openLeaderConfig
        : route.name === 'project'
          ? openProjectSettings
          : undefined,
      actionLabel: route.name === 'project' ? '项目设置' : 'Leader 配置',
    }"
    :on-navigate="go"
    :dark="dark"
    :on-theme="toggleTheme"
    :on-search="openSearch"
  >
    <RouteContent
      :route="route"
      :leaders="leaders"
      :projects="projects"
      :meeting-states="meetingStates"
      :mobile="isMobile"
      :on-navigate="go"
      :on-decide="decideCard"
      :on-create-leader="createLeader"
      :on-create-project="createProject"
      :notification-permission="notificationPermission"
      :on-request-notifications="requestNotifications"
      :on-simulate-message="simulateIncomingMessage"
    />
  </MobileShell>

  <SearchOverlay
    v-if="searchOpen"
    :mobile="isMobile"
    :leaders="leaders"
    :projects="projects"
    :on-close="closeSearch"
    :on-navigate="go"
  />
</template>
