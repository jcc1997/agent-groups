<script setup lang="ts">
import Icon from './Icon.vue'
const props = defineProps<{
  active: 'leaders' | 'projects' | 'settings'
  onNavigate: (path: string) => void
}>()
const items = [
  { id: 'leaders', label: 'Leader', path: '#/leaders' },
  { id: 'projects', label: '项目', path: '#/projects' },
  { id: 'settings', label: '设置', path: '#/settings' },
] as const
</script>

<template>
  <aside class="global-nav">
    <div class="nav-label">工作区</div>
    <button
      v-for="item in items"
      :key="item.id"
      class="nav-item"
      :class="{ active: props.active === item.id }"
      @click="props.onNavigate(item.path)"
    >
      <Icon :name="item.id" :size="16" /><span>{{ item.label }}</span>
    </button>

    <footer class="side-foot">
      <div class="foot-kicker">Runtime</div>
      <div class="foot-row"><span>可用</span><b class="mono">2 / 4</b></div>
      <div class="foot-row"><span>数据</span><b class="mono">~/.agent-groups</b></div>
      <div class="foot-path">本地模式 · 127.0.0.1</div>
    </footer>
  </aside>
</template>
