<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Agent, RuntimeInfo } from '../../api/types'
import { ROLE_TEMPLATE_OPTIONS } from '../../api/team'
import { useTeamStore } from '../../stores/team'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'

const props = defineProps<{
  leader: Agent
  runtimes: RuntimeInfo[]
  projects?: Array<{ id: string; name: string }>
  onClose: () => void
  onCreated?: (worker: Agent) => void
}>()

const team = useTeamStore()
const NAMES = ['小北', '阿岚', '木木', '阿禾', '小满', '七月']
const name = ref(`${NAMES[Math.floor(Math.random() * NAMES.length)]} niuma`)

const readyRuntimes = computed(() => props.runtimes.filter((runtime) => runtime.state === 'ready'))
const options = computed<RuntimeInfo[]>(() => (readyRuntimes.value.length ? readyRuntimes.value : props.runtimes))
const runtimeId = ref('')
const roleTemplate = ref<'general' | 'dev' | 'qa'>('general')
const projectId = ref('')
const prompt = ref('')
const inherit = ref(true)
const language = ref('')

const canSubmit = computed(() => Boolean(name.value.trim()) && !team.creating)

async function submit(): Promise<void> {
  if (!canSubmit.value) return
  const worker = await team.create(props.leader.id, {
    name: name.value.trim(),
    runtime: runtimeId.value || undefined,
    roleTemplate: roleTemplate.value,
    projectId: projectId.value || undefined,
    prompt: prompt.value.trim() || undefined,
    inherit: inherit.value,
    language: language.value || undefined,
  })
  if (worker) {
    props.onCreated?.(worker)
    props.onClose()
  }
}
</script>

<template>
  <div class="create-backdrop" @click.self="props.onClose">
    <form class="create-dialog worker-dialog" data-testid="worker-dialog" @submit.prevent="submit">
      <div class="create-dialog-head">
        <div>
          <div class="kicker">NIUMA · 团队</div>
          <h2>创建 niuma</h2>
        </div>
        <button type="button" class="create-close" aria-label="关闭" @click="props.onClose">×</button>
      </div>

      <Field label="名字">
        <input v-model="name" class="input" data-testid="worker-name-input" placeholder="例如：小北 niuma" autocomplete="off" />
      </Field>

      <div class="form-grid">
        <Field label="Runtime" hint="留空继承 leader；不可用的 runtime 不可选。">
          <select v-model="runtimeId" class="select" data-testid="worker-runtime-select">
            <option value="">继承 leader</option>
            <option v-for="runtime in options" :key="runtime.id" :value="runtime.id" :disabled="runtime.state !== 'ready' && readyRuntimes.length > 0">
              {{ runtime.name }}{{ runtime.state === 'ready' ? ' · 可用' : runtime.state === 'missing' ? ' · 未安装' : '' }}
            </option>
          </select>
        </Field>
        <Field label="角色模板">
          <select v-model="roleTemplate" class="select" data-testid="worker-role-select">
            <option v-for="item in ROLE_TEMPLATE_OPTIONS" :key="item.id" :value="item.id">{{ item.label }}</option>
          </select>
        </Field>
      </div>

      <div class="form-grid">
        <Field v-if="props.projects?.length" label="默认项目">
          <select v-model="projectId" class="select" data-testid="worker-project-select">
            <option value="">继承 leader</option>
            <option v-for="project in props.projects" :key="project.id" :value="project.id">{{ project.name }}</option>
          </select>
        </Field>
        <Field label="工作语言">
          <select v-model="language" class="select" data-testid="worker-language-select">
            <option value="">继承 leader</option>
            <option value="zh">中文</option>
            <option value="en">English</option>
          </select>
        </Field>
      </div>

      <Field label="个人说明" hint="只影响这个 niuma；平台底稿/角色职责不可改。">
        <textarea v-model="prompt" class="textarea" data-testid="worker-prompt-input" rows="3" placeholder="偏好、汇报方式、工作习惯（可留空）"></textarea>
      </Field>

      <label class="worker-inherit">
        <button
          class="switch"
          type="button"
          role="switch"
          data-testid="worker-inherit"
          :aria-checked="inherit ? 'true' : 'false'"
          @click="inherit = !inherit"
        ></button>
        <span>继承 leader 的 runtime / skills / 权限（默认开）</span>
      </label>

      <p v-if="team.createError" class="dialog-error" data-testid="worker-dialog-error" role="alert">
        {{ team.createError }}
      </p>

      <div class="create-actions">
        <Button type="button" :on-click="props.onClose">取消</Button>
        <Button type="submit" variant="solid" data-testid="worker-submit" :disabled="!canSubmit" :loading="team.creating">
          {{ team.creating ? '创建中…' : '创建 niuma' }}
        </Button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.worker-inherit { display: flex; align-items: center; gap: var(--space-2); font-size: 11px; color: var(--ink-2); line-height: 1.5; }
.dialog-error { margin: 0; font-size: 11px; color: var(--red); line-height: 1.6; }
</style>
