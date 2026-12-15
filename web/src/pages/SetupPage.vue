<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { RuntimeInfo } from '../api/types'
import { errorMessage } from '../api/client'
import { patchAgentConfig, suggestAgentName } from '../api/agents'
import { createProject } from '../api/projects'
import { issueNodeJoinToken, listNodes, type ExecutionNode, type NodeJoinToken } from '../api/nodes'
import { useAgentsStore } from '../stores/agents'
import { useMetaStore } from '../stores/meta'
import { useSettingsStore } from '../stores/settings'
import { useUiStore } from '../stores/ui'
import Checkbox from '../components/ui/Checkbox.vue'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import SelectInput from '../components/ui/SelectInput.vue'
import Textarea from '../components/ui/Textarea.vue'
import Icon from '../components/ui/Icon.vue'
import IconButton from '../components/ui/IconButton.vue'
import TextInput from '../components/ui/TextInput.vue'

/**
 * 首次进入引导（onboarding.md v2.0）：6 步、全可跳过。
 * 01–04 静态介绍；05 接入当前设备为执行节点；06 runtime + 可选首个 leader；07 可选首个项目。
 * 完成/跳过介绍时写 settings {onboarding.completed, autogit.enabled}，然后进入 Leader 页。
 */
const router = useRouter()
const meta = useMetaStore()
const agents = useAgentsStore()
const settings = useSettingsStore()
const ui = useUiStore()

const DEFAULT_LEADER_PROMPT =
  '汇报先给结论、选择与风险；不确定时先确认目标和验收标准，不要自行扩大范围。'
const DEFAULT_PROJECT_NAME = '我的第一个项目'
const TOTAL_STEPS = 7

const FALLBACK_RUNTIMES: RuntimeInfo[] = [
  { id: 'dsh', name: 'DSH', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'codex', name: 'Codex', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'claude', name: 'Claude Code', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'pi', name: 'Pi', state: 'unknown', stateRaw: 'unknown', models: [] },
]

const introSlides = [
  {
    kicker: '欢迎',
    title: '让一个人<br />管理一支 AI 团队',
    body: 'Agent Groups 是一个开源自托管的单机平台。你给目标和判断，AI leader 接住细节、组织 niuma 交付。',
    visual: 'welcome',
  },
  {
    kicker: '角色',
    title: 'leader 接住细节',
    body: '你只和 leader 打交道；niuma 的进度、卡点、产出都到 leader 那里。leader 自己先验收，再把结论和选择递给你。',
    visual: 'roles',
  },
  {
    kicker: '房间',
    title: '一切都在房间里',
    body: '直聊、会议、验收都是聊天室；会议和验收只是多一张上下文卡。Leader 页按 leader 组织所有房间。',
    visual: 'rooms',
  },
  {
    kicker: '注意力',
    title: '只处理需要你的事',
    body: '有 leader 需要你时，Leader 页会标出来；审批和知会是消息，不再单独占待办。',
    visual: 'attention',
  },
]

const step = ref(1)
const name = ref('')
const nameTouched = ref(false)
const suggestion = ref<{ slug: string; name: string } | null>(null)
const suggesting = ref(false)
const suggestionError = ref('')
const prompt = ref(DEFAULT_LEADER_PROMPT)
const runtimeId = ref('')
const dshModel = ref('')
const dshProvider = ref('')
const dshTouched = ref(false)
const leaderCreating = ref(false)
const leaderCreated = ref<{ id: string; name: string } | null>(null)
const leaderError = ref('')
const skippedLeader = ref(false)
const projectName = ref(DEFAULT_PROJECT_NAME)
const autoGit = ref(true)
const projectCreating = ref(false)
const projectCreated = ref(false)
const projectError = ref('')
const finishing = ref(false)
const finishError = ref('')

const nodes = ref<ExecutionNode[]>([])
const nodeToken = ref<NodeJoinToken | null>(null)
const nodeLoading = ref(false)
const nodeError = ref('')
const nodeChecking = ref(false)
const nodeCopied = ref(false)
let nodePollTimer = 0
let nodeCopyTimer = 0
const onlineNodes = computed(() => nodes.value.filter((node) => node.status === 'online'))
const nodeReady = computed(() => onlineNodes.value.length > 0)
const hubURL = computed(() => meta.meta?.publicUrl || `${window.location.protocol}//${window.location.host}`)
const nodeCommand = computed(() => {
  const token = nodeToken.value?.token || '<join-token>'
  return `ag node join --hub ${hubURL.value} --token ${token} --name <node-name>`
})

