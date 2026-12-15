<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useEventListener } from '@vueuse/core'
import Button from './ui/Button.vue'
import Field from './ui/Field.vue'
import ListRow from './ui/ListRow.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SplitLayout from './ui/SplitLayout.vue'
import Tag from './ui/Tag.vue'
import NiumaDialog from './skills/NiumaDialog.vue'
import { navigate } from '../router'
import { leaders as seedLeaders } from '../data'
import { agentSkills, niumaMembers, skillName, skillRepo, type NiumaMember } from '../lib/skills'
import {
  defaultNode,
  isNodeUsable,
  nodeById,
  nodeStatusMetaOf,
  nodes,
} from '../lib/nodes'

const props = defineProps<{
  leaderId: string
  leaderName: string
  leaderRuntime?: string
  leaderModel?: string
  leaderPrompt?: string
  leaderNodeId?: string
  onBack: () => void
}>()

const sections = [
  { id: 'basic', anchor: 'cfg-basic', num: '01', label: '基础', title: '基础', desc: '执行节点、runtime、模型与工作语言。' },
  { id: 'prompt', anchor: 'cfg-prompt', num: '02', label: '提示词', title: '提示词', desc: '平台介绍与 leader 通用职责只读；专属 prompt 可编辑。' },
  { id: 'skills', anchor: 'cfg-skills', num: '03', label: 'Skills', title: 'Skills', desc: 'leader 的 skills 由人从通用仓库选择。' },
  { id: 'tools', anchor: 'cfg-tools', num: '04', label: '工具与权限', title: '工具与权限', desc: '危险操作默认需要 boss 审批。' },
  { id: 'team', anchor: 'cfg-team', num: '05', label: '团队', title: '团队', desc: 'niuma 的节点默认沿用 leader；skills 由 leader 决定，可随时热更。' },
] as const

const tools = ['允许创建 niuma', '工作区操作', '网络访问', '危险操作需审批']

const active = ref<string>('basic')
const root = ref<HTMLElement | null>(null)
const scroller = ref<HTMLElement | null>(null)
const toast = ref('')
const niumaDialogOpen = ref(false)
const niumaDialogMode = ref<'create' | 'edit'>('create')
const editingNiuma = ref<NiumaMember | null>(null)

/** Prototype-only mock: a started leader has its node locked. */
const leaderStarted = ref(true)
const initialNode = nodeById(props.leaderNodeId) ?? defaultNode()
const nodeId = ref(initialNode?.id ?? '')
const currentNode = computed(() => nodeById(nodeId.value))
const nodeUsable = computed(() => isNodeUsable(currentNode.value))
const nodeRuntimeList = computed(() => currentNode.value?.runtimes ?? [])

const initialRuntime = nodeRuntimeList.value.find((item) => item.name === props.leaderRuntime) ?? nodeRuntimeList.value[0]
const runtimeName = ref(initialRuntime?.name ?? '')
const selectedRuntime = computed(
  () => nodeRuntimeList.value.find((item) => item.name === runtimeName.value) ?? nodeRuntimeList.value[0],
)
const modelOptions = computed(() => selectedRuntime.value?.models ?? ['runtime 默认'])
const model = ref(props.leaderModel ?? selectedRuntime.value?.models[0] ?? 'runtime 默认')

watch(nodeId, () => {
  const first = nodeRuntimeList.value[0]
  runtimeName.value = first?.name ?? ''
  model.value = first?.models[0] ?? 'runtime 默认'
})
watch(runtimeName, () => {
  model.value = modelOptions.value[0] ?? 'runtime 默认'
})

const currentNodeStatus = computed(() => (currentNode.value ? nodeStatusMetaOf(currentNode.value.status) : null))
const leaderSkills = computed(() => agentSkills[props.leaderId] ?? [])

function nodeStatusLabel(id?: string): string {
  const node = nodeById(id)
  return node ? nodeStatusMetaOf(node.status).label : '未分配'
}

function nodeToneClass(id?: string): string {
  const node = nodeById(id)
  return node ? `tone-${nodeStatusMetaOf(node.status).tone}` : 'tone-muted'
}

function nodeOnline(id?: string): boolean {
  return isNodeUsable(nodeById(id))
}

function nodeDisplayName(id?: string): string {
  return nodeById(id)?.name ?? '未分配'
}

function toggleStarted() {
  leaderStarted.value = !leaderStarted.value
}

function toggleLeaderSkill(id: string) {
  const current = agentSkills[props.leaderId] ?? (agentSkills[props.leaderId] = [])
  const index = current.indexOf(id)
  if (index >= 0) current.splice(index, 1)
  else current.push(id)
}

function openCreateNiuma() {
  niumaDialogMode.value = 'create'
  editingNiuma.value = null
  niumaDialogOpen.value = true
}

function openEditNiuma(member: NiumaMember) {
  niumaDialogMode.value = 'edit'
  editingNiuma.value = member
  niumaDialogOpen.value = true
}

function closeNiumaDialog() {
  niumaDialogOpen.value = false
  editingNiuma.value = null
}

