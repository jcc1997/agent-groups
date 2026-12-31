<script setup lang="ts">
import { computed } from 'vue'
import type { AgentStatus } from '../../api/types'
import StatusDot from './StatusDot.vue'
import Icon from './Icon.vue'

const props = defineProps<{
  status: AgentStatus
  raw?: string
  label: string
  dot?: 'busy' | 'idle' | 'off' | 'stalled'
  retryLabel?: string
  retrying?: boolean
  onRetry?: () => void
}>()

const dotState = computed<'busy' | 'idle' | 'off' | 'stalled'>(() => {
  if (props.dot) return props.dot
  if (props.status === 'busy' || props.status === 'starting') return 'busy'
  if (props.status === 'idle') return 'idle'
  if (props.status === 'stalled' || props.status === 'unreplied') return 'stalled'
  return 'off'
})

const tone = computed(() => {
  if (props.status === 'idle' || props.status === 'busy' || props.status === 'starting') return 'ok'
  if (props.status === 'stalled' || props.status === 'unreplied') return 'warn'
  if (props.status === 'error') return 'bad'
  return 'off'
})
</script>

<template>
  <span
    class="agent-status"
    :class="'agent-status--' + tone"
    data-testid="agent-status"
    :data-status="props.status"
    :data-status-raw="props.raw || ''"
    :title="`${props.label}${props.raw ? ` (${props.raw})` : ''}`"
  >
    <StatusDot :status="dotState" :label="props.label" />
    <span class="agent-status-label">{{ props.label }}</span>
    <button
      v-if="props.status === 'unreplied' && props.onRetry"
      type="button"
      class="agent-status-retry"
      data-testid="unreplied-retry"
      :disabled="props.retrying"
      @click.stop="props.onRetry"
    >
      <Icon name="refresh" :size="11" />
      {{ props.retrying ? '重试中…' : (props.retryLabel || '重试') }}
    </button>
  </span>
</template>

<style scoped>
.agent-status {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-25);
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  color: var(--muted);
  min-width: 0;
}
.agent-status--ok { color: var(--muted); }
.agent-status--warn { color: var(--amber); }
.agent-status--bad { color: var(--red); }
.agent-status--off { color: var(--muted); }
.agent-status-label { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.agent-status-retry {
  display: inline-flex;
  align-items: center;
  gap: var(--space-0-5);
  border: 1px solid currentColor;
  background: none;
  color: inherit;
  border-radius: var(--radius-xs);
  padding: 0 var(--space-1);
  font-size: var(--font-size-8-5);
  line-height: var(--line-height-base);
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .agent-status-retry {
    font-size: 11px;
  }
}
</style>
