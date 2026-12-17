<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { suggestAgentName } from '../../api/agents'
import { errorMessage } from '../../api/client'
import { runtimeDisplayName } from '../../api/meta'
import {
  DEFAULT_SECRETARY_NAME,
  DEFAULT_SECRETARY_SKILL_ID,
  DEFAULT_SECRETARY_SKILL_NAME,
  runtimeNeedsProvider,
  sameStringSet,
  secretaryIsRunning,
  secretaryStatusMeta,
  settingsRuntimeId,
  settingsRuntimeLabel,
} from '../../lib/settingsView'
import { useAgentsStore } from '../../stores/agents'
import { useMetaStore } from '../../stores/meta'
import { useSecretaryStore } from '../../stores/secretary'
import { useSitesStore } from '../../stores/sites'
import { useSkillsStore } from '../../stores/skills'
import { useUiStore } from '../../stores/ui'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import Icon from '../ui/Icon.vue'
import Tag from '../ui/Tag.vue'
import SecretaryCreateDialog from './SecretaryCreateDialog.vue'

/**
 * Settings → 03 Secretary.
 * One global singleton backed by GET/POST /secretary + PATCH /agents/{id}/config
 * + start/stop/restart/reset-session. No delete, no second instance, no site
 * editing; the only site rendering is the read-only identity chip (boss site,
 * same store as the topbar pill).
 */
const props = defineProps<{
  onNavigate: (path: string) => void
}>()

const meta = useMetaStore()
const secretary = useSecretaryStore()
const sites = useSitesStore()
const skills = useSkillsStore()
const agents = useAgentsStore()
const ui = useUiStore()

interface SecretaryDraft {
  name: string
  runtimeId: string
  model: string
  provider: string
  prompt: string
  skills: string[]
}

const draft = reactive<SecretaryDraft>({
  name: '',
  runtimeId: '',
  model: '',
  provider: '',
  prompt: '',
  skills: [],
})

/** Default Secretary persona from GET /meta.promptDefaults (M9); no local copy. */
const defaultSecretaryPersona = computed(
  () => meta.meta?.promptDefaults?.defaultSecretaryPersona?.trim() || '',
)

const fixed = computed(() => meta.meta?.promptDefaults)

/** Fill the textarea with the platform default persona (does not save by itself). */
function restoreDefaultPrompt(): void {
  if (busy.value) return
  draft.prompt = defaultSecretaryPersona.value
  clearMessages()
}
const baseline = ref<SecretaryDraft | null>(null)
const createOpen = ref(false)
const nameRefreshing = ref(false)
const stopping = ref(false)
const resetArmed = ref(false)
const feedback = ref('')
const saveError = ref('')
const actionError = ref('')
const retryAction = ref<(() => void) | null>(null)

let forceDraftSync = false
let feedbackTimer = 0
let resetTimer = 0

const statusMeta = computed(() => secretaryStatusMeta(secretary.agent?.status, secretary.agent?.statusRaw))
const running = computed(() => secretaryIsRunning(statusMeta.value))
const busy = computed(
  () =>
    secretary.loading ||
    secretary.saving ||
    secretary.starting ||
    secretary.restarting ||
    secretary.resetting ||
    stopping.value,
)
const displayName = computed(
  () => draft.name.trim() || baseline.value?.name || secretary.name || DEFAULT_SECRETARY_NAME,
)

/** Snapshot of what the hub reports as saved (defaults folded in for stable diffs). */
function savedSnapshot(): SecretaryDraft | null {
  const info = secretary.info
  if (!info) return null
  const agent = info.agent
  const rawConfig = info.config ?? {}
  const runtimeId = settingsRuntimeId(agent.runtime, meta.runtimes)
  const isDsh = runtimeId === 'dsh'
  const configModel = typeof rawConfig.model === 'string' ? rawConfig.model : ''
  const configProvider = typeof rawConfig.provider === 'string' ? rawConfig.provider : ''
  return {
    name: agent.name || DEFAULT_SECRETARY_NAME,
    runtimeId,
    model: agent.model || configModel || (isDsh ? meta.meta?.dshDefaults?.model || '' : ''),
    provider:
      info.effectiveConfig?.provider ||
      configProvider ||
      (isDsh ? meta.meta?.dshDefaults?.provider || '' : ''),
    prompt: info.prompt || defaultSecretaryPersona.value || '',
    skills: [...(info.skills ?? [])],
  }
}

