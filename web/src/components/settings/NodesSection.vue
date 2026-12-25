<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import { runtimeDisplayName } from '../../api/meta'
import {
  issueNodeJoinToken,
  listNodes,
  renameNode,
  requestNodeUpdate,
  revokeNode,
  type ExecutionNode,
  type NodeJoinToken,
  type NodeStatus,
} from '../../api/nodes'
import { formatShortTime } from '../../lib/settingsView'
import { useAgentsStore } from '../../stores/agents'
import { useEventsStore } from '../../stores/events'
import { useMetaStore } from '../../stores/meta'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import Skeleton from '../ui/Skeleton.vue'

/**
 * Settings → 04 执行节点. Real node registry backed by /nodes:
 * list/poll, one-time join token + `ag node join` command + copy, inline
 * rename, revoke with confirm, revoked history. No fake "default node" or
 * simulated join; missing hub fields degrade to what the hub actually reports.
 */
type NodeTone = 'ok' | 'warn' | 'muted' | 'bad'

const STATUS_META: Record<NodeStatus, { label: string; tone: NodeTone }> = {
  online: { label: '在线', tone: 'ok' },
  recently_lost: { label: '最近失联', tone: 'warn' },
  offline: { label: '离线', tone: 'muted' },
  revoked: { label: '已撤销', tone: 'bad' },
}
const STATUS_ORDER: NodeStatus[] = ['online', 'recently_lost', 'offline', 'revoked']
const legend = STATUS_ORDER.map((status) => ({ status, ...STATUS_META[status] }))

const props = defineProps<{
  /** Reports an in-progress node rename so SettingsPage can guard leaving. */
  onDirtyChange?: (dirty: boolean) => void
}>()

const meta = useMetaStore()
const events = useEventsStore()
const agents = useAgentsStore()
const ui = useUiStore()

const nodes = ref<ExecutionNode[]>([])
const loading = ref(false)
const loaded = ref(false)
const error = ref('')

const joinOpen = ref(false)
const joinLoading = ref(false)
const joinError = ref('')
const joinToken = ref<NodeJoinToken | null>(null)
const copyState = ref<'token' | 'command' | ''>('')

const renamingId = ref('')
const renameValue = ref('')
const renameSaving = ref(false)
const renameError = ref('')
const renamingDirty = computed(() => {
  if (!renamingId.value) return false
  const node = nodes.value.find((item) => item.id === renamingId.value)
  return Boolean(node && renameValue.value.trim() !== node.name)
})
watch(
  renamingDirty,
  (value) => props.onDirtyChange?.(value),
  { immediate: true },
)
const revokingId = ref('')
const updatingId = ref('')

let copyTimer = 0
let pollTimer = 0
let updateReloadTimer = 0

const hubURL = computed(() => meta.meta?.publicUrl || `${window.location.protocol}//${window.location.host}`)
const activeNodes = computed(() => nodes.value.filter((node) => node.status !== 'revoked'))
const revokedNodes = computed(() => nodes.value.filter((node) => node.status === 'revoked'))
const onlineCount = computed(() => activeNodes.value.filter((node) => node.status === 'online').length)
const totalNodeAgents = computed(() =>
  activeNodes.value.reduce((sum, node) => sum + nodeAgentCount(node.id), 0),
)
const joinCommand = computed(() => {
  const token = joinToken.value?.token || '<token>'
  return `ag node join --hub ${hubURL.value} --token ${token} --name <node-name>`
})

function nodeStatus(node: ExecutionNode): { label: string; tone: NodeTone } {
  return STATUS_META[node.status] ?? STATUS_META.offline
}

function nodeTone(node: ExecutionNode): string {
  return `tone-${nodeStatus(node).tone}`
}

function nodeAgentCount(nodeId: string): number {
  return agents.agents.filter((agent) => agent.nodeId === nodeId).length
}

