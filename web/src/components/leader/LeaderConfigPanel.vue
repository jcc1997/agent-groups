<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type {
  Agent,
  EffectiveAgentConfig,
  EffectiveAgentPermissions,
  PersonaTemplate,
  PromptPreview,
} from '../../api/types'
import {
  getAgentDetail,
  normalizeEffectiveConfig,
  patchAgentConfig,
  patchAgentConfigResult,
  restartAgent,
} from '../../api/agents'
import { errorMessage } from '../../api/client'
import { refreshNodeModels } from '../../api/nodes'
import { getPromptPreview } from '../../api/personaTemplates'
import { fixedLayerText, previewLayer, promptSourceLabel } from '../../lib/personaTemplates'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../../lib/nodeRuntimes'
import { useMetaStore } from '../../stores/meta'
import { useNodesStore } from '../../stores/nodes'
import { useProjectsStore } from '../../stores/projects'
import { useAgentsStore } from '../../stores/agents'
import { usePersonaTemplatesStore } from '../../stores/personaTemplates'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import PersonaTemplatePicker from '../persona/PersonaTemplatePicker.vue'
import SkillChecklist from '../ui/SkillChecklist.vue'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import ModelPicker from '../ui/ModelPicker.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import RuntimeBadge from '../ui/RuntimeBadge.vue'
import SelectInput from '../ui/SelectInput.vue'
import Switch from '../ui/Switch.vue'
import Tag from '../ui/Tag.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'
import TeamPanel from './TeamPanel.vue'

/**
 * N13 Leader 配置页（Stage1 leader-config.md）：
 * 基础 / 提示词 / Skills / 工具与权限 / 团队。
 *
 * Data source: GET /agents/{id} → {agent, config, effectiveConfig, inherited};
 * saving uses PATCH /agents/{id}/config (merge-patch; canonical permission keys).
 * `inherited[field]` flags show which fields still come from the parent layer
 * (niuma > leader > role template > platform default, D1 §3.2).
 */
const props = defineProps<{ leader: Agent; onBack: () => void }>()

const meta = useMetaStore()
const nodesStore = useNodesStore()
const projects = useProjectsStore()
const agents = useAgentsStore()
const skillsStore = useSkillsStore()
const personaTemplates = usePersonaTemplatesStore()
const ui = useUiStore()

type SectionId = 'basic' | 'prompt' | 'skills' | 'tools' | 'team'
const sections: Array<{ id: SectionId; num: string; label: string }> = [
  { id: 'basic', num: '01', label: '基础' },
  { id: 'prompt', num: '02', label: '提示词' },
  { id: 'skills', num: '03', label: 'Skills' },
  { id: 'tools', num: '04', label: '工具与权限' },
  { id: 'team', num: '05', label: '团队' },
]
const active = ref<SectionId>('basic')
const effective = ref<EffectiveAgentConfig>({})
const inherited = ref<Record<string, boolean>>({})
const loading = ref(false)
const saving = ref(false)
const restarting = ref(false)
const error = ref('')
const savedHint = ref('')

const nameValue = ref('')
const runtime = ref('')
const model = ref('')
const language = ref('')
const projectId = ref('')
const prompt = ref('')
const personaTemplateId = ref('')
const initialPersonaTemplateId = ref('')
const promptPreview = ref<PromptPreview | null>(null)
const initialRuntime = ref('')
const initialModel = ref('')
const initialName = ref('')
const skills = ref<string[]>([])
// No UI entry (feedback 209): kept only to round-trip the stored flag on save.
const inheritLeaderConfig = ref(true)
const savingSkills = ref(false)
const skillsHint = ref('')
const permissions = ref<Required<Pick<EffectiveAgentPermissions,
  'allowCreateNiuma' | 'requireApproval' | 'workspaceAccess' | 'networkAccess'>> & { maxNiuma: number }>({
  allowCreateNiuma: true,
  requireApproval: true,
  workspaceAccess: true,
  networkAccess: true,
  maxNiuma: 5,
})

