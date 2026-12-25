<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import router, { routePath } from '../router'
import { resolveCosStatus } from '../lib/cosStatus'
import { useCoSStore } from '../stores/cos'
import { useNodesStore } from '../stores/nodes'
import Icon from './Icon.vue'

const props = defineProps<{
  connected?: boolean
  onTheme: () => void
  onSearch: () => void
  onNavigate?: (path: string) => void
}>()

const injectedRouter = useRouter()
const cos = useCoSStore()
const nodes = useNodesStore()
const status = computed(() => resolveCosStatus(cos.agent, nodes.nodes))
const hasCos = computed(() => Boolean(cos.id || cos.name))
const toggleState = computed(() => (status.value.state === 'ok' ? 'ok' : status.value.state))
const toggleTitle = computed(() =>
  status.value.state === 'ok'
    ? `${cos.name || 'CoS'} · 正常`
    : status.value.summary || status.value.message,
)

function openCos(): void {
  if (!cos.id) return
  const path = routePath({ name: 'leader-config', leaderId: cos.id })
  // Module 7 (CoS Chat floating window) will take over this toggle's click;
  // until then it opens the CoS agent page.
  if (props.onNavigate) props.onNavigate(path)
  else if (injectedRouter) void injectedRouter.push(path)
  else void router.push(path)
}
</script>

<template>
  <header class="topbar app-topbar">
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

    <span class="topbar-spacer"></span>
    <button
      v-if="hasCos"
      type="button"
      class="cos-toggle"
      :class="{ 'is-bad': status.state !== 'ok' }"
      :data-state="toggleState"
      data-testid="cos-status-toggle"
      :title="toggleTitle"
      :aria-label="`CoS 状态：${toggleTitle}`"
      @click="openCos"
    >
      <span
        class="dot"
        :class="{
          busy: cos.status === 'busy' || cos.status === 'starting',
          off: status.state !== 'ok',
        }"
      ></span>
      <span class="cos-toggle-name">{{ cos.name || 'CoS' }}</span>
      <span v-if="status.state !== 'ok'" class="cos-toggle-badge">{{ status.state === 'error' ? '异常' : '离线' }}</span>
    </button>
    <span class="conn" data-testid="sse-status" :data-state="props.connected === false ? 'disconnected' : 'connected'"><span class="dot" :class="{ off: props.connected === false }"></span>{{ props.connected === false ? '重连中…' : '已连接' }}</span>
    <div class="topbar-tools">
      <button class="icon-btn" title="搜索" aria-label="搜索" data-testid="search-trigger" @click="props.onSearch"><Icon name="search" /></button>
      <button class="icon-btn" title="切换主题" aria-label="切换主题" data-testid="theme-toggle" @click="props.onTheme"><Icon name="sun" /></button>
    </div>
  </header>
</template>

<style scoped>
.cos-toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  height: 26px;
  padding: 0 var(--space-2);
  border: 1px solid var(--hair);
  border-radius: 999px;
  background: var(--sheet);
  color: var(--ink-2);
  font-size: 11px;
  line-height: 1;
  cursor: pointer;
}
.cos-toggle:hover { border-color: var(--hair-strong); color: var(--ink); }
.cos-toggle.is-bad {
  border-color: var(--red);
  background: var(--red-soft);
  color: var(--red);
}
.cos-toggle-name { max-width: 120px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cos-toggle-badge { font-size: 9px; font-weight: 600; }
</style>
