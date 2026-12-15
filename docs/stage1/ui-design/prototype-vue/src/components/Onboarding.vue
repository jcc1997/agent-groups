<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { DEFAULT_SECRETARY_NAME, generateAgentName } from '../lib/agentNames'
import { defaultNode, isNodeUsable, nodeStatusMetaOf, nodes } from '../lib/nodes'
import { skillRepo } from '../lib/skills'

const props = defineProps<{
  onFinish: () => void
  onCreateSecretary: (value: { name?: string; runtime: string; model?: string; prompt?: string; skills?: string[] }) => void
  initialSecretary?: { runtime?: string; model?: string }
}>()

const DEFAULT_PROMPT = '汇报先给结论、选择与风险；不确定时先确认目标和验收标准，不要自行扩大范围。'
const DEFAULT_SECRETARY_PROMPT = '你是 boss 的秘书：把 boss 的指令整理成给 leader 的 prompt；替 boss 追踪每个 leader 的状态；在会上控场、记录结论与未决项；用 secretary-duty 的方法工作。'

const step = ref(0)
const totalSteps = 8

const initialNode = defaultNode()
const nodeId = ref(initialNode?.id ?? '')
const selectedNode = computed(() => nodes.find((node) => node.id === nodeId.value) ?? null)
const nodeUsable = computed(() => isNodeUsable(selectedNode.value ?? undefined))
const nodeOnlineCount = computed(() => nodes.filter((node) => isNodeUsable(node)).length)

/** Runtimes are detected per execution node, not per hub. */
const runtimes = computed(() =>
  (selectedNode.value?.runtimes ?? []).map((runtime) => ({
    id: runtime.id,
    name: runtime.name,
    version: runtime.version,
    label: '可用',
    state: 'on',
    models: runtime.models ?? ['runtime 默认'],
  })),
)
const initialSecretaryRuntime = runtimes.value.find((item) => item.id === props.initialSecretary?.runtime)?.id
  ?? runtimes.value[0]?.id ?? ''
const leaderRuntime = ref(initialNode?.runtimes[0]?.id ?? '')
const secretaryRuntime = ref(initialSecretaryRuntime)
const secretaryModel = ref(props.initialSecretary?.model ?? runtimes.value[0]?.models?.[0] ?? 'runtime 默认')
const secretaryName = ref(DEFAULT_SECRETARY_NAME)
const secretaryPrompt = ref(DEFAULT_SECRETARY_PROMPT)
const secretarySkills = ref<string[]>(['secretary-duty'])
const secretaryCreated = ref(false)
const secretaryModels = computed(() => runtimes.value.find((item) => item.id === secretaryRuntime.value)?.models ?? ['runtime 默认'])

watch(nodeId, () => {
  leaderRuntime.value = runtimes.value[0]?.id ?? ''
  secretaryRuntime.value = runtimes.value[0]?.id ?? ''
  secretaryModel.value = runtimes.value[0]?.models?.[0] ?? 'runtime 默认'
})
watch(secretaryRuntime, () => {
  secretaryModel.value = secretaryModels.value[0] ?? 'runtime 默认'
})
const leaderPrompt = ref(DEFAULT_PROMPT)
const leaderName = ref('')
const leaderSlug = ref('')
const skippedLeader = ref(false)
const skippedProject = ref(false)
const projectName = ref('我的第一个项目')
const git = ref(true)
const checking = ref(false)

function regenerateName(): void {
  const next = generateAgentName(leaderSlug.value)
  leaderSlug.value = next.slug
  leaderName.value = next.name
}

function recheck(): void {
  if (checking.value) return
  checking.value = true
  window.setTimeout(() => {
    checking.value = false
  }, 600)
}
regenerateName()

