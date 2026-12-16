<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { getAutoGitStatus } from '../api/autogit'
import { accessUrl, authToken, maskedToken } from '../api/auth'
import { errorMessage } from '../api/client'
import type { AutoGitStatus, RuntimeInfo } from '../api/types'
import {
  KNOWLEDGE_DIRS,
  SETTINGS_SECTIONS,
  formatShortTime,
  normalizeSettingsSection,
  runtimeStateLabel,
  type SettingsSectionId,
} from '../lib/settingsView'
import { routePath } from '../router'
import { useAgentsStore } from '../stores/agents'
import { useEventsStore } from '../stores/events'
import { useMetaStore } from '../stores/meta'
import { useSecretaryStore } from '../stores/secretary'
import { useSessionStore } from '../stores/session'
import { useSettingsStore } from '../stores/settings'
import { useSitesStore } from '../stores/sites'
import { useUiStore } from '../stores/ui'
import type { PageProps } from '../types'
import '../styles/settings.css'
import AgentsSection from './settings/AgentsSection.vue'
import NodesSection from './settings/NodesSection.vue'
import NotificationsSection from './settings/NotificationsSection.vue'
import SecretarySection from './settings/SecretarySection.vue'
import SkillsRepoSection from './settings/SkillsRepoSection.vue'
import Button from './ui/Button.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import ListRow from './ui/ListRow.vue'
import PageHeader from './ui/PageHeader.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SelectInput from './ui/SelectInput.vue'
import SplitLayout from './ui/SplitLayout.vue'
import Switch from './ui/Switch.vue'
import Tag from './ui/Tag.vue'
import Textarea from './ui/Textarea.vue'

/**
 * Settings (/settings/:section?) — prototype directory + sections, with every
 * real settings capability kept: token rotate, runtime detection, Secretary,
 * agents overview, execution nodes, prompts (leader/secretary/niuma), skills
 * repository, theme, browser notifications, data/log/autogit and about.
 */
const props = defineProps<PageProps>()

const meta = useMetaStore()
const agents = useAgentsStore()
const settings = useSettingsStore()
const session = useSessionStore()
const events = useEventsStore()
const ui = useUiStore()
const sites = useSitesStore()
const secretary = useSecretaryStore()

const sections = SETTINGS_SECTIONS
const activeId = ref<SettingsSectionId>(
  props.route.name === 'settings' && props.route.section
    ? normalizeSettingsSection(props.route.section)
    : 'access',
)

/* -------------------------------------------------------------------------- */
/* Directory: deep link + scroll spy                                           */
/* -------------------------------------------------------------------------- */

let scroller: HTMLElement | null = null
let raf = 0
let suppressUntil = 0
let pageMounted = false

function sectionElement(id: SettingsSectionId): HTMLElement | null {
  return document.getElementById(`set-${id}`)
}

function scrollToSection(id: SettingsSectionId, behavior: ScrollBehavior = 'smooth'): void {
  suppressUntil = performance.now() + 900
  sectionElement(id)?.scrollIntoView({ behavior, block: 'start' })
}

/** App.vue resets `.main` scroll in a rAF after every route change; wait it out. */
function scheduleSectionScroll(id: SettingsSectionId, behavior: ScrollBehavior = 'smooth'): void {
  suppressUntil = performance.now() + 900
  void nextTick(() => {
    requestAnimationFrame(() => {
      requestAnimationFrame(() => scrollToSection(id, behavior))
    })
  })
}

function readActive(): SettingsSectionId {
  if (!scroller) return activeId.value
  const line = scroller.getBoundingClientRect().top + 56
  let current: SettingsSectionId = 'access'
  for (const section of sections) {
    const el = document.getElementById(section.anchor)
    if (el && el.getBoundingClientRect().top <= line) current = section.id
  }
  const atBottom =
    scroller.scrollHeight > scroller.clientHeight + 4 &&
    scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 2
  return atBottom ? 'about' : current
}

function syncActive(): void {
  if (performance.now() < suppressUntil) return
  activeId.value = readActive()
}

