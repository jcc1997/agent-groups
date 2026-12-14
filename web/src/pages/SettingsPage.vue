<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { accessUrl, authToken, maskedToken } from '../api/auth'
import { getAutoGitStatus } from '../api/autogit'
import type { AutoGitStatus, RuntimeInfo } from '../api/types'
import { agentStatusLabel } from '../lib/agent'
import { useAgentsStore } from '../stores/agents'
import { useEventsStore } from '../stores/events'
import { useMetaStore } from '../stores/meta'
import { useSessionStore } from '../stores/session'
import { useSettingsStore } from '../stores/settings'
import { useUiStore } from '../stores/ui'
import Button from '../components/ui/Button.vue'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SectionHeader from '../components/ui/SectionHeader.vue'
import SelectInput from '../components/ui/SelectInput.vue'
import Switch from '../components/ui/Switch.vue'
import SplitLayout from '../components/ui/SplitLayout.vue'
import Tag from '../components/ui/Tag.vue'
import Textarea from '../components/ui/Textarea.vue'
import SkillsRepoSection from '../components/settings/SkillsRepoSection.vue'

const meta = useMetaStore()
const agents = useAgentsStore()
const settings = useSettingsStore()
const session = useSessionStore()
const events = useEventsStore()
const ui = useUiStore()

const sections = [
  { id: 'access', num: '01', label: '访问', anchor: 'set-access' },
  { id: 'runtime', num: '02', label: '运行时', anchor: 'set-runtime' },
  { id: 'agents', num: '03', label: 'Agents', anchor: 'set-agents' },
  { id: 'prompts', num: '04', label: '提示词', anchor: 'set-prompts' },
  { id: 'skills', num: '05', label: 'Skills 仓库', anchor: 'set-skills' },
  { id: 'data', num: '06', label: '数据', anchor: 'set-data' },
  { id: 'about', num: '07', label: '关于', anchor: 'set-about' },
] as const

type SectionId = (typeof sections)[number]['id']
const activeId = ref<SectionId>('access')

const rotateMessage = ref('')
const rotateError = ref('')
const saveMessage = ref('')
const saveError = ref('')
const autoGit = ref<AutoGitStatus | null>(null)

const dataDir = computed(() => meta.dataDir || '—')
const logDir = computed(() => meta.meta?.logDir || meta.meta?.logs?.turns || (meta.dataDir ? `${meta.dataDir}/logs` : ''))
const logFile = computed(() => meta.meta?.logs?.hub || (logDir.value ? `${logDir.value}/hub.log` : ''))
const tokenPreview = computed(() => maskedToken(authToken.value))
const runtimeRows = computed<RuntimeInfo[]>(() => meta.runtimes)
const savedLogLevel = computed(() => settings.settings?.obs.logLevel ?? 'info')
const savedAutoGit = computed(() => settings.settings?.autogit.enabled ?? true)

// Explicit save (testid settings-save) keeps config edits reviewable before writing config.toml.
const pendingLogLevel = ref('info')
const pendingAutoGit = ref(true)
watch(
  () => settings.settings,
  (value) => {
    if (!value) return
    pendingLogLevel.value = value.obs.logLevel
    pendingAutoGit.value = value.autogit.enabled
  },
  { immediate: true },
)
const pendingPlatformLeader = ref('')
const pendingPlatformNiuma = ref('')
const pendingRoleGeneral = ref('')
const pendingRoleDev = ref('')
const pendingRoleQA = ref('')
const promptDefaults = computed(() => meta.meta?.promptDefaults)
const savedPromptValues = computed(() => ({
  platformLeader: settings.settings?.prompts?.platformLeader || promptDefaults.value?.platformLeader || '',
  platformNiuma: settings.settings?.prompts?.platformNiuma || promptDefaults.value?.platformNiuma || '',
  roleGeneral: settings.settings?.prompts?.roleGeneral || promptDefaults.value?.roleGeneral || '',
  roleDev: settings.settings?.prompts?.roleDev || promptDefaults.value?.roleDev || '',
  roleQA: settings.settings?.prompts?.roleQA || promptDefaults.value?.roleQA || '',
}))
watch(
  [() => settings.settings, () => meta.meta],
  () => {
    pendingPlatformLeader.value = savedPromptValues.value.platformLeader
    pendingPlatformNiuma.value = savedPromptValues.value.platformNiuma
    pendingRoleGeneral.value = savedPromptValues.value.roleGeneral
    pendingRoleDev.value = savedPromptValues.value.roleDev
    pendingRoleQA.value = savedPromptValues.value.roleQA
  },
  { immediate: true },
)
const dirty = computed(
  () =>
    pendingLogLevel.value !== savedLogLevel.value ||
    pendingAutoGit.value !== savedAutoGit.value ||
    pendingPlatformLeader.value !== savedPromptValues.value.platformLeader ||
    pendingPlatformNiuma.value !== savedPromptValues.value.platformNiuma ||
    pendingRoleGeneral.value !== savedPromptValues.value.roleGeneral ||
    pendingRoleDev.value !== savedPromptValues.value.roleDev ||
    pendingRoleQA.value !== savedPromptValues.value.roleQA,
)