const introSlides = [
  {
    kicker: '欢迎',
    title: '把一支 AI 团队<br />放在一张桌子上',
    body: 'Agent Groups 是一个开源自托管的单机平台。你给目标和判断，AI leader 接住细节、组织 niuma 交付。',
    visual: 'welcome',
  },
  {
    kicker: '角色',
    title: '秘书替你管 leader',
    body: '你把目标交给秘书；秘书替你对接 leader、起草 prompt、追进展、汇总汇报。niuma 的细节仍在 leader 那里。',
    visual: 'roles',
  },
  {
    kicker: '房间',
    title: '一切都在房间里',
    body: 'Leader 房间、会议、验收都是聊天室；会议已独立为全局会议空间，可多 leader 同会。每个角色都有 site：当前所在 room。',
    visual: 'rooms',
  },
  {
    kicker: '注意力',
    title: '只处理需要你的事',
    body: '有 leader 需要你时，Leader 页会标出来；审批和知会是消息，不再单独占待办。',
    visual: 'attention',
  },
]

const intro = computed(() => step.value < introSlides.length)
const current = computed(() => introSlides[Math.min(step.value, introSlides.length - 1)])
const readyRuntimes = computed(() => runtimes.value.filter((runtime) => runtime.state === 'on'))
const leaderAvailable = computed(() => !skippedLeader.value && nodeUsable.value && readyRuntimes.value.length > 0)
const secretaryAvailable = computed(() => nodeUsable.value && readyRuntimes.value.length > 0)

const stepLabel = computed(() => `${String(step.value + 1).padStart(2, '0')} / 0${totalSteps}`)
const progress = computed(() => ((step.value + 1) / totalSteps) * 100)

function next(): void {
  if (step.value < totalSteps - 1) step.value += 1
}
function prev(): void {
  if (step.value > 0) step.value -= 1
}
function finish(): void {
  props.onFinish()
}
function skipNode(): void {
  step.value += 1
}
function continueNode(): void {
  if (!nodeUsable.value) return
  step.value += 1
}
function skipLeader(): void {
  skippedLeader.value = true
  step.value += 1
}
function skipProject(): void {
  skippedProject.value = true
  finish()
}
function createLeaderAndContinue(): void {
  if (!leaderAvailable.value) return
  skippedLeader.value = false
  step.value += 1
}
function regenerateSecretaryName(): void {
  secretaryName.value = generateAgentName().name
}
function toggleSecretarySkill(id: string): void {
  const index = secretarySkills.value.indexOf(id)
  if (index >= 0) secretarySkills.value.splice(index, 1)
  else secretarySkills.value.push(id)
}
function skipIntro(): void {
  step.value = 4
}
function createSecretaryAndContinue(): void {
  if (!secretaryAvailable.value) return
  props.onCreateSecretary({
    name: secretaryName.value.trim() || DEFAULT_SECRETARY_NAME,
    runtime: runtimes.value.find((item) => item.id === secretaryRuntime.value)?.name ?? 'DSH',
    model: secretaryModel.value,
    prompt: secretaryPrompt.value,
    skills: [...secretarySkills.value],
  })
  secretaryCreated.value = true
  step.value += 1
  if (!leaderRuntime.value) leaderRuntime.value = runtimes.value[0]?.id ?? ''
}
</script>

