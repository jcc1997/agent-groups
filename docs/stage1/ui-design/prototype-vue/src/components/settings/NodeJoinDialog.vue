<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { addJoinedNode, nodes } from '../../lib/nodes'
import Button from '../ui/Button.vue'

const props = defineProps<{ onClose: () => void }>()

/** Prototype mock: join token is one-time and never persisted. */
const HUB = 'https://hub.agent-groups.local'
const ONE_TIME_TOKEN = 'agj_7Q2mK4xR9pL0sV6n'
const DISPLAY_COMMAND = `ag node join --hub ${HUB} --token <token> --name mac-laptop`
const joinedName = 'win-desktop'

const copied = ref<'token' | 'command' | ''>('')
const joinState = ref<'idle' | 'pending' | 'online'>('idle')
const joinedNodeId = ref('')
let copyTimer = 0
let joinTimer = 0

const onlineCount = computed(() => nodes.filter((node) => node.status === 'online').length)
const joinedNode = computed(() => nodes.find((node) => node.id === joinedNodeId.value))

async function copyText(text: string, kind: 'token' | 'command') {
  try {
    await navigator.clipboard?.writeText(text)
  } catch {
    // Prototype: clipboard permissions may be unavailable; feedback is mocked.
  }
  copied.value = kind
  window.clearTimeout(copyTimer)
  copyTimer = window.setTimeout(() => { copied.value = '' }, 2200)
}

function copyCommand() {
  copyText(DISPLAY_COMMAND.replace('<token>', ONE_TIME_TOKEN), 'command')
}

function simulateJoin() {
  if (joinState.value !== 'idle') return
  joinState.value = 'pending'
  joinTimer = window.setTimeout(() => {
    joinedNodeId.value = addJoinedNode(joinedName).id
    joinState.value = 'online'
  }, 1700)
}

onUnmounted(() => {
  window.clearTimeout(copyTimer)
  window.clearTimeout(joinTimer)
})
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <div class="create-dialog node-join-dialog" role="dialog" aria-label="添加执行节点">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">NODE</div>
          <h2>添加执行节点</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <p class="node-join-desc">
        在目标机器上执行一次 join 命令。token 只显示一次；daemon 接入后自动上报 runtime，工作区由 daemon 托管，hub 不需要仓库地址。
      </p>

      <div class="node-join-field">
        <div class="node-join-label">
          <span class="field-label">一次性 token</span>
          <span class="node-join-meta mono">仅显示一次</span>
        </div>
        <div class="token-box">
          <span class="token-value">{{ ONE_TIME_TOKEN }}</span>
          <Button size="sm" :on-click="() => copyText(ONE_TIME_TOKEN, 'token')">
            {{ copied === 'token' ? '已复制' : '复制' }}
          </Button>
        </div>
      </div>

      <div class="node-join-field">
        <div class="node-join-label">
          <span class="field-label">加入命令</span>
          <span class="node-join-meta mono">在目标机器执行</span>
        </div>
        <div class="node-command">
          <code>{{ DISPLAY_COMMAND }}</code>
          <Button size="sm" :on-click="copyCommand">{{ copied === 'command' ? '已复制' : '复制命令' }}</Button>
        </div>
        <p class="node-join-footnote">把 <code>&lt;token&gt;</code> 换成上面的 token；<code>--name</code> 可改成你的节点名。</p>
      </div>

      <div v-if="joinState === 'idle'" class="node-join-status">
        <span class="dot idle"></span>
        <span>当前 {{ onlineCount }} 个节点在线。命令执行后节点会自动出现在列表，首次心跳前显示「接入中」。</span>
      </div>
      <div v-else-if="joinState === 'pending'" class="node-join-status pending">
        <span class="dot busy"></span>
        <span>等待 {{ joinedName }} 首次心跳…（原型模拟）</span>
      </div>
      <div v-else class="node-join-status online">
        <span class="dot"></span>
        <span>
          {{ joinedName }} 已接入 · 在线 · 可用 runtime {{ joinedNode?.runtimes.length ?? 0 }} 个 · agent 0。
          已加入「执行节点」列表。
        </span>
      </div>

      <div class="create-actions">
        <template v-if="joinState === 'idle'">
          <Button type="button" :on-click="props.onClose">取消</Button>
          <Button type="button" variant="solid" :on-click="simulateJoin">模拟 daemon 接入</Button>
        </template>
        <Button v-else-if="joinState === 'online'" type="button" variant="solid" :on-click="props.onClose">完成</Button>
      </div>
    </div>
  </div>
</template>
