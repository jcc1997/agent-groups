<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { issueNodeJoinToken, listNodes, renameNode, revokeNode, type ExecutionNode, type NodeJoinToken, type NodeStatus } from '../../api/nodes'
import { errorMessage } from '../../api/client'
import { useMetaStore } from '../../stores/meta'
import Button from '../ui/Button.vue'
import Tag from '../ui/Tag.vue'

const meta = useMetaStore()
const nodes = ref<ExecutionNode[]>([])
const loading = ref(false)
const error = ref('')
const joinOpen = ref(false)
const joinToken = ref<NodeJoinToken | null>(null)
const joinLoading = ref(false)
const joinError = ref('')
const copyState = ref<'token' | 'command' | ''>('')
let copyTimer = 0
let pollTimer = 0

const STATUS: Record<NodeStatus, { label: string; tone: string }> = {
  online: { label: '在线', tone: 'ok' },
  recently_lost: { label: '最近失联', tone: 'warn' },
  offline: { label: '离线', tone: 'muted' },
  revoked: { label: '已撤销', tone: 'bad' },
}

const onlineCount = computed(() => nodes.value.filter((node) => node.status === 'online').length)
const activeNodes = computed(() => nodes.value.filter((node) => node.status !== 'revoked'))
const revokedNodes = computed(() => nodes.value.filter((node) => node.status === 'revoked'))
const hubURL = computed(() => meta.meta?.publicUrl || `${window.location.protocol}//${window.location.host}`)
const joinCommand = computed(() => {
  const token = joinToken.value?.token || '<token>'
  return `ag node join --hub ${hubURL.value} --token ${token} --name <node-name>`
})

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    nodes.value = await listNodes()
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
  copyState.value = ''
}

async function copyText(text: string, kind: 'token' | 'command'): Promise<void> {
  try {
    await navigator.clipboard.writeText(text)
    copyState.value = kind
    window.clearTimeout(copyTimer)
    copyTimer = window.setTimeout(() => { copyState.value = '' }, 2000)
  } catch {
    copyState.value = ''
  }
}

async function onRename(node: ExecutionNode): Promise<void> {
  const next = window.prompt('节点名称', node.name)
  if (next === null) return
  try {
    const updated = await renameNode(node.id, next.trim())
    if (updated) nodes.value = nodes.value.map((item) => item.id === updated.id ? updated : item)
    else await load()
  } catch (cause) {
    error.value = errorMessage(cause)
  }
}

async function onRevoke(node: ExecutionNode): Promise<void> {
  if (!window.confirm(`撤销节点「${node.name}」？该节点上的运行中 agent 会停止，且不能再次连接。`)) return
  try {
    await revokeNode(node.id)
    await load()
  } catch (cause) {
    error.value = errorMessage(cause)
  }
}

function statusOf(node: ExecutionNode): { label: string; tone: string } {
  return STATUS[node.status] ?? STATUS.offline
}

function heartbeatLabel(node: ExecutionNode): string {
  if (!node.lastSeenAt) return '还没有心跳'
  const at = new Date(node.lastSeenAt)
  if (Number.isNaN(at.getTime())) return node.lastSeenAt
  return `最后心跳 ${at.toLocaleString()}`
}

function runtimeLabel(node: ExecutionNode): string {
  if (!node.runtimes.length) return '尚未上报 runtime'
  return node.runtimes.map((runtime) => `${runtime.id}${runtime.version ? ` ${runtime.version}` : ''}`).join(' · ')
}

onMounted(async () => {
  await load()
  pollTimer = window.setInterval(() => { void load() }, 15_000)
})
onUnmounted(() => {
  window.clearTimeout(copyTimer)
  window.clearInterval(pollTimer)
})
</script>