function onScroll(): void {
  if (performance.now() < suppressUntil || raf) return
  raf = requestAnimationFrame(() => {
    raf = 0
    syncActive()
  })
}

watch(
  () => (props.route.name === 'settings' ? props.route.section ?? '' : null),
  (next, previous) => {
    if (!pageMounted || next === null || next === previous) return
    const id = normalizeSettingsSection(next)
    activeId.value = id
    scheduleSectionScroll(id)
  },
)

function selectSection(id: SettingsSectionId): void {
  activeId.value = id
  const raw = props.route.name === 'settings' ? props.route.section ?? '' : ''
  if (raw === id) {
    scrollToSection(id)
    return
  }
  props.onNavigate(routePath({ name: 'settings', section: id }))
  // When only the normalized section changes ('' → access, or set-x alias),
  // the route watch above won't fire; scroll from here instead.
  if (normalizeSettingsSection(raw) === id) scheduleSectionScroll(id)
}

/* -------------------------------------------------------------------------- */
/* Data loading                                                               */
/* -------------------------------------------------------------------------- */

const autoGit = ref<AutoGitStatus | null>(null)
const autoGitError = ref('')
const autoGitLoading = ref(false)

async function refreshAutoGit(): Promise<void> {
  if (autoGitLoading.value) return
  autoGitLoading.value = true
  try {
    autoGit.value = await getAutoGitStatus()
    autoGitError.value = ''
  } catch (cause) {
    autoGit.value = null
    autoGitError.value = errorMessage(cause)
  } finally {
    autoGitLoading.value = false
  }
}

async function loadPage(): Promise<void> {
  await Promise.allSettled([
    meta.load(),
    agents.load(),
    sites.load(),
    secretary.load(true),
    settings.load(),
    refreshAutoGit(),
  ])
  // Meta may already be cached before settings land (defaults = saved prompts),
  // so the saved-key watcher alone would not fire on first load.
  syncSettingsDraft(true)
}

/* -------------------------------------------------------------------------- */
/* Access (token rotate)                                                      */
/* -------------------------------------------------------------------------- */

const tokenPreview = computed(() => maskedToken(authToken.value))
const rotateMessage = ref('')
const rotateError = ref('')

async function copyLink(): Promise<void> {
  try {
    await navigator.clipboard.writeText(accessUrl(authToken.value))
    ui.toast('访问链接已复制。')
  } catch {
    ui.toast('复制失败，请手动从启动窗口复制带 token 的访问链接。', 'error')
  }
}

async function rotateToken(): Promise<void> {
  if (settings.rotating) return
  rotateError.value = ''
  rotateMessage.value = ''
  const result = await ui.confirm({
    title: '刷新 token？',
    body: '刷新后旧链接立即失效，其他设备需要重新获取新链接。当前页面会自动切换到新 token。',
    confirmLabel: '刷新 token',
    danger: true,
    confirmTestId: 'settings-token-rotate-confirm',
    cancelTestId: 'settings-token-rotate-cancel',
  })
  if (!result.ok) return
  // The old token dies as soon as rotate succeeds: pause SSE first, then swap
  // the stored token before restarting the stream.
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
  } catch (cause) {
    rotateError.value = errorMessage(cause)
    ui.toast(`刷新失败：${rotateError.value}`, 'error')
    events.start()
  }
}

/* -------------------------------------------------------------------------- */
/* Runtime detection                                                          */
/* -------------------------------------------------------------------------- */

const runtimeRows = computed<RuntimeInfo[]>(() => meta.runtimes)

function runtimeVersion(runtime: RuntimeInfo): string {
  if (runtime.version) return `版本 ${runtime.version}`
  if (runtime.binPath) return runtime.binPath
  if (runtime.message) return runtime.message
  return '版本未知'
}

async function recheckRuntimes(): Promise<void> {
  if (meta.loading) return
  await meta.load(true)
  if (meta.error) ui.toast(`重新检测失败：${meta.error}`, 'error')
  else ui.toast('已重新检测 runtime')
}

/* -------------------------------------------------------------------------- */
/* Settings (prompts + log level + autogit)                                    */
/* -------------------------------------------------------------------------- */

