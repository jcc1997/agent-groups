<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { Agent } from '../../api/types'
import { restartAgent } from '../../api/agents'
import { refreshNodeModels } from '../../api/nodes'
import { errorMessage } from '../../api/client'
import { agentStatusLabel, displayStatus, TEAM_INHERITANCE_NOTE } from '../../lib/agent'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../../lib/nodeRuntimes'
import { useNodesStore } from '../../stores/nodes'
import { useUiStore } from '../../stores/ui'
import { useMetaStore } from '../../stores/meta'
import { useSkillsStore } from '../../stores/skills'
import { useTeamStore } from '../../stores/team'
import Avatar from '../ui/Avatar.vue'
import AgentStatus from '../ui/AgentStatus.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Field from '../ui/Field.vue'
import ModelPicker from '../ui/ModelPicker.vue'
import RuntimeBadge from '../ui/RuntimeBadge.vue'
import SelectInput from '../ui/SelectInput.vue'
import SkillChecklist from '../ui/SkillChecklist.vue'
import Switch from '../ui/Switch.vue'
import Tag from '../ui/Tag.vue'
import Textarea from '../ui/Textarea.vue'
import TextInput from '../ui/TextInput.vue'
import CreateWorkerDialog from './CreateWorkerDialog.vue'

const props = defineProps<{ leader: Agent }>()

const team = useTeamStore()
const nodesStore = useNodesStore()
const meta = useMetaStore()
const skillsStore = useSkillsStore()
const ui = useUiStore()

const workers = computed(() => team.workersFor(props.leader.id))
const loading = computed(() => Boolean(team.loadingByLeader[props.leader.id]))
const error = computed(() => team.errorByLeader[props.leader.id] ?? '')
const createOpen = ref(false)
const editingId = ref('')
const editingNodeId = ref('')
const detailLoading = computed(() => team.detailLoading[editingId.value] ?? false)
const editRuntime = ref('')
const editModel = ref('')
const editPrompt = ref('')
const editInherit = ref(true)
const editError = ref('')
const editSkills = ref<string[]>([])
const editName = ref('')
const skillsHint = ref('')

const repoSkills = computed(() => skillsStore.selectable())
const skillsAvailable = computed(() => skillsStore.available !== false)
const enabledEditSkills = computed(() =>
  editSkills.value.filter((id) => skillsStore.byId.get(id)?.enabled === true),
)

const editingNode = computed(() => nodesStore.nodes.find((node) => node.id === editingNodeId.value))
const runtimeOptions = computed<NodeRuntimeOption[]>(() =>
  nodeRuntimeOptions(editingNode.value, meta.runtimes),
)
const activeRuntime = computed<NodeRuntimeOption | undefined>(
  () => runtimeOptions.value.find((item) => item.id === editRuntime.value) ?? runtimeOptions.value[0],
)
const editModelOptions = computed(() => modelOptionsForRuntime(activeRuntime.value))
const editModelSource = computed(() => modelSourceForRuntime(activeRuntime.value))
const editModelHint = computed(() => modelHintForRuntime(activeRuntime.value))
const editModelRefreshError = ref('')
const editModelsRetrying = ref(false)
const editModelError = computed(() =>
  modelErrorForRuntime(activeRuntime.value, editModelRefreshError.value, nodesStore.error),
)

function statusFor(worker: Agent): string {
  return agentStatusLabel({ ...worker, status: displayStatus(worker) })
}

/** Normalize a display runtime name ("Fake (dev/E2E)") back to its hub id ("fake"). */
function runtimeIdOf(value: string | undefined): string {
  if (!value || value === '—') return ''
  const lower = value.toLowerCase()
  const match = meta.runtimes.find(
    (item) => item.name === value || item.id === lower || item.id === value,
  )
  return match?.id ?? value
}

function canStart(worker: Agent): boolean {
  return worker.status === 'stopped' || worker.status === 'error'
}

function canStop(worker: Agent): boolean {
  return worker.status === 'idle' || worker.status === 'busy' || worker.status === 'starting' || worker.status === 'stalled'
}

async function loadTeam(force = false): Promise<void> {
  await team.load(props.leader.id, force)
  await team.loadDetails(props.leader.id, force)
}

onMounted(() => {
  void loadTeam(false)
  void skillsStore.load(true)
  void nodesStore.load(true)
})