const saved = computed<SecretaryDraft | null>(() => savedSnapshot())
const savedKey = computed(() => JSON.stringify(saved.value ?? null))

function draftValue(): SecretaryDraft {
  return {
    name: draft.name.trim() || baseline.value?.name || DEFAULT_SECRETARY_NAME,
    runtimeId: draft.runtimeId,
    model: draft.model.trim(),
    provider: draft.provider.trim(),
    prompt: draft.prompt,
    skills: [...draft.skills],
  }
}

function sameDraft(a: SecretaryDraft, b: SecretaryDraft): boolean {
  return (
    a.name === b.name &&
    a.runtimeId === b.runtimeId &&
    a.model === b.model &&
    a.provider === b.provider &&
    a.prompt === b.prompt &&
    sameStringSet(a.skills, b.skills)
  )
}

function applyDraft(value: SecretaryDraft): void {
  draft.name = value.name
  draft.runtimeId = value.runtimeId
  draft.model = value.model
  draft.provider = value.provider
  draft.prompt = value.prompt
  draft.skills = [...value.skills]
}

/** Adopt the hub state unless the boss has unsaved edits (or a save just landed). */
function syncDraft(force = false): void {
  const next = saved.value
  if (!next) {
    baseline.value = null
    return
  }
  const previous = baseline.value
  baseline.value = next
  if (force || !previous || sameDraft(draftValue(), previous)) applyDraft(next)
}

watch(savedKey, () => {
  const next = saved.value
  if (!next) {
    baseline.value = null
    return
  }
  const previous = baseline.value
  baseline.value = next
  if (!previous || forceDraftSync || sameDraft(draftValue(), previous)) applyDraft(next)
})

const secretaryDirty = computed(() => {
  const base = baseline.value
  if (!base) return false
  return !sameDraft(draftValue(), base)
})
const switchingRuntime = computed(() => Boolean(baseline.value && draft.runtimeId !== baseline.value.runtimeId))

const readyRuntimes = computed(() => meta.runtimes.filter((runtime) => runtime.state === 'ready'))
const hasReadyRuntime = computed(() => readyRuntimes.value.length > 0)
const runtimeOptions = computed(() => {
  const list = [...readyRuntimes.value]
  const ids = new Set(list.map((runtime) => runtime.id))
  const add = (id: string | undefined): void => {
    if (!id || ids.has(id)) return
    const known = meta.runtimes.find((runtime) => runtime.id === id)
    list.push(
      known ?? {
        id,
        name: runtimeDisplayName(id),
        state: 'unknown' as const,
        stateRaw: 'unknown',
        models: [],
      },
    )
    ids.add(id)
  }
  add(baseline.value?.runtimeId)
  add(draft.runtimeId)
  return list
})
const selectedRuntime = computed(() => meta.runtimes.find((runtime) => runtime.id === draft.runtimeId))
const needsProvider = computed(() => runtimeNeedsProvider(draft.runtimeId))
const hasModelOptions = computed(() => Boolean(selectedRuntime.value?.models?.length))
const modelChoices = computed(() => {
  const choices = [...(selectedRuntime.value?.models ?? [])]
  const current = draft.model.trim()
  if (current && !choices.includes(current)) choices.unshift(current)
  return choices
})

const skillOptions = computed(() => {
  const list = [...skills.skills]
  list.sort((a, b) => {
    const selected = Number(draft.skills.includes(b.id)) - Number(draft.skills.includes(a.id))
    if (selected !== 0) return selected
    const enabled = Number(b.enabled) - Number(a.enabled)
    if (enabled !== 0) return enabled
    return a.name.localeCompare(b.name)
  })
  return list
})
const skillsError = computed(() => skills.available === false || Boolean(skills.error))
/** M9 default Secretary skill: boss-communication (the legacy duty skill is retired). */
const defaultSkillEnabled = computed(() =>
  skills.skills.some((skill) => skill.id === DEFAULT_SECRETARY_SKILL_ID && skill.enabled),
)
const defaultSkillWarning = computed(() => skills.loaded && !defaultSkillEnabled.value)