function heartbeatLabel(node: ExecutionNode): string {
  if (!node.lastSeenAt) return '还没有心跳'
  return `心跳 ${formatShortTime(node.lastSeenAt)}`
}

function runtimeChip(runtime: { id: string; version?: string }): string {
  const name = runtimeDisplayName(runtime.id) || runtime.id
  return runtime.version ? `${name} ${runtime.version}` : name
}

async function load(): Promise<void> {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    nodes.value = await listNodes()
    loaded.value = true
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    loading.value = false
  }
}

async function openJoin(): Promise<void> {
  joinOpen.value = true
  joinToken.value = null
  joinError.value = ''
  copyState.value = ''
  joinLoading.value = true
  try {
    joinToken.value = await issueNodeJoinToken()
  } catch (cause) {
    joinError.value = errorMessage(cause)
  } finally {
    joinLoading.value = false
  }
}

function closeJoin(): void {
  joinOpen.value = false
  joinToken.value = null
  joinError.value = ''
  joinLoading.value = false
  copyState.value = ''
}

async function copyText(text: string, kind: 'token' | 'command'): Promise<void> {
  try {
    if (!navigator.clipboard?.writeText) throw new Error('clipboard unavailable')
    await navigator.clipboard.writeText(text)
    copyState.value = kind
    window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => {
      copyState.value = ''
    }, 2200)
  } catch {
    ui.toast('复制失败，请手动选择文本复制。', 'error')
  }
}

function copyJoinToken(): void {
  const token = joinToken.value?.token
  if (token) void copyText(token, 'token')
}

function startRename(node: ExecutionNode): void {
  renamingId.value = node.id
  renameValue.value = node.name
  renameError.value = ''
  void nextTick(() => {
    const input = document.querySelector<HTMLInputElement>('[data-testid="node-rename-input"]')
    input?.focus()
    input?.select()
  })
}

function cancelRename(): void {
  renamingId.value = ''
  renameValue.value = ''
  renameError.value = ''
}

async function saveRename(node: ExecutionNode): Promise<void> {
  if (renameSaving.value) return
  const next = renameValue.value.trim()
  if (!next) {
    renameError.value = '名称不能为空。'
    return
  }
  if (next === node.name) {
    cancelRename()
    return
  }
  renameSaving.value = true
  renameError.value = ''
  try {
    const updated = await renameNode(node.id, next)
    if (updated) {
      nodes.value = nodes.value.map((item) => (item.id === updated.id ? updated : item))
    } else {
      await load()
    }
    renamingId.value = ''
    renameValue.value = ''
    ui.toast('节点已重命名')
  } catch (cause) {
    renameError.value = errorMessage(cause)
    ui.toast(`重命名失败：${renameError.value}`, 'error')
  } finally {
    renameSaving.value = false
  }
}

async function onRevoke(node: ExecutionNode): Promise<void> {
  if (revokingId.value) return
  const result = await ui.confirm({
    title: `撤销节点「${node.name}」？`,
    body: '该节点上的运行中 agent 会停止，且不能再次连接。',
    confirmLabel: '撤销',
    danger: true,
    confirmTestId: 'node-revoke-confirm',
    cancelTestId: 'node-revoke-cancel',
  })
  if (!result.ok) return
  revokingId.value = node.id
  error.value = ''
  try {
    await revokeNode(node.id)
    await load()
    ui.toast('节点已撤销')
  } catch (cause) {
    error.value = `撤销失败：${errorMessage(cause)}`
    ui.toast(error.value, 'error')
  } finally {
    revokingId.value = ''
  }
}