const runtimes = computed<RuntimeInfo[]>(() => (meta.runtimes.length ? meta.runtimes : FALLBACK_RUNTIMES))
const readyRuntimes = computed(() => meta.runtimes.filter((runtime) => runtime.state === 'ready'))
const intro = computed(() => step.value <= 4)
const slide = computed(() => introSlides[Math.min(step.value, 4) - 1] ?? introSlides[0])
const stepLabel = computed(() => `${String(step.value).padStart(2, '0')} / ${String(TOTAL_STEPS).padStart(2, '0')}`)
const progress = computed(() => (step.value / TOTAL_STEPS) * 100)
const previewSlug = computed(() => leaderCreated.value?.id || suggestion.value?.slug || '')
const previewName = computed(
  () => name.value.trim() || leaderCreated.value?.name || suggestion.value?.name || 'Brave Otter',
)
const isDsh = computed(() => runtimeId.value === 'dsh')
const dshDefaults = computed(() => meta.meta?.dshDefaults)

// Inherit local DSH CLI defaults once they are known; manual edits win.
watch(
  [isDsh, dshDefaults],
  () => {
    if (!isDsh.value || dshTouched.value) return
    if (!dshModel.value && dshDefaults.value?.model) dshModel.value = dshDefaults.value.model
    if (!dshProvider.value && dshDefaults.value?.provider) dshProvider.value = dshDefaults.value.provider
  },
  { immediate: true },
)

function markDshTouched(): void {
  dshTouched.value = true
}
const dshIncomplete = computed(
  () => isDsh.value && (!dshModel.value.trim() || !dshProvider.value.trim()),
)
const canCreateLeader = computed(
  () => readyRuntimes.value.length > 0 && !leaderCreating.value && !skippedLeader.value && !dshIncomplete.value,
)
const currentError = computed(() => {
  if (step.value === 5) return nodeError.value
  if (step.value === 6) return leaderError.value
  if (step.value === 7) return projectError.value
  return finishError.value
})

watch(
  readyRuntimes,
  (list) => {
    if (!list.some((runtime) => runtime.id === runtimeId.value)) {
      runtimeId.value = list[0]?.id ?? ''
    }
  },
  { immediate: true },
)

watch(step, (value) => {
  if (value === 5) void prepareNodeStep()
  else stopNodePoll()
})

function runtimeStateLabel(runtime: RuntimeInfo): string {
  switch (runtime.state) {
    case 'ready':
      return runtime.version ? `可用 · ${runtime.version}` : '可用'
    case 'missing':
      return '未安装'
    case 'unsupported':
      return '版本不支持'
    case 'error':
      return '检测异常'
    default:
      return '状态未知'
  }
}

function runtimeTagClass(runtime: RuntimeInfo): string {
  return runtime.state === 'ready' ? '' : 'tag-off'
}

async function load(): Promise<void> {
  await meta.load(true)
}

async function refreshSuggestion(force = true): Promise<void> {
  if (suggesting.value) return
  suggesting.value = true
  suggestionError.value = ''
  try {
    const next = await suggestAgentName()
    suggestion.value = next
    if (next.name && (force || !nameTouched.value)) name.value = next.name
  } catch (cause) {
    suggestionError.value = `名称建议暂不可用：${errorMessage(cause)}`
  } finally {
    suggesting.value = false
  }
}

async function recheckRuntimes(): Promise<void> {
  await meta.load(true)
  if (meta.error) ui.toast(`重新检测失败：${meta.error}`, 'error')
  else ui.toast('已重新检测 runtime')
}

async function loadNodeList(): Promise<void> {
  try {
    nodes.value = await listNodes()
    if (nodeReady.value) stopNodePoll()
  } catch (cause) {
    nodeError.value = errorMessage(cause)
  }
}

async function issueToken(): Promise<void> {
  if (nodeLoading.value) return
  nodeLoading.value = true
  nodeError.value = ''
  try {
    nodeToken.value = await issueNodeJoinToken()
  } catch (cause) {
    nodeError.value = errorMessage(cause)
  } finally {
    nodeLoading.value = false
  }
}

async function prepareNodeStep(): Promise<void> {
  nodeChecking.value = true
  await loadNodeList()
  nodeChecking.value = false
  if (nodeReady.value) return
  if (!nodeToken.value) void issueToken()
  startNodePoll()
}

function startNodePoll(): void {
  if (nodePollTimer) return
  nodePollTimer = window.setInterval(() => {
    nodeChecking.value = true
    void loadNodeList().finally(() => { nodeChecking.value = false })
  }, 2_000)
}

function stopNodePoll(): void {
  if (nodePollTimer) {
    window.clearInterval(nodePollTimer)
    nodePollTimer = 0
  }
}

async function copyNodeCommand(): Promise<void> {
  try {
    await navigator.clipboard.writeText(nodeCommand.value)
    nodeCopied.value = true
    window.clearTimeout(nodeCopyTimer)
    nodeCopyTimer = window.setTimeout(() => { nodeCopied.value = false }, 2000)
  } catch {
    nodeCopied.value = false
  }
}

function next(): void {
  if (step.value >= TOTAL_STEPS) return
  if (step.value < 4) {
    step.value += 1
    return
  }
  if (step.value === 4) {
    step.value = 5
    void prepareNodeStep()
    return
  }
  if (step.value === 5 && nodeReady.value) continueNode()
}