<template>
  <div class="nodes-section">
    <div class="nodes-toolbar">
      <div class="nodes-summary">
        <span class="nodes-hub">{{ hubURL }}</span>
        <span class="nodes-count">{{ onlineCount }} / {{ activeNodes.length }} 在线</span>
        <span class="nodes-muted">Node 出站连接 Hub；agent 的工作区与凭据留在节点本机。</span>
      </div>
      <div class="nodes-actions">
        <Button variant="quiet" size="sm" :loading="loading" @click="load">刷新</Button>
        <Button size="sm" @click="openJoin">＋ 添加节点</Button>
      </div>
    </div>

    <p v-if="error" class="nodes-error" role="alert">{{ error }}</p>
    <div v-if="loading && !nodes.length" class="nodes-empty">正在读取执行节点…</div>
    <div v-else-if="!nodes.length" class="nodes-empty">
      还没有执行节点。添加一台节点后，leader / niuma 才能在那台机器上运行。
    </div>
    <div v-else class="nodes-list">
      <div v-for="node in activeNodes" :key="node.id" class="node-card" :class="`is-${node.status}`">
        <div class="node-card-head">
          <div class="node-identity">
            <span class="node-dot" :class="`is-${node.status}`"></span>
            <strong class="node-name">{{ node.name }}</strong>
            <Tag :class="['node-status', `tone-${statusOf(node).tone}`]">{{ statusOf(node).label }}</Tag>
          </div>
          <div v-if="node.status !== 'revoked'" class="node-actions">
            <button type="button" class="node-link" @click="onRename(node)">重命名</button>
            <button type="button" class="node-link danger" @click="onRevoke(node)">撤销</button>
          </div>
        </div>
        <div class="node-meta">
          <span>{{ node.platform || '平台未知' }} · {{ node.arch || '架构未知' }}</span>
          <span>daemon {{ node.version || '—' }}</span>
          <span>{{ heartbeatLabel(node) }}</span>
        </div>
        <div class="node-runtimes">
          <span class="node-runtimes-label">Runtime</span>
          <span class="node-runtimes-value">{{ runtimeLabel(node) }}</span>
        </div>
      </div>
    </div>

    <div v-if="revokedNodes.length" class="nodes-revoked">
      <span class="nodes-muted">已撤销：</span>
      <span v-for="node in revokedNodes" :key="node.id" class="nodes-revoked-item">{{ node.name }}</span>
    </div>

    <Teleport to="body">
      <div v-if="joinOpen" class="create-backdrop" @click.self="closeJoin">
        <div class="create-dialog node-join-dialog" role="dialog" aria-label="添加执行节点">
          <div class="create-dialog-head">
            <div>
              <div class="kicker">NODE</div>
              <h2>添加执行节点</h2>
            </div>
            <button type="button" class="create-close" aria-label="关闭" @click="closeJoin">×</button>
          </div>
          <p class="node-join-desc">
            在目标机器上执行一次 join 命令。token 只在这里显示一次；daemon 接入后会自动上报本机 runtime。
          </p>
          <div v-if="joinLoading" class="nodes-empty">正在生成一次性 token…</div>
          <p v-else-if="joinError" class="nodes-error" role="alert">{{ joinError }}</p>
          <template v-else-if="joinToken">
            <div class="node-join-field">
              <div class="node-join-label">
                <span class="field-label">一次性 token</span>
                <span class="nodes-muted">{{ joinToken.expiresAt ? `至 ${joinToken.expiresAt}` : '仅显示一次' }}</span>
              </div>
              <div class="node-join-row">
                <code class="node-join-code">{{ joinToken.token }}</code>
                <Button size="sm" @click="copyText(joinToken.token, 'token')">{{ copyState === 'token' ? '已复制' : '复制' }}</Button>
              </div>
            </div>
            <div class="node-join-field">
              <div class="node-join-label">
                <span class="field-label">加入命令</span>
                <span class="nodes-muted">在目标机器执行</span>
              </div>
              <div class="node-join-row">
                <code class="node-join-code command">{{ joinCommand }}</code>
                <Button size="sm" @click="copyText(joinCommand, 'command')">{{ copyState === 'command' ? '已复制' : '复制命令' }}</Button>
              </div>
              <p class="node-join-hint">把 <code>&lt;node-name&gt;</code> 换成节点名；token 只能使用一次。</p>
            </div>
          </template>
          <div class="create-actions">
            <Button type="button" @click="closeJoin">关闭</Button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.nodes-section { display: grid; gap: var(--space-4); }
