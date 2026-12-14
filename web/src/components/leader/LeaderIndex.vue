<script setup lang="ts">
import { computed } from 'vue'
import type { Agent, Todo } from '../../api/types'
import { agentPresence, todoLabel } from '../../lib/agent'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import Tag from '../ui/Tag.vue'

const props = defineProps<{
  agents: Agent[]
  selectedId: string
  todos: Todo[]
  loading: boolean
  onCreate: () => void
  onSelect: (agent: Agent) => void
}>()

function todoFor(agentId: string): Todo | undefined {
  return props.todos.find((todo) => todo.status === 'pending' && todo.agentId === agentId)
}

const count = computed(() => props.agents.length)
</script>

<template>
  <div class="leader-index-inner">
    <div class="index-head">
      <span>列表</span>
      <span>{{ String(count).padStart(2, '0') }}</span>
    </div>

    <div v-if="props.loading && !count" class="leader-index-skeleton" aria-hidden="true">
      <div v-for="index in 4" :key="index" class="skeleton-row"></div>
    </div>

    <EmptyState
      v-else-if="!count"
      title="还没有 leader"
      description="先创建一个 leader，然后就可以在直聊里接住它的汇报。"
    >
      <Button variant="solid" size="sm" :on-click="props.onCreate">＋ 创建 leader</Button>
    </EmptyState>

    <button
      v-for="agent in props.agents"
      :key="agent.id"
      type="button"
      class="leader-row"
      :class="{ active: agent.id === props.selectedId }"
      data-testid="leader-row"
      :data-agent-id="agent.id"
      :data-agent-slug="agent.id"
      :aria-current="agent.id === props.selectedId ? 'true' : undefined"
      @click="props.onSelect(agent)"
    >
      <span class="ui-row__leading">
        <span class="leader-avatar-wrap">
          <Avatar :name="agent.name" :seed="agent.id" />
          <span v-if="(agent.unreadCount ?? 0) > 0" class="unread-badge" title="有未读消息" aria-label="有未读消息"></span>
        </span>
      </span>
      <span class="leader-main ui-row__main">
        <span class="leader-top">
          <span class="leader-name">{{ agent.name }}</span>
          <Tag v-if="todoFor(agent.id)">{{ todoLabel(todoFor(agent.id)?.kind ?? 'other') }}</Tag>
          <span class="leader-presence">
            <span class="dot" :class="agentPresence(agent) === 'idle' ? 'idle' : 'busy'"></span>{{ agentPresence(agent) }}
          </span>
        </span>
        <span class="leader-subline">
          <span class="leader-slug mono" data-testid="leader-slug">{{ agent.id }}</span>
          <span class="leader-sep" aria-hidden="true">·</span>
          <span class="leader-runtime">{{ agent.runtime }}</span>
        </span>
        <span v-if="agent.lastMessage" class="leader-desc" :title="agent.lastMessage">{{ agent.lastMessage }}</span>
      </span>
    </button>
  </div>
</template>

<style scoped>
.leader-top .leader-name { flex: 1; min-width: 0; }
.leader-slug {
  display: block;
  max-width: 100%;
  margin-top: 1px;
  font-size: 8.5px;
  line-height: 1.3;
  color: var(--muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
