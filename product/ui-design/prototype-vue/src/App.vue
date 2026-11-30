<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import type { Leader, Project, Route } from './types'
import type { MeetingState } from './composables/useMeetingStore'
import { leaders as initialLeaders, meetingMessages, projects as initialProjects } from './data'
import { navigate, parseRoute, routeMeta } from './router'
import GlobalNav from './components/GlobalNav.vue'
import AppTopbar from './components/AppTopbar.vue'
import DetailContextbar from './components/DetailContextbar.vue'
import Icon from './components/Icon.vue'
import Avatar from './components/ui/Avatar.vue'
import LeaderPage from './components/LeaderPage.vue'
import MobileTabbar from './components/MobileTabbar.vue'
import ProjectPage from './components/ProjectPage.vue'
import SettingsPage from './components/SettingsPage.vue'
import AccessGate from './components/AccessGate.vue'
import Onboarding from './components/Onboarding.vue'

const params = new URLSearchParams(location.search)
// Base entry always shows the gate. Deep links for review/diff can pass ?token=demo-token.
const token = params.get('token') || ''
const skipOnboarding = params.get('skipOnboarding') === '1'
const entered = ref(Boolean(token))
// In-memory prototype flow, but the current step is carried by the URL so a
// refresh/deep link can restore the same screen. No localStorage.
const onboarded = ref(Boolean(token) && (skipOnboarding || params.get('onboarded') === '1'))
const dark = ref(false)
const route = ref<Route>(parseRoute())
const leaders = ref<Leader[]>(initialLeaders)
const projects = ref<Project[]>(initialProjects)
const meetingStates = reactive<Record<string, MeetingState>>({})
for (const leader of initialLeaders) {
  meetingStates[leader.id] = { pageId: 'p1', messages: [...meetingMessages], draft: '', chatOpen: false }
}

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
const activeProject = computed(() => {
  const current = route.value
  if (current.name === 'project' || current.name === 'project-settings') {
    return projects.value.find((item) => item.id === current.projectId) ?? null
  }
  return null
})

/** Mobile page-stack topbar: one contextual header, no duplicate room header. */
const topbarTitle = computed(() => {
  const current = route.value
  if (current.name === 'leader') return activeLeader.value?.name || 'Leader'
  if (current.name === 'leader-config') return 'Leader 配置'
  if (current.name === 'project' || current.name === 'project-settings') return activeProject.value?.name || '项目'
  return meta.value.title
})
const topbarSubtitle = computed(() => {
  const current = route.value
  if (current.name === 'leader') {
    const leader = activeLeader.value
    if (!leader) return ''
    const roomLabel = current.room === 'direct' ? '直聊' : current.room === 'meeting' ? '会议' : '验收'
    const status = leader.status === 'busy' ? '忙碌' : leader.status === 'idle' ? '空闲' : leader.status === 'stalled' ? '停滞' : '离线'
    return `${roomLabel} · ${leader.runtime} · ${status}`
  }
  if (current.name === 'leader-config') return activeLeader.value?.name || ''
  if (current.name === 'project' || current.name === 'project-settings') return ''
  return ''
})
function openLeaderConfig() {
  if (activeLeader.value) go(`#/leaders/${activeLeader.value.id}/config`)
}

function syncRoute() {
  route.value = parseRoute()
  window.requestAnimationFrame(() => {
    const main = document.querySelector<HTMLElement>('.main')
    if (main) main.scrollTop = 0
  })
}
function go(path: string) {
  navigate(path)
}
function goBack() {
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
  dark.value = !dark.value
  document.documentElement.dataset.theme = dark.value ? 'dark' : 'light'
}
function onFinishOnboarding() {
  onboarded.value = true
  replaceQuery({ onboarded: '1' })
  if (!location.hash) navigate('#/leaders')
}

onMounted(() => {
  document.documentElement.dataset.theme = dark.value ? 'dark' : 'light'
  window.addEventListener('hashchange', syncRoute)
})
onUnmounted(() => window.removeEventListener('hashchange', syncRoute))
</script>

<template>
  <AccessGate v-if="!entered" :on-enter="onEnter" />
  <Onboarding v-else-if="!onboarded" :on-finish="onFinishOnboarding" />
  <div
    v-else
    class="app"
    :class="{ 'has-tabbar': !isDetail }"
    :data-view="isDetail ? 'detail' : 'root'"
    :data-section="meta.section"
    :data-page="route.name"
  >
    <AppTopbar
      :on-theme="toggleTheme"
      :on-settings="() => go('#/settings/access')"
    />

    <DetailContextbar
      v-if="isDetail"
      :title="topbarTitle"
      :subtitle="topbarSubtitle"
      :back-label="meta.backLabel"
      :avatar-name="activeLeader && route.name === 'leader' ? activeLeader.name : ''"
      :avatar-seed="activeLeader?.id"
      :on-back="goBack"
      :on-config="route.name === 'leader' ? openLeaderConfig : undefined"
    />

    <div class="workspace">
      <GlobalNav :active="activeNav" :on-navigate="go" />

      <main class="main">
        <LeaderPage
          v-if="route.name === 'leaders' || route.name === 'leader' || route.name === 'leader-config'"
          :route="route"
          :leaders="leaders"
          :meeting-states="meetingStates"
          :on-navigate="go"
          :on-decide="decideCard"
        />
        <ProjectPage
          v-else-if="route.name === 'projects' || route.name === 'project' || route.name === 'project-settings'"
          :route="route"
          :projects="projects"
          :leaders="leaders"
          :on-navigate="go"
        />
        <SettingsPage
          v-else
          :route="route"
          :leaders="leaders"
          :meeting-states="meetingStates"
          :on-navigate="go"
        />
      </main>
    </div>

    <MobileTabbar v-if="!isDetail" :active="activeNav" :on-navigate="go" />
  </div>
</template>
