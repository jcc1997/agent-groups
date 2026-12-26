import { normalizeRuntimeId, runtimeDisplayName } from '../api/meta'
import type { RuntimeInfo } from '../api/types'

/* -------------------------------------------------------------------------- */
/* Settings sections (prototype IA, minus the mock "原型" section)             */
/* -------------------------------------------------------------------------- */

export type SettingsSectionId =
  | 'access'
  | 'cos'
  | 'nodes'
  | 'prompts'
  | 'skills'
  | 'appearance'
  | 'notifications'
  | 'data'

export interface SettingsSectionDef {
  id: SettingsSectionId
  anchor: string
  num: string
  /** Short label used by the directory. */
  label: string
  /** Section title (title case, no trailing descriptions). */
  title: string
}

export const SETTINGS_SECTIONS: readonly SettingsSectionDef[] = [
  { id: 'access', anchor: 'set-access', num: '01', label: '访问', title: '访问' },
  { id: 'cos', anchor: 'set-cos', num: '02', label: 'CoS', title: 'CoS' },
  { id: 'nodes', anchor: 'set-nodes', num: '03', label: '机器', title: '机器' },
  { id: 'prompts', anchor: 'set-prompts', num: '04', label: '提示词', title: '提示词' },
  { id: 'skills', anchor: 'set-skills', num: '05', label: 'Skills 仓库', title: 'Skills 仓库' },
  { id: 'appearance', anchor: 'set-appearance', num: '06', label: '外观', title: '外观 / 语言' },
  { id: 'notifications', anchor: 'set-notifications', num: '07', label: '通知', title: '通知' },
  { id: 'data', anchor: 'set-data', num: '08', label: '数据与关于', title: '数据与关于' },
] as const

/** Legacy `/settings/:section` slugs from the ten-section IA (and common aliases). */
const SETTINGS_SECTION_ALIASES: Readonly<Record<string, SettingsSectionId>> = {
  secretary: 'cos',
  machine: 'nodes',
  machines: 'nodes',
  'execution-nodes': 'nodes',
  execution_nodes: 'nodes',
  agents: 'nodes',
  prompt: 'prompts',
  template: 'prompts',
  templates: 'prompts',
  skill: 'skills',
  'skills-repo': 'skills',
  skills_repo: 'skills',
  skillsrepo: 'skills',
  'skill-repo': 'skills',
  theme: 'appearance',
  language: 'appearance',
  notification: 'notifications',
  about: 'data',
  'data-about': 'data',
  data_about: 'data',
}

/** Map an arbitrary `/settings/:section` segment to a real section (defaults to 01 访问). */
export function normalizeSettingsSection(raw?: string | null): SettingsSectionId {
  const value = String(raw ?? '')
    .trim()
    .toLowerCase()
    .replace(/^set-/, '')
  const found = SETTINGS_SECTIONS.find((section) => section.id === value)
  if (found) return found.id
  return SETTINGS_SECTION_ALIASES[value] ?? 'access'
}

export function settingsSectionDef(id: SettingsSectionId): SettingsSectionDef {
  return SETTINGS_SECTIONS.find((section) => section.id === id) ?? SETTINGS_SECTIONS[0]
}

/* -------------------------------------------------------------------------- */
/* Runtime / model helpers                                                     */
/* -------------------------------------------------------------------------- */

const RUNTIME_ALIASES: Record<string, string> = {
  dsh: 'dsh',
  codex: 'codex',
  claude: 'claude',
  'claude code': 'claude',
  'claude-code': 'claude',
  claudecode: 'claude',
  pi: 'pi',
  opencode: 'opencode',
  fake: 'fake',
  'fake (dev/e2e)': 'fake',
}

/**
 * Agents expose the runtime display name ("DSH", "Claude Code", …), while
 * config patches and creation calls take the runtime id ("dsh", "claude", …).
 */
export function settingsRuntimeId(value: string | undefined | null, runtimes: RuntimeInfo[] = []): string {
  const raw = String(value ?? '').trim()
  if (!raw) return ''
  const direct = runtimes.find((runtime) => runtime.id === raw || runtime.name === raw)
  if (direct) return direct.id
  return RUNTIME_ALIASES[raw.toLowerCase()] ?? normalizeRuntimeId(raw)
}

export function settingsRuntimeName(id: string, runtimes: RuntimeInfo[] = []): string {
  const known = runtimes.find((runtime) => runtime.id === id)
  return known?.name || runtimeDisplayName(id)
}

export function settingsRuntimeLabel(runtime: RuntimeInfo): string {
  return runtime.version ? `${runtime.name} · ${runtime.version}` : runtime.name
}

