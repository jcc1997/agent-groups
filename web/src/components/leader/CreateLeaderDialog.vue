<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { RuntimeInfo } from '../../api/types'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'

const props = defineProps<{
  runtimes: RuntimeInfo[]
  submitting: boolean
  error: string
  onClose: () => void
  onSubmit: (value: { name: string; runtime: string; model?: string }) => void
}>()

const NAMES = ['林', '周', '赵', '沈', '顾', '程', '许', '陆']
const FALLBACK_RUNTIMES: RuntimeInfo[] = [
  { id: 'dsh', name: 'DSH', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'codex', name: 'Codex', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'claude', name: 'Claude Code', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'pi', name: 'Pi', state: 'unknown', stateRaw: 'unknown', models: [] },
]

const suggestion = `${NAMES[Math.floor(Math.random() * NAMES.length)]} leader`
const name = ref(suggestion)

const available = computed<RuntimeInfo[]>(() => {
  const ready = props.runtimes.filter((runtime) => runtime.state === 'ready')
  return ready.length ? ready : props.runtimes
})
const options = computed<RuntimeInfo[]>(() => (available.value.length ? available.value : FALLBACK_RUNTIMES))
const runtimeId = ref('')

const activeRuntime = computed<RuntimeInfo | undefined>(() => {
  const selected = options.value.find((runtime) => runtime.id === runtimeId.value)
  return selected ?? options.value[0]
})

const runtimeValue = computed(() => activeRuntime.value?.id ?? '')

watch(
  options,
  (list) => {
    if (!list.some((runtime) => runtime.id === runtimeId.value)) {
      runtimeId.value = (list.find((runtime) => runtime.state === 'ready') ?? list[0])?.id ?? ''
    }
  },
  { immediate: true },
)
const modelOptions = computed(() => activeRuntime.value?.models ?? [])
const model = ref('')

const allUnavailable = computed(
  () => props.runtimes.length > 0 && props.runtimes.every((runtime) => runtime.state !== 'ready'),
)
const noDetection = computed(() => props.runtimes.length === 0)
const canSubmit = computed(() => Boolean(name.value.trim()) && !props.submitting && !allUnavailable.value)

function submit(): void {
  if (!canSubmit.value) return
  props.onSubmit({
    name: name.value.trim(),
    runtime: runtimeValue.value,
    model: model.value.trim() && model.value !== '__default__' ? model.value.trim() : undefined,
  })
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog" data-testid="create-leader-dialog" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">LEADER</div>
          <h2>创建 leader</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <Field label="名字">
        <input
          v-model="name"
          class="input"
          data-testid="dialog-name-input"
          placeholder="例如：林 leader"
          autocomplete="off"
        />
      </Field>

      <Field label="Runtime" hint="不可用的 runtime 不可选；检测结果来自 hub /meta。">
        <select v-model="runtimeId" class="select" data-testid="dialog-runtime-select">
          <option v-for="runtime in options" :key="runtime.id" :value="runtime.id" :disabled="runtime.state !== 'ready' && !noDetection">
            {{ runtime.name }}{{ runtime.state === 'ready' ? ` · ${runtime.version || '可用'}` : runtime.state === 'missing' ? ' · 未安装' : runtime.state === 'unsupported' ? ' · 版本不支持' : runtime.state === 'error' ? ' · 异常' : ' · 状态未知' }}
          </option>
        </select>
      </Field>

      <Field label="模型" :hint="modelOptions.length ? '默认使用 runtime 默认模型。' : '留空即使用 runtime 默认模型。'">
        <select v-if="modelOptions.length" v-model="model" class="select" data-testid="dialog-model-select">
          <option value="__default__">runtime 默认</option>
          <option v-for="item in modelOptions" :key="item" :value="item">{{ item }}</option>
        </select>
        <input
          v-else
          v-model="model"
          class="input"
          data-testid="dialog-model-input"
          placeholder="runtime 默认（可留空）"
          autocomplete="off"
        />
      </Field>

      <p v-if="noDetection" class="dialog-hint">
        后端暂未上报 runtime 检测结果（M1 接口未就绪），仍可先创建 leader。
      </p>
      <p v-else-if="allUnavailable" class="dialog-hint">
        没有可用的 runtime。请先安装并登录任一 runtime，然后在设置页重新检测。
      </p>
      <p v-if="props.error" class="dialog-error" data-testid="dialog-error" role="alert">{{ props.error }}</p>

      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" data-testid="dialog-submit" :disabled="!canSubmit" :loading="props.submitting">
          {{ props.submitting ? '创建中…' : '创建并启动' }}
        </Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.dialog-hint { margin: 0; font-size: 11px; color: var(--amber); line-height: 1.6; }
.dialog-error { margin: 0; font-size: 11px; color: var(--red); line-height: 1.6; }
</style>