watch(
  () => props.leader.id,
  () => {
    editingId.value = ''
    void loadTeam(false)
  },
)

async function start(worker: Agent): Promise<void> {
  await team.start(worker.id)
}

async function stop(worker: Agent): Promise<void> {
  await team.stop(worker.id)
}

const restartingId = ref('')
async function restart(worker: Agent): Promise<void> {
  if (restartingId.value) return
  const result = await ui.confirm({
    title: `重启 niuma「${worker.name}」？`,
    body: '重启会中断正在进行的回复并重启该 niuma 进程；会话、工作区与知识库会保留。',
    confirmLabel: '重启',
    cancelLabel: '取消',
    danger: true,
    confirmTestId: 'niuma-restart-confirm',
    cancelTestId: 'niuma-restart-cancel',
  })
  if (!result.ok || restartingId.value) return
  restartingId.value = worker.id
  team.actionError = ''
  try {
    await restartAgent(worker.id)
    await loadTeam(true)
    ui.toast(`niuma「${worker.name}」已重启`)
  } catch (cause) {
    const message = `重启失败：${errorMessage(cause)}`
    team.actionError = message
    ui.toast(message, 'error')
  } finally {
    restartingId.value = ''
  }
}

let applyingWorkerEdit = false

function applyWorkerEdit(worker: Agent): void {
  applyingWorkerEdit = true
  editingNodeId.value = worker.nodeId ?? ''
  editRuntime.value = runtimeIdOf(worker.effectiveConfig?.runtime ?? worker.runtime)
  editModel.value = worker.effectiveConfig?.model ?? worker.model ?? ''
  editPrompt.value = worker.effectiveConfig?.prompt ?? ''
  editName.value = worker.name
  editInherit.value = worker.inherited?.inheritLeaderConfig !== false
  editSkills.value = [...(worker.effectiveConfig?.skills ?? [])]
  queueMicrotask(() => {
    applyingWorkerEdit = false
  })
}

async function openConfig(worker: Agent): Promise<void> {
  if (editingId.value === worker.id) {
    editingId.value = ''
    return
  }
  editingId.value = worker.id
  editError.value = ''
  editModelRefreshError.value = ''
  skillsHint.value = ''
  applyWorkerEdit(worker)
  void nodesStore.load(true)
  await team.loadDetails(props.leader.id)
  const fresh = workers.value.find((item) => item.id === worker.id) ?? worker
  applyWorkerEdit(fresh)
}

watch(editRuntime, (next, previous) => {
  if (applyingWorkerEdit || !previous || next === previous) return
  editModel.value = ''
  editModelRefreshError.value = ''
})

async function retryEditModels(): Promise<void> {
  if (editModelsRetrying.value) return
  editModelsRetrying.value = true
  editModelRefreshError.value = ''
  try {
    const node = editingNode.value
    if (editingNodeId.value && node?.modelsRefresh) {
      try {
        const refreshed = await refreshNodeModels(editingNodeId.value, editRuntime.value || undefined)
        if (refreshed) {
          const index = nodesStore.nodes.findIndex((item) => item.id === refreshed.id)
          if (index >= 0) nodesStore.nodes[index] = refreshed
        }
      } catch (cause) {
        editModelRefreshError.value = `模型列表刷新失败：${errorMessage(cause)}`
      }
    }
    await nodesStore.load(true)
  } finally {
    editModelsRetrying.value = false
  }
}

async function saveConfig(worker: Agent): Promise<void> {
  editError.value = ''
  if (!editPrompt.value.trim()) {
    editError.value = '请填写专属 prompt。'
    return
  }
  const patch: Record<string, unknown> = {
    inheritLeaderConfig: editInherit.value,
    prompt: editPrompt.value,
  }
  // Display name is editable; the slug id is immutable.
  if (editName.value.trim() && editName.value.trim() !== worker.name) {
    patch.name = editName.value.trim()
  }
  const runtimeChanged =
    Boolean(editRuntime.value) &&
    editRuntime.value !== runtimeIdOf(worker.effectiveConfig?.runtime ?? worker.runtime)
  const modelChanged = editModel.value.trim() !== (worker.effectiveConfig?.model ?? worker.model ?? '')
  const nameChanged = Boolean(editName.value.trim()) && editName.value.trim() !== worker.name
  if (editRuntime.value) patch.runtime = editRuntime.value
  patch.model = editModel.value.trim()
  if (skillsAvailable.value) patch.skills = enabledEditSkills.value
  const updated = await team.configure(worker.id, patch)
  if (updated?.agent) {
    editingId.value = ''
    if (updated.hotReloaded) ui.toast('已热更：运行中的 niuma 已用新配置重启')
    else if (runtimeChanged || modelChanged || nameChanged) ui.toast('已保存；重启 niuma 后生效')
    else ui.toast('已保存，下一条消息自动生效')
    return
  }
  editError.value = team.actionError || '保存失败，请重试。'
}

