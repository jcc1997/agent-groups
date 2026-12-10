<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { Agent, RuntimeInfo } from '../../api/types'
import { getAgentDetail, patchAgentConfig } from '../../api/agents'
import { errorMessage } from '../../api/client'
import { useMetaStore } from '../../stores/meta'
import { useProjectsStore } from '../../stores/projects'
import { useAgentsStore } from '../../stores/agents'
import { useUiStore } from '../../stores/ui'
import Button from '../ui/Button.vue'
import Field from '../ui/Field.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import RuntimeBadge from '../ui/RuntimeBadge.vue'
import TeamPanel from './TeamPanel.vue'

/**
 * N13 Leader 配置页（Stage1 leader-config.md）：
 * 基础 / 提示词 / Skills / 工具与权限 / 团队。
 *
 * Config storage: PATCH /api/v1/agents/{id}/config merges top-level JSON keys
 * into the agent config (runtime/model also project to agent columns). Backend
 * "effective config + inherited flags" shape is landing in task-13; missing
 * fields render as `待核对` placeholders instead of guessing.
 */
const props = defineProps<{
  leader: Agent
  onBack: () => void
}>()

const meta = useMetaStore()
const projects = useProjectsStore()
const agents = useAgentsStore()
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
const detail = ref<Record<string, unknown>>({})
const config = ref<Record<string, unknown>>({})
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const savedHint = ref('')

const runtime = ref('')
const model = ref('')
const language = ref('')
const projectId = ref('')
const prompt = ref('')
const roleTemplate = ref('')

const permissions = ref({
  allowCreateNiuma: true,
  allowWorkspaceOps: true,
  allowContainerOps: true,
  allowNetwork: true,
  dangerousNeedsApproval: true,
  maxNiuma: 5,
})

const readyRuntimes = computed(() => meta.runtimes.filter((item) => item.state === 'ready'))
const runtimeOptions = computed<RuntimeInfo[]>(() =>
  readyRuntimes.value.length ? readyRuntimes.value : meta.runtimes,
)
const projectOptions = computed(() => projects.projects)
const workspace = computed(() => props.leader.workspace)
const worktree = computed(() => props.leader.worktree)
const branch = computed(() => props.leader.branch)
const skillList = computed<string[]>(() => {
  const raw = config.value.skills ?? config.value.effectiveSkills
  if (!Array.isArray(raw)) return []
  return raw
    .map((item) => (typeof item === 'string' ? item : String((item as Record<string, unknown>)?.name ?? '')))
    .filter(Boolean)
})
const customSkills = computed<string[]>(() => {
  const raw = config.value.customSkills
  if (!Array.isArray(raw)) return []
  return raw
    .map((item) => (typeof item === 'string' ? item : String((item as Record<string, unknown>)?.name ?? '')))
    .filter(Boolean)
})
const inheritedPrompt = computed(() => Boolean(config.value.inheritLeaderConfig))

function applyDetail(detailAgent: Agent, policy: Record<string, unknown>): void {
  detail.value = policy
  config.value = policy
  runtime.value = detailAgent.runtime && detailAgent.runtime !== '—' ? runtimeIdOf(detailAgent.runtime) : ''
  model.value = detailAgent.model ?? ''
  language.value = typeof policy.language === 'string' ? policy.language : ''
  projectId.value = typeof policy.defaultProjectId === 'string' ? policy.defaultProjectId : ''
  prompt.value = typeof policy.prompt === 'string' ? policy.prompt : ''
  roleTemplate.value = typeof policy.roleTemplate === 'string' ? policy.roleTemplate : ''
  const perms = (policy.permissions ?? {}) as Record<string, unknown>
  permissions.value = {
    allowCreateNiuma: perms.allowCreateNiuma !== false,
    allowWorkspaceOps: perms.allowWorkspaceOps !== false,
    allowContainerOps: perms.allowContainerOps !== false,
    allowNetwork: perms.allowNetwork !== false,
    dangerousNeedsApproval: perms.dangerousNeedsApproval !== false,
    maxNiuma: typeof perms.maxNiuma === 'number' ? perms.maxNiuma : 5,
  }
}