const dataDir = computed(() => meta.dataDir || meta.meta?.dataDir || '—')
const logDir = computed(
  () =>
    meta.meta?.logDir ||
    meta.meta?.logs?.turns ||
    (meta.dataDir ? `${meta.dataDir}/logs` : ''),
)
const hubLogFile = computed(
  () => meta.meta?.logs?.hub || (logDir.value ? `${logDir.value}/hub.log` : ''),
)
const versionText = computed(() => (meta.meta?.version ? `v${meta.meta.version}` : '—'))
const serverText = computed(() =>
  settings.settings ? `${settings.settings.server.host}:${settings.settings.server.port}` : '—',
)
const platformIntro = computed(() => meta.meta?.promptDefaults?.platformIntro || '')

interface SettingsDraft {
  logLevel: string
  autoGit: boolean
  roleLeader: string
  roleSecretary: string
  roleNiuma: string
}

const pendingLogLevel = ref('info')
const pendingAutoGit = ref(true)
const pendingRoleLeader = ref('')
const pendingRoleSecretary = ref('')
const pendingRoleNiuma = ref('')

function savedSettingsDraft(): SettingsDraft {
  const defaults = meta.meta?.promptDefaults
  const current = settings.settings
  return {
    logLevel: current?.obs.logLevel ?? 'info',
    autoGit: current?.autogit.enabled ?? true,
    roleLeader: current?.prompts?.roleLeader || defaults?.roleLeader || '',
    roleSecretary: current?.prompts?.roleSecretary || defaults?.roleSecretary || '',
    roleNiuma: current?.prompts?.roleNiuma || defaults?.roleNiuma || '',
  }
}

function pendingSettingsDraft(): SettingsDraft {
  return {
    logLevel: pendingLogLevel.value,
    autoGit: pendingAutoGit.value,
    roleLeader: pendingRoleLeader.value,
    roleSecretary: pendingRoleSecretary.value,
    roleNiuma: pendingRoleNiuma.value,
  }
}

function sameSettingsDraft(a: SettingsDraft, b: SettingsDraft): boolean {
  return (
    a.logLevel === b.logLevel &&
    a.autoGit === b.autoGit &&
    a.roleLeader === b.roleLeader &&
    a.roleSecretary === b.roleSecretary &&
    a.roleNiuma === b.roleNiuma
  )
}

function applySettingsDraft(value: SettingsDraft): void {
  pendingLogLevel.value = value.logLevel
  pendingAutoGit.value = value.autoGit
  pendingRoleLeader.value = value.roleLeader
  pendingRoleSecretary.value = value.roleSecretary
  pendingRoleNiuma.value = value.roleNiuma
}

let baselineSettings: SettingsDraft | null = null
let forceSettingsSync = false

/** Adopt hub values unless the boss has unsaved edits (or a save just landed). */
function syncSettingsDraft(force = false): void {
  const next = savedSettingsDraft()
  const previous = baselineSettings
  baselineSettings = next
  if (force || forceSettingsSync || !previous || sameSettingsDraft(pendingSettingsDraft(), previous)) {
    applySettingsDraft(next)
  }
}

watch(
  () => JSON.stringify(savedSettingsDraft()),
  () => syncSettingsDraft(),
)

const settingsDirty = computed(() => !sameSettingsDraft(pendingSettingsDraft(), savedSettingsDraft()))
const saveMessage = ref('')
const saveError = ref('')