function continueNode(): void {
  if (!nodeReady.value) return
  stopNodePoll()
  step.value = 6
  if (!suggestion.value && !leaderCreated.value) void refreshSuggestion(false)
}

function skipNode(): void {
  stopNodePoll()
  nodeError.value = ''
  step.value = 6
  if (!suggestion.value && !leaderCreated.value) void refreshSuggestion(false)
}

function prev(): void {
  if (step.value > 1) step.value -= 1
}

async function startLeader(agentId: string): Promise<boolean> {
  try {
    await agents.start(agentId)
    return true
  } catch (cause) {
    leaderError.value = `leader 已创建，但启动失败：${errorMessage(cause)}。可重试启动或跳过此步。`
    return false
  }
}

async function createLeaderAndContinue(): Promise<void> {
  if (!canCreateLeader.value && !leaderCreated.value) return
  leaderError.value = ''
  leaderCreating.value = true
  try {
    if (!leaderCreated.value) {
      const agent = await agents.createLeader({
        ...(name.value.trim() ? { name: name.value.trim() } : {}),
        // Keep preview and actual id in sync (task-37 accepts an explicit slug).
        ...(previewSlug.value ? { slug: previewSlug.value } : {}),
        runtime: runtimeId.value,
        ...(isDsh.value
          ? { model: dshModel.value.trim(), provider: dshProvider.value.trim() }
          : {}),
        prompt: prompt.value.trim() || DEFAULT_LEADER_PROMPT,
      })
      leaderCreated.value = { id: agent.id, name: agent.name }
      if (!agent.id) {
        leaderError.value = 'leader 已创建，但 hub 未返回 id；可稍后在 Leader 页查看。'
        return
      }
    }
    if (await startLeader(leaderCreated.value.id)) {
      ui.toast(`leader「${leaderCreated.value.name}」已创建并启动`)
      step.value = 7
    }
  } catch (cause) {
    leaderError.value = errorMessage(cause)
  } finally {
    leaderCreating.value = false
  }
}

function skipLeader(): void {
  skippedLeader.value = true
  leaderError.value = ''
  step.value = 7
}

async function createProjectAndFinish(): Promise<void> {
  if (projectCreating.value || finishing.value) return
  projectError.value = ''
  if (projectCreated.value) {
    await finishOnboarding()
    return
  }
  projectCreating.value = true
  try {
    const project = await createProject({ name: projectName.value.trim() || DEFAULT_PROJECT_NAME })
    projectCreated.value = true
    if (leaderCreated.value) {
      try {
        await patchAgentConfig(leaderCreated.value.id, { defaultProjectId: project.id })
      } catch (cause) {
        ui.toast(`项目已创建，但回填 leader 默认项目失败：${errorMessage(cause)}`, 'error')
      }
    }
    await finishOnboarding()
  } catch (cause) {
    projectError.value = errorMessage(cause)
  } finally {
    projectCreating.value = false
  }
}

async function skipProject(): Promise<void> {
  await finishOnboarding()
}

/** The only terminal action: persist onboarding completed + auto-git, then leaders. */
async function finishOnboarding(): Promise<void> {
  if (finishing.value) return
  finishing.value = true
  finishError.value = ''
  try {
    const result = await settings.patch({
      autogit: { enabled: autoGit.value },
      onboarding: { completed: true },
    })
    if (result.error) {
      finishError.value = `引导完成标记保存失败：${result.error}`
      return
    }
    await meta.load(true)
    ui.toast('引导已完成，欢迎使用 Agent Groups')
    await router.replace({ name: 'leaders' })
  } catch (cause) {
    finishError.value = errorMessage(cause)
  } finally {
    finishing.value = false
  }
}

onMounted(async () => {
  await load()
  void refreshSuggestion(false)
})
onUnmounted(() => {
  stopNodePoll()
  window.clearTimeout(nodeCopyTimer)
})
</script>

