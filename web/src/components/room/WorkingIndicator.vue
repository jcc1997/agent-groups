<script setup lang="ts">
import { computed } from 'vue'
import { useWorkingStore } from '../../stores/working'
import Avatar from '../ui/Avatar.vue'

/**
 * H3: transient in-room "working / thinking" indication (leader, niuma,
 * cos). Purely presentational: it reads the working store, never a chat
 * message; `data-testid="working-indicator"` / `working-agent` are the stable
 * hooks for live/E2E verification. Not a `.message-item` and not persisted.
 */
const props = defineProps<{
  roomId: string
}>()

const working = useWorkingStore()
const agents = computed(() => working.agentsInRoom(props.roomId))
</script>

<template>
  <div
    v-if="agents.length"
    class="working-indicator"
    role="status"
    aria-live="polite"
    data-testid="working-indicator"
    :data-room-id="props.roomId"
    :data-count="agents.length"
  >
    <div
      v-for="agent in agents"
      :key="agent.agentId"
      class="working-agent"
      data-testid="working-agent"
      :data-agent-id="agent.agentId"
      :data-agent-role="agent.role || undefined"
    >
      <span class="working-avatar">
        <Avatar :name="agent.agentName" :seed="agent.agentId" size="sm" />
        <span class="working-badge" aria-hidden="true"></span>
      </span>
      <span class="working-copy">
        <b class="working-name">{{ agent.agentName }}</b>
        <span class="working-text">干活中<span class="working-dots" aria-hidden="true">…</span></span>
      </span>
    </div>
  </div>
</template>

<style scoped>
.working-indicator {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1-5) var(--space-2);
  width: fit-content;
  max-width: 100%;
  margin: var(--space-1) 0 var(--space-3);
  padding: var(--space-1-25) var(--space-2-5);
  border: 1px dashed var(--hair);
  border-radius: var(--radius-pill);
  background: var(--sheet-2);
  color: var(--muted);
}
.working-agent {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}
.working-avatar {
  position: relative;
  display: inline-flex;
  flex: 0 0 auto;
}
.working-badge {
  position: absolute;
  right: -1px;
  bottom: -1px;
  width: 8px;
  height: 8px;
  border-radius: var(--radius-circle);
  background: var(--copper);
  box-shadow: 0 0 0 2px var(--sheet-2);
  animation: working-pulse 1.2s ease-in-out infinite;
}
.working-copy {
  display: inline-flex;
  align-items: baseline;
  gap: var(--space-1-5);
  min-width: 0;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-1-45);
}
.working-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--ink-2);
  font-weight: var(--font-weight-semibold);
}
.working-text {
  white-space: nowrap;
  color: var(--muted);
}
.working-dots {
  display: inline-block;
  margin-left: var(--space-0-25);
  animation: working-fade 1.2s ease-in-out infinite;
}
@keyframes working-pulse {
  0%,
  100% {
    opacity: 0.35;
    transform: scale(0.85);
  }
  50% {
    opacity: 1;
    transform: scale(1);
  }
}
@keyframes working-fade {
  0%,
  100% {
    opacity: 0.45;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .working-badge,
  .working-dots {
    animation: none;
  }
}
</style>