async function saveSettings(): Promise<void> {
  if (settings.saving) return
  saveMessage.value = ''
  saveError.value = ''
  if (!settings.settings) {
    saveError.value = '设置尚未加载完成，请稍后重试。'
    return
  }
  const saved = savedSettingsDraft()
  const pending = pendingSettingsDraft()
  const patch: Record<string, unknown> = {}
  if (pending.logLevel !== saved.logLevel) patch.obs = { logLevel: pending.logLevel }
  if (pending.autoGit !== saved.autoGit) patch.autogit = { enabled: pending.autoGit }
  const prompts: Record<string, string> = {}
  if (pending.roleLeader !== saved.roleLeader) prompts.roleLeader = pending.roleLeader
  if (pending.roleSecretary !== saved.roleSecretary) prompts.roleSecretary = pending.roleSecretary
  if (pending.roleNiuma !== saved.roleNiuma) prompts.roleNiuma = pending.roleNiuma
  if (Object.keys(prompts).length) patch.prompts = prompts
  if (!Object.keys(patch).length) {
    saveMessage.value = '没有需要保存的修改。'
    return
  }
  forceSettingsSync = true
  try {
    const outcome = await settings.patch(patch)
    if (outcome.error) {
      saveError.value = outcome.error
      ui.toast(`保存失败：${outcome.error}`, 'error')
      return
    }
    syncSettingsDraft(true)
    saveMessage.value = outcome.restartRequired
      ? '已写入 config.toml；server.host/port 变更需要重启 hub 后生效。'
      : '已写入 config.toml；提示词变更在下一次运行生效。'
    ui.toast('设置已保存')
    void refreshAutoGit()
  } catch (cause) {
    saveError.value = errorMessage(cause)
    ui.toast(`保存失败：${saveError.value}`, 'error')
  } finally {
    forceSettingsSync = false
  }
}

/* -------------------------------------------------------------------------- */
/* Lifecycle                                                                  */
/* -------------------------------------------------------------------------- */

onMounted(() => {
  pageMounted = true
  scroller = document.querySelector<HTMLElement>('.main')
  scroller?.addEventListener('scroll', onScroll, { passive: true })
  window.addEventListener('resize', onScroll, { passive: true })

  const initialRaw = props.route.name === 'settings' ? props.route.section : undefined
  if (initialRaw) {
    const initial = normalizeSettingsSection(initialRaw)
    activeId.value = initial
    scheduleSectionScroll(initial, 'auto')
  } else if (scroller) {
    scroller.scrollTop = 0
  }
  void loadPage()
  void nextTick(syncActive)
})

onBeforeUnmount(() => {
  pageMounted = false
  scroller?.removeEventListener('scroll', onScroll)
  window.removeEventListener('resize', onScroll)
  if (raf) cancelAnimationFrame(raf)
  raf = 0
})
</script>

