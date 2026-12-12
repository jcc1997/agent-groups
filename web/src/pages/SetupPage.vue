<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { RuntimeInfo } from '../api/types'
import { errorMessage } from '../api/client'
import { useAgentsStore } from '../stores/agents'
import { useMetaStore } from '../stores/meta'
import { useSkillsStore } from '../stores/skills'
import { useUiStore } from '../stores/ui'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import SkillChecklist from '../components/ui/SkillChecklist.vue'

const router = useRouter()
const meta = useMetaStore()
const agents = useAgentsStore()
const skillsStore = useSkillsStore()
const ui = useUiStore()

const FALLBACK_RUNTIMES: RuntimeInfo[] = [
  { id: 'dsh', name: 'DSH', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'codex', name: 'Codex', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'claude', name: 'Claude Code', state: 'unknown', stateRaw: 'unknown', models: [] },
  { id: 'pi', name: 'Pi', state: 'unknown', stateRaw: 'unknown', models: [] },
]

const name = ref('')
const runtimeId = ref('')
const model = ref('')
const submitting = ref(false)
const submitError = ref('')
const createdAgentId = ref('')
const createdName = ref('')
const selectedSkills = ref<string[]>([])
const skillsTouched = ref(false)

const runtimes = computed<RuntimeInfo[]>(() => meta.runtimes)
const readyRuntimes = computed(() => runtimes.value.filter((runtime) => runtime.state === 'ready'))
const detectionKnown = computed(() => runtimes.value.length > 0)
const allUnavailable = computed(() => detectionKnown.value && readyRuntimes.value.length === 0)
const options = computed<RuntimeInfo[]>(() => (detectionKnown.value ? runtimes.value : FALLBACK_RUNTIMES))

watch(
  options,
  (list) => {
    if (!list.some((runtime) => runtime.id === runtimeId.value)) {
      runtimeId.value = (list.find((runtime) => runtime.state === 'ready') ?? list[0])?.id ?? ''
    }
  },
  { immediate: true },
)

const activeRuntime = computed(() => options.value.find((runtime) => runtime.id === runtimeId.value))
const modelOptions = computed(() => activeRuntime.value?.models ?? [])

const stateLabel = (runtime: RuntimeInfo): string => {
  switch (runtime.state) {
    case 'ready':
      return runtime.version ? `可用 · ${runtime.version}` : '可用'
    case 'missing':
      return '未安装'
    case 'unsupported':
      return '版本不支持'
    case 'error':
      return '检测异常'
    default:
      return '状态未知'
  }
}

const stateTagClass = (runtime: RuntimeInfo): string => {
  if (runtime.state === 'ready') return ''
  if (runtime.state === 'unsupported' || runtime.state === 'error') return 'tag-off'
  return 'tag-off'
}

async function load(): Promise<void> {
  await Promise.all([meta.load(true), agents.load(), skillsStore.load(true)])
  applyDefaultSkills()
}

/** Default-check repo skills marked defaultSelected until the user changes them (contract §7). */
function applyDefaultSkills(): void {
  if (skillsTouched.value) return
  selectedSkills.value = [...skillsStore.defaultSelection]
}

function updateSkills(ids: string[]): void {
  selectedSkills.value = ids
  skillsTouched.value = true
}

onMounted(load)

async function recheck(): Promise<void> {
  await meta.load(true)
  if (meta.error) ui.toast(`重新检测失败：${meta.error}`, 'error')
  else ui.toast('已重新检测 runtime')
}