function runtimeLabel(runtime: RuntimeInfo): string {
  switch (runtime.state) {
    case 'ready':
      return '可用'
    case 'missing':
      return '未安装'
    case 'unsupported':
      return '版本不支持'
    case 'error':
      return '检测异常'
    default:
      return '未知'
  }
}

function runtimeReady(runtime: RuntimeInfo): boolean {
  return runtime.state === 'ready'
}

function scrollTo(id: SectionId): void {
  activeId.value = id
  const section = sections.find((item) => item.id === id)
  if (section) document.getElementById(section.anchor)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

onMounted(async () => {
  await Promise.all([meta.load(true), agents.load(), settings.load()])
  try {
    autoGit.value = await getAutoGitStatus()
  } catch {
    autoGit.value = null
  }
})

async function recheckRuntimes(): Promise<void> {
  await meta.load(true)
  if (meta.error) ui.toast(`重新检测失败：${meta.error}`, 'error')
  else ui.toast('已重新检测 runtime')
}

async function copyLink(): Promise<void> {
  const url = accessUrl(authToken.value)
  try {
    await navigator.clipboard.writeText(url)
    ui.toast('访问链接已复制。')
  } catch {
    ui.toast('复制失败，请手动从启动窗口复制带 token 的访问链接。', 'error')
  }
}

async function rotateToken(): Promise<void> {
  rotateMessage.value = ''
  rotateError.value = ''
  const result = await ui.confirm({
    title: '刷新 token？',
    body: '刷新后旧链接立即失效，其他设备需要重新获取新链接。当前页面会自动切换到新 token。',
    confirmLabel: '刷新 token',
    danger: true,
  })
  if (!result.ok) return
  // The old token dies as soon as the rotate request succeeds: pause the event
  // stream first, then swap the token in sessionStorage before anything else.
  events.stop()
  try {
    const outcome = await settings.rotate()
    if (outcome.error) {
      rotateError.value = outcome.error
      ui.toast(`刷新失败：${outcome.error}`, 'error')
      events.start()
      return
    }
    const next = outcome.result?.token
    if (!next) {
      rotateError.value = 'hub 未返回新 token，旧 token 仍然有效。'
      ui.toast(rotateError.value, 'error')
      events.start()
      return
    }
    session.replaceToken(next)
    rotateMessage.value = 'token 已刷新，本机已自动切换到新 token。'
    ui.toast('token 已刷新')
    events.start()
  } catch {
    events.start()
  }
}

async function saveSettings(): Promise<void> {
  if (!settings.settings) return
  saveMessage.value = ''
  saveError.value = ''
  const patch: Record<string, unknown> = {}
  if (pendingLogLevel.value !== savedLogLevel.value) patch.obs = { logLevel: pendingLogLevel.value }
  if (pendingAutoGit.value !== savedAutoGit.value) patch.autogit = { enabled: pendingAutoGit.value }
  const prompts: Record<string, string> = {}
  if (pendingPlatformLeader.value !== savedPromptValues.value.platformLeader) prompts.platformLeader = pendingPlatformLeader.value
  if (pendingPlatformNiuma.value !== savedPromptValues.value.platformNiuma) prompts.platformNiuma = pendingPlatformNiuma.value
  if (pendingRoleGeneral.value !== savedPromptValues.value.roleGeneral) prompts.roleGeneral = pendingRoleGeneral.value
  if (pendingRoleDev.value !== savedPromptValues.value.roleDev) prompts.roleDev = pendingRoleDev.value
  if (pendingRoleQA.value !== savedPromptValues.value.roleQA) prompts.roleQA = pendingRoleQA.value
  if (Object.keys(prompts).length) patch.prompts = prompts
  if (!Object.keys(patch).length) {
    saveMessage.value = '没有需要保存的修改。'
    return
  }
  const outcome = await settings.patch(patch)
  if (outcome.error) {
    saveError.value = `保存失败：${outcome.error}`
    ui.toast(saveError.value, 'error')
    return
  }
  saveMessage.value = outcome.restartRequired
    ? '已写入 config.toml；server.host/port 变更需要重启 hub 后生效。'
    : '已写入 config.toml；提示词变更在下一次 agent 启动生效。'
  ui.toast('设置已保存')
}
</script>

<template>
  <section class="settings-page" data-testid="settings-panel">
    <PageHeader title="设置" sub="runtime 状态、access token、数据目录与日志路径。" />

    <ErrorBanner
      v-if="meta.error"
      :message="`runtime 检测失败：${meta.error}`"
      hint="请确认 hub 正在运行。"
      :on-retry="() => meta.load(true)"
    />

    <SplitLayout variant="directory">
      <template #index>
        <div class="settings-index" role="navigation" aria-label="设置分区">
          <div class="nav-label">设置</div>
          <button
            v-for="section in sections"
            :key="section.id"
            type="button"
            class="settings-link"
            :class="{ active: activeId === section.id }"
            :aria-current="activeId === section.id ? 'true' : undefined"
            @click="scrollTo(section.id)"
          >
            <span class="n">{{ section.num }}</span><span>{{ section.label }}</span>
          </button>
        </div>
      </template>

      <div class="settings-content">
        <section id="set-access" class="set-section">
          <SectionHeader num="01" title="访问" description="刷新后旧链接立即失效；其他设备需要重新获取新链接。" />
          <div class="set-body">
            <div class="def-k set-token-label">访问 token</div>
            <div class="token-box"><span class="token-value">{{ tokenPreview }}</span></div>
            <div class="token-actions">
              <Button size="sm" :on-click="copyLink">复制访问链接</Button>
              <Button variant="quiet" size="sm" :loading="settings.rotating" :on-click="rotateToken">刷新 token</Button>
            </div>
            <p v-if="rotateError" class="set-inline-error" role="alert">刷新失败：{{ rotateError }}</p>
            <p v-else-if="rotateMessage" class="set-inline-note">{{ rotateMessage }}</p>
          </div>
        </section>

        <section id="set-runtime" class="set-section">
          <SectionHeader num="02" title="Agent 运行时" description="平台只检测安装与版本；登录与环境由你自行准备。" />
          <div class="set-body">
            <div v-if="meta.loading && !runtimeRows.length" class="setup-skeleton" aria-hidden="true">
              <div class="skeleton-line"></div>
              <div class="skeleton-line short"></div>
            </div>
            <div v-else-if="!runtimeRows.length" class="set-empty-note">
              暂无 runtime 检测结果。检测到结果后会在这里显示。
            </div>
            <div v-else class="runtime-table">
              <div v-for="runtime in runtimeRows" :key="runtime.id" class="rt-row">
                <div>
                  <div class="rt-name">{{ runtime.name }}</div>
                  <div class="rt-version">{{ runtime.version || runtime.binPath || '版本未知' }}</div>
                </div>
                <span class="rt-status" :class="runtimeReady(runtime) ? 'ready' : 'warn'">
                  <span class="dot"></span>{{ runtimeLabel(runtime) }}
                </span>
                <span class="rt-action">
                  <Button variant="quiet" size="sm" :title="`重新检测 ${runtime.name}`" :on-click="recheckRuntimes">
                    重新检测
                  </Button>
                </span>
              </div>
            </div>
            <div class="set-actions-row">
              <Button size="sm" :loading="meta.loading" :on-click="recheckRuntimes">重新检测全部</Button>
              <span class="set-mono-sm">{{ meta.readyRuntimeCount }} / {{ runtimeRows.length || 0 }} 可用</span>
            </div>
          </div>
        </section>

        <section id="set-agents" class="set-section">
          <SectionHeader num="03" title="Agents" description="所有 leader / niuma 的当前状态、runtime 和工作目录。" />
          <div class="set-body">
            <div v-if="!agents.agents.length" class="set-empty-note">还没有 agent；在初始化页或 Leader 页创建 leader。</div>
            <div v-for="agent in agents.agents" :key="agent.id" class="def-row">
              <div>
                <div class="def-k">
                  {{ agent.name }}
                  <Tag class="set-tag">{{ agent.role === 'leader' ? 'leader' : agent.role }}</Tag>
                </div>
                <div class="def-d">
                  <span class="mono" data-testid="agent-slug" :data-agent-slug="agent.id">{{ agent.id }}</span>
                </div>
                <div class="def-d">
                  {{ agent.runtime }}<span v-if="agent.model"> · {{ agent.model }}</span>
                </div>
                <div class="def-d" data-testid="agent-workspace">
                  <span class="mono">{{ agent.workspace || 'workspace：在 leader 配置页查看（详情字段）' }}</span>
                </div>
              </div>
              <div class="def-v">
                <span :class="'status-inline ' + (agent.status === 'idle' || agent.status === 'busy' ? 'ok' : '')">
                  {{ agentStatusLabel(agent) }}
                </span>
              </div>
            </div>
          </div>
        </section>

        <section id="set-prompts" class="set-section">
          <SectionHeader num="04" title="提示词" description="全局平台底稿与角色职责；留空使用内置文案，保存后下一次 agent 启动生效。" />
          <div class="set-body prompt-fields">
            <label class="field">
              <span class="field-label">平台底稿 · leader</span>
              <Textarea v-model="pendingPlatformLeader" rows="4" data-testid="settings-prompt-platform-leader"></Textarea>
            </label>
            <label class="field">
              <span class="field-label">平台底稿 · niuma</span>
              <Textarea v-model="pendingPlatformNiuma" rows="4" data-testid="settings-prompt-platform-niuma"></Textarea>
            </label>
            <label class="field">
              <span class="field-label">角色职责 · general</span>
              <Textarea v-model="pendingRoleGeneral" rows="3" data-testid="settings-prompt-role-general"></Textarea>
            </label>
            <label class="field">
              <span class="field-label">角色职责 · dev</span>
              <Textarea v-model="pendingRoleDev" rows="3" data-testid="settings-prompt-role-dev"></Textarea>
            </label>
            <label class="field">
              <span class="field-label">角色职责 · qa</span>
              <Textarea v-model="pendingRoleQA" rows="3" data-testid="settings-prompt-role-qa"></Textarea>
            </label>
            <p class="set-inline-note">平台硬规则（安全边界）不在本页，仍由平台固定注入。</p>
          </div>
        </section>

        <section id="set-skills" class="set-section">
          <SectionHeader num="05" title="Skills 仓库" />
          <div class="set-body">
            <SkillsRepoSection />
          </div>
        </section>

        <section id="set-data" class="set-section">
          <SectionHeader num="06" title="数据" description="固定目录；平台代你用 git 记录数据目录，不上传云端。" />
          <div class="set-body">
            <div class="def-row">
              <div>
                <div class="def-k">数据目录</div>
                <div class="def-d">只读展示，来自 hub /meta。</div>
              </div>
              <div class="def-v"><span class="set-mono">{{ dataDir }}</span></div>
            </div>
            <div class="def-row">
              <div>
                <div class="def-k">日志目录</div>
                <div class="def-d">D5 约定：hub.log / turns 记录都在数据目录下的 logs/。</div>
              </div>
              <div class="def-v"><span class="set-mono">{{ logDir || '未提供' }}</span></div>
            </div>
            <div class="def-row">
              <div>
                <div class="def-k">hub 日志</div>
                <div class="def-d">结构化 JSON lines；0600。</div>
              </div>
              <div class="def-v"><span class="set-mono">{{ logFile || '未提供' }}</span></div>
            </div>
            <div class="def-row">
              <div>
                <div class="def-k">日志级别</div>
                <div class="def-d">debug 仅排障时临时开启（D5 §8）。</div>
              </div>
              <div class="def-v">
                <SelectInput
                  v-model="pendingLogLevel"
                  class="set-select"
                  data-testid="settings-loglevel"
                  :disabled="settings.saving || !settings.settings"
                >
                  <option value="debug">debug</option>
                  <option value="info">info</option>
                  <option value="warn">warn</option>
                  <option value="error">error</option>
                </SelectInput>
              </div>
            </div>
            <div class="def-row">
              <div>
                <div class="def-k">自动 git</div>
                <div class="def-d">平台托管的数据目录版本管理（ADR-0010）。</div>
              </div>
              <div class="def-v">
                <Switch
                  v-model="pendingAutoGit"
                  data-testid="settings-autogit"
                  aria-label="自动 git"
                  :disabled="settings.saving || !settings.settings"
                />
              </div>
            </div>
            <div class="set-actions-row">
              <Button
                size="sm"
                variant="solid"
                data-testid="settings-save"
                :disabled="!dirty || settings.saving || !settings.settings"
                :loading="settings.saving"
                :on-click="saveSettings"
              >保存设置</Button>
              <span class="set-mono-sm">{{ dirty ? '有未保存的修改' : '已与 config.toml 同步' }}</span>
            </div>
            <p v-if="saveError" class="set-inline-error" role="alert">{{ saveError }}</p>
            <p v-else-if="saveMessage" class="set-inline-note">{{ saveMessage }}</p>
            <p v-if="settings.restartRequired" class="set-inline-note" data-testid="settings-restart-required">
              部分设置需要重启 hub 后生效。
            </p>
            <p v-if="settings.error" class="set-inline-note">设置接口暂不可用：{{ settings.error }}</p>
            <div v-if="autoGit" class="set-agent-card" data-testid="settings-autogit-status">
              <div class="def-k">自动 git 状态</div>
              <div class="def-d">
                {{ autoGit.initialized ? '已初始化' : '未初始化' }}
                <span v-if="autoGit.lastCommitAt"> · 最近提交 {{ autoGit.lastCommitAt }}</span>
                <span v-if="autoGit.lastCommitMessage"> · {{ autoGit.lastCommitMessage }}</span>
              </div>
              <div v-if="autoGit.lastError" class="set-inline-error">最近错误：{{ autoGit.lastError }}</div>
            </div>
          </div>
        </section>

        <section id="set-about" class="set-section">
          <SectionHeader num="07" title="关于" description="MIT · 开源自托管 · 单二进制" />
          <div class="set-body">
            <div class="def-row">
              <div><div class="def-k">Agent Groups</div><div class="def-d">让一个人管理一支 AI 团队。</div></div>
              <div class="def-v"><span class="set-mono-sm">{{ meta.meta?.version ? `v${meta.meta.version}` : '版本未知' }}</span></div>
            </div>
            <div class="def-row">
              <div><div class="def-k">API</div><div class="def-d">boss HTTP API + 共享 MCP endpoint。</div></div>
              <div class="def-v">
                <span class="set-mono-sm">
                  api {{ meta.meta?.apiVersion || 'v1' }} · db schema {{ meta.meta?.dbSchemaVersion ?? '—' }}
                </span>
              </div>
            </div>
            <div class="def-row">
              <div><div class="def-k">服务监听</div><div class="def-d">只监听本机；服务器模式由你反代。</div></div>
              <div class="def-v">
                <span class="set-mono-sm">{{ settings.settings ? `${settings.settings.server.host}:${settings.settings.server.port}` : '—' }}</span>
              </div>
            </div>
          </div>
        </section>
      </div>
    </SplitLayout>
  </section>
</template>