const leaderNode = computed(() => nodesStore.nodes.find((node) => node.id === props.leader.nodeId))
const runtimeOptions = computed<NodeRuntimeOption[]>(() =>
  nodeRuntimeOptions(leaderNode.value, meta.runtimes),
)
const activeRuntime = computed<NodeRuntimeOption | undefined>(
  () => runtimeOptions.value.find((item) => item.id === runtime.value) ?? runtimeOptions.value[0],
)
const modelOptions = computed(() => modelOptionsForRuntime(activeRuntime.value))
const modelSource = computed(() => modelSourceForRuntime(activeRuntime.value))
const modelHint = computed(() => modelHintForRuntime(activeRuntime.value))
const modelRefreshError = ref('')
const modelsRetrying = ref(false)
const modelError = computed(() =>
  modelErrorForRuntime(activeRuntime.value, modelRefreshError.value, nodesStore.error),
)
const projectOptions = computed(() => projects.projects)
const workspaceBinding = computed(() => props.leader.workspaceBinding)
/** Prefer the B2 binding path; fall back to legacy string project/worktree fields. */
const workspace = computed(() => workspaceBinding.value?.path ?? props.leader.workspace)
const workspaceProject = computed(() => workspaceBinding.value?.projectId)
const worktree = computed(() => props.leader.worktree || workspace.value)
const branch = computed(() => props.leader.branch ?? workspaceBinding.value?.branch)
const currentRoomId = computed(() => props.leader.currentRoomId || props.leader.activeRoomId)
const repoSkills = computed(() => skillsStore.selectable())
const skillsAvailable = computed(() => skillsStore.available !== false)
const skillsLoaded = computed(() => skillsStore.loaded)
const selectedEnabledSkills = computed(() =>
  skills.value.filter((id) => skillsStore.byId.get(id)?.enabled === true),
)

function isInherited(field: string): boolean {
  return inherited.value[field] === true
}

function runtimeIdOf(displayName: string): string {
  const match = meta.runtimes.find((item) => item.name === displayName || item.id === displayName.toLowerCase())
  return match?.id ?? displayName.toLowerCase()
}

function permissionValue(key: keyof EffectiveAgentPermissions): boolean | undefined {
  const value = effective.value.permissions?.[key]
  return typeof value === 'boolean' ? value : undefined
}

let applyingServerDetail = false

function applyDetail(detailAgent: Agent, rawConfig: Record<string, unknown>, effectiveConfig: EffectiveAgentConfig, inheritedMap: Record<string, boolean>): void {
  applyingServerDetail = true
  effective.value = effectiveConfig
  nameValue.value = detailAgent.name
  inherited.value = inheritedMap
  runtime.value = effectiveConfig.runtime && effectiveConfig.runtime !== '—'
    ? runtimeIdOf(effectiveConfig.runtime)
    : (detailAgent.runtime && detailAgent.runtime !== '—' ? runtimeIdOf(detailAgent.runtime) : '')
  model.value = effectiveConfig.model ?? detailAgent.model ?? ''
  language.value = effectiveConfig.language ?? (typeof rawConfig.language === 'string' ? rawConfig.language : '')
  projectId.value = effectiveConfig.defaultProjectId ?? (typeof rawConfig.defaultProjectId === 'string' ? rawConfig.defaultProjectId : '')
  // Edit the stored config prompt, never the resolved fallback text.
  prompt.value = typeof rawConfig.prompt === 'string' ? rawConfig.prompt : ''
  initialRuntime.value = runtime.value
  initialModel.value = model.value
  initialName.value = nameValue.value
  const provenance =
    typeof rawConfig.personaTemplateId === 'string'
      ? rawConfig.personaTemplateId
      : (effectiveConfig.personaTemplateId ?? detailAgent.personaTemplateId ?? '')
  personaTemplateId.value = provenance
  initialPersonaTemplateId.value = provenance
  inheritLeaderConfig.value = effectiveConfig.inheritLeaderConfig ?? true
  // Skills are ids from the shared repo (no inheritance markers, no legacy customSkills).
  const rawSkills = Array.isArray(rawConfig.skills) ? (rawConfig.skills as unknown[]) : []
  const ids = Array.isArray(effectiveConfig.skills)
    ? effectiveConfig.skills
    : rawSkills.map((item) => String(item))
  skills.value = [...new Set(ids.filter(Boolean))]
  const perms = effectiveConfig.permissions ?? {}
  permissions.value = {
    allowCreateNiuma: perms.allowCreateNiuma ?? permissionValue('allowCreateNiuma') ?? true,
    requireApproval: perms.requireApproval ?? perms.dangerousNeedsApproval ?? permissionValue('requireApproval') ?? true,
    workspaceAccess: perms.workspaceAccess ?? perms.allowWorkspaceOps ?? permissionValue('workspaceAccess') ?? true,
    networkAccess: perms.networkAccess ?? perms.allowNetwork ?? permissionValue('networkAccess') ?? true,
    maxNiuma: typeof perms.maxNiuma === 'number' ? perms.maxNiuma : 5,
  }
  queueMicrotask(() => {
    applyingServerDetail = false
  })
}