.nodes-toolbar { display: flex; align-items: flex-end; justify-content: space-between; gap: var(--space-4); flex-wrap: wrap; }
.nodes-summary { display: grid; gap: 3px; }
.nodes-hub { font-family: var(--mono); font-size: 10px; color: var(--ink-2); }
.nodes-count { font-size: 12px; color: var(--ink); }
.nodes-muted { font-size: 10px; color: var(--muted); line-height: 1.5; }
.nodes-actions { display: flex; gap: var(--space-1-5); flex-wrap: wrap; }
.nodes-list { display: grid; gap: var(--space-2); }
.nodes-empty { padding: var(--space-4); border: 1px dashed var(--hair-strong); border-radius: 9px; font-size: 11px; color: var(--muted); }
.nodes-error { margin: 0; font-size: 11px; color: var(--red); line-height: 1.6; }
.node-card { border: 1px solid var(--hair); border-radius: 9px; background: var(--sheet); padding: var(--space-3); display: grid; gap: var(--space-2); }
.node-card.is-revoked { opacity: .68; }
.node-card-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
.node-identity { display: flex; align-items: center; gap: var(--space-2); min-width: 0; }
.node-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--muted); flex: 0 0 auto; }
.node-dot.is-online { background: var(--green); }
.node-dot.is-recently_lost { background: var(--amber); }
.node-dot.is-revoked { background: var(--red); }
.node-name { font-size: 12.5px; font-weight: 600; color: var(--ink); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.node-status.tone-ok { color: var(--green); }
.node-status.tone-warn { color: var(--amber); }
.node-status.tone-bad { color: var(--red); }
.node-status.tone-muted { color: var(--muted); }
.node-actions { display: flex; align-items: center; gap: var(--space-2); }
.node-link { border: 0; background: none; padding: 0; color: var(--muted); font-size: 10px; cursor: pointer; }
.node-link:hover { color: var(--ink); }
.node-link.danger:hover { color: var(--red); }
.node-meta { display: flex; align-items: center; gap: var(--space-3); flex-wrap: wrap; font-family: var(--mono); font-size: 9px; color: var(--muted); }
.node-runtimes { display: flex; gap: var(--space-2); align-items: baseline; padding-top: var(--space-1-5); border-top: 1px dashed var(--hair); font-size: 10px; }
.node-runtimes-label { color: var(--muted); font-size: 8.5px; text-transform: uppercase; letter-spacing: .06em; flex: 0 0 auto; }
.node-runtimes-value { font-family: var(--mono); font-size: 9.5px; color: var(--ink-2); }
.nodes-revoked { display: flex; align-items: baseline; gap: var(--space-2); flex-wrap: wrap; }
.nodes-revoked-item { font-size: 10px; color: var(--muted); text-decoration: line-through; }
.node-join-dialog { width: min(620px, 100%); }
.node-join-desc { margin: 0; font-size: 11px; line-height: 1.7; color: var(--muted); }
.node-join-field { display: grid; gap: var(--space-1-5); }
.node-join-label { display: flex; justify-content: space-between; gap: var(--space-2); align-items: baseline; }
.node-join-row { display: flex; align-items: center; gap: var(--space-2); border: 1px solid var(--hair); border-radius: var(--r-sm); background: var(--sheet-2); padding: var(--space-1-5) var(--space-2); }
.node-join-code { flex: 1; min-width: 0; font-family: var(--mono); font-size: 10.5px; color: var(--ink-2); overflow-wrap: anywhere; }
.node-join-code.command { line-height: 1.6; }
.node-join-hint { margin: 0; font-size: 10px; color: var(--muted); }
.node-join-hint code { font-family: var(--mono); font-size: 9.5px; color: var(--ink-2); }
</style>
