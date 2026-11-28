<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import type { Leader, Project, Route } from './types'
import { leaders as initialLeaders, projects as initialProjects } from './data'
import { navigate, parseRoute, routeMeta } from './router'
import GlobalNav from './components/GlobalNav.vue'
import Icon from './components/Icon.vue'
import LeaderPage from './components/LeaderPage.vue'
import MobileTabbar from './components/MobileTabbar.vue'
import ProjectPage from './components/ProjectPage.vue'
import SettingsPage from './components/SettingsPage.vue'
import AccessGate from './components/AccessGate.vue'
import Onboarding from './components/Onboarding.vue'

const params = new URLSearchParams(location.search)
// Base entry always shows the gate. Deep links for review/diff can pass ?token=demo-token.
const token = params.get('token') || ''
const entered = ref(Boolean(token))
// A bare entry always runs the full first-run flow; explicit token deep links
// restore the saved onboarding state for review/regression screenshots.
const onboarded = ref(Boolean(token) && localStorage.getItem('ag_onboarded') === 'done')
const dark = ref(localStorage.getItem('ag_theme') === 'dark')
const route = ref<Route>(parseRoute())
const leaders = ref<Leader[]>(initialLeaders)
const projects = ref<Project[]>(initialProjects)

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

/** Mobile page-stack topbar: section title + the entity being opened. */
const topbarTitle = computed(() => meta.value.title)
const topbarSubtitle = computed(() => {
  const current = route.value
  if (current.name === 'leader') {
    const leader = activeLeader.value
    return leader ? [leader.name, leader.runtime, leader.status].filter(Boolean).join(' · ') : ''
  }
  if (current.name === 'leader-config') {
    return activeLeader.value ? `${activeLeader.value.name} · 配置` : ''
  }
  if (current.name === 'project' || current.name === 'project-settings') {
    return activeProject.value?.name || ''
  }
  return ''
})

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

function onEnter(value: string) {
  if (!value.trim()) return
  sessionStorage.setItem('ag_token', value.trim())
  entered.value = true
}
function toggleTheme() {
  dark.value = !dark.value
  document.documentElement.dataset.theme = dark.value ? 'dark' : 'light'
  localStorage.setItem('ag_theme', dark.value ? 'dark' : 'light')
}
function onFinishOnboarding() {
  localStorage.setItem('ag_onboarded', 'done')
  onboarded.value = true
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
    <header class="topbar app-topbar" :class="{ 'is-detail': isDetail }">
      <button
        v-if="isDetail"
        type="button"
        class="topbar-back"
        :title="'返回 ' + (meta.backLabel || '上一页')"
        :aria-label="'返回 ' + (meta.backLabel || '上一页')"
        @click="goBack"
      >
        <Icon name="arrow-left" :size="18" />
      </button>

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

      <div v-if="isDetail" class="topbar-context">
        <span class="topbar-title">{{ topbarTitle }}</span>
        <span v-if="topbarSubtitle" class="topbar-sub">{{ topbarSubtitle }}</span>
      </div>

      <span class="topbar-spacer"></span>
      <span class="conn"><span class="dot"></span>已连接</span>
      <div class="topbar-tools">
        <button class="icon-btn" title="搜索"><Icon name="search" /></button>
        <button class="icon-btn" title="切换主题" @click="toggleTheme"><Icon name="sun" /></button>
        <button class="icon-btn" title="设置" @click="go('#/settings')"><Icon name="settings" /></button>
      </div>
    </header>

    <div class="workspace">
      <GlobalNav :active="activeNav" :on-navigate="go" />

      <main class="main">
        <LeaderPage
          v-if="route.name === 'leaders' || route.name === 'leader' || route.name === 'leader-config'"
          :route="route"
          :leaders="leaders"
          :on-navigate="go"
          :on-decide="decideCard"
        />
        <ProjectPage
          v-else-if="route.name === 'projects' || route.name === 'project' || route.name === 'project-settings'"
          :route="route"
          :projects="projects"
          :on-navigate="go"
        />
        <SettingsPage
          v-else
          :route="route"
          :leaders="leaders"
          :on-navigate="go"
        />
      </main>
    </div>

    <MobileTabbar v-if="!isDetail" :active="activeNav" :on-navigate="go" />
  </div>
</template>