function onRuntimeChange(event: Event): void {
  draft.runtimeId = (event.target as HTMLSelectElement).value
  if (draft.runtimeId === 'dsh') {
    const defaults = meta.meta?.dshDefaults
    if (!draft.model.trim()) draft.model = defaults?.model || ''
    if (!draft.provider.trim()) draft.provider = defaults?.provider || ''
  }
}

function toggleSkill(id: string): void {
  if (draft.skills.includes(id)) draft.skills = draft.skills.filter((item) => item !== id)
  else draft.skills = [...draft.skills, id]
}

function openSkillsRepo(): void {
  props.onNavigate('/settings/skills')
}

async function retrySkills(): Promise<void> {
  await skills.load(true)
}

function flash(message: string): void {
  feedback.value = message
  window.clearTimeout(feedbackTimer)
  feedbackTimer = window.setTimeout(() => {
    if (feedback.value === message) feedback.value = ''
  }, 5000)
}

function clearMessages(): void {
  window.clearTimeout(feedbackTimer)
  feedback.value = ''
  saveError.value = ''
  actionError.value = ''
  retryAction.value = null
}

function openCreate(): void {
  createOpen.value = true
}

function closeCreate(): void {
  createOpen.value = false
}

async function retryLoad(): Promise<void> {
  await secretary.load(true)
}

async function regenerateName(): Promise<void> {
  if (nameRefreshing.value) return
  nameRefreshing.value = true
  try {
    const suggestion = await suggestAgentName()
    if (suggestion.name) draft.name = suggestion.name
  } catch (cause) {
    ui.toast(`重新生成名称失败：${errorMessage(cause)}`, 'error')
  } finally {
    nameRefreshing.value = false
  }
}

async function recheckRuntimes(): Promise<void> {
  await meta.load(true)
  if (meta.error) ui.toast(`重新检测失败：${meta.error}`, 'error')
  else ui.toast('已重新检测 runtime')
}

async function saveSecretary(): Promise<void> {
  if (busy.value) return
  const base = baseline.value
  if (!base) return
  clearMessages()
  if (!hasReadyRuntime.value) {
    saveError.value = '没有可用 runtime，无法保存配置。'
    return
  }
  const next = draftValue()
  const patch: Record<string, unknown> = {}
  if (next.name !== base.name) patch.name = next.name
  if (next.runtimeId !== base.runtimeId) patch.runtime = next.runtimeId
  if (next.model !== base.model) patch.model = next.model
  if (needsProvider.value && next.provider !== base.provider) patch.provider = next.provider
  if (next.prompt !== base.prompt) patch.prompt = next.prompt
  if (!sameStringSet(next.skills, base.skills)) patch.skills = [...next.skills]
  const runtimeSwitched = next.runtimeId !== base.runtimeId
  if (!Object.keys(patch).length) {
    flash('已保存。')
    ui.toast('已保存')
    return
  }
  forceDraftSync = true
  try {
    const outcome = await secretary.save(patch)
    if (outcome.error) {
      saveError.value = outcome.error
      ui.toast(`保存失败：${outcome.error}`, 'error')
      return
    }
    syncDraft(true)
    flash(runtimeSwitched ? '已保存；runtime 已切换，将开启新 session。' : '已保存。')
    ui.toast('已保存')
    void agents.load()
  } catch (cause) {
    saveError.value = errorMessage(cause)
    ui.toast(`保存失败：${saveError.value}`, 'error')
  } finally {
    forceDraftSync = false
  }
}