function showToast(text: string) {
  toast.value = text
  window.setTimeout(() => { toast.value = '' }, 4200)
}

function saveNiuma(value: { name: string; prompt: string; skills: string[]; nodeId?: string; runtime?: string; model?: string }) {
  if (niumaDialogMode.value === 'edit' && editingNiuma.value) {
    editingNiuma.value.name = value.name
    editingNiuma.value.prompt = value.prompt
    editingNiuma.value.skills = [...value.skills]
    editingNiuma.value.nodeId = value.nodeId
    editingNiuma.value.runtime = value.runtime ?? editingNiuma.value.runtime
    editingNiuma.value.model = value.model ?? editingNiuma.value.model
    showToast(`已热更「${value.name}」：专属 prompt / skills 下一次对话生效，不重启该 niuma。`)
  } else {
    niumaMembers.push({
      id: `n${Date.now()}`,
      leaderId: props.leaderId,
      name: value.name,
      runtime: value.runtime ?? 'DSH',
      nodeId: value.nodeId,
      model: value.model,
      role: '通用',
      status: 'idle',
      prompt: value.prompt,
      skills: [...value.skills],
    })
    showToast(`已创建「${value.name}」：默认运行在 ${nodeDisplayName(value.nodeId)}，节点启动后锁定；专属 prompt 与 skills 只属于该 niuma。`)
  }
  closeNiumaDialog()
}

function niumaSite(member: NiumaMember): string {
  const leader = seedLeaders.find((item) => item.id === member.leaderId)
  return `${leader?.name ?? member.leaderId} office room`
}

function niumaStatusLabel(status: NiumaMember['status']): string {
  return status === 'busy'
    ? '运行中'
    : status === 'stalled'
      ? '无响应'
      : status === 'sleeping'
        ? '休眠中'
        : status === 'waking'
          ? '唤醒中'
          : '空闲'
}