/** Skills-only save (contract §7); prompt/skill changes apply on the next turn. */
async function saveSkillsOnly(worker: Agent): Promise<void> {
  editError.value = ''
  skillsHint.value = ''
  const result = await team.configure(worker.id, { skills: enabledEditSkills.value })
  if (!result) {
    editError.value = team.actionError || '保存失败，请重试。'
    return
  }
  if (result.effectiveConfig?.skills) editSkills.value = [...result.effectiveConfig.skills]
  skillsHint.value = result.hotReloaded
    ? '已热更：运行中的 niuma 已用新配置重启，下一条消息即生效。'
    : '已保存，下一条消息自动生效。'
  if (result.warning) skillsHint.value += `（${result.warning}）`
}

function onWorkerCreated(worker: Agent): void {
  createOpen.value = false
  ui.toast(`niuma「${worker.name}」已创建（id: ${worker.id}）`)
  void loadTeam(true)
}

async function reload(): Promise<void> {
  await loadTeam(true)
}
</script>

<template>
  <section class="team-panel" data-testid="team-panel" :data-leader-id="props.leader.id">
    <header class="team-head">
      <div>
        <div class="kicker">团队</div>
        <h3 class="team-title">
          niuma 列表
          <span class="team-count mono">{{ workers.length }}</span>
        </h3>
        <p class="team-note" data-testid="team-inherit-note">{{ TEAM_INHERITANCE_NOTE }}</p>
      </div>
      <div class="team-head-actions">
        <Button size="sm" :on-click="reload" :loading="loading">刷新</Button>
        <Button size="sm" variant="solid" data-testid="niuma-create" :on-click="() => (createOpen = true)">＋ 创建 niuma</Button>
      </div>
    </header>

    <ErrorBanner v-if="error" :message="error" :on-retry="reload" />
    <p v-if="team.actionError" class="team-error" data-testid="team-error" role="alert">{{ team.actionError }}</p>

    <div v-if="loading && !workers.length" class="team-skeleton" aria-hidden="true">
      <div class="skeleton-row"></div>
      <div class="skeleton-row"></div>
    </div>

    <EmptyState
      v-else-if="!workers.length"
      data-testid="team-empty"
      title="还没有 niuma"
      description="niuma 由 leader 招聘，或由你在下面创建；创建后在这里查看状态、当前任务与配置。"
    >
      <Button size="sm" variant="solid" :on-click="() => (createOpen = true)">＋ 创建 niuma</Button>
    </EmptyState>

    <div v-else class="team-list">
      <article
        v-for="worker in workers"
        :key="worker.id"
        class="niuma-row"
        data-testid="niuma-row"
        :data-agent-id="worker.id"
        :data-niuma-id="worker.id"
        :data-agent-slug="worker.id"
        :data-status="worker.status"
      >
        <Avatar :name="worker.name" :seed="worker.id" size="md" />
        <div class="niuma-main">
          <div class="niuma-top">
            <span class="niuma-name">{{ worker.name }}</span>
            <span class="niuma-slug mono" data-testid="niuma-slug">{{ worker.id }}</span>
            <Tag>niuma</Tag>
            <RuntimeBadge :runtime="worker.runtime" :model="worker.model" tone="niuma" />
            <AgentStatus :status="displayStatus(worker)" :raw="worker.statusRaw" :label="statusFor(worker)" />
          </div>
          <div class="niuma-meta">
            <span class="niuma-task" data-testid="niuma-task">
              当前任务：{{ worker.currentTask || '暂无任务' }}
            </span>
            <span
              v-if="worker.workspaceBinding?.path || worker.workspace"
              class="niuma-workspace mono"
              data-testid="niuma-workspace"
            >
              workspace：{{ worker.workspaceBinding?.path || worker.workspace }}
              <template v-if="worker.branch || worker.workspaceBinding?.branch">
                · branch：{{ worker.branch || worker.workspaceBinding?.branch }}
              </template>
            </span>
            <span v-else class="niuma-workspace niuma-workspace--pending mono" data-testid="niuma-workspace">
              未绑定工作区（分配任务后生成）
            </span>
            <span v-if="worker.currentRoomId" class="mono">当前房间：{{ worker.currentRoomId }}</span>
            <span v-if="worker.language" class="mono">语言：{{ worker.language }}</span>
            <span v-if="worker.lastTurn?.status === 'deliveredNoReply'" class="niuma-unreplied">
              未回复
            </span>
          </div>
        </div>
        <div class="niuma-actions">
          <Button v-if="canStart(worker)" size="sm" data-testid="niuma-start" :loading="team.actingId === worker.id" :on-click="() => start(worker)">启动</Button>
          <Button v-if="canStop(worker)" size="sm" variant="quiet" data-testid="niuma-stop" :loading="team.actingId === worker.id" :on-click="() => stop(worker)">停止</Button>
          <Button
            size="sm"
            variant="quiet"
            data-testid="niuma-restart"
            :loading="restartingId === worker.id"
            :disabled="Boolean(restartingId) || team.actingId === worker.id || team.savingId === worker.id"
            :on-click="() => restart(worker)"
          >重启</Button>
          <Button size="sm" variant="quiet" data-testid="niuma-config" :on-click="() => openConfig(worker)">
            {{ editingId === worker.id ? '收起' : '配置' }}
          </Button>
        </div>

        <form
          v-if="editingId === worker.id"
          class="niuma-config"
          data-testid="niuma-config-panel"
          @submit.prevent="saveConfig(worker)"
        >
          <div v-if="detailLoading" class="setup-skeleton" aria-hidden="true"><div class="skeleton-line short"></div></div>
          <Field label="显示名" hint="可改；slug id（如 brave-alice）不可改。">
            <TextInput v-model="editName" data-testid="niuma-config-name" maxlength="120" placeholder="显示名" />
          </Field>
          <div class="form-grid">
            <Field label="Runtime">
              <SelectInput v-model="editRuntime" data-testid="niuma-config-runtime" :disabled="!runtimeOptions.length">
                <option v-if="!runtimeOptions.length" value="">所选节点没有上报 runtime</option>
                <option v-for="runtime in runtimeOptions" :key="runtime.id" :value="runtime.id">
                  {{ runtime.name }}
                </option>
              </SelectInput>
              <p v-if="editingNodeId && !runtimeOptions.length" class="dialog-hint" data-testid="niuma-config-no-runtime">
                所选节点没有上报任何 runtime，不显示其它机器的 runtime。
              </p>
            </Field>
            <Field label="模型">
              <ModelPicker
                v-if="editModelOptions.length"
                input-label="搜索成员模型"
                v-model="editModel"
                :options="editModelOptions"
                :source="editModelSource"
                :error="editModelError"
                :hint="editModelHint"
                :retrying="editModelsRetrying"
                :reset-key="`${editingNodeId}|${activeRuntime?.id ?? ''}`"
                @retry="retryEditModels"
              />
              <template v-else>
                <p v-if="editModelError" class="dialog-error" role="alert" data-testid="niuma-config-model-error">{{ editModelError }}</p>
                <button
                  v-if="editModelError"
                  type="button"
                  class="btn btn-quiet btn-sm"
                  data-testid="niuma-config-model-retry"
                  :disabled="editModelsRetrying"
                  @click="retryEditModels"
                >
                  {{ editModelsRetrying ? '重试中…' : '重试获取模型列表' }}
                </button>
                <TextInput v-model="editModel" data-testid="niuma-config-model" placeholder="留空继承 leader" />
                <p v-if="editModelHint" class="dialog-hint">{{ editModelHint }}</p>
              </template>
            </Field>
            <Field label="继承 leader 配置" hint="runtime/权限等；Skills 始终单独选择。">
              <Switch v-model="editInherit" data-testid="niuma-config-inherit" />
            </Field>
          </div>
          <Field label="Niuma 人格（仅此 niuma）" hint="由 leader 为这个 niuma 配置；空时回退平台默认 Niuma 人格，不继承 leader 人格。保存后下一条消息自动生效。" required>
            <Textarea v-model="editPrompt" rows="2" data-testid="niuma-config-prompt" />
          </Field>
          <div class="niuma-skills" data-testid="niuma-skills">
            <div class="niuma-skills-head">
              <span class="field-label">Skills（来自共享仓库）</span>
            </div>
            <p v-if="!skillsAvailable" class="team-error">
              Skills 暂不可用；已选 id 暂不可编辑。
            </p>
            <SkillChecklist
              v-else
              :skills="repoSkills"
              :model-value="editSkills"
              test-id-prefix="niuma-skill"
              compact
              :on-update="(ids: string[]) => (editSkills = ids)"
            />
            <div class="niuma-skills-actions">
              <Button
                type="button"
                size="sm"
                data-testid="niuma-skills-save"
                :disabled="!skillsAvailable"
                :loading="team.savingId === worker.id"
                :on-click="() => saveSkillsOnly(worker)"
              >保存 Skills</Button>
              <span v-if="skillsHint" class="niuma-skills-hint" data-testid="niuma-skills-hint">{{ skillsHint }}</span>
            </div>
          </div>
          <p v-if="editError" class="team-error" role="alert">{{ editError }}</p>
          <div class="niuma-config-actions">
            <Button type="button" size="sm" :on-click="() => (editingId = '')">取消</Button>
            <Button type="submit" size="sm" variant="solid" data-testid="niuma-config-save" :loading="team.savingId === worker.id">保存</Button>
          </div>
        </form>
      </article>
    </div>

    <CreateWorkerDialog
      v-if="createOpen"
      :leader="props.leader"
      :runtimes="meta.runtimes"
      :on-close="() => (createOpen = false)"
      :on-created="onWorkerCreated"
    />
  </section>