async function startSecretary(): Promise<void> {
  if (busy.value || !secretary.id) return
  clearMessages()
  try {
    const outcome = await secretary.start()
    if (outcome.error) {
      actionError.value = `启动失败：${outcome.error}`
      retryAction.value = startSecretary
      ui.toast(actionError.value, 'error')
      return
    }
    flash('秘书已启动。')
    ui.toast('秘书已启动')
    void agents.load(true)
  } catch (cause) {
    actionError.value = `启动失败：${errorMessage(cause)}`
    retryAction.value = startSecretary
    ui.toast(actionError.value, 'error')
  }
}

async function stopSecretary(): Promise<void> {
  if (busy.value || !secretary.id) return
  clearMessages()
  stopping.value = true
  try {
    const outcome = await secretary.stop()
    if (outcome.error) {
      actionError.value = `停止失败：${outcome.error}`
      retryAction.value = stopSecretary
      ui.toast(actionError.value, 'error')
      return
    }
    flash('秘书已停止。')
    ui.toast('秘书已停止')
    void agents.load(true)
  } catch (cause) {
    actionError.value = `停止失败：${errorMessage(cause)}`
    retryAction.value = stopSecretary
    ui.toast(actionError.value, 'error')
  } finally {
    stopping.value = false
  }
}

function toggleStatus(): void {
  if (running.value) void stopSecretary()
  else void startSecretary()
}

async function restartSecretary(): Promise<void> {
  if (busy.value || !secretary.id) return
  clearMessages()
  try {
    const outcome = await secretary.restart()
    if (outcome.error) {
      actionError.value = `重启失败：${outcome.error}`
      retryAction.value = restartSecretary
      ui.toast(actionError.value, 'error')
      return
    }
    flash('秘书已重启。')
    ui.toast('秘书已重启')
    void agents.load(true)
  } catch (cause) {
    actionError.value = `重启失败：${errorMessage(cause)}`
    retryAction.value = restartSecretary
    ui.toast(actionError.value, 'error')
  }
}

async function confirmReset(): Promise<void> {
  if (busy.value || !secretary.id) return
  resetArmed.value = false
  window.clearTimeout(resetTimer)
  clearMessages()
  try {
    const outcome = await secretary.resetSession()
    if (outcome.error) {
      actionError.value = `重置失败：${outcome.error}`
      retryAction.value = confirmReset
      ui.toast(actionError.value, 'error')
      return
    }
    flash('会话已重置。')
    ui.toast('会话已重置')
  } catch (cause) {
    actionError.value = `重置失败：${errorMessage(cause)}`
    retryAction.value = confirmReset
    ui.toast(actionError.value, 'error')
  }
}

function onResetClick(): void {
  if (busy.value) return
  if (!resetArmed.value) {
    resetArmed.value = true
    window.clearTimeout(resetTimer)
    resetTimer = window.setTimeout(() => {
      resetArmed.value = false
    }, 4000)
    return
  }
  void confirmReset()
}

onMounted(() => {
  void skills.load()
  void sites.load()
  syncDraft()
})

onBeforeUnmount(() => {
  window.clearTimeout(feedbackTimer)
  window.clearTimeout(resetTimer)
})
</script>