<template>
  <div class="onboard setup-onboard" data-testid="setup-page" :data-step="step">
    <header class="ob-top">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg width="20" height="20" viewBox="0 0 28 28" fill="none">
            <path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" />
            <circle cx="10.8" cy="14" r="1.25" fill="currentColor" />
            <circle cx="14" cy="14" r="1.6" fill="currentColor" />
            <circle cx="17.2" cy="14" r="1.25" fill="currentColor" />
          </svg>
        </span>
        <span class="brand-name">Agent Groups</span>
      </div>
      <span class="ob-step" data-testid="setup-step-label">{{ stepLabel }}</span>
      <span class="topbar-spacer"></span>
      <button class="btn btn-quiet btn-sm ob-skip" type="button" data-testid="setup-skip" :disabled="finishing" @click="finishOnboarding">
        {{ finishing ? '保存中…' : '跳过' }}
      </button>
    </header>
    <div
      class="ob-progress"
      role="progressbar"
      aria-label="引导进度"
      :aria-valuenow="step"
      aria-valuemin="1"
      :aria-valuemax="TOTAL_STEPS"
    >
      <span :style="{ width: progress + '%' }"></span>
    </div>

    <div class="ob-scroll">
      <div v-if="currentError" class="setup-error-bar" data-testid="setup-error" role="alert">{{ currentError }}</div>
      <section class="ob-shell" :class="{ 'has-setup': !intro }">
        <main class="ob-main">
          <div class="kicker">{{ intro ? slide.kicker : step === 5 ? '执行节点' : step === 6 ? '初始化' : '第一个项目' }}</div>
          <h1 v-if="intro" class="ob-title" v-html="slide.title"></h1>
          <h1 v-else-if="step === 5" class="ob-title compact">把当前设备<br />接入为执行节点</h1>
          <h1 v-else-if="step === 6" class="ob-title compact">检测 runtime，<br />创建第一个 leader</h1>
          <h1 v-else class="ob-title compact">创建第一个项目</h1>
          <p v-if="intro" class="ob-body">{{ slide.body }}</p>
          <p v-else-if="step === 5" class="ob-body">
            Hub 只做控制面；leader / niuma 需要在一台执行节点上运行，才能使用那台机器的 CLI、凭据和工作区。
          </p>
          <p v-else-if="step === 6" class="ob-body">
            runtime 由你自行安装/登录，平台只负责检测和接入。首个 leader 只需要名称、prompt 和 runtime。
          </p>
          <p v-else class="ob-body">
            项目是需求、任务和知识库的容器。先建一个空项目也可以，之后随时可以补。
          </p>
        </main>

        <aside class="ob-visual" :data-visual="intro ? slide.visual : step === 5 ? 'node' : step === 6 ? 'leader' : 'project'" aria-live="polite">
          <div v-if="step === 1" class="ob-plate ob-welcome">
            <div class="ob-plate-top"><span>欢迎 / 01</span><span>V2.0</span></div>
            <div class="ob-welcome-lede">
              <span class="ob-welcome-kicker">自托管 · 单机</span>
              <b>早上好。</b>
              <span>你给目标，leader 接住人，niuma 干活。</span>
            </div>
            <div class="ob-stat-row">
              <div><b>1</b><span>boss</span></div>
              <div><b>4</b><span>leader</span></div>
              <div><b>8</b><span>niuma</span></div>
              <div><b>3</b><span>房间</span></div>
            </div>
            <div class="ob-welcome-list">
              <span>直聊 · 会议 · 验收</span>
              <span>数据留在本地</span>
            </div>
          </div>

          <div v-else-if="step === 2" class="ob-plate ob-roles">
            <div class="ob-plate-top"><span>角色 / 02</span><span>1 → 1 → N</span></div>
            <div class="ob-role-stack">
              <div class="ob-boss"><b>你 · boss</b><span>给目标、判断和验收结论</span></div>
              <div class="ob-down">↓ 目标 / 判断</div>
              <div class="ob-role-row">
                <span class="avatar">L</span>
                <div><b>leader</b><span>接住细节，先自验</span></div>
              </div>
              <div class="ob-down">↓ 拆任务 / 验收</div>
              <div class="ob-role-row">
                <span class="avatar">N</span>
                <div><b>niuma</b><span>执行 / 交付 / 回报</span></div>
              </div>
            </div>
            <div class="ob-note">niuma 不直接找你；leader 先挡住细节。</div>
          </div>

          <div v-else-if="step === 3" class="ob-plate ob-rooms">
            <div class="ob-plate-top"><span>房间 / 03</span><span>直聊 · 会议 · 验收</span></div>
            <div class="ob-mini-tabs"><span>直聊</span><span class="on">会议</span><span>验收</span></div>
            <div class="ob-mini-bubble"><b>林 leader</b><span>需要你定：这一轮是否包含跨零点对账？</span></div>
            <div class="ob-mini-bubble me">先不包含，跨零点放下一轮。</div>
            <div class="ob-mini-record"><b>上下文卡</b><span>需求已更新 · 范围 / 验收 / 下一步</span></div>
          </div>

          <div v-else-if="step === 4" class="ob-plate ob-attention">
            <div class="ob-plate-top"><span>需要你的事 / 04</span><span>2 待处理</span></div>
            <div class="ob-attention-row"><span class="avatar">林</span><div><b>林 leader</b><span>需要你定：这一轮是否包含跨零点对账</span></div><span class="tag alert">会议</span></div>
            <div class="ob-attention-row"><span class="avatar">周</span><div><b>周 leader</b><span>申请一次越界操作</span></div><span class="tag alert">审批</span></div>
            <div class="ob-attention-row"><span class="avatar">赵</span><div><b>赵 leader</b><span>办公室已交付第一版</span></div><span class="tag">知会</span></div>
            <div class="ob-attention-foot"><span class="dot"></span><span>审批 / 知会是消息；只有会议 / 验收占待办。</span></div>
          </div>

          <div v-else-if="step === 5" class="ob-plate ob-preview">
            <div class="ob-plate-top"><span>node / 05</span><span>{{ nodeReady ? '已接入' : '等待接入' }}</span></div>
            <div class="ob-preview-agent">
              <span class="avatar">{{ nodeReady ? (onlineNodes[0]?.name.charAt(0) || 'N') : 'N' }}</span>
              <div>
                <b>{{ nodeReady ? onlineNodes[0]?.name : '当前设备' }}</b>
                <span class="mono">{{ nodeReady ? `${onlineNodes[0]?.platform || ''} · ${onlineNodes[0]?.arch || ''}` : '执行节点' }}</span>
              </div>
            </div>
            <div class="ob-preview-meta"><span>状态</span><b>{{ nodeReady ? '在线' : '未接入' }}</b></div>
            <div class="ob-preview-meta"><span>runtime</span><b>{{ nodeReady ? (onlineNodes[0]?.runtimes.length || 0) + ' 个可用' : '接入后检测' }}</b></div>
            <div class="ob-preview-prompt"><span>工作区</span><p>由节点 daemon 托管；Hub 不读取代码目录。</p></div>
          </div>

          <div v-else-if="step === 6" class="ob-plate ob-preview">
            <div class="ob-plate-top"><span>leader / 06</span><span>{{ skippedLeader ? '已跳过' : '预览' }}</span></div>
            <div class="ob-preview-agent">
              <span class="avatar">{{ previewName.charAt(0) || 'L' }}</span>
              <div>
                <b>{{ skippedLeader ? '不创建 leader' : previewName }}</b>
                <span class="mono">{{ skippedLeader ? '可稍后在 Leader 页创建' : previewSlug || '（创建时生成）' }}</span>
              </div>
            </div>
            <div class="ob-preview-meta"><span>runtime</span><b>{{ runtimes.find((item) => item.id === runtimeId)?.name || '未选择' }}</b></div>
            <template v-if="isDsh">
              <div class="ob-preview-meta"><span>model</span><b>{{ dshModel || '未填写' }}</b></div>
              <div class="ob-preview-meta"><span>provider</span><b>{{ dshProvider || '未填写' }}</b></div>
            </template>
            <div class="ob-preview-prompt"><span>prompt</span><p>{{ prompt || '（使用平台默认）' }}</p></div>
          </div>

          <div v-else class="ob-plate ob-preview">
            <div class="ob-plate-top"><span>项目 / 07</span><span>预览</span></div>
            <div class="ob-preview-agent">
              <span class="avatar ob-project-mark">P</span>
              <div>
                <b>{{ projectName || DEFAULT_PROJECT_NAME }}</b>
                <span>空项目 · 之后可添加需求 / 知识库</span>
              </div>
            </div>
            <div class="ob-preview-meta"><span>leader</span><b>{{ leaderCreated ? `${leaderCreated.name} · ${leaderCreated.id}` : '未创建（可稍后补）' }}</b></div>
            <div class="ob-preview-meta"><span>自动 git 记录</span><b>{{ autoGit ? '已开启（默认）' : '已关闭' }}</b></div>
          </div>
        </aside>

        <div v-if="step === 5" class="ob-setup" data-testid="setup-node-step">
          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">当前设备</span>
              <span class="ob-setup-meta">
                {{ nodeReady ? '已接入' : '作为执行节点' }}
                <span v-if="nodeChecking && !nodeReady" class="ob-node-checking">检查中…</span>
              </span>
            </div>

            <div v-if="nodeReady" class="ob-node-ready" data-testid="setup-node-online">
              <span class="dot"></span>
              <div>
                <b>{{ onlineNodes[0]?.name }}</b>
                <span>{{ onlineNodes[0]?.platform }} · {{ onlineNodes[0]?.arch }} · {{ onlineNodes[0]?.runtimes.length || 0 }} 个 runtime</span>
              </div>
            </div>
            <button v-if="nodeReady" class="ob-node-skip" type="button" data-testid="setup-skip-node" :disabled="finishing" @click="skipNode">
              跳过节点接入
            </button>

            <template v-else>
              <p class="ob-node-desc">
                在<b>运行 Hub 的这台机器</b>（或任意一台要执行 agent 的机器）上执行一次 join 命令。
                节点会主动连接 Hub，不需要开放入站端口。
              </p>
              <div v-if="nodeLoading && !nodeToken" class="ob-node-waiting">正在生成接入 token…</div>
              <template v-else-if="nodeToken">
                <div class="ob-node-field">
                  <span class="field-label">一次性 token</span>
                  <code class="ob-node-token" data-testid="setup-node-token">{{ nodeToken.token }}</code>
                </div>
                <label class="field">
                  <span class="field-label">加入命令</span>
                  <div class="ob-node-command">
                    <code data-testid="setup-node-command">{{ nodeCommand }}</code>
                    <button class="btn btn-quiet btn-sm" type="button" @click="copyNodeCommand">{{ nodeCopied ? '已复制' : '复制' }}</button>
                  </div>
                </label>
                <p class="ob-node-desc">
                  在终端执行后等待首次心跳；这里会自动刷新。token 只显示一次，过期后回到上一步重新生成。
                </p>
                <div class="ob-node-waiting">
                  <span class="dot busy"></span>
                  <span>{{ nodeChecking ? '等待节点心跳…' : '尚未检测到节点' }}</span>
                </div>
              </template>
              <button class="ob-node-skip" type="button" data-testid="setup-skip-node" :disabled="finishing" @click="skipNode">
                稍后接入，跳过
              </button>
            </template>
          </div>
        </div>

        <div v-else-if="step === 6" class="ob-setup">
          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">runtime 检测</span>
              <span class="ob-setup-meta">
                {{ readyRuntimes.length }} / {{ meta.runtimes.length || runtimes.length }} 可用
                <button class="btn btn-quiet btn-sm ob-recheck" type="button" data-testid="setup-runtime-refresh" :disabled="meta.loading" @click="recheckRuntimes">
                  {{ meta.loading ? '检测中…' : '重新检测' }}
                </button>
              </span>
            </div>
            <ErrorBanner
              v-if="meta.error"
              :message="`runtime 检测失败：${meta.error}`"
              :on-retry="() => meta.load(true)"
            />
            <div class="runtime-table">
              <div v-for="runtime in runtimes" :key="runtime.id" class="runtime-row">
                <div>
                  <b>{{ runtime.name }}</b>
                  <span>{{ runtime.version || runtime.binPath || '—' }}</span>
                </div>
                <span class="tag" :class="runtimeTagClass(runtime)">{{ runtimeStateLabel(runtime) }}</span>
              </div>
            </div>
            <p v-if="!readyRuntimes.length" class="ob-setup-warn">
              没有可用的 runtime。请先安装并登录任一 runtime 后重新检测；也可以跳过 leader，先进入产品。
            </p>
          </div>

          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">创建第一个 leader</span>
              <span class="ob-setup-meta">可跳过</span>
            </div>
            <div class="form-grid ob-leader-grid">
              <label class="field">
                <span class="field-label">名称</span>
                <span class="ob-name-row">
                  <TextInput
                    v-model="name"
                    data-testid="setup-name-input"
                    maxlength="120"
                    placeholder="留空自动生成名字"
                    autocomplete="off"
                    @input="nameTouched = true"
                  />
                  <IconButton
                    label="重新生成名称"
                    data-testid="setup-leader-refresh"
                    :disabled="suggesting"
                    :on-click="() => refreshSuggestion(true)"
                  >
                    <Icon name="refresh" :size="14" />
                  </IconButton>
                </span>
              </label>
              <label class="field">
                <span class="field-label">Runtime</span>
                <SelectInput v-model="runtimeId" data-testid="setup-runtime-select" :disabled="!readyRuntimes.length">
                  <option v-if="!readyRuntimes.length" value="">没有可用的 runtime</option>
                  <option v-for="runtime in readyRuntimes" :key="runtime.id" :value="runtime.id">
                    {{ runtime.name }}{{ runtime.version ? ` · ${runtime.version}` : ' · 可用' }}
                  </option>
                </SelectInput>
              </label>
            </div>
            <p class="ob-slug-line">
              <b class="mono" data-testid="setup-leader-slug">{{ previewSlug || '创建时生成' }}</b>
              <span v-if="suggestionError" class="ob-setup-warn">{{ suggestionError }}</span>
            </p>
            <div v-if="isDsh" class="form-grid ob-leader-grid ob-dsh-grid">
              <label class="field">
                <span class="field-label">模型</span>
                <TextInput v-model="dshModel" data-testid="setup-model-input" autocomplete="off" @input="markDshTouched" />
              </label>
              <label class="field">
                <span class="field-label">Provider</span>
                <TextInput v-model="dshProvider" data-testid="setup-provider-input" autocomplete="off" @input="markDshTouched" />
              </label>
            </div>
            <p v-if="dshDefaults?.model && dshDefaults?.provider" class="ob-setup-meta" data-testid="setup-dsh-source">
              默认继承本机 DSH 配置：{{ dshDefaults.provider }} / {{ dshDefaults.model }}{{ dshDefaults.credentialsAvailable ? '（凭据已继承）' : '（未找到本机凭据，请确保 hub 环境有 provider key）' }}；可修改。
            </p>
            <p v-else-if="dshIncomplete" class="ob-setup-warn" data-testid="setup-dsh-hint">DSH 需要模型与 Provider 才能创建/启动。</p>
            <label class="field ob-prompt-field">
              <span class="field-label">Prompt</span>
              <Textarea v-model="prompt" rows="4" data-testid="setup-leader-prompt"></Textarea>
            </label>
          </div>
        </div>

        <div v-else-if="step === 7" class="ob-setup">
          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">创建第一个项目</span>
              <span class="ob-setup-meta">可跳过</span>
            </div>
            <label class="field">
              <span class="field-label">项目名</span>
              <TextInput
                v-model="projectName"
                data-testid="setup-project-name"
                maxlength="80"
                :placeholder="DEFAULT_PROJECT_NAME"
                autocomplete="off"
              />
            </label>
            <label class="ob-git">
              <Checkbox v-model="autoGit" data-testid="setup-git" />
              <span>用 git 自动记录数据目录（默认勾选，不上传云端）</span>
            </label>
            <p v-if="projectCreated" class="ob-setup-meta">项目已创建；可重试完成引导。</p>
          </div>
        </div>
      </section>
    </div>

    <footer class="ob-foot">
      <span class="ob-foot-meta">MIT · 自托管 · 多 runtime</span>
      <div class="ob-actions">
        <button
          class="btn btn-quiet"
          type="button"
          data-testid="setup-prev"
          :disabled="step === 1 || finishing"
          @click="prev"
        >
          上一步
        </button>
        <template v-if="intro">
          <button class="btn btn-solid" type="button" data-testid="setup-next" :disabled="finishing" @click="next">
            下一步
          </button>
        </template>
        <template v-else-if="step === 5">
          <button
            class="btn btn-solid"
            type="button"
            data-testid="setup-node-continue"
            :disabled="!nodeReady || finishing"
            @click="continueNode"
          >
            {{ nodeReady ? '继续' : '等待节点接入' }}
          </button>
        </template>
        <template v-else-if="step === 6">
          <button class="btn" type="button" data-testid="setup-skip-leader" :disabled="leaderCreating || finishing" @click="skipLeader">
            跳过此步
          </button>
          <button
            class="btn btn-solid"
            type="button"
            data-testid="setup-create-leader"
            :disabled="(!canCreateLeader && !leaderCreated) || leaderCreating"
            @click="createLeaderAndContinue"
          >
            {{ leaderCreating ? '创建中…' : leaderCreated ? '重试启动' : '创建并继续' }}
          </button>
        </template>
        <template v-else>
          <button class="btn" type="button" data-testid="setup-skip-project" :disabled="projectCreating || finishing" @click="skipProject">
            跳过此步
          </button>
          <button
            class="btn btn-solid"
            type="button"
            data-testid="setup-create-project"
            :disabled="projectCreating || finishing"
            @click="createProjectAndFinish"
          >
            {{ projectCreating ? '创建中…' : finishing ? '保存中…' : '进入 Agent Groups' }}
          </button>
        </template>
      </div>
    </footer>
  </div>
