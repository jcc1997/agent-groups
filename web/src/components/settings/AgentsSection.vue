<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import { listNodes, type ExecutionNode } from '../../api/nodes'
import { agentStatusLabel, workerRoleLabel } from '../../lib/agent'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useMetaStore } from '../../stores/meta'
import Avatar from '../ui/Avatar.vue'
import EmptyState from '../ui/EmptyState.vue'
import Skeleton from '../ui/Skeleton.vue'
import Tag from '../ui/Tag.vue'

/**
 * Settings → 03 Agents: read-only overview of leaders + niuma (never the
 * cos; it lives in its own section). Node names/tones are joined from
 * the real `/nodes` list; the data path falls back to `<dataDir>/agents/<id>`.
 */
const agentsStore = useAgentsStore()
const events = useEventsStore()
const meta = useMetaStore()

const nodes = ref<ExecutionNode[]>([])
const nodesError = ref('')

const list = computed(() => agentsStore.agents.filter((agent) => agent.role !== 'cos'))
const dataDir = computed(() => meta.dataDir || meta.meta?.dataDir || '~/.agent-groups')
const nodesById = computed(() => new Map(nodes.value.map((node) => [node.id, node])))

const loading = computed(() => agentsStore.loading && !list.value.length)
const loadError = computed(() => agentsStore.error)

function roleLabel(role: string, roleTemplate?: string): string {
  if (role === 'leader') return 'leader'
  if (role === 'niuma') {
    const template = roleTemplate?.trim()
    return template ? `niuma · ${workerRoleLabel(template)}` : 'niuma'
  }
  return role || 'agent'
}

function nodeLabel(nodeId?: string): string {
  if (!nodeId) return '未分配'
  return nodesById.value.get(nodeId)?.name || nodeId
}

function nodeTone(nodeId?: string): string {
  if (!nodeId) return ''
  const status = nodesById.value.get(nodeId)?.status
  if (status === 'recently_lost') return 'tone-warn'
  if (status === 'revoked') return 'tone-bad'
  if (status === 'offline') return 'tone-muted'
  return ''
}

function statusTone(status: string, statusRaw?: string): string {
  if (status === 'idle' && statusRaw === 'created') return ''
  if (status === 'idle' || status === 'busy' || status === 'starting') return 'ok'
  if (status === 'stalled' || status === 'unreplied' || status === 'error') return 'warn'
  return ''
}

function workspaceOf(agentId: string, workspace?: string): string {
  if (workspace) return workspace
  return `${dataDir.value}/agents/${agentId}`
}

async function load(): Promise<void> {
  nodesError.value = ''
  const [agentsResult, nodesResult] = await Promise.allSettled([agentsStore.load(true), listNodes()])
  void agentsResult
  if (nodesResult.status === 'fulfilled') {
    nodes.value = nodesResult.value
  } else {
    nodes.value = []
    nodesError.value = errorMessage(nodesResult.reason)
  }
}

async function refreshNodes(): Promise<void> {
  nodesError.value = ''
  try {
    nodes.value = await listNodes()
  } catch (cause) {
    nodes.value = []
    nodesError.value = errorMessage(cause)
  }
}

onMounted(() => {
  void load()
})

// SSE reconnect catch-up: agents refresh globally; only the local node list is ours.
watch(
  () => events.resyncEpoch,
  (epoch) => {
    if (epoch) void refreshNodes()
  },
)
</script>

<template>
  <div class="agents-section">
    <Skeleton v-if="loading" variant="row" :count="3" test-id="agents-loading" />

    <p v-else-if="loadError && !list.length" class="set-inline-error" role="alert" data-testid="agents-error">
      读取 agents 失败：{{ loadError }}
      <button type="button" class="set-text-btn" @click="load">重试</button>
    </p>

    <EmptyState
      v-else-if="!list.length"
      title="还没有 leader 或 niuma"
      description="创建 Leader 后，它会带着 niuma 在房间里推进目标；Leader 和 niuma 都会列在这里。在房间页点「＋ 创建 leader」开始。"
      data-testid="agents-empty"
    />

    <div v-else class="agents-list" data-testid="agents-list">
      <p v-if="loadError" class="set-inline-error" role="alert">
        读取 agents 失败：{{ loadError }}
        <button type="button" class="set-text-btn" @click="load">重试</button>
      </p>
      <p v-if="nodesError" class="set-inline-note">节点名称暂不可用，显示节点 id。</p>
      <div
        v-for="agent in list"
        :key="agent.id"
        class="def-row agent-setting-row"
        data-testid="agent-row"
        :data-agent-id="agent.id"
        :data-role="agent.role"
      >
        <div class="agent-main">
          <Avatar :name="agent.name" :seed="agent.id" />
          <div class="agent-copy">
            <div class="def-k">
              {{ agent.name }}<Tag class="set-tag">{{ roleLabel(agent.role, agent.roleTemplate) }}</Tag>
            </div>
            <div class="def-d">
              {{ agent.runtime }}<template v-if="agent.model"> · {{ agent.model }}</template> ·
              <span class="node-inline" :class="nodeTone(agent.nodeId)">{{ nodeLabel(agent.nodeId) }}</span>
            </div>
            <div class="def-d">
              <span class="mono" data-testid="agent-slug" :data-agent-slug="agent.id">{{ agent.id }}</span>
              <span class="agent-path mono" data-testid="agent-workspace">{{ workspaceOf(agent.id, agent.workspace) }}</span>
            </div>
          </div>
        </div>
        <div class="def-v">
          <span class="status-inline" :class="statusTone(agent.status, agent.statusRaw)" data-testid="agent-status">
            {{ agentStatusLabel(agent) }}
          </span>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.agents-section {
  display: grid;
}
.set-loading,
.set-empty {
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--muted);
  padding: var(--space-1) 0;
}
.set-inline-error {
  margin: 0 0 var(--space-2);
  font-size: 11px;
  line-height: 1.6;
  color: var(--red);
}
.set-inline-note {
  margin: 0 0 var(--space-2);
  font-size: 10.5px;
  line-height: 1.6;
  color: var(--muted);
}
.set-text-btn {
  border: 0;
  background: none;
  padding: 0;
  margin-left: var(--space-1);
  font-size: inherit;
  color: var(--copper-ink);
  text-decoration: underline;
  cursor: pointer;
}
.agent-copy {
  min-width: 0;
}
.agent-setting-row {
  align-items: center;
}
.agent-path {
  margin-left: var(--space-2);
  font-size: 10px;
  color: var(--muted);
  overflow-wrap: anywhere;
}
</style>