async function createAndStart(): Promise<void> {
  if (submitting.value) return
  submitError.value = ''
  const trimmed = name.value.trim()
  // Display name is optional (blank → hub generates from slug); keep only the
  // backend-enforced length limit.
  if (trimmed.length > 120) {
    submitError.value = '名字过长（最多 120 字符）。'
    return
  }
  if (!runtimeId.value) {
    submitError.value = '没有可用的 runtime，请先安装并登录任一 runtime。'
    return
  }
  submitting.value = true
  try {
    let agentId = createdAgentId.value
    if (!agentId) {
      const agent = await agents.createLeader({
        ...(trimmed ? { name: trimmed } : {}),
        runtime: runtimeId.value,
        model: model.value.trim() && model.value !== '__default__' ? model.value.trim() : undefined,
        ...(selectedSkills.value.length ? { skills: selectedSkills.value } : {}),
      })
      agentId = agent.id
      createdAgentId.value = agent.id
      createdName.value = agent.name
      if (!agentId) {
        submitError.value = 'leader 已创建，但 hub 未返回 agentId；请刷新后到 Leader 页查看。'
        return
      }
    }
    try {
      await agents.start(agentId)
      ui.toast(`leader${createdName.value ? `「${createdName.value}」` : ''} 已创建并启动`)
      await router.push({ name: 'leaders' })
    } catch (cause) {
      submitError.value = `leader${createdName.value ? `「${createdName.value}」` : ''} 已创建，但启动失败：${errorMessage(cause)}。可以重试启动。`
    }
  } catch (cause) {
    submitError.value = errorMessage(cause)
  } finally {
    submitting.value = false
  }
}

function goLeaders(): void {
  void router.push({ name: 'leaders' })
}
</script>

