<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import Icon from '../ui/Icon.vue'
import { useMetaStore } from '../../stores/meta'

const route = useRoute()
const meta = useMetaStore()

const items = [
  { id: 'leaders', label: 'Leader', icon: 'leader', path: '/' },
  { id: 'projects', label: '项目', icon: 'projects', path: '/projects' },
  { id: 'settings', label: '设置', icon: 'settings', path: '/settings' },
]

const active = computed(() => {
  if (route.name === 'settings') return 'settings'
  if (String(route.name ?? '').startsWith('project')) return 'projects'
  return 'leaders'
})

const runtimeSummary = computed(() => {
  const total = meta.runtimes.length
  if (!total) return '未检测'
  return `${meta.readyRuntimeCount} / ${total}`
})
</script>

<template>
  <aside class="global-nav" aria-label="主导航">
    <div class="nav-label">工作区</div>
    <router-link
      v-for="item in items"
      :key="item.id"
      :to="item.path"
      class="nav-item nav-item-main"
      :class="{ active: active === item.id }"
      :aria-current="active === item.id ? 'page' : undefined"
    >
      <Icon :name="item.icon" :size="16" />
      <span>{{ item.label }}</span>
    </router-link>
    <footer class="side-foot">
      <div class="foot-kicker">Runtime</div>
      <div class="foot-row"><span>可用</span><b class="mono">{{ runtimeSummary }}</b></div>
      <div class="foot-row"><span>数据</span><b class="mono">{{ meta.dataDir || '~/.agent-groups' }}</b></div>
      <div class="foot-path">本地模式 · 127.0.0.1</div>
    </footer>
  </aside>
</template>

<style scoped>
a.nav-item { text-decoration: none; }
</style>