<template>
  <section class="settings-page" data-testid="settings-panel">
    <PageHeader title="设置" />

    <ErrorBanner
      v-if="meta.error"
      :message="`runtime 检测失败：${meta.error}`"
      hint="请确认 hub 正在运行。"
      :on-retry="() => meta.load(true)"
      test-id="settings-runtime-error"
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
            :data-testid="`settings-link-${section.id}`"
            :data-section="section.id"
            @click="selectSection(section.id)"
          >
            <span class="n">{{ section.num }}</span><span>{{ section.label }}</span>
          </button>
        </div>
      </template>

      <div class="settings-content">
        <!-- 01 访问 -->
        <section id="set-access" class="set-section" data-testid="settings-section-access">
          <SectionHeader num="01" title="访问" />
          <div class="set-body">
            <div class="def-k set-token-label">访问链接</div>
            <div class="token-box">
              <span class="token-value" data-testid="settings-token">{{ tokenPreview }}</span>
            </div>
            <div class="token-actions">
              <Button size="sm" data-testid="settings-token-copy" :on-click="copyLink">复制链接</Button>
              <Button
                variant="quiet"
                size="sm"
                class="btn-danger"
                data-testid="settings-token-rotate"
                :loading="settings.rotating"
                :on-click="rotateToken"
              >刷新 token</Button>
            </div>
            <p class="set-hint token-hint">刷新后旧链接立即失效。</p>
            <p v-if="rotateError" class="set-inline-error" role="alert" data-testid="settings-token-error">
              刷新失败：{{ rotateError }}
            </p>
            <p v-else-if="rotateMessage" class="set-inline-note" role="status" data-testid="settings-token-note">
              {{ rotateMessage }}
            </p>
          </div>
        </section>

        <!-- 02 Agent 运行时 -->
        <section id="set-runtime" class="set-section" data-testid="settings-section-runtime">
          <SectionHeader num="02" title="Agent 运行时" />
          <div class="set-body">
            <div v-if="runtimeRows.length" class="runtime-table" data-testid="settings-runtime">
              <div
                v-for="runtime in runtimeRows"
                :key="runtime.id"
                class="rt-row"
                data-testid="runtime-row"
                :data-runtime-id="runtime.id"
                :data-runtime-state="runtime.state"
              >
                <div>
                  <div class="rt-name">{{ runtime.name }}</div>
                  <div class="rt-version">{{ runtimeVersion(runtime) }}</div>
                </div>
                <span
                  class="rt-status"
                  :class="runtime.state === 'ready' ? 'ready' : 'warn'"
                  :title="runtime.message || runtime.stateRaw"
                >
                  <span class="dot"></span>{{ runtimeStateLabel(runtime.state) }}
                </span>
                <span class="rt-action">
                  <Button
                    variant="quiet"
                    size="sm"
                    :title="`重新检测 ${runtime.name}`"
                    data-testid="runtime-recheck"
                    :loading="meta.loading"
                    :on-click="recheckRuntimes"
                  >重新检测</Button>
                </span>
              </div>
            </div>
            <div v-else-if="meta.loading" class="set-loading" role="status" data-testid="runtime-loading">
              正在检测 runtime…
            </div>
            <div v-else class="set-empty" data-testid="runtime-empty">
              暂无 runtime 检测结果。
              <button type="button" class="set-text-btn" :disabled="meta.loading" @click="recheckRuntimes">重新检测</button>
            </div>
          </div>
        </section>

        <!-- 03 Secretary -->
        <section id="set-secretary" class="set-section" data-testid="settings-section-secretary">
          <SectionHeader num="03" title="Secretary" />
          <div class="set-body">
            <SecretarySection :on-navigate="props.onNavigate" />
          </div>
        </section>

        <!-- 04 Agents -->
        <section id="set-agents" class="set-section" data-testid="settings-section-agents">
          <SectionHeader num="04" title="Agents" />
          <div class="set-body">
            <AgentsSection />
          </div>
        </section>

        <!-- 05 执行节点 -->
        <section id="set-nodes" class="set-section" data-testid="settings-section-nodes">
          <SectionHeader num="05" title="执行节点" />
          <div class="set-body">
            <NodesSection />
          </div>
        </section>

        <!-- 06 提示词 -->
        <section id="set-prompts" class="set-section" data-testid="settings-section-prompts">
          <SectionHeader num="06" title="提示词" />
          <div class="set-body prompt-fields">
            <div class="prompt-layer">
              <div class="prompt-layer-head"><span>平台介绍</span><Tag>产品固定</Tag></div>
              <p>{{ platformIntro || '—' }}</p>
            </div>
            <label class="field">
              <span class="field-label">leader 通用职责</span>
              <Textarea
                v-model="pendingRoleLeader"
                rows="3"
                data-testid="settings-prompt-role-leader"
                aria-label="leader 通用职责"
                :disabled="!settings.settings"
              />
            </label>
            <label class="field">
              <span class="field-label">secretary 通用职责</span>
              <Textarea
                v-model="pendingRoleSecretary"
                rows="3"
                data-testid="settings-prompt-role-secretary"
                aria-label="secretary 通用职责"
                :disabled="!settings.settings"
              />
            </label>
            <label class="field">
              <span class="field-label">niuma 通用职责</span>
              <Textarea
                v-model="pendingRoleNiuma"
                rows="3"
                data-testid="settings-prompt-role-niuma"
                aria-label="niuma 通用职责"
                :disabled="!settings.settings"
              />
            </label>
          </div>
        </section>

        <!-- 07 Skills 仓库 -->
        <section id="set-skills" class="set-section" data-testid="settings-section-skills">
          <SectionHeader num="07" title="Skills 仓库" />
          <div class="set-body">
            <SkillsRepoSection />
          </div>
        </section>

        <!-- 08 外观 / 语言 -->
        <section id="set-appearance" class="set-section" data-testid="settings-section-appearance">
          <SectionHeader num="08" title="外观 / 语言" />
          <div class="set-body">
            <ListRow variant="setting">
              <div class="def-k">暗色模式</div>
              <template #trailing>
                <div class="def-v">
                  <Switch
                    :model-value="ui.dark"
                    aria-label="暗色模式"
                    data-testid="settings-theme-toggle"
                    @update:model-value="ui.toggleTheme()"
                  />
                </div>
              </template>
            </ListRow>
          </div>
        </section>

        <!-- 09 通知 -->
        <section id="set-notifications" class="set-section" data-testid="settings-section-notifications">
          <SectionHeader num="09" title="通知" />
          <div class="set-body">
            <NotificationsSection />
          </div>
        </section>

        <!-- 10 数据 -->
        <section id="set-data" class="set-section" data-testid="settings-section-data">
          <SectionHeader num="10" title="数据" />
          <div class="set-body">
            <ErrorBanner
              v-if="settings.error && !settings.settings"
              :message="`设置接口暂不可用：${settings.error}`"
              hint="请确认 hub 正在运行。"
              :on-retry="() => settings.load()"
              test-id="settings-load-error"
            />
            <div class="def-row">
              <div><div class="def-k">数据目录</div></div>
              <div class="def-v"><span class="set-mono" data-testid="settings-data-dir">{{ dataDir }}</span></div>
            </div>
            <div class="def-row">
              <div><div class="def-k">日志目录</div></div>
              <div class="def-v"><span class="set-mono" data-testid="settings-log-dir">{{ logDir || '未提供' }}</span></div>
            </div>
            <div class="def-row">
              <div><div class="def-k">hub 日志</div></div>
              <div class="def-v"><span class="set-mono" data-testid="settings-log-file">{{ hubLogFile || '未提供' }}</span></div>
            </div>
            <div class="def-row">
              <div>
                <div class="def-k">知识目录</div>
                <div class="def-d">知识以文档形式保存在数据目录中，不提供记忆条目管理。</div>
              </div>
              <div class="def-v"><span class="set-mono">knowledge/ · projects/</span></div>
            </div>
            <div class="knowledge-dirs" data-testid="settings-knowledge-dirs">
              <div v-for="dir in KNOWLEDGE_DIRS" :key="dir.path" class="knowledge-dir">
                <code class="knowledge-dir-path">{{ dir.path }}</code>
                <span class="knowledge-dir-note">{{ dir.note }}</span>
              </div>
            </div>
            <div class="def-row">
              <div>
                <div class="def-k">日志级别</div>
                <div class="def-d">debug 仅排障时临时开启。</div>
              </div>
              <div class="def-v">
                <SelectInput
                  v-model="pendingLogLevel"
                  class="set-select"
                  data-testid="settings-loglevel"
                  aria-label="日志级别"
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
                <div class="def-d">平台托管的数据目录版本管理。</div>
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
            <div v-if="autoGit" class="autogit-status" data-testid="settings-autogit-status">
              <span class="autogit-status-k">自动 git 状态</span>
              <span class="autogit-status-v">
                {{ autoGit.initialized ? '已初始化' : '未初始化' }}<template v-if="autoGit.lastCommitAt"> · 最近提交 {{ formatShortTime(autoGit.lastCommitAt) }}</template><template v-if="autoGit.lastCommitMessage"> · {{ autoGit.lastCommitMessage }}</template>
              </span>
              <span v-if="autoGit.lastError" class="autogit-status-error">最近错误：{{ autoGit.lastError }}</span>
            </div>
            <p v-else-if="autoGitError" class="set-inline-error" role="alert" data-testid="settings-autogit-error">
              自动 git 状态读取失败：{{ autoGitError }}
              <button type="button" class="set-text-btn" :disabled="autoGitLoading" @click="refreshAutoGit">重试</button>
            </p>

            <div class="set-save-row">
              <Button
                size="sm"
                variant="solid"
                data-testid="settings-save"
                :disabled="!settingsDirty || settings.saving || !settings.settings"
                :loading="settings.saving"
                :on-click="saveSettings"
              >保存设置</Button>
              <span class="set-mono-sm" data-testid="settings-dirty-state">
                {{ settingsDirty ? '有未保存的修改' : '已与 config.toml 同步' }}
              </span>
            </div>
            <p v-if="saveError" class="set-inline-error" role="alert" data-testid="settings-save-error">
              保存失败：{{ saveError }}
              <button type="button" class="set-text-btn" :disabled="settings.saving" @click="saveSettings">重试</button>
            </p>
            <p v-else-if="saveMessage" class="set-inline-note" role="status" data-testid="settings-save-message">
              {{ saveMessage }}
            </p>
            <p v-if="settings.restartRequired" class="set-inline-note" data-testid="settings-restart-required">
              部分设置需要重启 hub 后生效。
            </p>
          </div>
        </section>

        <!-- 11 关于 -->
        <section id="set-about" class="set-section" data-testid="settings-section-about">
          <SectionHeader num="11" title="关于" />
          <div class="set-body">
            <div class="def-row">
              <div><div class="def-k">Agent Groups</div></div>
              <div class="def-v"><span class="set-mono-sm" data-testid="settings-about-version">{{ versionText }}</span></div>
            </div>
            <div class="def-row">
              <div><div class="def-k">API</div></div>
              <div class="def-v">
                <span class="set-mono-sm" data-testid="settings-about-api">
                  api {{ meta.meta?.apiVersion || 'v1' }} · db schema {{ meta.meta?.dbSchemaVersion ?? '—' }}
                </span>
              </div>
            </div>
            <div class="def-row">
              <div><div class="def-k">服务监听</div></div>
              <div class="def-v"><span class="set-mono-sm" data-testid="settings-about-server">{{ serverText }}</span></div>
            </div>
            <div class="def-row">
              <div><div class="def-k">开源协议</div></div>
              <div class="def-v"><span class="set-mono-sm">MIT</span></div>
            </div>
          </div>
        </section>
      </div>
    </SplitLayout>
  </section>