<template>
  <div class="onboard setup-onboard" data-testid="setup-page">
    <header class="ob-top">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">
          <svg width="20" height="20" viewBox="0 0 28 28" fill="none">
            <path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" />
            <circle cx="10.8" cy="14" r="1.25" fill="currentColor" />
            <circle cx="14" cy="14" r="1.6" fill="currentColor" />
            <circle cx="17.2" cy="14" r="1.25" fill="currentColor" />
          </svg>
        </span>
        <span class="brand-name">Agent Groups</span>
      </div>
      <span class="ob-step">M1 · 初始化</span>
      <span class="topbar-spacer"></span>
      <button v-if="agents.agents.length" class="btn btn-quiet btn-sm" type="button" @click="goLeaders">
        返回 Leader 页
      </button>
    </header>
    <div class="ob-progress" role="progressbar" aria-label="初始化进度" :aria-valuenow="1" :aria-valuemin="0" :aria-valuemax="1">
      <span style="width: 100%"></span>
    </div>

    <div class="ob-scroll">
      <section class="ob-shell has-setup">
        <main class="ob-main">
          <div class="kicker">自托管 · 单机 · 多 runtime</div>
          <h1 class="ob-title compact">检测 runtime，<br />创建第一个 leader</h1>
          <p class="ob-body">
            runtime 由你自行安装/登录，平台只负责检测和接入。创建后 leader 会启动，直聊房间会自动准备好。
          </p>
        </main>

        <aside class="ob-visual" aria-live="polite">
          <div class="ob-plate ob-init">
            <div class="ob-plate-top"><span>runtime / 检测</span><span>{{ readyRuntimes.length }} / {{ Math.max(runtimes.length, 4) }}</span></div>
            <div class="ob-init-list">
              <div v-for="runtime in (runtimes.length ? runtimes : FALLBACK_RUNTIMES)" :key="runtime.id" class="ob-init-row" :class="{ done: runtime.state === 'ready' }">
                <span class="ob-init-check">{{ runtime.state === 'ready' ? '✓' : '·' }}</span>
                <div>
                  <b>{{ runtime.name }}</b>
                  <span>{{ runtime.version || runtime.binPath || '检测结果来自 hub /meta' }}</span>
                </div>
                <span class="tag" :class="stateTagClass(runtime)">{{ stateLabel(runtime) }}</span>
              </div>
            </div>
            <div class="ob-init-foot">
              <span class="mono">{{ meta.dataDir || '~/.agent-groups' }}</span>
              <span>{{ meta.version ? `hub ${meta.version}` : 'hub 版本未知' }}</span>
            </div>
          </div>
        </aside>

        <div class="ob-setup">
          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">runtime 检测</span>
              <span class="ob-setup-meta">
                <button class="btn btn-sm" type="button" :disabled="meta.loading" @click="recheck">
                  {{ meta.loading ? '检测中…' : '重新检测' }}
                </button>
              </span>
            </div>
            <ErrorBanner
              v-if="meta.error"
              :message="`runtime 检测失败：${meta.error}`"
              :on-retry="() => meta.load(true)"
            />
            <div v-else-if="meta.loading && !detectionKnown" class="setup-skeleton">
              <div class="skeleton-line"></div>
              <div class="skeleton-line"></div>
              <div class="skeleton-line short"></div>
            </div>
            <div v-else class="runtime-table">
              <div v-for="runtime in (runtimes.length ? runtimes : FALLBACK_RUNTIMES)" :key="runtime.id" class="runtime-row">
                <div>
                  <b>{{ runtime.name }}</b>
                  <span>{{ runtime.binPath || runtime.version || '—' }}</span>
                </div>
                <span class="tag" :class="stateTagClass(runtime)">{{ stateLabel(runtime) }}</span>
              </div>
              <p v-if="!detectionKnown" class="setup-note">
                暂无 runtime 检测结果。仍可先创建 leader，稍后可在设置页重新检测。
              </p>
            </div>
          </div>

          <div class="ob-setup-block">
            <div class="ob-setup-head">
              <span class="kicker">创建 leader</span>
              <span class="ob-setup-meta">创建后自动启动</span>
            </div>
            <div class="form-grid">
              <label class="field">
                <span class="field-label">显示名（可选）</span>
                <input v-model="name" class="input" data-testid="setup-name-input" maxlength="120" placeholder="留空自动生成名字（如 Brave Otter）" autocomplete="off" />
                <span class="ob-setup-meta">留空由 hub 自动生成；id 为生成的 slug（如 brave-otter）。</span>
              </label>
              <label class="field">
                <span class="field-label">Runtime</span>
                <select v-model="runtimeId" class="select" data-testid="setup-runtime-select">
                  <option
                    v-for="runtime in options"
                    :key="runtime.id"
                    :value="runtime.id"
                    :disabled="detectionKnown && runtime.state !== 'ready'"
                  >
                    {{ runtime.name }}{{ runtime.state === 'ready' ? ' · 可用' : runtime.state === 'missing' ? ' · 未安装' : runtime.state === 'unsupported' ? ' · 版本不支持' : '' }}
                  </option>
                </select>
              </label>
              <label class="field">
                <span class="field-label">模型</span>
                <select v-if="modelOptions.length" v-model="model" class="select" data-testid="setup-model-select">
                  <option value="__default__">runtime 默认</option>
                  <option v-for="item in modelOptions" :key="item" :value="item">{{ item }}</option>
                </select>
                <input
                  v-else
                  v-model="model"
                  class="input"
                  data-testid="setup-model-input"
                  placeholder="runtime 默认（可留空）"
                  autocomplete="off"
                />
              </label>
            </div>
            <div class="setup-skills" data-testid="setup-skills">
              <div class="setup-skills-head">
                <span class="field-label">Skills（来自共享仓库）</span>
                <span class="ob-setup-meta">创建后仍可在 leader 配置页调整</span>
              </div>
              <ErrorBanner
                v-if="skillsStore.available === false"
                :message="skillsStore.error || 'Skills 暂不可用'"
                hint="可先创建 leader（不带 skills），接口上线后在 leader 配置页补选。"
                :on-retry="() => skillsStore.load(true)"
              />
              <SkillChecklist
                v-else
                :skills="skillsStore.selectable()"
                :model-value="selectedSkills"
                test-id-prefix="setup-skill"
                compact
                empty-text="共享仓库暂无条目；可先创建 leader，稍后在设置 → Skills 仓库维护。"
                :on-update="updateSkills"
              />
            </div>
            <p v-if="allUnavailable" class="setup-warn">
              没有可用的 runtime。请先安装并登录任一 runtime 后重新检测；当前不能创建 leader。
            </p>
            <p v-if="submitError" class="setup-error" data-testid="setup-error" role="alert">{{ submitError }}</p>
          </div>
        </div>
      </section>
    </div>

    <footer class="ob-foot">
      <span class="ob-foot-meta">MIT · 自托管 · {{ meta.version ? `hub ${meta.version}` : 'hub 未连接' }}</span>
      <div class="ob-actions">
        <button
          class="btn btn-solid"
          type="button"
          data-testid="setup-create-leader"
          :disabled="submitting || allUnavailable"
          @click="createAndStart"
        >
          {{ submitting ? '处理中…' : createdAgentId ? '重试启动 leader' : '创建并启动 leader' }}
        </button>
      </div>
    </footer>
  </div>
</template>
