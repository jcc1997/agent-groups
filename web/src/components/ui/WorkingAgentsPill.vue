<script setup lang="ts">
import { computed, ref } from 'vue'
import { selectWorkingAgents, type WorkingAgentItem } from '../../lib/workingAgents'
import { useAgentsStore } from '../../stores/agents'
import { useCoSStore } from '../../stores/cos'
import { useNodesStore } from '../../stores/nodes'
import { useWorkingStore } from '../../stores/working'

const props = defineProps<{
  onNavigate: (path: string) => void
  compact?: boolean
}>()

const working = useWorkingStore()
const agents = useAgentsStore()
const nodes = useNodesStore()
const cos = useCoSStore()

const expanded = ref(false)

/** Non-CoS agents currently working (role/id, status and offline filtered). */
const selection = computed(() =>
  selectWorkingAgents({
    entries: working.byAgent,
    agents: agents.byId,
    nodes: nodes.nodes,
    cosId: cos.id,
    now: Date.now(),
  }),
)
const items = computed(() => selection.value.items)
const count = computed(() => selection.value.count)

function toggle(): void {
  expanded.value = !expanded.value
}

function openItem(item: WorkingAgentItem): void {
  if (!item.path) return
  props.onNavigate(item.path)
  expanded.value = false
}
</script>

<template>
  <div
    class="working-pill"
    :class="{ 'working-pill--zero': count === 0, 'working-pill--compact': props.compact }"
    data-testid="working-agents"
  >
    <button
      type="button"
      class="working-pill__button"
      data-testid="working-agents-pill"
      :aria-expanded="expanded"
      aria-controls="working-agents-list"
      :aria-label="`${count} 个 Agent 工作中`"
      @click="toggle"
    >
      <span class="working-pill__dot" aria-hidden="true"></span>
      <span class="working-pill__text">{{ count }} 个 Agent 工作中</span>
      <span class="working-pill__badge" aria-hidden="true">{{ count }}</span>
    </button>
    <ul
      v-if="expanded"
      id="working-agents-list"
      class="working-pill__list"
      data-testid="working-agents-list"
    >
      <li
        v-if="items.length === 0"
        class="working-pill__empty"
        data-testid="working-agents-empty"
      >
        当前没有 Agent 在工作
      </li>
      <li v-for="item in items" :key="item.agentId" class="working-pill__row">
        <button
          type="button"
          class="working-pill__item"
          data-testid="working-agent-item"
          :data-agent-id="item.agentId"
          :disabled="!item.path"
          :title="item.path ? item.agentName : '该 Agent 当前没有可跳转的房间'"
          @click="openItem(item)"
        >
          <span class="working-pill__name">{{ item.agentName }}</span>
          <span v-if="item.role" class="working-pill__role">{{ item.role }}</span>
        </button>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.working-pill {
  margin-top: var(--space-4);
  padding: 0 var(--space-1);
  min-width: 0;
}
.working-pill__button {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  width: 100%;
  min-width: 0;
  border: 1px solid var(--hair);
  background: var(--sheet);
  color: var(--ink);
  border-radius: var(--radius-pill);
  padding: var(--space-1-5) var(--space-2-5);
  font-size: var(--font-size-md);
  font-weight: var(--font-weight-medium);
  text-align: left;
  cursor: pointer;
}
.working-pill__button:hover {
  border-color: var(--ink-2);
}
.working-pill__dot {
  flex: 0 0 auto;
  width: 6px;
  height: 6px;
  border-radius: var(--radius-circle);
  background: var(--green);
}
.working-pill__text {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.working-pill__badge {
  display: none;
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  color: var(--ink);
}
.working-pill--zero .working-pill__button {
  border-color: transparent;
  background: transparent;
  color: var(--muted);
}
.working-pill--zero .working-pill__dot {
  background: var(--muted);
}
.working-pill--compact {
  padding: 0;
}
.working-pill--compact .working-pill__button {
  justify-content: center;
  padding: var(--space-1-5) 0;
}
.working-pill--compact .working-pill__text {
  display: none;
}
.working-pill--compact .working-pill__badge {
  display: inline;
}
.working-pill__list {
  list-style: none;
  margin: var(--space-1-5) 0 0;
  padding: 0;
  display: grid;
  gap: var(--space-0-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  padding: var(--space-1);
}
.working-pill__empty {
  padding: var(--space-1-5) var(--space-2);
  font-size: var(--font-size-sm);
  color: var(--muted);
}
.working-pill__item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-width: 0;
  border: 0;
  background: none;
  border-radius: var(--radius-md);
  padding: var(--space-1-5) var(--space-2);
  font-size: var(--font-size-md);
  color: var(--ink-2);
  text-align: left;
  cursor: pointer;
}
.working-pill__item:hover:not(:disabled) {
  background: var(--sheet-2);
  color: var(--ink);
}
.working-pill__item:disabled {
  cursor: default;
  color: var(--muted);
}
.working-pill__name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.working-pill__role {
  flex: 0 0 auto;
  margin-left: auto;
  font-family: var(--mono);
  font-size: var(--font-size-2xs);
  color: var(--muted);
}
</style>
