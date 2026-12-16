<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import type { SiteEntry } from '../types'
import Avatar from './ui/Avatar.vue'
import Icon from './Icon.vue'

const props = defineProps<{
  entries: SiteEntry[]
  secretary?: { status?: string }
  onClose: () => void
}>()

/** Presence lists Secretary first, then leaders. Boss stays in the topbar; niuma is out of this panel. */
const visibleEntries = computed(() => {
  const secretary = props.entries.filter((entry) => entry.role === 'secretary')
  const leaders = props.entries.filter((entry) => entry.role === 'leader')
  return [...secretary, ...leaders]
})

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') props.onClose()
}
function showRole(entry: SiteEntry): boolean {
  return !entry.name.toLowerCase().includes(entry.roleLabel.toLowerCase())
}
onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))
</script>

<template>
  <div class="site-backdrop" role="presentation" data-testid="site-panel-backdrop" @click.self="props.onClose">
    <aside class="site-panel" role="dialog" aria-modal="true" aria-label="在场位置" data-testid="site-panel">
      <header class="site-panel-head">
        <div>
          <h2>在场</h2>
        </div>
        <button class="icon-btn site-close" type="button" aria-label="关闭在场位置" @click="props.onClose">
          <Icon name="close" :size="16" />
        </button>
      </header>

      <ul v-if="visibleEntries.length" class="site-list">
        <li v-for="entry in visibleEntries" :key="`${entry.role}-${entry.id}`" class="site-row" :class="`site-row--${entry.role}`" data-testid="site-entry" :data-agent-id="entry.id" :data-role="entry.role">
          <span class="site-avatar">
            <Avatar :name="entry.name" :seed="entry.seed ?? entry.id" size="sm" />
            <span v-if="entry.online !== false" class="site-online-dot" aria-hidden="true"></span>
          </span>
          <span class="site-main">
            <span class="site-name-line">
              <b>{{ entry.name }}</b>
              <span v-if="showRole(entry)" class="site-role">{{ entry.roleLabel }}</span>
            </span>
            <span class="site-value mono">site: {{ entry.site }}</span>
          </span>
          <span v-if="entry.role === 'secretary' && props.secretary?.status === 'busy'" class="site-state">工作中</span>
        </li>
      </ul>
      <p v-else class="site-empty">暂无在场角色。</p>
    </aside>
  </div>
</template>

<style scoped>
.site-empty {
  margin: var(--space-4) 0 var(--space-1-5);
  color: var(--muted);
  font-size: 11px;
  line-height: 1.6;
}
</style>