async function onUpdate(node: ExecutionNode): Promise<void> {
  if (updatingId.value) return
  updatingId.value = node.id
  error.value = ''
  try {
    const ticket = await requestNodeUpdate(node.id)
    const target = ticket.version || node.latestVersion || '新版本'
    ui.toast(`已下发更新到 ${target}，节点将重启并重连`)
    window.clearTimeout(updateReloadTimer)
    updateReloadTimer = window.setTimeout(() => {
      void load()
    }, 3000)
  } catch (cause) {
    error.value = `更新失败：${errorMessage(cause)}`
    ui.toast(error.value, 'error')
  } finally {
    updatingId.value = ''
  }
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  if (joinOpen.value) {
    event.preventDefault()
    closeJoin()
    return
  }
  if (renamingId.value) {
    event.preventDefault()
    cancelRename()
  }
}

onMounted(async () => {
  window.addEventListener('keydown', onKeydown)
  void agents.load()
  await load()
  pollTimer = window.setInterval(() => {
    if (!joinOpen.value && !renamingId.value) void load()
  }, 15_000)
})

// SSE reconnect catch-up: refresh the node registry right away.
watch(
  () => events.resyncEpoch,
  (epoch) => {
    if (epoch) void load()
  },
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  window.clearTimeout(copyTimer)
  window.clearInterval(pollTimer)
  window.clearTimeout(updateReloadTimer)
})
</script>