</template>

<style scoped>
.setup-onboard .ob-shell.has-setup { grid-template-columns: 1fr 1fr; grid-template-areas: "intro visual" "setup visual"; align-items: start; padding-top: var(--space-9); padding-bottom: var(--space-6); }
.setup-onboard .ob-setup { grid-area: setup; display: grid; grid-template-columns: 1fr; gap: var(--space-5-5); margin-top: var(--space-5); }
.ob-setup-block { border-top: 1px solid var(--hair); padding-top: var(--space-4); min-width: 0; }
.ob-setup-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; margin-bottom: var(--space-3); }
.ob-setup-head .kicker { margin: 0; }
.ob-setup-meta { display: inline-flex; align-items: baseline; gap: var(--space-2); font-size: 10.5px; color: var(--muted); flex-wrap: wrap; }
.ob-recheck { padding: 1px 8px; font-size: 10px; }
.ob-name-row { display: flex; gap: var(--space-1-5); align-items: stretch; }
.ob-name-row .ui-control { flex: 1; min-width: 0; }
.ob-name-row :deep(.ui-icon-btn) { width: 38px; height: 38px; }
.ob-refresh { width: 32px; height: 38px; padding: 0; display: inline-flex; align-items: center; justify-content: center; color: var(--muted); }
.ob-slug-line { margin-top: var(--space-1); font-size: 9px; color: var(--muted); }
.ob-leader-grid { margin-bottom: var(--space-3); }
.ob-prompt-field { margin-top: var(--space-3); }
.ob-setup-warn { margin-top: var(--space-2); font-size: 10.5px; line-height: 1.6; color: var(--amber); }
.setup-error-bar {
  width: min(1180px, calc(100% - var(--space-7)));
  margin: var(--space-3) auto 0;
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--red);
  background: var(--red-soft);
  color: var(--red);
  font-size: 11px;
  line-height: 1.6;
  border-radius: 6px;
}
.ob-skip:disabled, .ob-actions button:disabled { opacity: .55; }
.ob-welcome-lede { display: grid; gap: var(--space-1); padding: var(--space-3) 0; }
.ob-welcome-kicker { font-family: var(--mono); font-size: 8.5px; color: var(--muted); letter-spacing: .08em; }
.ob-welcome-lede b { font-family: var(--serif); font-size: 24px; font-weight: 500; }
.ob-welcome-lede span { font-size: 11.5px; color: var(--muted); }
.ob-stat-row { display: grid; grid-template-columns: repeat(4, 1fr); gap: var(--space-1-5); border-top: 1px solid var(--hair); border-bottom: 1px solid var(--hair); padding: var(--space-2-5) 0; }
.ob-stat-row div { display: grid; gap: 1px; }
.ob-stat-row b { font-family: var(--mono); font-size: 16px; font-weight: 500; }
.ob-stat-row span { font-size: 8.5px; color: var(--muted); letter-spacing: .06em; }
.ob-welcome-list { display: flex; justify-content: space-between; gap: var(--space-2); padding-top: var(--space-2-5); font-size: 10px; color: var(--muted); flex-wrap: wrap; }
.ob-preview-agent { display: flex; align-items: center; gap: var(--space-2-5); padding: var(--space-3) 0; border-bottom: 1px solid var(--hair); }
.ob-preview-agent > div { display: grid; gap: 1px; min-width: 0; }
.ob-preview-agent b { font-size: 13px; font-weight: 500; }
.ob-preview-agent span { font-size: 9px; color: var(--muted); }
.ob-project-mark { background: var(--copper-soft); color: var(--copper); }
.ob-preview-meta { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); padding: var(--space-2) 0; border-bottom: 1px solid var(--hair); font-size: 10.5px; }
.ob-preview-meta span { color: var(--muted); }
.ob-preview-meta b { font-weight: 500; text-align: right; overflow-wrap: anywhere; }
.ob-node-desc { margin: 0 0 var(--space-3); font-size: 11px; line-height: 1.75; color: var(--muted); }
.ob-node-desc b { color: var(--ink-2); font-weight: 500; }
.ob-node-field { display: grid; gap: var(--space-1); margin-bottom: var(--space-3); }
.ob-node-token { display: block; padding: var(--space-2) var(--space-2-5); border: 1px solid var(--hair); border-radius: var(--r-sm); background: var(--sheet-2); font-family: var(--mono); font-size: 10px; color: var(--ink-2); overflow-wrap: anywhere; }
.ob-node-command { display: flex; align-items: center; gap: var(--space-2); border: 1px solid var(--hair); border-radius: var(--r-sm); background: var(--sheet-2); padding: var(--space-1-5) var(--space-2); }
.ob-node-command code { flex: 1; min-width: 0; font-family: var(--mono); font-size: 10px; line-height: 1.6; color: var(--ink-2); overflow-wrap: anywhere; }
.ob-node-command .btn { flex: 0 0 auto; }
.ob-node-waiting { display: flex; align-items: center; gap: var(--space-2); margin-top: var(--space-3); font-size: 10.5px; color: var(--muted); }
.ob-node-waiting .dot { width: 6px; height: 6px; border-radius: 50%; background: var(--amber); }
.ob-node-checking { color: var(--muted); font-size: 9.5px; }
.ob-node-ready { display: flex; align-items: center; gap: var(--space-2-5); padding: var(--space-3); border: 1px solid var(--hair); border-radius: var(--r-sm); background: var(--sheet-2); }
.ob-node-ready .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--green); flex: 0 0 auto; }
.ob-node-ready > div { display: grid; gap: 2px; }
.ob-node-ready b { font-size: 12px; font-weight: 600; }
.ob-node-ready span { font-family: var(--mono); font-size: 9px; color: var(--muted); }
.ob-node-skip { justify-self: start; margin-top: var(--space-3); border: 0; background: none; padding: 0; color: var(--muted); font-size: 10px; cursor: pointer; text-decoration: underline; text-underline-offset: 3px; }
.ob-node-skip:hover { color: var(--ink); }
.ob-preview-prompt { display: grid; gap: var(--space-1); padding-top: var(--space-2-5); }
.ob-preview-prompt span { font-size: 9px; color: var(--muted); }
.ob-preview-prompt p { margin: 0; font-size: 10.5px; line-height: 1.7; color: var(--ink-2); }
.ob-attention-foot { display: flex; align-items: center; gap: var(--space-1-5); padding-top: var(--space-2-5); font-size: 10px; color: var(--muted); }
.ob-attention-foot .dot { width: 5px; height: 5px; border-radius: 50%; background: var(--green); }
.ob-skip { margin-left: auto; }
@media (max-width: 720px) {
  .setup-onboard .ob-shell.has-setup { display: flex; padding-top: var(--space-7); }
  .setup-onboard .ob-shell.has-setup .ob-setup { order: 2; display: block; margin-top: var(--space-4); }
  .setup-onboard .ob-shell.has-setup .ob-visual { order: 3; }
  .ob-setup-block + .ob-setup-block { margin-top: var(--space-5); }
  .setup-error-bar { width: calc(100% - var(--space-8)); }
}
</style>
