<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { generateAgentName } from '../../lib/agentNames'
import { defaultSkillIds, skillRepo } from '../../lib/skills'
import {
  defaultNode,
  isNodeUsable,
  nodeStatusMeta,
  nodes,
  runtimeById,
} from '../../lib/nodes'
import Button from './Button.vue'
import Icon from '../Icon.vue'
import IconButton from './IconButton.vue'
import Tag from './Tag.vue'

const props = defineProps<{
  kind: 'leader' | 'project'
  onClose: () => void
  onSubmit: (value: { name: string; runtime: string; model?: string; nodeId?: string; prompt?: string; skills: string[] }) => void
}>()

const initialNode = defaultNode()
const name = ref(generateAgentName().name)
const nodeId = ref(initialNode?.id ?? '')
const runtime = ref(initialNode?.runtimes[0]?.id ?? '')
const model = ref(initialNode?.runtimes[0]?.models[0] ?? 'runtime 默认')
function refreshName(): void {
  name.value = generateAgentName().name
}

const prompt = ref('汇报先给结论、选择与风险；不确定时先确认目标和验收标准，不要自行扩大范围。')
const skills = ref<string[]>(defaultSkillIds())

const selectedNode = computed(() => nodes.find((node) => node.id === nodeId.value))
const nodeUsable = computed(() => isNodeUsable(selectedNode.value))
const nodeRuntimeList = computed(() => selectedNode.value?.runtimes ?? [])
const selectedRuntime = computed(() => runtimeById(selectedNode.value, runtime.value))
const modelOptions = computed(() => selectedRuntime.value?.models ?? ['runtime 默认'])
const nodeMeta = computed(() => {
  const node = selectedNode.value
  if (!node) return '还没有执行节点'
  return `${node.platform} · ${node.arch} · daemon ${node.daemon}`
})
const nodeStatus = computed(() => selectedNode.value ? nodeStatusMeta[selectedNode.value.status] : null)
const nodeHint = computed(() => {
  const node = selectedNode.value
  if (!node) return '还没有可用的执行节点。先在 设置 → 执行节点 接入一台节点。'
  if (!nodeUsable.value) return `${nodeStatusMeta[node.status].label}：${nodeStatusMeta[node.status].hint}`
  return ''
})

watch(nodeId, () => {
  const nextRuntime = nodeRuntimeList.value[0]
  runtime.value = nextRuntime?.id ?? ''
  model.value = nextRuntime?.models[0] ?? 'runtime 默认'
})

watch(runtime, () => {
  model.value = modelOptions.value[0] ?? 'runtime 默认'
})

function toggleSkill(id: string) {
  const index = skills.value.indexOf(id)
  if (index >= 0) skills.value.splice(index, 1)
  else skills.value.push(id)
}

function submit() {
  const value = name.value.trim()
  if (!value || !nodeUsable.value || !runtime.value) return
  const runtimeName = selectedRuntime.value?.name ?? ''
  props.onSubmit({
    name: value,
    runtime: runtimeName,
    model: model.value,
    nodeId: nodeId.value,
    prompt: prompt.value.trim(),
    skills: props.kind === 'leader' ? [...skills.value] : [],
  })
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog" :class="{ 'create-leader-dialog': props.kind === 'leader' }" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">{{ props.kind === 'leader' ? 'LEADER' : 'PROJECT' }}</div>
          <h2>{{ props.kind === 'leader' ? '创建 leader' : '创建项目' }}</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>
      <label class="field">
        <span class="field-label">{{ props.kind === 'leader' ? '名称' : '项目名字' }}</span>
        <span v-if="props.kind === 'leader'" class="create-name-row">
          <input
            v-model="name"
            class="input"
            placeholder="自动生成，可修改"
            autocomplete="off"
            autofocus
          />
          <IconButton label="重新生成名称" title="重新生成名称" :on-click="refreshName">
            <Icon name="refresh" :size="14" />
          </IconButton>
        </span>
        <input v-else v-model="name" class="input" placeholder="例如：家庭账本" autofocus />
      </label>
      <template v-if="props.kind === 'leader'">
        <section class="leader-env-card">
          <div class="leader-env-head">
            <span>执行环境</span>
            <span class="leader-env-lock">leader 启动后锁定</span>
          </div>
          <div class="leader-env-node" :class="{ 'is-warn': !nodeUsable }">
            <span class="leader-env-dot" :class="selectedNode?.status ?? 'offline'"></span>
            <span class="leader-env-node-copy">
              <span class="leader-env-node-name">
                {{ selectedNode?.name || '未选择节点' }}
                <Tag v-if="selectedNode?.host">本机</Tag>
              </span>
              <span class="leader-env-node-meta">
                {{ nodeMeta }}<template v-if="nodeStatus"> · {{ nodeStatus.label }}</template>
              </span>
            </span>
            <span class="leader-env-change">更换</span>
            <select v-model="nodeId" class="leader-env-native" aria-label="执行节点">
              <option
                v-for="node in nodes"
                :key="node.id"
                :value="node.id"
                :disabled="!isNodeUsable(node)"
              >
                {{ node.name }}{{ node.host ? ' · 本机' : '' }} · {{ nodeStatusMeta[node.status].label }}
              </option>
            </select>
          </div>
          <div class="leader-env-grid">
            <label class="field">
              <span class="field-label">Runtime</span>
              <select v-model="runtime" class="select" :disabled="!nodeUsable || nodeRuntimeList.length === 0">
                <option v-for="item in nodeRuntimeList" :key="item.id" :value="item.id">
                  {{ item.name }} · {{ item.version }}
                </option>
              </select>
            </label>
            <label class="field">
              <span class="field-label">模型</span>
              <select v-model="model" class="select" :disabled="!nodeUsable || !selectedRuntime">
                <option v-for="item in modelOptions" :key="item" :value="item">{{ item }}</option>
              </select>
            </label>
          </div>
          <div class="leader-env-workspace">
            <span>工作区</span>
            <code>{{ selectedNode?.workspaceRoot || '—' }}</code>
            <span class="leader-env-muted">daemon 托管</span>
          </div>
          <p v-if="nodeHint" class="leader-env-warn">{{ nodeHint }}</p>
        </section>
        <label class="field">
          <span class="field-label">专属 prompt</span>
          <textarea v-model="prompt" class="textarea" rows="3" placeholder="会写入该 leader 的 system prompt；只对该 leader 生效。"></textarea>
          <span class="ui-field__hint">会写入 system prompt；之后的个人配置仍可修改。</span>
        </label>
        <p class="node-remember-line">
          节点在 leader 启动后锁定，之后不能切换；niuma 创建时默认沿用 leader 的节点，可另选。
        </p>
      </template>
      <div v-if="props.kind === 'leader'" class="create-skills">
        <div class="skill-picker-head">
          <span class="field-label">Skills</span>
        </div>
        <div class="create-skill-list">
          <label v-for="skill in skillRepo" :key="skill.id" class="skill-picker-row" :class="{ disabled: !skill.enabled }">
            <input
              type="checkbox"
              :checked="skills.includes(skill.id)"
              :disabled="!skill.enabled"
              @change="toggleSkill(skill.id)"
            />
            <span class="skill-picker-copy">
              <span class="skill-picker-name">{{ skill.name }}</span>
              <span class="skill-picker-desc">{{ skill.description }}</span>
            </span>
          </label>
        </div>
      </div>
      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" :disabled="!name.trim() || (props.kind === 'leader' && (!nodeUsable || !runtime))">创建</Button>
      </div>
    </form>
  </div>
</template>