<template>
  <div class="secretary-settings-wrap">
    <div v-if="secretary.loading && !secretary.info && !secretary.loaded" class="settings-empty" role="status" data-testid="secretary-loading">
      正在读取 Secretary…
    </div>

    <div v-else-if="secretary.error && !secretary.info" class="settings-error" role="alert" data-testid="secretary-load-error">
      读取 Secretary 失败：{{ secretary.error }}
      <button type="button" class="settings-text-btn" @click="retryLoad">重试</button>
    </div>

    <div v-else-if="!secretary.info" class="settings-empty" data-testid="secretary-empty">
      <p class="settings-empty-text">还没有秘书。</p>
      <Button size="sm" variant="solid" data-testid="secretary-create" :on-click="openCreate">创建秘书</Button>
    </div>

    <div v-else class="set-body secretary-settings">
      <div class="secretary-identity" data-testid="secretary-identity">
        <span class="secretary-identity-avatar"><Avatar :name="displayName" seed="secretary" /></span>
        <div class="secretary-identity-meta">
          <span class="secretary-identity-name">{{ displayName }}</span>
          <Tag
            class="secretary-status-tag"
            :class="`tone-${statusMeta.tone}`"
            data-testid="secretary-status"
            :data-status="statusMeta.key"
          ><span class="dot" aria-hidden="true"></span>{{ statusMeta.label }}</Tag>
          <span class="secretary-site-chip mono" data-testid="secretary-site" :title="sites.bossSiteText">
            <Icon name="site" :size="12" /> {{ sites.bossSiteText }}
          </span>
        </div>
      </div>

      <p v-if="secretary.error" class="secretary-inline-error" role="alert" data-testid="secretary-refresh-error">
        刷新状态失败：{{ secretary.error }}
        <button type="button" class="settings-text-btn" @click="retryLoad">重试</button>
      </p>

      <div class="field secretary-name-field">
        <label class="field-label" for="secretary-name">名称</label>
        <span class="secretary-name-row">
          <input
            id="secretary-name"
            v-model="draft.name"
            class="input"
            data-testid="secretary-name"
            maxlength="120"
            placeholder="Old Humpy"
            autocomplete="off"
          />
          <Button
            size="sm"
            variant="quiet"
            data-testid="secretary-name-refresh"
            :loading="nameRefreshing"
            :on-click="regenerateName"
          >重新生成</Button>
        </span>
      </div>

      <div class="form-grid secretary-form-grid" :class="{ 'secretary-form-grid--three': needsProvider }">
        <label class="field">
          <span class="field-label">Runtime</span>
          <select
            class="select"
            data-testid="secretary-runtime"
            :value="draft.runtimeId"
            :disabled="busy"
            @change="onRuntimeChange"
          >
            <option v-for="runtime in runtimeOptions" :key="runtime.id" :value="runtime.id">
              {{ settingsRuntimeLabel(runtime) }}
            </option>
          </select>
        </label>
        <label class="field">
          <span class="field-label">Model</span>
          <select
            v-if="hasModelOptions"
            v-model="draft.model"
            class="select"
            data-testid="secretary-model"
            :disabled="busy"
          >
            <option value="">runtime 默认</option>
            <option v-for="choice in modelChoices" :key="choice" :value="choice">{{ choice }}</option>
          </select>
          <input
            v-else
            v-model="draft.model"
            class="input"
            data-testid="secretary-model"
            :placeholder="draft.runtimeId === 'opencode' ? '留空 = 免费 opencode/deepseek-v4.1-flash-free' : 'runtime 默认'"
            autocomplete="off"
            :disabled="busy"
          />
        </label>
        <label v-if="needsProvider" class="field">
          <span class="field-label">Provider</span>
          <input
            v-model="draft.provider"
            class="input"
            data-testid="secretary-provider"
            placeholder="runtime 默认"
            autocomplete="off"
            :disabled="busy"
          />
        </label>
      </div>

      <p v-if="switchingRuntime" class="secretary-inline-warn" role="status" data-testid="secretary-runtime-warning">
        切换 runtime 会重启并开启新 session；旧 session 不能跨 runtime 恢复。
      </p>

      <div class="secretary-prompt-field">
        <div class="secretary-prompt-head">
          <label class="field-label" for="secretary-prompt">Secretary 人格（Persona）</label>
          <button
            type="button"
            class="settings-text-btn"
            data-testid="secretary-prompt-restore-default"
            :disabled="busy || !defaultSecretaryPersona || draft.prompt === defaultSecretaryPersona"
            @click="restoreDefaultPrompt"
          >恢复默认人格</button>
        </div>
        <textarea
          id="secretary-prompt"
          v-model="draft.prompt"
          class="textarea"
          rows="6"
          data-testid="secretary-prompt"
          aria-label="Secretary 人格（Persona）"
          placeholder="默认填入平台 Secretary 人格；可继续修改。"
          :disabled="busy"
        ></textarea>
        <p class="set-hint secretary-save-hint">
          助理 / 文书定位：帮 boss 使用 Hub、按指示传话与整理文书；无决定权。固定层（平台介绍、协作流程、硬规则）由平台只读注入，不在此编辑。
        </p>
      </div>
      <details class="secretary-fixed-layers" data-testid="secretary-fixed-layers">
        <summary>查看固定层（只读）</summary>
        <div class="secretary-fixed-layer">
          <b>平台介绍</b>
          <p data-testid="secretary-fixed-platform">{{ fixed?.platformIntro || '—' }}</p>
        </div>
        <div class="secretary-fixed-layer">
          <b>协作流程</b>
          <p data-testid="secretary-fixed-workflow">{{ fixed?.collaborationWorkflow || '—' }}</p>
        </div>
        <div class="secretary-fixed-layer">
          <b>硬规则</b>
          <p data-testid="secretary-fixed-hardrules">{{ fixed?.hardRules || '—' }}</p>
        </div>
      </details>

      <div class="secretary-skill-block">
        <div class="secretary-skill-head">
          <span class="field-label">Skills</span>
          <button
            type="button"
            class="secretary-skill-manage"
            data-testid="secretary-skills-manage"
            @click="openSkillsRepo"
          >管理 skill 仓库</button>
        </div>
        <p v-if="skillsError" class="secretary-inline-error" role="alert">
          Skills 仓库读取失败。{{ skills.error || '' }}
          <button type="button" class="settings-text-btn" @click="retrySkills">重试</button>
        </p>
        <p v-else-if="skills.loading && !skills.loaded" class="secretary-skill-note">正在读取 Skills 仓库…</p>
        <div v-else-if="skillOptions.length" class="skill-cfg-list secretary-skill-list" data-testid="secretary-skills">
          <label
            v-for="skill in skillOptions"
            :key="skill.id"
            class="skill-cfg-row"
            :class="{ disabled: !skill.enabled }"
            :data-skill-id="skill.id"
          >
            <input
              type="checkbox"
              :checked="draft.skills.includes(skill.id)"
              :disabled="!skill.enabled || busy"
              :data-testid="`secretary-skill-${skill.id}`"
              @change="toggleSkill(skill.id)"
            />
            <span class="skill-picker-copy">
              <span class="skill-picker-name">{{ skill.name }}<span class="skill-picker-tag">{{ skill.id }}</span></span>
              <span v-if="skill.description" class="skill-picker-desc">{{ skill.description }}</span>
            </span>
          </label>
        </div>
        <p v-else-if="skills.loaded" class="secretary-skill-note">仓库里还没有 skill。</p>
        <p v-if="defaultSkillWarning" class="secretary-inline-warn" role="status" data-testid="secretary-default-skill-warning">
          仓库中未启用 {{ DEFAULT_SECRETARY_SKILL_ID }}（{{ DEFAULT_SECRETARY_SKILL_NAME }}）；下次启动不再注入。
        </p>
      </div>

      <p v-if="!hasReadyRuntime" class="secretary-inline-warn" role="alert" data-testid="secretary-no-runtime">
        没有可用 runtime，无法保存配置。
        <button type="button" class="settings-text-btn" :disabled="meta.loading" @click="recheckRuntimes">重新检测</button>
      </p>

      <p v-if="saveError" class="secretary-inline-error" role="alert" data-testid="secretary-save-error">
        保存失败：{{ saveError }}
        <button type="button" class="settings-text-btn" :disabled="busy" @click="saveSecretary">重试</button>
      </p>
      <p v-if="actionError" class="secretary-inline-error" role="alert" data-testid="secretary-action-error">
        {{ actionError }}
        <button type="button" class="settings-text-btn" :disabled="busy" @click="retryAction?.()">重试</button>
      </p>

      <div class="secretary-actions">
        <Button
          variant="solid"
          size="sm"
          data-testid="secretary-save"
          :disabled="busy || !hasReadyRuntime"
          :loading="secretary.saving"
          :on-click="saveSecretary"
        >保存配置</Button>
        <Button
          size="sm"
          :data-testid="running ? 'secretary-stop' : 'secretary-start'"
          :disabled="busy || !hasReadyRuntime"
          :loading="stopping || secretary.starting"
          :on-click="toggleStatus"
        >{{ running ? '停止秘书' : '启动秘书' }}</Button>
        <Button
          v-if="running"
          size="sm"
          data-testid="secretary-restart"
          :disabled="busy"
          :loading="secretary.restarting"
          :on-click="restartSecretary"
        >重启</Button>
        <Button
          size="sm"
          variant="quiet"
          data-testid="secretary-reset"
          :disabled="busy"
          :loading="secretary.resetting"
          :data-armed="resetArmed ? 'true' : 'false'"
          :on-click="onResetClick"
        >{{ resetArmed ? '再点一次确认重置' : '重置会话' }}</Button>
        <span v-if="feedback" class="config-toast-inline" role="status" data-testid="secretary-feedback">{{ feedback }}</span>
        <span v-else-if="secretaryDirty" class="secretary-dirty-hint" data-testid="secretary-dirty">有未保存的修改</span>
      </div>

      <p v-if="resetArmed" class="secretary-inline-warn" role="status" data-testid="secretary-reset-warning">
        重置会清空对话上下文；长期知识文档保留。
      </p>
      <p v-else class="set-hint secretary-save-hint">保存后下次启动/重启该 Secretary 生效（停止 → 启动）。</p>
    </div>

    <SecretaryCreateDialog v-if="createOpen" :on-close="closeCreate" :on-navigate="props.onNavigate" />
  </div>