<template>
  <div class="nodes-section" data-testid="nodes-section">
    <div class="node-toolbar">
      <div class="node-toolbar-meta">
        <span class="node-hub mono">hub {{ hubURL }}</span>
        <span class="node-toolbar-count" data-testid="nodes-count">
          {{ onlineCount }} / {{ activeNodes.length }} 在线 · {{ totalNodeAgents }} 个 agent
        </span>
      </div>
      <div class="nodes-actions">
        <Button variant="quiet" size="sm" data-testid="nodes-refresh" :loading="loading" :on-click="load">刷新</Button>
        <Button size="sm" data-testid="nodes-add" :on-click="openJoin">＋ 添加节点</Button>
      </div>
    </div>

    <p v-if="error" class="nodes-error" role="alert" data-testid="nodes-error">
      {{ error }}
      <button type="button" class="nodes-text-btn" @click="load">重试</button>
    </p>

    <Skeleton v-if="loading && !nodes.length" variant="row" :count="3" test-id="nodes-loading" />
    <EmptyState
      v-else-if="!nodes.length && !error && loaded"
      title="还没有执行节点"
      description="执行节点是运行 Leader 和 niuma 的机器。点「＋ 添加节点」获取接入命令；接入后这里会显示在线状态、runtime 和 agent 数。"
      data-testid="nodes-empty"
    />

    <div v-if="activeNodes.length" class="node-table" data-testid="nodes-list">
      <div
        v-for="node in activeNodes"
        :key="node.id"
        class="node-row"
        :class="nodeTone(node)"
        data-testid="node-row"
        :data-node-id="node.id"
        :data-node-status="node.status"
      >
        <div class="node-row-head">
          <span class="node-identity">
            <span class="node-state-chip" :class="nodeTone(node)" data-testid="node-status">
              <span class="dot"></span>{{ nodeStatus(node).label }}
            </span>
            <span
              v-if="!node.compatible"
              class="node-compat-badge"
              data-testid="node-incompat-badge"
              :title="node.compatRange ? `兼容范围 ${node.compatRange}` : '节点构建与当前 Hub 不兼容'"
            >版本不兼容 · 需更新</span>
            <template v-if="renamingId === node.id">
              <input
                v-model="renameValue"
                class="input node-rename-input"
                data-testid="node-rename-input"
                maxlength="120"
                aria-label="节点名称"
                autocomplete="off"
                @keydown.enter.prevent="saveRename(node)"
                @keydown.esc.prevent="cancelRename"
              />
              <span class="node-rename-actions">
                <Button size="sm" variant="solid" data-testid="node-rename-save" :loading="renameSaving" :on-click="() => saveRename(node)">保存</Button>
                <Button size="sm" variant="quiet" data-testid="node-rename-cancel" :on-click="cancelRename">取消</Button>
              </span>
            </template>
            <template v-else>
              <b class="node-name" data-testid="node-name">{{ node.name }}</b>
              <span class="node-heartbeat mono">{{ heartbeatLabel(node) }}</span>
            </template>
          </span>
          <span v-if="renamingId !== node.id" class="node-row-actions">
            <Button
              v-if="node.status === 'online' && node.updateAvailable"
              size="sm"
              variant="quiet"
              data-testid="node-update"
              :loading="updatingId === node.id"
              :title="node.latestVersion ? `更新到 ${node.latestVersion}` : '更新节点构建'"
              :on-click="() => onUpdate(node)"
            >更新</Button>
            <Button size="sm" variant="quiet" data-testid="node-rename" :on-click="() => startRename(node)">重命名</Button>
            <Button
              size="sm"
              variant="quiet"
              class="btn-danger"
              data-testid="node-revoke"
              :loading="revokingId === node.id"
              :on-click="() => onRevoke(node)"
            >撤销</Button>
          </span>
        </div>

        <p v-if="renamingId === node.id && renameError" class="nodes-error" role="alert" data-testid="node-rename-error">
          {{ renameError }}
        </p>

        <div class="node-row-meta">
          <span class="node-meta-item">
            <span class="node-meta-k">平台</span>{{ node.platform || '—' }} · {{ node.arch || '—' }}
          </span>
          <span class="node-meta-item">
            <span class="node-meta-k">daemon</span><span class="mono">{{ node.version || '—' }}</span>
          </span>
          <span v-if="node.compatRange" class="node-meta-item" data-testid="node-compat-range">
            <span class="node-meta-k">兼容范围</span><span class="mono">{{ node.compatRange }}</span>
          </span>
          <span class="node-meta-item">
            <span class="node-meta-k">agents</span>{{ nodeAgentCount(node.id) }}
          </span>
        </div>
        <div class="node-row-line">
          <span class="node-meta-k">可用 runtime</span>
          <span class="node-runtime-chips">
            <span v-for="runtime in node.runtimes" :key="runtime.id" class="node-runtime-chip mono">
              {{ runtimeChip(runtime) }}
            </span>
            <span v-if="!node.runtimes.length" class="config-note">无</span>
          </span>
        </div>
      </div>
    </div>

    <div v-if="revokedNodes.length" class="nodes-revoked" data-testid="nodes-revoked">
      <div class="nodes-revoked-head">已撤销</div>
      <div
        v-for="node in revokedNodes"
        :key="node.id"
        class="nodes-revoked-row"
        data-testid="node-revoked-row"
        :data-node-id="node.id"
      >
        <span class="node-state-chip tone-bad"><span class="dot"></span>已撤销</span>
        <span class="nodes-revoked-name">{{ node.name }}</span>
        <span class="nodes-revoked-meta mono">
          {{ node.platform || '—' }} · {{ node.arch || '—' }}{{ node.revokedAt ? ` · ${formatShortTime(node.revokedAt)} 吊销` : ' · 已吊销' }}
        </span>
      </div>
    </div>

    <div v-if="nodes.length" class="node-legend">
      <span class="node-legend-label">状态</span>
      <span
        v-for="item in legend"
        :key="item.status"
        class="node-legend-item"
        :class="`tone-${item.tone}`"
      >
        <span class="dot"></span>{{ item.label }}
      </span>
    </div>

    <div v-if="joinOpen" class="create-backdrop" @click.self="closeJoin">
      <div
        class="create-dialog node-join-dialog"
        role="dialog"
        aria-modal="true"
        aria-label="添加执行节点"
        data-testid="node-join-dialog"
      >
        <div class="create-dialog-head">
          <h2>添加执行节点</h2>
          <button type="button" class="create-close" aria-label="关闭" @click="closeJoin">×</button>
        </div>

        <p class="node-join-desc">在目标机器上执行一次 join 命令。token 只显示一次。</p>

        <p v-if="joinLoading" class="node-join-status pending" role="status" data-testid="node-join-loading">
          <span class="dot busy"></span><span>正在生成一次性 token…</span>
        </p>
        <p v-else-if="joinError" class="nodes-error" role="alert" data-testid="node-join-error">
          生成加入 token 失败：{{ joinError }}
          <button type="button" class="nodes-text-btn" :disabled="joinLoading" @click="openJoin">重试</button>
        </p>
        <template v-else-if="joinToken">
          <div class="node-join-field">
            <div class="node-join-label">
              <span class="field-label">一次性 token</span>
              <span class="node-join-meta mono">{{ joinToken.expiresAt ? `至 ${joinToken.expiresAt}` : '仅显示一次' }}</span>
            </div>
            <div class="token-box">
              <code class="token-value node-join-code" data-testid="node-join-token">{{ joinToken.token }}</code>
              <Button size="sm" data-testid="node-join-copy-token" :on-click="copyJoinToken">
                {{ copyState === 'token' ? '已复制' : '复制' }}
              </Button>
            </div>
          </div>
          <div class="node-join-field">
            <div class="node-join-label">
              <span class="field-label">加入命令</span>
              <span class="node-join-meta mono">在目标机器执行</span>
            </div>
            <div class="node-command">
              <code data-testid="node-join-command">{{ joinCommand }}</code>
              <Button size="sm" data-testid="node-join-copy-command" :on-click="() => copyText(joinCommand, 'command')">
                {{ copyState === 'command' ? '已复制' : '复制命令' }}
              </Button>
            </div>
            <p class="node-join-footnote">把 <code>&lt;node-name&gt;</code> 换成节点名；token 只能使用一次。</p>
          </div>
          <div class="node-join-status" data-testid="node-join-status">
            <span class="dot idle"></span>
            <span>当前 {{ onlineCount }} 个节点在线。接入后自动出现在列表。</span>
          </div>
        </template>

        <div class="create-actions">
          <Button type="button" data-testid="node-join-close" :on-click="closeJoin">关闭</Button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.nodes-section {
  display: grid;
  gap: var(--space-3);
}
.nodes-actions {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  flex-wrap: wrap;
}
.nodes-error {
  margin: 0;
  font-size: 11px;
  line-height: 1.6;
  color: var(--red);
}
.nodes-note {
  margin: 0;
  font-size: 11px;
  line-height: 1.65;
  color: var(--muted);
}
.nodes-text-btn {
  border: 0;
  background: none;
  padding: 0;
  margin-left: var(--space-1);
  font-size: inherit;
  color: var(--copper-ink);
  text-decoration: underline;
  cursor: pointer;
}
.nodes-text-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.node-heartbeat {
  white-space: nowrap;
}
.node-rename-input {
  width: min(240px, 100%);
  height: 28px;
  padding: 0 var(--space-2);
  font-size: 12px;
}
.node-rename-actions {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
}
.nodes-revoked {
  display: grid;
  gap: var(--space-1-5);
  margin-top: var(--space-1);
  padding-top: var(--space-2-5);
  border-top: 1px dashed var(--hair);
}
.nodes-revoked-head {
  font-family: var(--mono);
  font-size: 8.5px;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--muted);
}
.nodes-revoked-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-wrap: wrap;
  font-size: 11px;
  color: var(--muted);
}
.nodes-revoked-name {
  color: var(--ink-2);
  text-decoration: line-through;
}
.nodes-revoked-meta {
  font-size: 9.5px;
  color: var(--muted);
}
.node-compat-badge {
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--red);
  border-radius: 3px;
  padding: var(--space-0-75) var(--space-1-75);
  background: var(--red-soft);
  color: var(--red);
  font-family: var(--mono);
  font-size: 9px;
  line-height: 1.2;
  letter-spacing: 0.02em;
  white-space: nowrap;
}
</style>
