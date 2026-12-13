<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { Agent, RuntimeInfo } from '../../api/types'
import { suggestAgentName } from '../../api/agents'
import { ROLE_TEMPLATE_OPTIONS } from '../../api/team'
import { useSkillsStore } from '../../stores/skills'
import { useTeamStore } from '../../stores/team'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import SelectInput from '../ui/SelectInput.vue'
import SkillChecklist from '../ui/SkillChecklist.vue'
import Switch from '../ui/Switch.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'

const props = defineProps<{
  leader: Agent
  runtimes: RuntimeInfo[]
  projects?: Array<{ id: string; name: string }>
  onClose: () => void
  onCreated?: (worker: Agent) => void
}>()

const team = useTeamStore()
const skillsStore = useSkillsStore()
const selectedSkills = ref<string[]>([])
const name = ref('')
const nameTouched = ref(false)
const nameRefreshing = ref(false)

async function refreshName(force = true): Promise<void> {
  if (nameRefreshing.value) return
  nameRefreshing.value = true
  try {
    const suggestion = await suggestAgentName()
    if (suggestion.name && (force || !nameTouched.value)) name.value = suggestion.name
  } catch {
    // Blank name is still valid; the hub generates one on create.
  } finally {
    nameRefreshing.value = false
  }
}

const readyRuntimes = computed(() => props.runtimes.filter((runtime) => runtime.state === 'ready'))
const options = computed<RuntimeInfo[]>(() => (readyRuntimes.value.length ? readyRuntimes.value : props.runtimes))
const runtimeId = ref('')
const roleTemplate = ref<'general' | 'dev' | 'qa'>('general')
const projectId = ref('')
const prompt = ref('')
const inherit = ref(true)
const language = ref('')

const canSubmit = computed(() => !team.creating)

function updateSkills(ids: string[]): void {
  selectedSkills.value = ids
}

onMounted(() => {
  void refreshName(false)
  void skillsStore.load(true)
})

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
    ...(selectedSkills.value.length ? { skills: selectedSkills.value } : {}),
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

      <Field label="名称">
        <div class="worker-name-row">
          <TextInput v-model="name" data-testid="worker-name-input" maxlength="120" placeholder="留空自动生成名字" autocomplete="off" @input="nameTouched = true" />
          <IconButton label="重新生成名称" data-testid="worker-name-refresh" :on-click="() => refreshName(true)">
            <Icon name="refresh" :size="14" />
          </IconButton>
        </div>
      </Field>

      <div class="form-grid">
        <Field label="Runtime">
          <SelectInput v-model="runtimeId" data-testid="worker-runtime-select">
            <option value="">继承 leader</option>
            <option v-for="runtime in options" :key="runtime.id" :value="runtime.id" :disabled="runtime.state !== 'ready' && readyRuntimes.length > 0">
              {{ runtime.name }}{{ runtime.state === 'ready' ? ' · 可用' : runtime.state === 'missing' ? ' · 未安装' : '' }}
            </option>
          </SelectInput>
        </Field>
        <Field label="角色模板">
          <SelectInput v-model="roleTemplate" data-testid="worker-role-select">
            <option v-for="item in ROLE_TEMPLATE_OPTIONS" :key="item.id" :value="item.id">{{ item.label }}</option>
          </SelectInput>
        </Field>
      </div>

      <div class="form-grid">
        <Field v-if="props.projects?.length" label="默认项目">
          <SelectInput v-model="projectId" data-testid="worker-project-select">
            <option value="">继承 leader</option>
            <option v-for="project in props.projects" :key="project.id" :value="project.id">{{ project.name }}</option>
          </SelectInput>
        </Field>
        <Field label="工作语言">
          <SelectInput v-model="language" data-testid="worker-language-select">
            <option value="">继承 leader</option>
            <option value="zh">中文</option>
            <option value="en">English</option>
          </SelectInput>
        </Field>
      </div>

      <Field label="个人说明">
        <Textarea v-model="prompt" data-testid="worker-prompt-input" rows="3" placeholder="偏好、汇报方式、工作习惯（可留空）" />
      </Field>

      <div class="worker-skills" data-testid="worker-skills">
        <div class="worker-skills-head">
          <span class="field-label">Skills</span>
        </div>
        <p v-if="skillsStore.available === false" class="dialog-hint">
          Skills 暂不可用，可稍后补选。
        </p>
        <SkillChecklist
          v-else
          :skills="skillsStore.selectable()"
          :model-value="selectedSkills"
          test-id-prefix="worker-skill"
          compact
          :on-update="updateSkills"
        />
      </div>

      <label class="worker-inherit">
        <Switch v-model="inherit" data-testid="worker-inherit" />
        <span>继承 leader 的 runtime / 权限</span>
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
.worker-name-row { display: flex; gap: var(--space-1-5); align-items: stretch; }
.worker-name-row .input { flex: 1; min-width: 0; }
.worker-name-row :deep(.icon-btn) { width: 38px; height: 38px; flex: 0 0 auto; }
.worker-skills { display: grid; gap: var(--space-1-5); border-top: 1px dashed var(--hair); padding-top: var(--space-2); }
.worker-skills-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; }
.worker-inherit { display: flex; align-items: center; gap: var(--space-2); font-size: 11px; color: var(--ink-2); line-height: 1.5; }
.dialog-error { margin: 0; font-size: 11px; color: var(--red); line-height: 1.6; }
</style>