watch(runtime, (next, previous) => {
  if (applyingServerDetail || !previous || next === previous) return
  model.value = ''
  modelRefreshError.value = ''
})

async function retryModels(): Promise<void> {
  if (modelsRetrying.value) return
  modelsRetrying.value = true
  modelRefreshError.value = ''
  try {
    const node = leaderNode.value
    if (node?.modelsRefresh) {
      try {
        await refreshNodeModels(node.id, runtime.value || undefined)
      } catch (cause) {
        modelRefreshError.value = `模型列表刷新失败：${errorMessage(cause)}`
      }
    }
    await nodesStore.load(true)
  } finally {
    modelsRetrying.value = false
  }
}

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    await Promise.all([meta.load(), projects.loadProjects(), skillsStore.load(true), personaTemplates.load(), nodesStore.load(true)])
    const data = await getAgentDetail(props.leader.id)
    agents.upsert(data.agent)
    applyDetail(
      data.agent,
      data.config,
      data.effectiveConfig ?? normalizeEffectiveConfig(data.config) ?? {},
      // Prefer the detail top-level map (backend projection fix), then the agent
      // projection, then the list row already loaded by the leader page.
      data.inherited ?? data.agent.inherited ?? props.leader.inherited ?? {},
    )
    await getPromptPreview(props.leader.id)
      .then((preview) => (promptPreview.value = preview))
      .catch(() => (promptPreview.value = null))
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void load()
})

const fixedCommon = computed(() =>
  fixedLayerText('commonPrompt', meta.meta?.promptDefaults, promptPreview.value),
)
const fixedRole = computed(() => {
  const text = fixedLayerText(
    'rolePrompt',
    meta.meta?.promptDefaults,
    promptPreview.value,
    props.leader.role || 'leader',
  )
  return text && text !== fixedCommon.value ? text : ''
})
const fixedHardRules = computed(() =>
  fixedLayerText('hardRules', meta.meta?.promptDefaults, promptPreview.value),
)
const promptVersion = computed(
  () => meta.meta?.promptDefaults?.promptVersion || promptPreview.value?.promptVersion || '',
)
const effectivePersonaSource = computed(() =>
  promptSourceLabel(promptPreview.value?.personaSource, promptPreview.value?.personaTemplateId),
)
const personaFallbackText = computed(
  () => previewLayer(promptPreview.value, 'persona')?.text ?? '',
)

function applyPersonaTemplate(template: PersonaTemplate): void {
  prompt.value = template.body
}

/** Skills section saves PATCH `skills` only (contract §7). */
async function saveSkillsOnly(): Promise<void> {
  if (!skillsAvailable.value || !skillsLoaded.value) return
  savingSkills.value = true
  skillsHint.value = ''
  try {
    const result = await patchAgentConfigResult(props.leader.id, {
      skills: selectedEnabledSkills.value,
    })
    if (result.agent) agents.upsert(result.agent)
    skillsHint.value = 'Skills 已保存；下一条消息自动生效。'
    ui.toast('leader skills 已保存')
    await load()
  } catch (cause) {
    skillsHint.value = `保存失败：${errorMessage(cause)}`
    ui.toast('保存 skills 失败', 'error')
  } finally {
    savingSkills.value = false
  }
}