export function runtimeStateLabel(state: RuntimeInfo['state']): string {
  switch (state) {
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

/** Only DSH needs an explicit model/provider pair on v1 (other runtimes use CLI defaults). */
export function runtimeNeedsProvider(runtimeId: string): boolean {
  return runtimeId === 'dsh'
}

/* -------------------------------------------------------------------------- */
/* CoS helpers                                                                */
/* -------------------------------------------------------------------------- */

export const DEFAULT_COS_NAME = 'Old Humpy'

/**
 * Default skills assigned to a new CoS (prompt-v10): the five CoS role
 * defaults, matching backend `agents.DefaultCoSSkillIDs`. New CoS creation
 * selects every enabled one; missing/disabled defaults are warned about.
 */
export interface DefaultCosSkill {
  id: string
  name: string
}

export const DEFAULT_COS_SKILLS: readonly DefaultCosSkill[] = [
  { id: 'chat-requirements', name: '聊需求' },
  { id: 'kickoff-project', name: '立项开工' },
  { id: 'talk-to-leaders', name: '和 Leader 沟通' },
  { id: 'review-frame', name: '看 Frame 和验收' },
  { id: 'show-boss-page', name: '带 Boss 看页面' },
]
export const DEFAULT_COS_SKILL_IDS: readonly string[] = DEFAULT_COS_SKILLS.map((skill) => skill.id)
export const DEFAULT_COS_SKILLS_LABEL = DEFAULT_COS_SKILLS.map(
  (skill) => `${skill.name}（${skill.id}）`,
).join('、')

/**
 * Compatibility aliases for the pre-8 branch Onboarding.vue import:
 * the first default CoS skill. New code should use DEFAULT_COS_SKILLS/IDS.
 */
export const DEFAULT_COS_SKILL_ID = DEFAULT_COS_SKILL_IDS[0]
export const DEFAULT_COS_SKILL_NAME = DEFAULT_COS_SKILLS[0].name

export type CoSStatusKey = 'working' | 'idle' | 'stopped' | 'unresponsive' | 'unknown'

export interface CoSStatusMeta {
  key: CoSStatusKey
  label: string
  tone: 'ok' | 'idle' | 'bad' | 'muted'
}

/** One status label per cos, derived from the real agent status. */
export function cosStatusMeta(status: string | undefined, statusRaw?: string): CoSStatusMeta {
  const raw = String(statusRaw ?? '').toLowerCase()
  switch (String(status ?? '').toLowerCase()) {
    case 'busy':
      return { key: 'working', label: '工作中', tone: 'ok' }
    case 'starting':
      return { key: 'working', label: '启动中', tone: 'ok' }
    case 'stalled':
    case 'error':
    case 'unreplied':
      return { key: 'unresponsive', label: '无响应', tone: 'bad' }
    case 'idle':
      // `created` normalizes to idle upstream; it is not running yet.
      if (raw === 'created') return { key: 'stopped', label: '已停止', tone: 'muted' }
      return { key: 'idle', label: '随行', tone: 'idle' }
    case 'stopped':
    case 'offline':
    case 'sleeping':
      return { key: 'stopped', label: '已停止', tone: 'muted' }
    default:
      return { key: 'unknown', label: '状态未知', tone: 'muted' }
  }
}

export function cosIsRunning(meta: CoSStatusMeta): boolean {
  return meta.key === 'working' || meta.key === 'idle' || meta.key === 'unresponsive'
}

/* -------------------------------------------------------------------------- */
/* Knowledge directory notes (Settings → 数据)                                  */
/* -------------------------------------------------------------------------- */

export interface KnowledgeDirNote {
  path: string
  note: string
}

export const KNOWLEDGE_DIRS: readonly KnowledgeDirNote[] = [
  { path: 'knowledge/agents/<agentId>/', note: '各 agent 个人长期知识（CoS 也用它）' },
  { path: 'knowledge/boss/', note: 'boss 偏好（自由文档）' },
  { path: 'projects/<projectId>/knowledge/', note: '项目长期知识' },
  { path: 'projects/<projectId>/issues/<issueId>/board/', note: 'issue 白板页' },
] as const

/* -------------------------------------------------------------------------- */
/* Small formatters                                                            */
/* -------------------------------------------------------------------------- */

export function formatShortTime(value?: string): string {
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const pad = (part: number) => String(part).padStart(2, '0')
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

export function sameStringSet(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false
  const left = [...a].sort()
  const right = [...b].sort()
  return left.every((value, index) => value === right[index])
}

/* -------------------------------------------------------------------------- */
/* Browser notifications (real Notification API + local preference)            */
/* -------------------------------------------------------------------------- */

export type BrowserNotificationPermission = 'unsupported' | NotificationPermission

const NOTIFICATIONS_PREF_KEY = 'ag.notifications'

export function readNotificationPermission(): BrowserNotificationPermission {
  if (typeof Notification === 'undefined') return 'unsupported'
  return Notification.permission
}

export async function requestBrowserNotificationPermission(): Promise<BrowserNotificationPermission> {
  if (typeof Notification === 'undefined') return 'unsupported'
  if (Notification.permission === 'granted') return 'granted'
  try {
    return await Notification.requestPermission()
  } catch {
    return Notification.permission
  }
}

export function readNotificationsEnabled(): boolean {
  try {
    return localStorage.getItem(NOTIFICATIONS_PREF_KEY) !== 'off'
  } catch {
    return true
  }
}

export function writeNotificationsEnabled(enabled: boolean): void {
  try {
    localStorage.setItem(NOTIFICATIONS_PREF_KEY, enabled ? 'on' : 'off')
  } catch {
    // Private mode / storage disabled: the in-memory toggle still applies.
  }
}

/** Fire a real browser notification; returns false when unsupported or not granted. */
export function showBrowserNotification(
  title: string,
  options: { body?: string; tag?: string; onClick?: () => void } = {},
): boolean {
  if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return false
  if (!readNotificationsEnabled()) return false
  try {
    const notification = new Notification(title, { body: options.body, tag: options.tag })
    notification.onclick = () => {
      window.focus()
      options.onClick?.()
      notification.close()
    }
    return true
  } catch {
    return false
  }
}