</template>

<style scoped>
.secretary-settings-wrap {
  display: block;
}
.settings-empty {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  flex-wrap: wrap;
  padding: var(--space-2) 0;
}
.settings-empty-text {
  margin: 0;
  font-size: 12.5px;
  color: var(--ink-2);
}
.settings-error {
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--red);
}
.settings-text-btn {
  border: 0;
  background: none;
  padding: 0;
  margin-left: var(--space-1);
  font-size: inherit;
  color: var(--copper-ink);
  text-decoration: underline;
  cursor: pointer;
}
.settings-text-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.secretary-form-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.secretary-form-grid--three {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.secretary-inline-error {
  margin: 0 0 var(--space-2-5);
  font-size: 11px;
  line-height: 1.6;
  color: var(--red);
}
.secretary-skill-note {
  margin: 0;
  font-size: 11px;
  line-height: 1.6;
  color: var(--muted);
}
.secretary-skill-manage {
  margin-left: auto;
  border: 0;
  background: none;
  padding: 0;
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--copper-ink);
  cursor: pointer;
}
.secretary-skill-manage:hover {
  text-decoration: underline;
}
.secretary-status-tag {
  gap: var(--space-1);
}
.secretary-status-tag .dot {
  width: 5px;
  height: 5px;
  background: currentColor;
}
.secretary-status-tag.tone-ok {
  color: var(--green);
  border-color: var(--green);
}
.secretary-status-tag.tone-idle {
  color: var(--copper-ink);
  border-color: var(--hair-strong);
}
.secretary-status-tag.tone-bad {
  color: var(--red);
  border-color: var(--red);
}
.secretary-status-tag.tone-muted {
  color: var(--muted);
}
.secretary-dirty-hint {
  font-size: 10px;
  color: var(--muted);
}
.secretary-prompt-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); flex-wrap: wrap; margin-bottom: var(--space-1); }
.secretary-fixed-layers { border: 1px solid var(--hair); border-radius: 6px; background: var(--sheet-2); padding: var(--space-2-5) var(--space-3); font-size: 11px; line-height: 1.6; color: var(--ink-2); }
.secretary-fixed-layers > summary { cursor: pointer; font-weight: 500; color: var(--ink); }
.secretary-fixed-layer { margin-top: var(--space-2); }
.secretary-fixed-layer b { display: block; font-size: 11.5px; }
.secretary-fixed-layer p { margin: var(--space-0-5) 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
@media (max-width: 720px) {
  .secretary-form-grid,
  .secretary-form-grid--three {
    grid-template-columns: 1fr;
  }
  .secretary-actions {
    row-gap: var(--space-2);
  }
  .config-toast-inline {
    margin-left: 0;
    flex-basis: 100%;
  }
}
</style>
