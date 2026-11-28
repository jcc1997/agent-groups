<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import type { Leader, Project, Route } from './types'
import { leaders as initialLeaders, projects as initialProjects } from './data'
import { navigate, parseRoute } from './router'
import GlobalNav from './components/GlobalNav.vue'
import LeaderPage from './components/LeaderPage.vue'
import ProjectPage from './components/ProjectPage.vue'
import SettingsPage from './components/SettingsPage.vue'

const route = ref<Route>(parseRoute())
const leaders = ref<Leader[]>(initialLeaders)
const projects = ref<Project[]>(initialProjects)

const activeNav = computed(() => {
  if (route.value.name === 'projects' || route.value.name === 'project' || route.value.name === 'project-settings') return 'projects' as const
  if (route.value.name === 'settings') return 'settings' as const
  return 'leaders' as const
})

function syncRoute() {
  route.value = parseRoute()
}
function go(path: string) {
  navigate(path)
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

onMounted(() => window.addEventListener('hashchange', syncRoute))
onUnmounted(() => window.removeEventListener('hashchange', syncRoute))
</script>

<template>
  <div class="app">
    <header class="topbar">
      <div class="brand"><span class="brand-mark">AG</span><span>Agent Groups</span></div>
      <span class="topbar-spacer"></span>
      <span class="conn"><span class="dot"></span>已连接</span>
      <button class="icon-btn" title="搜索">⌕</button>
      <button class="icon-btn" title="主题">◐</button>
      <button class="icon-btn" title="设置" @click="go('#/settings/access')">⚙</button>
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
  </div>
</template>