</template>

<style scoped>
.team-panel { display: grid; gap: var(--space-3); }
.team-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-4); }
.team-title { display: flex; align-items: baseline; gap: var(--space-2); font-family: var(--serif); font-size: 20px; font-weight: 500; margin-top: var(--space-1); }
.team-count { font-family: var(--mono); font-size: 10px; color: var(--muted); }
.team-note { margin-top: var(--space-1); font-size: 10.5px; color: var(--muted); line-height: 1.6; max-width: 560px; }
.team-head-actions { display: flex; gap: var(--space-1-5); flex: 0 0 auto; }
.team-error { font-size: 11px; color: var(--red); line-height: 1.6; }
.team-skeleton { display: grid; gap: var(--space-2); }
.team-list { display: grid; gap: var(--space-2); }
.niuma-row { display: grid; grid-template-columns: 30px minmax(0, 1fr) auto; gap: var(--space-2-5); align-items: start; padding: var(--space-2-5) var(--space-3); border: 1px solid var(--hair); border-radius: 8px; background: var(--sheet); }
.niuma-main { min-width: 0; display: grid; gap: var(--space-1); }
.niuma-top { display: flex; align-items: center; gap: var(--space-1-5); flex-wrap: wrap; min-width: 0; }
.niuma-slug { font-size: 8.5px; color: var(--muted); }
.niuma-name { font-size: 13px; font-weight: 500; }
.niuma-meta { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-2-5); font-size: 10px; color: var(--muted); }
.niuma-workspace { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 100%; }
.niuma-workspace--pending { color: var(--amber); }
.niuma-unreplied { color: var(--amber); border: 1px solid var(--amber); border-radius: 3px; padding: 0 4px; font-size: 8.5px; }
.niuma-actions { display: flex; gap: var(--space-1); flex-wrap: wrap; justify-content: flex-end; }
.niuma-config { grid-column: 1 / -1; margin-top: var(--space-2); padding-top: var(--space-2); border-top: 1px dashed var(--hair); display: grid; gap: var(--space-2); }
.niuma-skills { display: grid; gap: var(--space-1-5); border-top: 1px dashed var(--hair); padding-top: var(--space-2); }
.niuma-skills-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; }
.niuma-skills-actions { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
.niuma-skills-hint { font-size: 10.5px; color: var(--green); line-height: 1.5; }
.niuma-config-actions { display: flex; justify-content: flex-end; gap: var(--space-1-5); }
@media (max-width: 720px) {
  .team-head { flex-direction: column; }
  .niuma-row { grid-template-columns: 30px minmax(0, 1fr); }
  .niuma-actions { grid-column: 1 / -1; justify-content: flex-start; }
}
</style>