async function restartLeader(): Promise<void> {
  if (restarting.value) return
  const result = await ui.confirm({
    title: '重启 Leader？',
    body: '重启会中断正在进行的回复并重启 Leader 进程；会话、工作区与知识库会保留。',
    confirmLabel: '重启',
    cancelLabel: '取消',
    danger: true,
    confirmTestId: 'config-restart-confirm',
    cancelTestId: 'config-restart-cancel',
  })
  if (!result.ok || restarting.value) return
  restarting.value = true
  error.value = ''
  savedHint.value = ''
  try {
    const updated = await restartAgent(props.leader.id)
    if (updated) agents.upsert(updated)
    await load()
    if (error.value) return
    savedHint.value = 'Leader 已重启；会话与工作区保留。'
    ui.toast(savedHint.value)
  } catch (cause) {
    error.value = `重启失败：${errorMessage(cause)}`
    ui.toast(error.value, 'error')
  } finally {
    restarting.value = false
  }
}

async function save(): Promise<void> {
  saving.value = true
  error.value = ''
  savedHint.value = ''
  try {
    const patch: Record<string, unknown> = {
      prompt: prompt.value,
      permissions: {
        allowCreateNiuma: permissions.value.allowCreateNiuma,
        maxNiuma: permissions.value.maxNiuma,
        requireApproval: permissions.value.requireApproval,
        workspaceAccess: permissions.value.workspaceAccess,
        networkAccess: permissions.value.networkAccess,
      },
      inheritLeaderConfig: inheritLeaderConfig.value,
    }
    // Display name is editable; blank keeps the current name (hub also generates
    // on create). The slug id is immutable.
    if (nameValue.value.trim() && nameValue.value.trim() !== props.leader.name) {
      patch.name = nameValue.value.trim()
    }
    // Disabled/deleted ids must not be sent back (backend validates enabled repo
    // entries); leave the field untouched when the repo is unavailable.
    if (skillsAvailable.value && skillsLoaded.value) patch.skills = selectedEnabledSkills.value
    if (runtime.value) patch.runtime = runtime.value
    patch.model = model.value.trim()
    if (language.value) patch.language = language.value
    if (projectId.value) patch.defaultProjectId = projectId.value
    if (personaTemplateId.value !== initialPersonaTemplateId.value) {
      patch.personaTemplateId = personaTemplateId.value
    }
    const needsRestart =
      (Boolean(runtime.value) && runtime.value !== initialRuntime.value) ||
      model.value.trim() !== initialModel.value ||
      (Boolean(nameValue.value.trim()) && nameValue.value.trim() !== initialName.value)
    const updated = await patchAgentConfig(props.leader.id, patch)
    if (updated) agents.upsert(updated)
    savedHint.value = needsRestart
      ? '配置已保存；重启该 leader 后生效（现在重启或等空下来后重启）。'
      : '配置已保存；下一条消息自动生效。'
    ui.toast('leader 配置已保存')
    await load()
  } catch (cause) {
    error.value = errorMessage(cause)
    ui.toast(`保存失败：${error.value}`, 'error')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section class="config-page" data-testid="leader-config-panel" :data-agent-id="props.leader.id">
    <header class="config-head">
      <IconButton label="返回" title="返回上一页" data-testid="config-back" :on-click="props.onBack">
        <Icon name="arrow-left" :size="18" />
      </IconButton>
      <div class="config-head-copy">
        <div class="kicker">LEADER 配置</div>
        <h2 class="config-head-title">{{ props.leader.name }}</h2>
        <div class="config-head-meta">
          <span class="mono" data-testid="config-agent-slug" :data-agent-slug="props.leader.id">{{ props.leader.id }}</span>
          <RuntimeBadge :runtime="props.leader.runtime" :model="props.leader.model" tone="leader" />
          <span v-if="workspace" class="mono">workspace：{{ workspace }}</span>
          <span v-if="worktree" class="mono">worktree：{{ worktree }}</span>
          <span v-if="branch" class="mono">branch：{{ branch }}</span>
        </div>
      </div>
      <div class="config-head-actions">
        <Button
          class="config-icon-btn"
          data-testid="config-restart"
          aria-label="重启 Leader"
          title="重启 Leader（会中断进行中的回复）"
          :loading="restarting"
          :disabled="loading || restarting || saving"
          :on-click="restartLeader"
        ><Icon v-if="!restarting" name="refresh" :size="18" /></Button>
        <Button
          class="config-icon-btn"
          variant="solid"
          data-testid="config-save"
          aria-label="保存配置"
          title="保存配置"
          :loading="saving"
          :disabled="loading || restarting"
          :on-click="save"
        ><Icon v-if="!saving" name="check" :size="18" /></Button>
      </div>
    </header>

    <div class="config-body">
      <nav class="config-index" aria-label="配置分区">
        <button
          v-for="section in sections"
          :key="section.id"
          type="button"
          class="config-tab"
          :class="{ active: active === section.id }"
          :data-testid="`config-tab-${section.id}`"
          :aria-current="active === section.id ? 'true' : undefined"
          @click="active = section.id"
        >
          <span class="n">{{ section.num }}</span><span>{{ section.label }}</span>
        </button>
      </nav>

      <div class="config-content">
        <p v-if="error" class="config-error" data-testid="config-error" role="alert">{{ error }}</p>
        <p v-if="savedHint" class="config-hint">{{ savedHint }}</p>
        <div v-if="loading" class="setup-skeleton" aria-hidden="true">
          <div class="skeleton-line short"></div>
          <div class="skeleton-line"></div>
        </div>

        <template v-else>
          <section v-if="active === 'basic'" class="config-section" data-testid="config-section-basic">
            <div class="kicker">基础</div>
            <h3 class="config-title">运行时与默认值</h3>
            <div class="form-grid">
              <Field label="显示名">
                <TextInput
                  v-model="nameValue"
                  data-testid="config-name-input"
                  maxlength="120"
                  placeholder="显示名（留空则保留）"
                  title="可改；slug id（如 brave-alice）不可改。"
                />
              </Field>
              <Field label="Runtime">
                <SelectInput
                  v-model="runtime"
                  data-testid="config-runtime-select"
                  :disabled="!runtimeOptions.length"
                  title="只列该 leader 所在节点上报的 runtime；继承字段改后即覆盖继承。"
                >
                  <option v-if="!runtimeOptions.length" value="">所选节点没有上报 runtime</option>
                  <option v-for="item in runtimeOptions" :key="item.id" :value="item.id">
                    {{ item.name }}{{ item.state === 'ready' ? ' · 可用' : item.state === 'missing' ? ' · 未安装' : '' }}
                  </option>
                </SelectInput>
                <span v-if="isInherited('runtime')" class="config-inherit-tag" data-testid="config-inherited-runtime">继承</span>
                <p v-if="leaderNode && !runtimeOptions.length" class="dialog-hint" data-testid="config-no-runtime">
                  所选节点没有上报任何 runtime，不显示其它机器的 runtime。
                </p>
              </Field>
              <Field label="模型">
                <ModelPicker
                  v-if="modelOptions.length"
                  v-model="model"
                  input-label="搜索 Leader 模型"
                  :options="modelOptions"
                  :source="modelSource"
                  :error="modelError"
                  :hint="modelHint"
                  :retrying="modelsRetrying"
                  :reset-key="`${leaderNode?.id ?? ''}|${activeRuntime?.id ?? ''}`"
                  @retry="retryModels"
                />
                <template v-else>
                  <p v-if="modelError" class="dialog-error" role="alert" data-testid="config-model-error">{{ modelError }}</p>
                  <button
                    v-if="modelError"
                    type="button"
                    class="btn btn-quiet btn-sm"
                    data-testid="config-model-retry"
                    :disabled="modelsRetrying"
                    @click="retryModels"
                  >
                    {{ modelsRetrying ? '重试中…' : '重试获取模型列表' }}
                  </button>
                  <TextInput v-model="model" data-testid="config-model-input" placeholder="runtime 默认（可留空）" />
                  <p v-if="modelHint" class="dialog-hint">{{ modelHint }}</p>
                </template>
              </Field>
              <Field label="默认项目">
                <SelectInput v-model="projectId" data-testid="config-project-select">
                  <option value="">不指定</option>
                  <option v-for="project in projectOptions" :key="project.id" :value="project.id">{{ project.name }}</option>
                </SelectInput>
              </Field>
              <Field label="工作语言">
                <SelectInput v-model="language" data-testid="config-language-select">
                  <option value="">默认（中文）</option>
                  <option value="zh">中文</option>
                  <option value="en">English</option>
                </SelectInput>
              </Field>
            </div>
            <div class="config-readonly" title="`继承` 标记来自 GET /agents/{id} 的 inherited 映射；保存即覆盖对应字段的继承值。">
              <div class="config-readonly-row"><span>workspace</span><b class="mono" data-testid="config-workspace-path">{{ workspace || '未绑定工作区（任务分配/默认项目后生成）' }}</b></div>
              <div class="config-readonly-row"><span>projectId</span><b class="mono" data-testid="config-workspace-project">{{ workspaceProject || '—' }}</b></div>
              <div class="config-readonly-row"><span>worktree</span><b class="mono">{{ worktree || '未绑定工作区' }}</b></div>
              <div class="config-readonly-row"><span>branch</span><b class="mono" data-testid="config-workspace-branch">{{ branch || '—' }}</b></div>
              <div class="config-readonly-row"><span>当前活跃房间（只读）</span><b class="mono">{{ currentRoomId || '—' }}</b></div>
            </div>
          </section>

          <section v-else-if="active === 'prompt'" class="config-section" data-testid="config-section-prompt">
            <div class="kicker">提示词</div>
            <h3 class="config-title">分层提示词</h3>
            <div class="config-layers">
              <div class="config-layer">
                <div class="config-layer-head"><span>共同提示词</span><Tag>产品固定</Tag></div>
                <p class="config-layer-body">{{ fixedCommon || '共同提示词由产品固定。' }}</p>
              </div>
              <div class="config-layer">
                <div class="config-layer-head"><span>角色提示词</span><Tag>产品固定</Tag></div>
                <p class="config-layer-body">{{ fixedRole || '角色提示词由产品固定。' }}</p>
              </div>
              <div class="config-layer">
                <div class="config-layer-head"><span>硬规则</span><Tag>产品固定</Tag><Tag>最后注入</Tag></div>
                <p class="config-layer-body">{{ fixedHardRules || '硬规则由产品固定。' }}</p>
              </div>
              <p class="config-note">
                固定层只读、始终注入；版本：{{ promptVersion || '—' }}。已保存状态生效人格来源：{{ effectivePersonaSource || '—' }}。
              </p>
            </div>
            <Field label="人物模板（Persona）" hint="选择模板填充下方人格；不改动时模板后续更新不会联动该 leader。">
              <PersonaTemplatePicker
                v-model="personaTemplateId"
                :prompt="prompt"
                role="leader"
                test-id="panel-config"
                show-reapply
                @apply="applyPersonaTemplate"
              />
            </Field>
            <Field label="Leader 人格（Persona）" hint="只对该 leader 生效；保存后下一条消息自动生效。">
              <Textarea v-model="prompt" rows="6" data-testid="config-prompt-input" placeholder="从上方模板预填，或写这套 Leader 的人格；留空则按关联模板/默认人格回退。" />
            </Field>
            <p v-if="!prompt.trim() && personaFallbackText" class="config-note" data-testid="config-persona-fallback">
              当前人格输入为空：实际会回退使用「{{ effectivePersonaSource }}」人格。
            </p>
          </section>

          <section v-else-if="active === 'skills'" class="config-section" data-testid="config-section-skills">
            <div class="kicker">SKILLS</div>
            <h3 class="config-title">Skills（来自共享仓库）</h3>
            <ErrorBanner
              v-if="!skillsAvailable || skillsStore.error"
              :message="skillsStore.error || 'Skills 仓库暂不可用'"
              hint="已选 id 会以只读方式保留。"
              :on-retry="() => skillsStore.load(true)"
            />
            <div v-if="skillsStore.loading && !repoSkills.length" class="setup-skeleton" aria-hidden="true">
              <div class="skeleton-line"></div>
              <div class="skeleton-line short"></div>
            </div>
            <SkillChecklist
              v-else
              :skills="repoSkills"
              :model-value="skills"
              :disabled="!skillsAvailable"
              test-id-prefix="leader-skill"
              empty-text="共享仓库暂无条目；请先在设置 → Skills 仓库创建。"
              :on-update="(ids: string[]) => (skills = ids)"
            />
            <div class="config-actions-row">
              <Button
                size="sm"
                variant="solid"
                data-testid="config-skills-save"
                :disabled="!skillsAvailable || !skillsLoaded"
                :loading="savingSkills"
                :on-click="saveSkillsOnly"
              >保存 Skills</Button>
              <span v-if="skillsHint" class="config-note">{{ skillsHint }}</span>
            </div>
          </section>

          <section v-else-if="active === 'tools'" class="config-section" data-testid="config-section-tools">
            <div class="kicker">工具与权限</div>
            <h3 class="config-title">工具与权限</h3>
            <div class="config-toggles">
              <div class="config-toggle-row">
                <span>允许创建 niuma<Tag v-if="isInherited('permissions.allowCreateNiuma')">继承</Tag></span>
                <Switch v-model="permissions.allowCreateNiuma" data-testid="config-allow-create-niuma" />
              </div>
              <div class="config-toggle-row">
                <span>危险操作需审批<Tag v-if="isInherited('permissions.requireApproval')">继承</Tag></span>
                <Switch v-model="permissions.requireApproval" data-testid="config-require-approval" />
              </div>
              <div class="config-toggle-row">
                <span>同时运行的下属数上限（maxNiuma）<Tag v-if="isInherited('permissions.maxNiuma')">继承</Tag></span>
                <TextInput v-model="permissions.maxNiuma" class="config-num-input" type="number" min="1" max="20" data-testid="config-max-niuma" />
              </div>
            </div>
          </section>

          <TeamPanel v-else-if="active === 'team'" :leader="props.leader" />
        </template>
      </div>
    </div>
  </section>
</template>

<style scoped>
.config-page { display: flex; flex-direction: column; gap: var(--space-3); min-height: 560px; }
.config-page :deep(.input),
.config-page :deep(.select),
.config-page :deep(.textarea) { background: var(--sheet); }
.config-head { display: flex; align-items: flex-start; gap: var(--space-3); padding-bottom: var(--space-2-5); border-bottom: 1px solid var(--hair); }
.config-head-copy { flex: 1; min-width: 0; }
.config-head-actions { display: flex; align-items: center; gap: var(--space-1-75); margin-left: auto; align-self: center; }
.config-icon-btn {
  width: 32px;
  height: 32px;
  padding: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0;
}
.config-icon-btn :deep(svg) { display: block; flex: 0 0 auto; }
.config-icon-btn :deep(.btn-spinner) { margin-right: 0; }
.config-head-title { font-family: var(--serif); font-size: 22px; font-weight: 500; line-height: 1.2; }
.config-head-meta { display: flex; align-items: center; gap: var(--space-2); margin-top: var(--space-1); flex-wrap: wrap; font-size: 9px; color: var(--muted); }
.config-body { display: grid; grid-template-columns: 168px minmax(0, 1fr); gap: var(--space-6); align-items: start; }
.config-index { display: grid; gap: var(--space-0-5); }
.config-tab { display: flex; align-items: baseline; gap: var(--space-2); border: 0; background: none; text-align: left; color: var(--muted); font-size: 12.5px; padding: var(--space-1-5) var(--space-2); border-radius: 5px; }
.config-tab:hover { background: var(--sheet-2); color: var(--ink); }
.config-tab.active { background: var(--sheet-2); color: var(--ink); font-weight: 500; }
.config-tab .n { font-family: var(--mono); font-size: 8.5px; color: var(--copper); }
.config-content { min-width: 0; max-width: 780px; }
.config-section { display: grid; gap: var(--space-2-5); }
.config-title { font-family: var(--serif); font-size: 20px; font-weight: 500; margin-bottom: var(--space-1); }
.config-subtitle { font-family: var(--serif); font-size: 15px; font-weight: 500; margin-top: var(--space-2); }
.config-error { color: var(--red); font-size: 11px; }
.config-hint { color: var(--green); font-size: 11px; }
.config-note { font-size: 10.5px; color: var(--muted); line-height: 1.6; }
.config-inherit-tag { display: inline-block; margin-top: var(--space-0-5); font-family: var(--mono); font-size: 8px; color: var(--amber); border: 1px solid var(--amber); border-radius: 3px; padding: 0 3px; }
.config-readonly { margin-top: var(--space-2); padding: var(--space-2-5) var(--space-3); border: 1px solid var(--hair); border-radius: 8px; background: var(--sheet-2); display: grid; gap: var(--space-1-5); }
.config-readonly-row { display: flex; justify-content: space-between; gap: var(--space-4); font-size: 11px; }
.config-readonly-row span { color: var(--muted); }
.config-readonly-row b { font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.config-layers { display: grid; gap: var(--space-2); margin-bottom: var(--space-2); }
.config-layers .config-layer-body { white-space: pre-wrap; overflow-wrap: anywhere; }
.config-layer { border: 1px solid var(--hair); border-radius: 8px; padding: var(--space-2) var(--space-2-5); background: var(--sheet-2); }
.config-layer-head { display: flex; align-items: center; justify-content: flex-start; gap: var(--space-2); font-size: 12px; font-weight: 500; }
.config-layer-body { margin-top: var(--space-1); font-size: 10.5px; color: var(--muted); line-height: 1.6; }
.skill-list { display: grid; gap: var(--space-1); }
.skill-row { display: flex; gap: var(--space-2); align-items: flex-start; padding: var(--space-1-5) var(--space-2); border: 1px solid var(--hair); border-radius: 6px; background: var(--sheet); cursor: pointer; }
.skill-row:hover { border-color: var(--hair-strong); }
.skill-row input { margin-top: 2px; }
.skill-copy { display: grid; gap: 1px; }
.skill-name { font-size: 12px; font-weight: 500; }
.skill-id { margin-left: var(--space-1-5); font-size: 8.5px; color: var(--muted); }
.skill-desc { font-size: 10.5px; color: var(--muted); }
.config-actions-row { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
.custom-skill-list { display: grid; gap: var(--space-1-5); }
.custom-skill-row { display: grid; grid-template-columns: 150px minmax(0, 1fr) auto; gap: var(--space-1-5); align-items: center; }
.config-toggles { display: grid; gap: 0; border-top: 1px solid var(--hair); }
.config-toggle-row { display: flex; align-items: center; justify-content: space-between; gap: var(--space-4); padding: var(--space-2-25) 0; border-bottom: 1px solid var(--hair); font-size: 12px; }
.config-toggle-row > span { display: inline-flex; align-items: center; gap: var(--space-1-5); }
.config-num-input { width: 84px; }
@media (max-width: 720px) {
  .config-body { grid-template-columns: 1fr; gap: var(--space-3); }
  .config-index { display: flex; overflow-x: auto; gap: var(--space-1); border-bottom: 1px solid var(--hair); padding-bottom: var(--space-1); }
  .config-tab { white-space: nowrap; }
  .custom-skill-row { grid-template-columns: 1fr; }
}
</style>
