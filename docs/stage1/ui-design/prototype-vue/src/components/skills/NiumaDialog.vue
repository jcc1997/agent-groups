<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { NiumaMember } from '../../lib/skills'
import { skillRepo } from '../../lib/skills'
import {
  defaultNode,
  isNodeUsable,
  nodeById,
  nodeStatusMetaOf,
  nodes,
} from '../../lib/nodes'
import Button from '../ui/Button.vue'

const props = defineProps<{
  mode: 'create' | 'edit'
  member: NiumaMember | null
  leaderNodeId?: string
  leaderRuntime?: string
  leaderModel?: string
  leaderName?: string
  onClose: () => void
  onSubmit: (value: { name: string; prompt: string; skills: string[]; nodeId?: string; runtime?: string; model?: string }) => void
}>()

const name = ref(props.member?.name ?? '')
const prompt = ref(props.member?.prompt ?? '')
const query = ref('')
const selected = ref<string[]>([...(props.member?.skills ?? [])])

/** Node is bound when the niuma is created and locked once it has started. */
const initialNodeId = props.member?.nodeId ?? props.leaderNodeId ?? defaultNode()?.id ?? ''
const nodeId = ref(initialNodeId)
const nodeLocked = computed(() => props.mode === 'edit')
const currentNode = computed(() => nodeById(nodeId.value))
const nodeUsable = computed(() => isNodeUsable(currentNode.value))
const nodeRuntimeList = computed(() => currentNode.value?.runtimes ?? [])

const initialRuntimeName = (() => {
  const wanted = props.member?.runtime ?? props.leaderRuntime
  const match = nodeRuntimeList.value.find((item) => item.name === wanted)
  return (match ?? nodeRuntimeList.value[0])?.name ?? ''
})()
const runtimeName = ref(initialRuntimeName)
const selectedRuntime = computed(
  () => nodeRuntimeList.value.find((item) => item.name === runtimeName.value) ?? nodeRuntimeList.value[0],
)
const modelOptions = computed(() => selectedRuntime.value?.models ?? ['runtime 默认'])
const model = ref(props.member?.model ?? props.leaderModel ?? modelOptions.value[0] ?? 'runtime 默认')

watch(nodeId, () => {
  const first = nodeRuntimeList.value[0]
  runtimeName.value = first?.name ?? ''
  model.value = first?.models[0] ?? 'runtime 默认'
})
watch(runtimeName, () => {
  model.value = modelOptions.value[0] ?? 'runtime 默认'
})

const nodeHint = computed(() => {
  const node = currentNode.value
  if (!node) return '还没有可用节点；先到 设置 → 执行节点 接入。'
  if (props.mode === 'edit') return 'agent 已启动：节点锁定，不能切换；休眠 / 唤醒不改变绑定。'
  if (!nodeUsable.value) return `${nodeStatusMetaOf(node.status).label}：niuma 会先休眠，节点恢复后自动唤醒。`
  if (node.id === props.leaderNodeId && props.leaderName) return `默认沿用 leader（${props.leaderName}）的节点；也可以选其它在线节点。`
  return '可以选用其它在线节点；启动后节点锁定。'
})

const visible = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q) return skillRepo
  return skillRepo.filter((skill) =>
    `${skill.name} ${skill.description} ${skill.creator}`.toLowerCase().includes(q),
  )
})

function toggle(id: string) {
  const index = selected.value.indexOf(id)
  if (index >= 0) selected.value.splice(index, 1)
  else selected.value.push(id)
}

function submit() {
  if (!name.value.trim() || !prompt.value.trim()) return
  props.onSubmit({
    name: name.value.trim(),
    prompt: prompt.value.trim(),
    skills: [...selected.value],
    nodeId: nodeId.value,
    runtime: selectedRuntime.value?.name,
    model: model.value,
  })
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog niuma-dialog" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">NIUMA</div>
          <h2>{{ props.mode === 'create' ? '创建 niuma' : '配置 niuma' }}</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <label class="field">
        <span class="field-label">名字</span>
        <input v-model="name" class="input" placeholder="例如：阿岚" autofocus />
      </label>

      <label class="field">
        <span class="field-label">执行节点</span>
        <select v-model="nodeId" class="select" :disabled="nodeLocked">
          <option
            v-for="node in nodes"
            :key="node.id"
            :value="node.id"
            :disabled="!nodeLocked && !isNodeUsable(node)"
          >
            {{ node.name }}{{ node.host ? ' · 本机' : '' }} · {{ nodeStatusMetaOf(node.status).label }}
          </option>
        </select>
        <span class="ui-field__hint node-hint" :class="{ 'node-hint-warn': !nodeUsable }">
          <span v-if="nodeLocked" class="node-lock-glyph" aria-hidden="true">🔒</span>{{ nodeHint }}
        </span>
      </label>

      <div class="niuma-runtime-grid">
        <label class="field">
          <span class="field-label">Runtime</span>
          <select v-model="runtimeName" class="select" :disabled="nodeLocked || !nodeRuntimeList.length">
            <option v-for="item in nodeRuntimeList" :key="item.id" :value="item.name">
              {{ item.name }} · {{ item.version }}
            </option>
          </select>
        </label>
        <label class="field">
          <span class="field-label">模型</span>
          <select v-model="model" class="select" :disabled="nodeLocked || !selectedRuntime">
            <option v-for="item in modelOptions" :key="item" :value="item">{{ item }}</option>
          </select>
        </label>
      </div>

      <label class="field">
        <span class="field-label">专属 prompt</span>
        <textarea v-model="prompt" class="textarea" rows="3" placeholder="这个 niuma 的职责与工作方式，例如：负责实现与自测，小步提交，交付可运行代码和证据"></textarea>
      </label>

      <div class="skill-picker-head">
        <span class="field-label">该 niuma 使用的 skills</span>
        <input v-model="query" class="input skill-picker-search" placeholder="搜索仓库" />
      </div>
      <div class="skill-picker">
        <label v-for="skill in visible" :key="skill.id" class="skill-picker-row" :class="{ disabled: !skill.enabled }">
          <input
            type="checkbox"
            :checked="selected.includes(skill.id)"
            :disabled="!skill.enabled"
            @change="toggle(skill.id)"
          />
          <span class="skill-picker-copy">
            <span class="skill-picker-name">{{ skill.name }}<span class="skill-picker-tag">{{ skill.creator }}</span></span>
            <span class="skill-picker-desc">{{ skill.description }}</span>
          </span>
        </label>
        <div v-if="!visible.length" class="skill-repo-empty">没有匹配的 skill</div>
      </div>

      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" :disabled="!name.trim() || !prompt.trim()">
          {{ props.mode === 'create' ? '创建' : '保存并热更' }}
        </Button>
      </div>
    </form>
  </div>
</template>