function runtimeIdOf(displayName: string): string {
  const match = meta.runtimes.find((item) => item.name === displayName || item.id === displayName.toLowerCase())
  return match?.id ?? displayName.toLowerCase()
}

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    await Promise.all([meta.load(), projects.loadProjects()])
    const data = await getAgentDetail(props.leader.id)
    agents.upsert(data.agent)
    applyDetail(data.agent, data.config)
  } catch (cause) {
    error.value = errorMessage(cause)
  } finally {
    loading.value = false
  }
}

onMounted(load)

async function save(): Promise<void> {
  saving.value = true
  error.value = ''
  savedHint.value = ''
  try {
    const patch: Record<string, unknown> = {
      runtime: runtime.value || props.leader.runtime,
      model: model.value.trim(),
      prompt: prompt.value,
      permissions: permissions.value,
    }
    if (language.value) patch.language = language.value
    if (projectId.value) patch.defaultProjectId = projectId.value
    if (roleTemplate.value) patch.roleTemplate = roleTemplate.value
    const updated = await patchAgentConfig(props.leader.id, patch)
    if (updated) agents.upsert(updated)
    savedHint.value = '配置已保存，下一次对话生效。'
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
      <IconButton label="返回直聊" data-testid="config-back" :on-click="props.onBack">
        <Icon name="arrow-left" :size="15" />
      </IconButton>
      <div class="config-head-copy">
        <div class="kicker">LEADER 配置</div>
        <h2 class="config-head-title">{{ props.leader.name }}</h2>
        <div class="config-head-meta">
          <RuntimeBadge :runtime="props.leader.runtime" :model="props.leader.model" tone="leader" />
          <span v-if="workspace" class="mono">workspace：{{ workspace }}</span>
          <span v-if="worktree" class="mono">worktree：{{ worktree }}</span>
          <span v-if="branch" class="mono">branch：{{ branch }}</span>
        </div>
      </div>
      <Button size="sm" variant="solid" data-testid="config-save" :loading="saving" :disabled="loading" :on-click="save">
        保存配置
      </Button>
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
              <Field label="Runtime" hint="不可用的 runtime 不可选。">
                <select v-model="runtime" class="select" data-testid="config-runtime-select">
                  <option v-for="item in runtimeOptions" :key="item.id" :value="item.id" :disabled="item.state !== 'ready' && readyRuntimes.length > 0">
                    {{ item.name }}{{ item.state === 'ready' ? ' · 可用' : item.state === 'missing' ? ' · 未安装' : '' }}
                  </option>
                </select>
              </Field>
              <Field label="模型">
                <input v-model="model" class="input" data-testid="config-model-input" placeholder="runtime 默认（可留空）" />
              </Field>
              <Field label="角色模板">
                <select v-model="roleTemplate" class="select" data-testid="config-role-select">
                  <option value="">默认</option>
                  <option value="general">通用管理者</option>
                  <option value="dev">技术型</option>
                  <option value="qa">产品/QA</option>
                </select>
              </Field>
              <Field label="默认项目">
                <select v-model="projectId" class="select" data-testid="config-project-select">
                  <option value="">不指定</option>
                  <option v-for="project in projectOptions" :key="project.id" :value="project.id">{{ project.name }}</option>
                </select>
              </Field>
              <Field label="工作语言">
                <select v-model="language" class="select" data-testid="config-language-select">
                  <option value="">默认（中文）</option>
                  <option value="zh">中文</option>
                  <option value="en">English</option>
                </select>
              </Field>
            </div>
            <div class="config-readonly">
              <div class="config-readonly-row"><span>workspace</span><b class="mono">{{ workspace || '待 GET /agents/{id} 返回' }}</b></div>
              <div class="config-readonly-row"><span>worktree</span><b class="mono">{{ worktree || '待 workspace 配置落地（Q3）' }}</b></div>
              <div class="config-readonly-row"><span>branch</span><b class="mono">{{ branch || '—' }}</b></div>
              <div class="config-readonly-row"><span>继承 leader config</span><b>{{ inheritedPrompt ? '开' : '关' }}</b></div>
              <div class="config-readonly-row"><span>当前活跃房间（只读）</span><b class="mono">{{ props.leader.currentRoomId || '—' }}</b></div>
              <p class="config-note">workspace/worktree 只读展示；由后端 workspace 配置写入（lead ruling Q3）。</p>
            </div>
          </section>

          <section v-else-if="active === 'prompt'" class="config-section" data-testid="config-section-prompt">
            <div class="kicker">提示词</div>
            <h3 class="config-title">分层提示词</h3>
            <div class="config-layers">
              <div class="config-layer">
                <div class="config-layer-head"><span>平台底稿</span><span class="tag">不可编辑</span></div>
                <p class="config-layer-body">产品是什么、平台边界、协作约定（产品内置）。</p>
              </div>
              <div class="config-layer">
                <div class="config-layer-head"><span>角色职责</span><span class="tag">不可编辑</span></div>
                <p class="config-layer-body">角色模板：{{ roleTemplate || '默认' }}；恢复默认请重新应用角色模板。</p>
              </div>
              <div class="config-layer">
                <div class="config-layer-head"><span>项目说明</span><span class="tag">项目上下文</span></div>
                <p class="config-layer-body">项目目标/术语/AGENTS.md（由项目自动注入，不在本页编辑）。</p>
              </div>
            </div>
            <Field label="个人说明" hint="只对该 leader 生效；保存后下一次对话生效。">
              <textarea v-model="prompt" class="textarea" rows="5" data-testid="config-prompt-input" placeholder="汇报方式、偏好、工作习惯"></textarea>
            </Field>
          </section>

          <section v-else-if="active === 'skills'" class="config-section" data-testid="config-section-skills">
            <div class="kicker">SKILLS</div>
            <h3 class="config-title">Skills（建议，不是硬规则）</h3>
            <div v-if="skillList.length" class="config-chip-list">
              <span v-for="skill in skillList" :key="skill" class="config-chip">{{ skill }}</span>
            </div>
            <p v-else class="config-note" data-testid="config-skills-readonly">
              effective skills 需后端 config 返回（task-13 形状：effective config + inherited flags）；当前为空，待核对。
            </p>
            <div v-if="customSkills.length" class="config-chip-list">
              <span class="config-chip-label">自定义</span>
              <span v-for="skill in customSkills" :key="`custom-${skill}`" class="config-chip">{{ skill }}</span>
            </div>
            <p class="config-note">Skill 开关/自定义编辑在后端 config schema（customSkills）发布后接线；当前只读展示。</p>
          </section>

          <section v-else-if="active === 'tools'" class="config-section" data-testid="config-section-tools">
            <div class="kicker">工具与权限</div>
            <h3 class="config-title">工具与权限（只影响该 leader）</h3>
            <div class="config-toggles">
              <div class="config-toggle-row"><span>允许创建 niuma</span><button class="switch" type="button" role="switch" data-testid="config-allow-create-niuma" :aria-checked="permissions.allowCreateNiuma ? 'true' : 'false'" @click="permissions.allowCreateNiuma = !permissions.allowCreateNiuma"></button></div>
              <div class="config-toggle-row"><span>允许工作区操作（git/worktree）</span><button class="switch" type="button" role="switch" data-testid="config-allow-workspace" :aria-checked="permissions.allowWorkspaceOps ? 'true' : 'false'" @click="permissions.allowWorkspaceOps = !permissions.allowWorkspaceOps"></button></div>
              <div class="config-toggle-row"><span>允许容器操作</span><button class="switch" type="button" role="switch" data-testid="config-allow-container" :aria-checked="permissions.allowContainerOps ? 'true' : 'false'" @click="permissions.allowContainerOps = !permissions.allowContainerOps"></button></div>
              <div class="config-toggle-row"><span>允许网络访问</span><button class="switch" type="button" role="switch" data-testid="config-allow-network" :aria-checked="permissions.allowNetwork ? 'true' : 'false'" @click="permissions.allowNetwork = !permissions.allowNetwork"></button></div>
              <div class="config-toggle-row"><span>危险操作需审批</span><button class="switch" type="button" role="switch" data-testid="config-allow-dangerous" :aria-checked="permissions.dangerousNeedsApproval ? 'true' : 'false'" @click="permissions.dangerousNeedsApproval = !permissions.dangerousNeedsApproval"></button></div>
              <div class="config-toggle-row">
                <span>最大下属数</span>
                <input v-model.number="permissions.maxNiuma" class="input config-num-input" type="number" min="0" max="20" data-testid="config-max-niuma" />
              </div>
            </div>
            <p class="config-note">权限变更只影响该 leader，不改变平台安全边界；平台底稿/工具白名单编辑待后端到位。</p>
          </section>

          <TeamPanel v-else-if="active === 'team'" :leader="props.leader" />
        </template>
      </div>
    </div>
  </section>
</template>

<style scoped>
.config-page { display: flex; flex-direction: column; gap: var(--space-3); min-height: 560px; }
.config-head { display: flex; align-items: flex-start; gap: var(--space-3); padding-bottom: var(--space-2-5); border-bottom: 1px solid var(--hair); }
.config-head-copy { flex: 1; min-width: 0; }
.config-head-title { font-family: var(--serif); font-size: 22px; font-weight: 500; line-height: 1.2; }
.config-head-meta { display: flex; align-items: center; gap: var(--space-2); margin-top: var(--space-1); flex-wrap: wrap; font-size: 9px; color: var(--muted); }
.config-body { display: grid; grid-template-columns: 168px minmax(0, 1fr); gap: var(--space-6); align-items: start; }
.config-index { display: grid; gap: var(--space-0-5); }
.config-tab { display: flex; align-items: baseline; gap: var(--space-2); border: 0; background: none; text-align: left; color: var(--muted); font-size: 12.5px; padding: var(--space-1-5) var(--space-2); border-radius: 5px; }
.config-tab:hover { background: var(--sheet-2); color: var(--ink); }
.config-tab.active { background: var(--sheet-2); color: var(--ink); font-weight: 500; }
.config-tab .n { font-family: var(--mono); font-size: 8.5px; color: var(--copper); }
.config-content { min-width: 0; max-width: 760px; }
.config-section { display: grid; gap: var(--space-2-5); }
.config-title { font-family: var(--serif); font-size: 20px; font-weight: 500; margin-bottom: var(--space-1); }
.config-error { color: var(--red); font-size: 11px; }
.config-hint { color: var(--green); font-size: 11px; }
.config-note { font-size: 10.5px; color: var(--muted); line-height: 1.6; }
.config-readonly { margin-top: var(--space-2); padding: var(--space-2-5) var(--space-3); border: 1px solid var(--hair); border-radius: 8px; background: var(--sheet-2); display: grid; gap: var(--space-1-5); }
.config-readonly-row { display: flex; justify-content: space-between; gap: var(--space-4); font-size: 11px; }
.config-readonly-row span { color: var(--muted); }
.config-readonly-row b { font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.config-layers { display: grid; gap: var(--space-2); margin-bottom: var(--space-2); }
.config-layer { border: 1px solid var(--hair); border-radius: 8px; padding: var(--space-2) var(--space-2-5); background: var(--sheet-2); }
.config-layer-head { display: flex; justify-content: space-between; gap: var(--space-2); font-size: 12px; font-weight: 500; }
.config-layer-body { margin-top: var(--space-1); font-size: 10.5px; color: var(--muted); line-height: 1.6; }
.config-chip-list { display: flex; flex-wrap: wrap; gap: var(--space-1-5); }
.config-chip { border: 1px solid var(--hair-strong); border-radius: 999px; padding: var(--space-0-5) var(--space-2); font-size: 10.5px; color: var(--ink-2); background: var(--sheet); }
.config-chip-label { font-family: var(--mono); font-size: 9px; color: var(--muted); align-self: center; }
.config-toggles { display: grid; gap: 0; border-top: 1px solid var(--hair); }
.config-toggle-row { display: flex; align-items: center; justify-content: space-between; gap: var(--space-4); padding: var(--space-2-25) 0; border-bottom: 1px solid var(--hair); font-size: 12px; }
.config-num-input { width: 84px; }
@media (max-width: 720px) {
  .config-body { grid-template-columns: 1fr; gap: var(--space-3); }
  .config-index { display: flex; overflow-x: auto; gap: var(--space-1); border-bottom: 1px solid var(--hair); padding-bottom: var(--space-1); }
  .config-tab { white-space: nowrap; }
}
</style>
