<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'
import type { Secretary, SiteEntry } from '../types'
import Avatar from './ui/Avatar.vue'
import Icon from './Icon.vue'

const props = defineProps<{
  entries: SiteEntry[]
  bossSite: string
  secretary: Secretary
  onClose: () => void
}>()

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') props.onClose()
}
onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))
</script>

<template>
  <div class="site-backdrop" role="presentation" @click.self="props.onClose">
    <aside class="site-panel" role="dialog" aria-modal="true" aria-label="在场位置">
      <header class="site-panel-head">
        <div>
          <div class="kicker">PRESENCE</div>
          <h2>在场</h2>
          <p>site = 当前所在 room。只有发消息、强制召回或会议进出场会切换；打开页面不算。</p>
        </div>
        <button class="icon-btn site-close" type="button" aria-label="关闭在场位置" @click="props.onClose">
          <Icon name="close" :size="16" />
        </button>
      </header>

      <div class="site-current">
        <span class="site-current-kicker">Boss 当前 site</span>
        <span class="site-current-value mono">{{ props.bossSite }}</span>
      </div>

      <ul class="site-list">
        <li v-for="entry in props.entries" :key="`${entry.role}-${entry.id}`" class="site-row" :class="`site-row--${entry.role}`">
          <span class="site-avatar">
            <Avatar :name="entry.name" :seed="entry.seed ?? entry.id" size="sm" />
            <span v-if="entry.online !== false" class="site-online-dot" aria-hidden="true"></span>
          </span>
          <span class="site-main">
            <span class="site-name-line">
              <b>{{ entry.name }}</b>
              <span class="site-role">{{ entry.roleLabel }}</span>
            </span>
            <span class="site-value mono">site: {{ entry.site }}</span>
          </span>
          <span v-if="entry.role === 'secretary' && props.secretary.status === 'busy'" class="site-state">工作中</span>
        </li>
      </ul>

      <footer class="site-panel-foot">
        <span>秘书始终与 boss 同步 site。</span>
        <span>共 {{ props.entries.length }} 位</span>
      </footer>
    </aside>
  </div>
</template>