function scrollTo(id: string, anchor: string) {
  active.value = id
  document.getElementById(anchor)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

function onScroll() {
  if (!scroller.value) return
  const top = scroller.value.getBoundingClientRect().top + 88
  let current: string = sections[0].id
  for (const section of sections) {
    const el = document.getElementById(section.anchor)
    if (el && el.getBoundingClientRect().top <= top) current = section.id
  }
  active.value = current
}

onMounted(() => {
  scroller.value = root.value?.closest<HTMLElement>('.room-body') ?? null
  onScroll()
})

useEventListener(scroller, 'scroll', onScroll, { passive: true })
</script>

<template>
  <div ref="root" class="leader-config">
    <div class="config-head">
      <div>
        <div class="config-title">Leader 配置</div>
        <div class="config-sub">{{ props.leaderName }} · 下一次对话生效</div>
      </div>
      <div class="config-actions">
        <Button :on-click="props.onBack">取消</Button>
        <Button variant="solid" :on-click="props.onBack">保存</Button>
      </div>
    </div>

    <div v-if="toast" class="config-toast">{{ toast }}</div>

    <SplitLayout variant="directory">
      <template #index>
        <div class="settings-index">
          <div class="nav-label">配置</div>
          <button
            v-for="section in sections"
            :key="section.id"
            type="button"
            class="split-link"
            :class="{ active: active === section.id }"
            @click="scrollTo(section.id, section.anchor)"
          >
            <span class="n">{{ section.num }}</span><span>{{ section.label }}</span>
          </button>
        </div>
      </template>

      <div class="settings-content">
        <section id="cfg-basic" class="set-section">
          <SectionHeader num="01" title="基础" description="执行节点、runtime、模型与工作语言。节点启动后锁定。" />
          <div class="form-grid">
            <Field class="config-node-field" label="执行节点">
              <div class="node-field-row">
                <select v-model="nodeId" class="select" :disabled="leaderStarted">
                  <option v-for="node in nodes" :key="node.id" :value="node.id">
                    {{ node.name }}{{ node.host ? ' · 本机' : '' }} · {{ nodeStatusMetaOf(node.status).label }}
                  </option>
                </select>
                <span v-if="currentNodeStatus" class="node-state-chip" :class="nodeToneClass(nodeId)">
                  <span class="dot"></span>{{ currentNodeStatus.label }}
                </span>
              </div>
              <p class="config-note node-config-hint">
                <template v-if="leaderStarted">已启动：节点锁定，不能切换；niuma 创建时可以另选节点。</template>
                <template v-else>未启动：可以切换节点；runtime 与模型选项来自所选节点。</template>
                <button type="button" class="node-proto-toggle" @click.stop="toggleStarted">
                  原型：{{ leaderStarted ? '模拟未启动' : '模拟已启动' }}
                </button>
              </p>
              <p v-if="!nodeOnline(nodeId)" class="config-note node-config-warn">
                {{ nodeDisplayName(nodeId) }} 当前{{ nodeStatusLabel(nodeId) }}，该 leader 的 agent 休眠；节点恢复后才能启动。
              </p>
            </Field>
            <Field label="名字"><input class="input" :value="props.leaderName" /></Field>
            <Field label="runtime">
              <select v-model="runtimeName" class="select" :disabled="!nodeRuntimeList.length">
                <option v-for="item in nodeRuntimeList" :key="item.id" :value="item.name">
                  {{ item.name }} · {{ item.version }}
                </option>
              </select>
            </Field>
            <Field label="模型">
              <select v-model="model" class="select" :disabled="!selectedRuntime">
                <option v-for="item in modelOptions" :key="item" :value="item">{{ item }}</option>
              </select>
            </Field>
            <Field label="思考深度">
              <select class="select"><option>中</option><option>低</option><option>高</option></select>
            </Field>
            <Field label="工作语言">
              <select class="select"><option>中文</option><option>English</option></select>
            </Field>
          </div>
        </section>

        <section id="cfg-prompt" class="set-section">
          <SectionHeader num="02" title="提示词" description="平台介绍与 leader 通用职责只读；专属 prompt 可编辑。" />
          <div class="prompt-fields">
            <div class="prompt-layer">
              <div class="prompt-layer-head"><span>平台介绍</span><Tag>产品固定</Tag></div>
              <p>Agent Groups 是自托管、单机的 AI 团队平台：boss 给目标和判断，leader 负责拆解与协调，niuma 负责执行；对外回复只走 room_say。</p>
            </div>
            <div class="prompt-layer">
              <div class="prompt-layer-head"><span>leader 通用职责</span><Tag>全局配置</Tag></div>
              <p>理解目标、拆分任务、协调团队、跟踪风险；向 boss 递结论、选择与风险；一次只提一条待办。</p>
            </div>
            <Field class="config-field" label="专属 prompt">
              <textarea class="textarea" :value="props.leaderPrompt || ''" placeholder="例如：汇报优先给结论和风险，不要贴实现细节。"></textarea>
            </Field>
          </div>
        </section>

        <section id="cfg-skills" class="set-section">
          <SectionHeader num="03" title="Skills" />
          <div class="skill-cfg-list">
            <label v-for="skill in skillRepo" :key="skill.id" class="skill-cfg-row" :class="{ disabled: !skill.enabled }">
              <input
                type="checkbox"
                :checked="leaderSkills.includes(skill.id)"
                :disabled="!skill.enabled"
                @change="toggleLeaderSkill(skill.id)"
              />
              <span class="skill-picker-copy">
                <span class="skill-picker-name">
                  {{ skill.name }}<span class="skill-picker-tag">{{ skill.creator }}</span>
                </span>
                <span class="skill-picker-desc">{{ skill.description }}</span>
              </span>
            </label>
          </div>
          <div class="skill-cfg-actions">
            <Button size="sm" variant="quiet" :on-click="() => navigate('#/settings/skills')">管理 skill 仓库</Button>
          </div>
        </section>

        <section id="cfg-tools" class="set-section">
          <SectionHeader num="04" title="工具与权限" description="危险操作默认需要 boss 审批。" />
          <ListRow v-for="name in tools" :key="name" variant="setting">
            <div class="switch-copy"><b>{{ name }}</b></div>
            <template #trailing><button class="switch on" type="button"></button></template>
          </ListRow>
        </section>

        <section id="cfg-team" class="set-section">
          <SectionHeader num="05" title="团队" description="节点默认沿用 leader，可在创建时另选；启动后锁定。" />
          <ListRow v-for="member in niumaMembers" :key="member.id" variant="setting">
            <div class="switch-copy">
              <b>
                {{ member.name }}<span class="niuma-meta">{{ member.runtime }} · {{ nodeDisplayName(member.nodeId) }} · {{ niumaStatusLabel(member.status) }} · site: {{ niumaSite(member) }}</span>
              </b>
              <span class="niuma-skill-chips">
                <Tag v-if="member.status === 'sleeping'">休眠 · session 保留</Tag>
                <Tag v-else-if="member.status === 'waking'">唤醒中</Tag>
                <Tag v-if="!nodeOnline(member.nodeId)" alert>节点{{ nodeStatusLabel(member.nodeId) }}</Tag>
                <Tag v-for="id in member.skills" :key="id">{{ skillName(id) }}</Tag>
                <span v-if="!member.skills.length" class="config-note">未选择 skill</span>
              </span>
            </div>
            <template #trailing><Button size="sm" :on-click="() => openEditNiuma(member)">配置</Button></template>
          </ListRow>
          <div class="config-actions-row">
            <Button size="sm" :on-click="openCreateNiuma">＋ 创建 niuma</Button>
            <span class="config-note">默认节点：{{ nodeDisplayName(nodeId) }}</span>
          </div>
        </section>
      </div>
    </SplitLayout>

    <NiumaDialog
      v-if="niumaDialogOpen"
      :mode="niumaDialogMode"
      :member="editingNiuma"
      :leader-node-id="nodeId"
      :leader-runtime="runtimeName"
      :leader-model="model"
      :leader-name="props.leaderName"
      :on-close="closeNiumaDialog"
      :on-submit="saveNiuma"
    />
  </div>
</template>