<template>
  <div class="onboard">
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
      <span class="ob-step">{{ stepLabel }}</span>
      <span class="topbar-spacer"></span>
      <button v-if="step < 4" class="btn btn-quiet btn-sm ob-skip" type="button" @click="skipIntro">跳过介绍</button>
    </header>
    <div
      class="ob-progress"
      role="progressbar"
      aria-label="引导进度"
      :aria-valuenow="step + 1"
      aria-valuemin="1"
      :aria-valuemax="totalSteps"
    >
      <span :style="{ width: progress + '%' }"></span>
    </div>

    <div class="ob-scroll">
      <section class="ob-shell" :class="{ 'has-setup': step >= 4 }">
        <main class="ob-main">
          <div class="kicker">{{ intro ? current.kicker : step === 4 ? '执行节点' : step === 5 ? '秘书' : step === 6 ? '第一个 leader' : '第一个项目' }}</div>
          <h1 v-if="intro" class="ob-title" v-html="current.title"></h1>
          <h1 v-else-if="step === 4" class="ob-title compact">把当前设备<br />接入为执行节点</h1>
          <h1 v-else-if="step === 5" class="ob-title compact">创建你的秘书</h1>
          <h1 v-else-if="step === 6" class="ob-title compact">选择执行节点，<br />创建第一个 leader</h1>
          <h1 v-else class="ob-title compact">创建第一个项目</h1>
          <p v-if="intro" class="ob-body">{{ current.body }}</p>
          <p v-else-if="step === 4" class="ob-body">
            Hub 只做控制面；leader / niuma 需要在一台执行节点上运行，才能使用那台机器的 CLI、凭据和工作区。
          </p>
          <p v-else-if="step === 5" class="ob-body">
            SECRETARY 是全局唯一、始终随行的幕僚长：替你对接所有 leader、起草 prompt、控会与纪要。先选 runtime 和 prompt，之后可在 Settings → Secretary 调整。
          </p>
          <p v-else-if="step === 6" class="ob-body">
            runtime 由你在节点上自行安装/登录，平台只负责检测和接入。首个 leader 只需要名称、prompt、runtime 和所在节点；启动后节点锁定，不能切换。
          </p>
          <p v-else class="ob-body">
            项目是需求、任务和知识库的容器。先建一个空项目也可以，之后随时可以补。
          </p>
        </main>

        <aside class="ob-visual" :data-visual="intro ? current.visual : step === 4 ? 'node' : step === 5 ? 'secretary' : step === 6 ? 'leader' : 'project'" aria-live="polite">
          <div v-if="step === 0" class="ob-plate ob-welcome">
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

          <div v-else-if="step === 1" class="ob-plate ob-roles">
            <div class="ob-plate-top"><span>角色 / 02</span><span>1 → 1 → N</span></div>
            <div class="ob-chain">
              <div class="ob-chain-node">
                <span class="avatar">你</span>
                <div><b>你 · boss</b><span>给目标、判断和验收结论</span></div>
                <span class="tag">1</span>
              </div>
              <div class="ob-chain-link"><span></span><em>目标 / 判断</em></div>
              <div class="ob-chain-node">
                <span class="avatar">L</span>
                <div><b>leader</b><span>接住细节，先自验</span></div>
                <span class="tag">汇报结论</span>
              </div>
              <div class="ob-chain-link"><span></span><em>拆任务 / 验收</em></div>
              <div class="ob-chain-node">
                <span class="avatar">N</span>
                <div><b>niuma</b><span>执行 / 交付 / 回报</span></div>
                <span class="tag">团队</span>
              </div>
            </div>
            <div class="ob-note">niuma 不直接找你；leader 先挡住细节。</div>
          </div>

          <div v-else-if="step === 2" class="ob-plate ob-rooms">
            <div class="ob-plate-top"><span>房间 / 03</span><span>直聊 · 会议 · 验收</span></div>
            <div class="ob-mini-tabs"><span>直聊</span><span class="on">会议</span><span>验收</span></div>
            <div class="ob-mini-bubble"><b>林 leader</b><span>需要你定：这一轮是否包含跨零点对账？</span></div>
            <div class="ob-mini-bubble me">先不包含，跨零点放下一轮。</div>
            <div class="ob-mini-record"><b>上下文卡</b><span>需求已更新 · 范围 / 验收 / 下一步</span></div>
          </div>

          <div v-else-if="step === 3" class="ob-plate ob-attention">
            <div class="ob-plate-top"><span>需要你的事 / 04</span><span>2 待处理</span></div>
            <div class="ob-attention-row"><span class="avatar">林</span><div><b>林 leader</b><span>需要你定：这一轮是否包含跨零点对账</span></div><span class="tag alert">会议</span></div>
            <div class="ob-attention-row"><span class="avatar">周</span><div><b>周 leader</b><span>申请一次越界操作</span></div><span class="tag alert">审批</span></div>
            <div class="ob-attention-row"><span class="avatar">赵</span><div><b>赵 leader</b><span>办公室已交付第一版</span></div><span class="tag">知会</span></div>
            <div class="ob-attention-foot"><span class="dot"></span><span>审批 / 知会是消息；只有会议 / 验收占待办。</span></div>
          </div>

          <div v-else-if="step === 4" class="ob-plate ob-preview">
            <div class="ob-plate-top"><span>node / 05</span><span>{{ nodeUsable ? '已接入' : '等待接入' }}</span></div>
            <div class="ob-preview-agent">
              <span class="avatar">{{ selectedNode?.name.charAt(0) || 'N' }}</span>
              <div>
                <b>{{ selectedNode?.name || '当前设备' }}</b>
                <span class="mono">{{ selectedNode ? `${selectedNode.platform} · ${selectedNode.arch}` : '执行节点' }}</span>
              </div>
            </div>
            <div class="ob-preview-meta">
              <span>状态</span>
              <b>{{ selectedNode ? nodeStatusMetaOf(selectedNode.status).label : '未接入' }}</b>
            </div>
            <div class="ob-preview-meta">
              <span>runtime</span>
              <b>{{ selectedNode?.runtimes.length || 0 }} 个可用</b>
            </div>
            <div class="ob-preview-prompt">
              <span>工作区</span>
              <p>由节点 daemon 托管；hub 不读取代码目录。</p>
            </div>
          </div>

          <div v-else-if="step === 5" class="ob-plate ob-preview ob-secretary-plate">
            <div class="ob-plate-top"><span>secretary / 06</span><span>{{ secretaryCreated ? '已创建' : '待创建' }}</span></div>
            <div class="ob-preview-agent">
              <span class="avatar">S</span>
              <div>
                <b>{{ secretaryName || DEFAULT_SECRETARY_NAME }}</b>
                <span class="mono">Secretary · 全局唯一 · 随行 BOSS</span>
              </div>
            </div>
            <div class="ob-preview-meta">
              <span>runtime</span>
              <b>{{ runtimes.find((item) => item.id === secretaryRuntime)?.name || '未选择' }}</b>
            </div>
            <div class="ob-preview-meta">
              <span>model</span>
              <b>{{ secretaryModel }}</b>
            </div>
            <div class="ob-preview-meta">
              <span>site</span>
              <b>boss room</b>
            </div>
            <div class="ob-preview-meta">
              <span>skills</span>
              <b>secretary-duty</b>
            </div>
            <div class="ob-preview-prompt">
              <span>prompt</span>
              <p>{{ secretaryPrompt || '（使用平台默认）' }}</p>
            </div>
          </div>

          <div v-else-if="step === 6" class="ob-plate ob-preview">
            <div class="ob-plate-top"><span>leader / 07</span><span>{{ skippedLeader ? '已跳过' : '预览' }}</span></div>
            <div class="ob-preview-agent">
              <span class="avatar">{{ leaderName.charAt(0) || 'L' }}</span>
              <div>
                <b>{{ skippedLeader ? '不创建 leader' : leaderName || 'Brave Alice' }}</b>
                <span class="mono">{{ skippedLeader ? '可稍后在 Leader 页创建' : leaderSlug || 'brave-alice' }}</span>
              </div>
            </div>
            <div class="ob-preview-meta">
              <span>node</span>
              <b>{{ selectedNode ? `${selectedNode.name} · ${nodeStatusMetaOf(selectedNode.status).label}` : '未接入节点' }}</b>
            </div>
            <div class="ob-preview-meta">
              <span>runtime</span>
              <b>{{ runtimes.find((item) => item.id === leaderRuntime)?.name || '未选择' }}</b>
            </div>
            <div class="ob-preview-prompt">
              <span>prompt</span>
              <p>{{ leaderPrompt || '（使用平台默认）' }}</p>
            </div>
          </div>

          <div v-else class="ob-plate ob-preview">
            <div class="ob-plate-top"><span>项目 / 08</span><span>{{ skippedProject ? '已跳过' : '预览' }}</span></div>
            <div class="ob-preview-project">
              <span class="ob-project-mark">P</span>
              <div>
                <b>{{ skippedProject ? '不创建项目' : projectName || '我的第一个项目' }}</b>
                <span>空项目 · 之后可添加需求 / 知识库</span>
              </div>
            </div>
            <div class="ob-preview-meta">
              <span>leader</span>
              <b>{{ skippedLeader ? '未创建（可稍后补）' : `${leaderName} · ${leaderSlug}` }}</b>
            </div>
            <div class="ob-preview-meta">
              <span>自动 git 记录</span>
              <b>{{ git ? '已开启（默认）' : '已关闭' }}</b>
            </div>
          </div>
        </aside>

        <div v-if="step === 4" class="ob-setup">
          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">执行节点</span>
              <span class="ob-setup-meta">{{ nodeOnlineCount }} / {{ nodes.length }} 在线</span>
            </div>
            <label class="field ob-node-field">
              <span class="field-label">agent 运行在</span>
              <select v-model="nodeId" class="select">
                <option v-for="node in nodes" :key="node.id" :value="node.id" :disabled="!isNodeUsable(node)">
                  {{ node.name }}{{ node.host ? ' · 本机' : '' }} · {{ nodeStatusMetaOf(node.status).label }}
                </option>
              </select>
            </label>
            <p class="ob-node-guide">
              需要更多算力？在目标机器执行一次
              <code class="mono">ag node join --hub https://... --token &lt;token&gt; --name &lt;name&gt;</code>
              即可接入新节点（token 在 设置 → 执行节点 生成）。工作区由节点 daemon 托管，不需要填代码目录。
            </p>
            <p v-if="!nodeUsable" class="ob-setup-warn">没有在线的执行节点：先在目标机器接入节点，或跳过这一歩稍后再创建。</p>
            <button class="ob-node-skip" type="button" @click="skipNode">稍后接入，跳过</button>
          </div>
        </div>

        <div v-else-if="step === 5" class="ob-setup ob-secretary-setup">
          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">创建 SECRETARY</span>
              <span class="ob-setup-meta">必选 · 全局唯一</span>
            </div>
            <label class="field ob-secretary-name-field">
              <span class="field-label">名称</span>
              <span class="ob-name-row">
                <input v-model="secretaryName" class="input" maxlength="120" placeholder="Old Humpy" autocomplete="off" />
                <button class="btn btn-sm ob-refresh" type="button" title="重新生成名称" aria-label="重新生成名称" @click="regenerateSecretaryName">
                  <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M13.5 8a5.5 5.5 0 1 1-1.6-3.9" />
                    <path d="M13.5 3.5v3.2h-3.2" />
                  </svg>
                </button>
              </span>
            </label>
            <div class="form-grid ob-leader-grid">
              <label class="field">
                <span class="field-label">Runtime</span>
                <select v-model="secretaryRuntime" class="select" :disabled="!nodeUsable || readyRuntimes.length === 0">
                  <option v-for="runtime in runtimes" :key="runtime.id" :value="runtime.id" :disabled="runtime.state === 'off'">
                    {{ runtime.name }}{{ runtime.state === 'on' ? ' · 可用' : ' · 未安装' }}
                  </option>
                </select>
              </label>
              <label class="field">
                <span class="field-label">Model</span>
                <select v-model="secretaryModel" class="select" :disabled="!secretaryAvailable">
                  <option v-for="model in secretaryModels" :key="model" :value="model">{{ model }}</option>
                </select>
              </label>
            </div>
            <label class="field ob-prompt-field">
              <span class="field-label">专属 prompt</span>
              <textarea v-model="secretaryPrompt" class="textarea" rows="4"></textarea>
            </label>
            <div class="ob-secretary-skill">
              <span class="field-label">Skills</span>
              <div class="ob-skill-options">
                <label v-for="skill in skillRepo" :key="skill.id" class="ob-skill-option" :class="{ disabled: !skill.enabled }">
                  <input type="checkbox" :checked="secretarySkills.includes(skill.id)" :disabled="!skill.enabled" @change="toggleSecretarySkill(skill.id)" />
                  <span>{{ skill.name }}</span>
                </label>
              </div>
              <span class="ob-secretary-skill-note">默认选中 secretary-duty；之后可在 Settings → Secretary 调整。</span>
            </div>
            <p v-if="!secretaryAvailable" class="ob-setup-warn">
              需要先接入在线执行节点并准备 runtime，才能创建秘书。请返回上一步接入节点。
            </p>
          </div>
        </div>

        <div v-else-if="step === 6" class="ob-setup">
          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">{{ selectedNode?.name || '节点' }} · runtime 检测</span>
              <span class="ob-setup-meta">
                {{ readyRuntimes.length }} / {{ runtimes.length }} 可用
                <button class="btn btn-quiet btn-sm ob-recheck" type="button" :disabled="checking" @click="recheck">{{ checking ? '检测中…' : '重新检测' }}</button>
              </span>
            </div>
            <div class="runtime-table">
              <div v-for="runtime in runtimes" :key="runtime.id" class="runtime-row">
                <div>
                  <b>{{ runtime.name }}</b>
                  <span>{{ runtime.version }}</span>
                </div>
                <span class="tag" :class="{ 'tag-off': runtime.state === 'off' }">{{ runtime.label }}</span>
              </div>
            </div>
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
                  <input v-model="leaderName" class="input" maxlength="120" placeholder="留空自动生成名字" autocomplete="off" />
                  <button class="btn btn-sm ob-refresh" type="button" title="重新生成名称" aria-label="重新生成名称" @click="regenerateName">
                    <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <path d="M13.5 8a5.5 5.5 0 1 1-1.6-3.9" />
                      <path d="M13.5 3.5v3.2h-3.2" />
                    </svg>
                  </button>
                </span>
              </label>
              <label class="field">
                <span class="field-label">Runtime</span>
                <select v-model="leaderRuntime" class="select" :disabled="!nodeUsable || readyRuntimes.length === 0">
                  <option v-for="runtime in runtimes" :key="runtime.id" :value="runtime.id" :disabled="runtime.state === 'off'">
                    {{ runtime.name }}{{ runtime.state === 'on' ? ' · 可用' : ' · 未安装' }}
                  </option>
                </select>
              </label>
            </div>
            <p class="ob-slug-line mono">{{ leaderSlug }}</p>
            <label class="field ob-prompt-field">
              <span class="field-label">Prompt</span>
              <textarea v-model="leaderPrompt" class="textarea" rows="4"></textarea>
            </label>
            <p v-if="nodeUsable && readyRuntimes.length === 0" class="ob-setup-warn">
              没有可用的 runtime。请在该节点安装并登录任一 runtime 后重新检测；也可以跳过 leader，先进入产品。
            </p>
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
              <input v-model="projectName" class="input" maxlength="80" placeholder="我的第一个项目" autocomplete="off" />
            </label>
            <label class="ob-git">
              <input v-model="git" type="checkbox" />
              <span>用 git 自动记录数据目录（默认勾选，不上传云端）</span>
            </label>
          </div>
        </div>
      </section>
    </div>

    <footer class="ob-foot">
      <span class="ob-foot-meta">MIT · 自托管 · 多 runtime</span>
      <div class="ob-actions">
        <button class="btn btn-quiet" :disabled="step === 0" @click="prev">上一步</button>
        <template v-if="step < 4">
          <button class="btn btn-solid" @click="next">下一步</button>
        </template>
        <template v-else-if="step === 4">
          <button class="btn btn-solid" :disabled="!nodeUsable" @click="continueNode">继续</button>
        </template>
        <template v-else-if="step === 5">
          <button class="btn btn-solid" :disabled="!secretaryAvailable" @click="createSecretaryAndContinue">
            {{ secretaryCreated ? '已创建，继续' : '创建秘书并继续' }}
          </button>
        </template>
        <template v-else-if="step === 6">
          <button class="btn" @click="skipLeader">跳过此步</button>
          <button class="btn btn-solid" :disabled="!leaderAvailable" @click="createLeaderAndContinue">
            创建并继续
          </button>
        </template>
        <template v-else>
          <button class="btn" @click="skipProject">跳过此步</button>
          <button class="btn btn-solid" @click="finish">进入 Agent Groups</button>
        </template>
      </div>
    </footer>
  </div>
</template>