</template>

<style scoped>
.set-loading,
.set-empty {
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--muted);
  padding: var(--space-1) 0;
}
.set-inline-error {
  margin: var(--space-2) 0 0;
  font-size: 11px;
  line-height: 1.6;
  color: var(--red);
}
.set-inline-note {
  margin: var(--space-2) 0 0;
  font-size: 11px;
  line-height: 1.6;
  color: var(--muted);
}
.set-text-btn {
  border: 0;
  background: none;
  padding: 0;
  margin-left: var(--space-1);
  font-size: inherit;
  color: var(--copper-ink);
  text-decoration: underline;
  cursor: pointer;
}
.set-text-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.knowledge-dirs {
  display: grid;
  gap: var(--space-1-25);
  margin: 0 0 var(--space-2);
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet-2);
}
.knowledge-dir {
  display: flex;
  align-items: baseline;
  gap: var(--space-2-5);
  flex-wrap: wrap;
  min-width: 0;
}
.knowledge-dir-path {
  font-family: var(--mono);
  font-size: 10px;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}
.knowledge-dir-note {
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--muted);
}
.autogit-status {
  display: flex;
  align-items: baseline;
  gap: var(--space-1-5) var(--space-2-5);
  flex-wrap: wrap;
  margin: var(--space-1) 0 var(--space-2);
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet-2);
  font-size: 11px;
  line-height: 1.55;
  color: var(--ink-2);
}
.autogit-status-k {
  font-family: var(--mono);
  font-size: 8.5px;
  letter-spacing: 0.05em;
  text-transform: uppercase;
  color: var(--muted);
}
.autogit-status-error {
  flex-basis: 100%;
  color: var(--red);
}
.set-save-row {
  display: flex;
  align-items: center;
  gap: var(--space-2-5);
  flex-wrap: wrap;
  margin-top: var(--space-4);
}
@media (max-width: 720px) {
  .set-save-row .btn {
    min-height: 40px;
  }
  .set-inline-note,
  .set-inline-error {
    overflow-wrap: anywhere;
  }
}
</style>
