import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import SettingsPage from '../../src/components/SettingsPage.vue'
import CoSCreateDialog from '../../src/components/settings/CoSCreateDialog.vue'
import {
  SETTINGS_SECTIONS,
  cosDefaultsFromManifest,
  normalizeSettingsSection,
  settingsSectionDef,
} from '../../src/lib/settingsView'
import { normalizeCoSInfo } from '../../src/api/cos'
import type { SkillManifestEntry } from '../../src/api/skills'
import type { Agent, CoSInfo, MetaInfo, RuntimeInfo, Skill } from '../../src/api/types'

const mocks = vi.hoisted(() => ({
  getMeta: vi.fn(),
  listAgents: vi.fn(),
  listSites: vi.fn(),
  getCoS: vi.fn(),
  getSettings: vi.fn(),
  patchSettings: vi.fn(),
  getAutoGitStatus: vi.fn(),
  listSkills: vi.fn(),
  getSkillManifest: vi.fn(),
  listPersonaTemplates: vi.fn(),
  listNodes: vi.fn(),
  refreshNodeModels: vi.fn(),
  createCoS: vi.fn(),
  startAgent: vi.fn(),
  suggestAgentName: vi.fn(),
}))

vi.mock('../../src/api/meta', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/meta')>()
  return { ...actual, getMeta: mocks.getMeta }
})
vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return { ...actual, listAgents: mocks.listAgents, startAgent: mocks.startAgent, suggestAgentName: mocks.suggestAgentName }
})
vi.mock('../../src/api/sites', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/sites')>()
  return { ...actual, listSites: mocks.listSites }
})
vi.mock('../../src/api/cos', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/cos')>()
  return { ...actual, getCoS: mocks.getCoS, createCoS: mocks.createCoS }
})
vi.mock('../../src/api/settings', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/settings')>()
  return { ...actual, getSettings: mocks.getSettings, patchSettings: mocks.patchSettings }
})
vi.mock('../../src/api/autogit', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/autogit')>()
  return { ...actual, getAutoGitStatus: mocks.getAutoGitStatus }
})
vi.mock('../../src/api/skills', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/skills')>()
  return { ...actual, listSkills: mocks.listSkills, getSkillManifest: mocks.getSkillManifest }
})
vi.mock('../../src/api/personaTemplates', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/personaTemplates')>()
  return { ...actual, listPersonaTemplates: mocks.listPersonaTemplates }
})
vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return { ...actual, listNodes: mocks.listNodes, refreshNodeModels: mocks.refreshNodeModels }
})

const RUNTIMES: RuntimeInfo[] = [
  { id: 'opencode', name: 'OpenCode', state: 'ready', stateRaw: 'ready', models: [] },
]

function skillFixture(id: string, name: string, enabled = true): Skill {
  return {
    id,
    slug: id,
    name,
    description: `${name} 的说明`,
    body: '',
    createdBy: 'platform',
    createdByKind: 'platform',
    defaultSelected: false,
    enabled,
  }
}

const COS_SKILLS: Skill[] = [
  skillFixture('chat-requirements', '聊需求'),
  skillFixture('kickoff-project', '立项开工'),
  skillFixture('talk-to-leaders', '和 Leader 沟通'),
  skillFixture('review-frame', '看 Frame 和验收'),
  skillFixture('show-boss-page', '带 Boss 看页面'),
]

/**
 * Backend manifest fixture (`GET /api/v1/skills/manifest`): the single source
 * for built-in titles/default roles. Includes non-CoS roles to prove the UI
 * filters `defaultRoles` to `cos` instead of using every entry.
 */
const COS_SKILL_MANIFEST: SkillManifestEntry[] = [
  { id: 'chat-requirements', title: '聊需求', description: '聊需求 的说明', defaultRoles: ['cos'], order: 1 },
  { id: 'kickoff-project', title: '立项开工', description: '立项开工 的说明', defaultRoles: ['cos'], order: 2 },
  { id: 'talk-to-leaders', title: '和 Leader 沟通', description: '和 Leader 沟通 的说明', defaultRoles: ['cos'], order: 3 },
  { id: 'review-frame', title: '看 Frame 和验收', description: '看 Frame 和验收 的说明', defaultRoles: ['cos'], order: 4 },
  { id: 'show-boss-page', title: '带 Boss 看页面', description: '带 Boss 看页面 的说明', defaultRoles: ['cos'], order: 5 },
  { id: 'lead-niuma', title: '带 Niuma', description: 'Leader 默认', defaultRoles: ['leader'], order: 6 },
  { id: 'task-execution', title: '做 task', description: 'Niuma 默认', defaultRoles: ['niuma'], order: 7 },
]

/** CoS defaults derived from the manifest fixture, in manifest order. */
function cosDefaults(manifest: SkillManifestEntry[] = COS_SKILL_MANIFEST) {
  return cosDefaultsFromManifest(manifest)
}

const COS_DEFAULT_IDS = cosDefaults().map((skill) => skill.id)

const PROMPT_DEFAULTS: NonNullable<MetaInfo['promptDefaults']> = {
  commonPrompt: '共同提示词正文',
  cosPrompt: 'CoS 角色提示词正文',
  leaderPrompt: 'Leader 角色提示词正文',
  niumaPrompt: 'Niuma 角色提示词正文',
  platformIntro: '共同提示词正文',
  collaborationWorkflow: '共同提示词正文',
  hardRules: '硬规则正文',
  defaultCoSPersona: '默认 CoS 人格',
  defaultNiumaPersona: '默认 Niuma 人格',
  defaultLeaderTemplateId: 'leader-design-veteran',
  promptVersion: 'prompt-v10',
}

function metaFixture(
  promptDefaults: MetaInfo['promptDefaults'] = PROMPT_DEFAULTS,
): MetaInfo {
  return {
    version: '1.2.3',
    apiVersion: 'v1',
    dbSchemaVersion: 100,
    dataDir: '/data',
    logDir: '/data/logs',
    logs: { hub: '/data/logs/hub.log' },
    publicUrl: 'http://hub.test',
    runtimes: RUNTIMES,
    promptDefaults,
  }
}

function cosFixture(workspace?: string): CoSInfo {
  return {
    agent: {
      id: 'cos-1',
      name: 'Old Humpy',
      role: 'cos',
      runtime: 'OpenCode',
      model: 'gpt-x',
      status: 'idle',
      statusRaw: 'idle',
      nodeId: 'node-a',
      ...(workspace ? { workspace } : {}),
      effectiveConfig: { runtime: 'opencode', model: 'gpt-x' },
    },
    config: { runtime: 'opencode', model: 'gpt-x', provider: 'opencode' },
    effectiveConfig: { runtime: 'opencode', model: 'gpt-x' },
    prompt: 'CoS 人格正文',
    skills: ['chat-requirements', 'kickoff-project', 'talk-to-leaders', 'review-frame', 'show-boss-page'],
    currentRoomId: 'room-boss',
    currentRoom: { id: 'room-boss', kind: 'boss', title: 'Boss 房' },
    roomId: 'room-boss',
    unreadCount: 0,
  }
}

let scrolledIds: string[] = []

async function mountSettings(
  section?: string,
  options: {
    workspace?: string
    skills?: Skill[]
    manifest?: SkillManifestEntry[] | null
    promptDefaults?: MetaInfo['promptDefaults']
    agents?: Agent[]
  } = {},
) {
  const pinia = createPinia()
  setActivePinia(pinia)
  mocks.getMeta.mockResolvedValue(
    options.promptDefaults === undefined ? metaFixture() : metaFixture(options.promptDefaults),
  )
  mocks.listAgents.mockResolvedValue(options.agents ?? [])
  mocks.listSites.mockResolvedValue([])
  mocks.getCoS.mockResolvedValue(cosFixture(options.workspace))
  mocks.getSettings.mockResolvedValue({
    server: { host: '127.0.0.1', port: 4517 },
    obs: { enabled: true, logLevel: 'info', retentionDays: 7, maxTotalMB: 500 },
    mcp: { toolTimeoutMs: 30000 },
    autogit: { enabled: true, debounceMs: 5000 },
    onboarding: { completed: true },
  })
  mocks.getAutoGitStatus.mockResolvedValue({
    enabled: true,
    initialized: true,
    lastCommitAt: '2026-12-25T10:00:00Z',
    lastCommitMessage: 'init',
  })
  mocks.listSkills.mockResolvedValue(options.skills ?? COS_SKILLS)
  if (options.manifest === null) {
    mocks.getSkillManifest.mockRejectedValue(new Error('manifest unavailable'))
  } else {
    mocks.getSkillManifest.mockResolvedValue(options.manifest ?? COS_SKILL_MANIFEST)
  }
  mocks.listPersonaTemplates.mockResolvedValue([])
  mocks.listNodes.mockResolvedValue([])
  mocks.refreshNodeModels.mockResolvedValue(undefined)
  const onNavigate = vi.fn()
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/settings/:section?', name: 'settings', component: { template: '<div />' } },
      { path: '/rooms', name: 'leaders', component: { template: '<div />' } },
    ],
  })
  await router.push(section ? `/settings/${section}` : '/settings')
  await router.isReady()
  const wrapper = mount(SettingsPage, {
    props: {
      route: { name: 'settings', section },
      mobile: false,
      onNavigate,
    },
    global: { plugins: [pinia, router] },
    attachTo: document.body,
  })
  await flushPromises()
  await nextTick()
  await flushPromises()
  return { wrapper, onNavigate, pinia }
}

beforeEach(() => {
  vi.clearAllMocks()
  scrolledIds = []
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
    configurable: true,
    writable: true,
    value: vi.fn(function (this: HTMLElement) {
      scrolledIds.push(this.id)
    }),
  })
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    callback(0)
    return 1
  })
  vi.stubGlobal('cancelAnimationFrame', () => {})
})

describe('Settings 八节定义与旧 slug 兼容', () => {
  it('exactly eight sections in order with 01–08 numbers and stable ids/anchors', () => {
    expect(SETTINGS_SECTIONS.map((section) => section.id)).toEqual([
      'access',
      'cos',
      'nodes',
      'prompts',
      'skills',
      'appearance',
      'notifications',
      'data',
    ])
    expect(SETTINGS_SECTIONS.map((section) => section.num)).toEqual([
      '01', '02', '03', '04', '05', '06', '07', '08',
    ])
    expect(SETTINGS_SECTIONS.map((section) => section.anchor)).toEqual([
      'set-access',
      'set-cos',
      'set-nodes',
      'set-prompts',
      'set-skills',
      'set-appearance',
      'set-notifications',
      'set-data',
    ])
    expect(settingsSectionDef('nodes')).toMatchObject({ num: '03', label: '节点', title: '节点' })
    expect(settingsSectionDef('data')).toMatchObject({ num: '08', label: '数据与关于', title: '数据与关于' })
    expect(SETTINGS_SECTIONS.some((section) => (section.id as string) === 'agents')).toBe(false)
    expect(SETTINGS_SECTIONS.some((section) => (section.id as string) === 'about')).toBe(false)
  })

  it('maps legacy slugs to new sections and falls back to access', () => {
    expect(normalizeSettingsSection('about')).toBe('data')
    expect(normalizeSettingsSection('data-about')).toBe('data')
    expect(normalizeSettingsSection('agents')).toBe('nodes')
    expect(normalizeSettingsSection('nodes')).toBe('nodes')
    expect(normalizeSettingsSection('machines')).toBe('nodes')
    expect(normalizeSettingsSection('skills-repo')).toBe('skills')
    expect(normalizeSettingsSection('skill')).toBe('skills')
    expect(normalizeSettingsSection('secretary')).toBe('cos')
    expect(normalizeSettingsSection('set-data')).toBe('data')
    expect(normalizeSettingsSection('unknown-slug')).toBe('access')
  })
})

describe('SettingsPage 八节目录与直达', () => {
  it.each(['access', 'cos', 'nodes', 'prompts', 'skills', 'appearance', 'notifications', 'data'])(
    'direct /settings/%s highlights its directory item and renders its section',
    async (id) => {
      const { wrapper } = await mountSettings(id)
      const links = wrapper.findAll('[data-testid^="settings-link-"]')
      expect(links).toHaveLength(8)
      expect(wrapper.get(`[data-testid="settings-link-${id}"]`).attributes('aria-current')).toBe('true')
      expect(wrapper.find(`[data-testid="settings-section-${id}"]`).exists()).toBe(true)
      expect(wrapper.find('[data-testid="settings-section-agents"]').exists()).toBe(false)
      expect(wrapper.find('[data-testid="settings-section-about"]').exists()).toBe(false)
      expect(scrolledIds).toContain(`set-${id}`)
    },
  )

  it('legacy /settings/about lands on data and /settings/agents lands on nodes', async () => {
    const about = await mountSettings('about')
    expect(about.wrapper.get('[data-testid="settings-link-data"]').attributes('aria-current')).toBe('true')
    expect(about.wrapper.find('[data-testid="settings-section-data"]').exists()).toBe(true)

    const agents = await mountSettings('agents')
    expect(agents.wrapper.get('[data-testid="settings-link-nodes"]').attributes('aria-current')).toBe('true')
    expect(agents.wrapper.find('[data-testid="settings-section-nodes"]').exists()).toBe(true)
  })

  it('renders directory order and sections 03/04/05/06/07 with new numbering', async () => {
    const { wrapper } = await mountSettings('data')
    const navLabels = wrapper.findAll('[data-testid^="settings-link-"]').map((link) => link.text().replace(/\s+/g, ' ').trim())
    expect(navLabels).toEqual([
      '01访问',
      '02CoS',
      '03节点',
      '04提示词',
      '05Skills 仓库',
      '06外观',
      '07通知',
      '08数据与关于',
    ])
    expect(wrapper.get('[data-testid="settings-section-nodes"]').text()).toContain('03')
    expect(wrapper.get('[data-testid="settings-section-prompts"]').text()).toContain('04')
    expect(wrapper.get('[data-testid="settings-section-skills"]').text()).toContain('05')
    expect(wrapper.get('[data-testid="settings-section-appearance"]').text()).toContain('06')
    expect(wrapper.get('[data-testid="settings-section-notifications"]').text()).toContain('07')
    expect(wrapper.get('[data-testid="settings-section-data"]').text()).toContain('08')
  })
})

describe('Settings 数据 + 关于合并节', () => {
  it('keeps all data settings and about info in one section', async () => {
    const { wrapper } = await mountSettings('data')
    const data = wrapper.get('[data-testid="settings-section-data"]')
    expect(data.get('[data-testid="settings-data-dir"]').text()).toBe('/data')
    expect(data.get('[data-testid="settings-log-dir"]').text()).toBe('/data/logs')
    expect(data.get('[data-testid="settings-log-file"]').text()).toBe('/data/logs/hub.log')
    expect(data.find('[data-testid="settings-knowledge-dirs"]').exists()).toBe(true)
    expect(data.find('[data-testid="settings-loglevel"]').exists()).toBe(true)
    expect(data.find('[data-testid="settings-autogit"]').exists()).toBe(true)
    expect(data.get('[data-testid="settings-autogit-status"]').text()).toContain('已初始化')
    expect(data.find('[data-testid="settings-save"]').exists()).toBe(true)

    expect(data.find('[data-testid="settings-about"]').exists()).toBe(true)
    expect(data.get('[data-testid="settings-about-version"]').text()).toBe('v1.2.3')
    expect(data.get('[data-testid="settings-about-api"]').text()).toContain('api v1')
    expect(data.get('[data-testid="settings-about-api"]').text()).toContain('db schema 100')
    expect(data.get('[data-testid="settings-about-server"]').text()).toBe('127.0.0.1:4517')
    expect(data.text()).toContain('MIT')
    expect(wrapper.find('[data-testid="settings-section-about"]').exists()).toBe(false)
  })
})

describe('Settings 共享设计规范（settings-shell）', () => {
  it('uses the shared shell with no extra directory title and collapsible prompt layers', async () => {
    const { wrapper } = await mountSettings('prompts')
    const root = wrapper.get('[data-testid="settings-panel"]')
    expect(root.classes()).toContain('settings-shell')
    expect(root.classes()).toContain('settings-page')
    const index = wrapper.get('.settings-index')
    expect(index.attributes('role')).toBe('navigation')
    // 068: drop the redundant small "设置" label above the directory.
    expect(index.find('.nav-label').exists()).toBe(false)
    expect(index.find('.settings-index-title').exists()).toBe(false)
    // 078: fixed prompt layers are native details, collapsed by default.
    for (const id of ['prompt-layer-common', 'prompt-layer-role', 'prompt-layer-hardrules']) {
      const layer = wrapper.get(`[data-testid="${id}"]`)
      expect(layer.element.tagName).toBe('DETAILS')
      expect(layer.classes()).toContain('ui-collapse')
      expect(layer.attributes('open')).toBeUndefined()
      expect(layer.find('summary').exists()).toBe(true)
    }
    const common = wrapper.get('[data-testid="prompt-layer-common"]')
    expect(common.text()).toContain('共同提示词正文')
    ;(common.element as HTMLDetailsElement).open = true
    expect(common.attributes('open')).toBeDefined()
    const fixed = wrapper.get('[data-testid="prompt-fixed-layers"]')
    expect(fixed.classes()).toContain('ui-card')
  })

  it('233: settings page shares the page measure so title and directory align left', () => {
    const css = readFileSync(resolve(__dirname, '../../src/styles/settings.css'), 'utf8')
    // A narrower max-width cap re-centred the 1000px shell, pushing the page
    // title and directory off the far-left line used by Projects/Rooms.
    expect(css).not.toContain('.settings-shell.settings-page { max-width: 1000px; }')
    expect(css).toMatch(/\.settings-shell\.settings-page\s*\{\s*max-width:\s*var\(--layout-content-max\);/)
    // The directory column starts on the page's left line (no extra left inset).
    const indexRule = css.slice(css.indexOf('.settings-shell .ui-split__index {'), css.indexOf('.settings-shell .settings-content {'))
    expect(indexRule).not.toMatch(/(?:margin-left|padding-left):/)
  })
})

describe('Settings 提示词节：prompt-v10 固定层', () => {
  it('renders common prompt, the three role prompts and hard rules without duplicating the common prompt', async () => {
    const { wrapper } = await mountSettings('prompts')
    const fixed = wrapper.get('[data-testid="prompt-fixed-layers"]')
    expect(fixed.get('[data-testid="prompt-layer-version"]').text()).toBe('prompt-v10')
    expect(fixed.get('[data-testid="prompt-layer-common"]').text()).toContain('共同提示词')
    expect(fixed.get('[data-testid="prompt-layer-common"]').text()).toContain('共同提示词正文')
    expect(fixed.get('[data-testid="prompt-layer-role"]').text()).toContain('角色提示词')
    expect(fixed.get('[data-testid="prompt-layer-role-cos"]').text()).toContain('CoS 角色提示词正文')
    expect(fixed.get('[data-testid="prompt-layer-role-leader"]').text()).toContain('Leader 角色提示词正文')
    expect(fixed.get('[data-testid="prompt-layer-role-niuma"]').text()).toContain('Niuma 角色提示词正文')
    expect(fixed.get('[data-testid="prompt-layer-hardrules"]').text()).toContain('硬规则正文')
    expect(fixed.text().split('共同提示词正文').length - 1).toBe(1)
    expect(fixed.text()).not.toContain('平台介绍')
    expect(fixed.text()).not.toContain('协作流程')
    expect(fixed.text()).toContain('共同提示词 → 角色提示词 → 人格 → Skills → 硬规则')
    expect(fixed.find('textarea, input, select, [contenteditable="true"]').exists()).toBe(false)
  })

  it('keeps rendering legacy promptDefaults fixtures without repeating the old common aliases', async () => {
    const { wrapper } = await mountSettings('prompts', {
      promptDefaults: {
        platformIntro: '旧平台介绍',
        collaborationWorkflow: '旧协作流程',
        hardRules: '旧硬规则',
        promptVersion: 'prompt-v9',
      },
    })
    const fixed = wrapper.get('[data-testid="prompt-fixed-layers"]')
    expect(fixed.get('[data-testid="prompt-layer-version"]').text()).toBe('prompt-v9')
    expect(fixed.get('[data-testid="prompt-layer-common"]').text()).toContain('旧平台介绍')
    expect(fixed.find('[data-testid="prompt-layer-role-cos"]').exists()).toBe(false)
    expect(fixed.text().split('旧平台介绍').length - 1).toBe(1)
    expect(fixed.text()).not.toContain('旧协作流程')
    expect(fixed.get('[data-testid="prompt-layer-hardrules"]').text()).toContain('旧硬规则')
  })

  it('opens a leader config at the /agents/{agent} route from the apply-template picker', async () => {
    const leader: Agent = {
      id: 'leader 1',
      name: 'Leader One',
      role: 'leader',
      runtime: 'OpenCode',
      status: 'idle',
      statusRaw: 'idle',
    }
    const { wrapper, onNavigate } = await mountSettings('prompts', { agents: [leader] })
    expect(onNavigate).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="prompt-template-apply-leader-select"]').setValue('leader 1')
    await nextTick()
    await wrapper.get('[data-testid="prompt-template-apply-open"]').trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/agents/leader%201')
    expect(onNavigate).not.toHaveBeenCalledWith(expect.stringContaining('/leaders/'))
  })
})

describe('Settings CoS 节：字段与自己的空间', () => {
  it('normalizes top-level workspace/workspaceDir from the CoS API', () => {
    expect(normalizeCoSInfo({ agent: { id: 'cos-1', role: 'cos' }, workspaceDir: '/w/cos' }).agent.workspace).toBe('/w/cos')
    expect(normalizeCoSInfo({ agent: { id: 'cos-1', role: 'cos' }, workspace: '/w/agent' }).agent.workspace).toBe('/w/agent')
  })

  it('shows name/runtime/model/prompt/skill and workspace path when reported', async () => {
    const { wrapper } = await mountSettings('cos', { workspace: '/workspace/cos-1' })
    const cos = wrapper.get('[data-testid="settings-section-cos"]')
    expect((cos.get('[data-testid="cos-name"]').element as HTMLInputElement).value).toBe('Old Humpy')
    expect((cos.get('[data-testid="cos-runtime"]').element as HTMLSelectElement).value).toBe('opencode')
    expect((cos.get('[data-testid="cos-model"]').element as HTMLInputElement).value).toBe('gpt-x')
    expect((cos.get('[data-testid="cos-prompt"]').element as HTMLTextAreaElement).value).toBe('CoS 人格正文')
    for (const id of COS_DEFAULT_IDS) {
      expect((cos.get(`[data-testid="cos-skill-${id}"]`).element as HTMLInputElement).checked).toBe(true)
    }
    expect(cos.find('[data-testid="cos-default-skill-warning"]').exists()).toBe(false)
    const saveHints = cos.findAll('.cos-save-hint').map((node) => node.text())
    expect(saveHints.some((text) => text.includes('下一条消息自动生效'))).toBe(true)
    for (const text of saveHints) expect(text).not.toMatch(/下次启动|停止 → 启动/)
    // 072: the role note calls the CoS Chief of Staff, never 助理 / 文书.
    expect(cos.text()).toContain('Chief of Staff 定位')
    expect(cos.text()).not.toContain('助理 / 文书')

    expect(cos.find('[data-testid="cos-space"]').exists()).toBe(true)
    expect(cos.get('[data-testid="cos-space"] h3').text()).toBe('知识空间与执行节点')
    expect(cos.get('[data-testid="cos-space"]').text()).not.toContain('它自己的空间')
    expect(cos.get('[data-testid="cos-workspace"]').text()).toBe('/workspace/cos-1')
    expect(cos.get('[data-testid="cos-knowledge"]').text()).toBe('knowledge/agents/cos-1/')
    expect(cos.get('[data-testid="cos-space-node"]').text()).toBe('node-a')
    // 021: each fact once — no status tag, site chip or "current room" row.
    expect(cos.find('[data-testid="cos-status"]').exists()).toBe(false)
    expect(cos.find('[data-testid="cos-site"]').exists()).toBe(false)
    expect(cos.find('[data-testid="cos-space-room"]').exists()).toBe(false)
    expect(cos.get('[data-testid="cos-space"]').text()).not.toContain('当前房间')
    expect(cos.get('[data-testid="cos-space"]').text()).not.toContain('Boss 房')
    expect(cos.get('[data-testid="cos-space"]').text()).not.toContain('Boss 与 CoS')
    expect(cos.find('[data-testid="cos-workspace-note"]').exists()).toBe(false)
  })

  it('shows common + CoS role prompts once, falling back to legacy aliases without duplication', async () => {
    const { wrapper } = await mountSettings('cos')
    const cos = wrapper.get('[data-testid="settings-section-cos"]')
    expect(cos.get('[data-testid="cos-fixed-common"]').text()).toBe('共同提示词正文')
    expect(cos.get('[data-testid="cos-fixed-role"]').text()).toBe('CoS 角色提示词正文')
    expect(cos.get('[data-testid="cos-fixed-hardrules"]').text()).toBe('硬规则正文')
    expect(cos.text().split('共同提示词正文').length - 1).toBe(1)
    expect(cos.text()).not.toContain('平台介绍、协作流程')

    const legacy = await mountSettings('cos', {
      promptDefaults: {
        platformIntro: '旧平台介绍',
        collaborationWorkflow: '旧协作流程',
        hardRules: '旧硬规则',
      },
    })
    const legacyCos = legacy.wrapper.get('[data-testid="settings-section-cos"]')
    expect(legacyCos.get('[data-testid="cos-fixed-common"]').text()).toBe('旧平台介绍')
    expect(legacyCos.find('[data-testid="cos-fixed-role"]').exists()).toBe(false)
    expect(legacyCos.text().split('旧平台介绍').length - 1).toBe(1)
    expect(legacyCos.text()).not.toContain('旧协作流程')
  })

  it('hides the workspace row and technical note when workspace is not reported', async () => {
    const { wrapper } = await mountSettings('cos')
    const cos = wrapper.get('[data-testid="settings-section-cos"]')
    const space = cos.get('[data-testid="cos-space"]')
    expect(space.get('h3').text()).toBe('知识空间与执行节点')
    expect(space.text()).not.toContain('它自己的空间')
    expect(space.text()).not.toContain('工作空间')
    expect(cos.find('[data-testid="cos-workspace"]').exists()).toBe(false)
    expect(cos.find('[data-testid="cos-workspace-note"]').exists()).toBe(false)
    expect(space.text()).not.toContain('workspaceDir')
    expect(cos.get('[data-testid="cos-knowledge"]').text()).toBe('knowledge/agents/cos-1/')
    expect(cos.get('[data-testid="cos-space-node"]').text()).toBe('node-a')
  })
})

describe('CoS 默认 5 个 skill', () => {
  it('derives the five CoS default skills from the backend manifest (defaultRoles=cos, manifest order)', () => {
    const defaults = cosDefaults()
    expect(defaults.map((skill) => skill.id)).toEqual([
      'chat-requirements',
      'kickoff-project',
      'talk-to-leaders',
      'review-frame',
      'show-boss-page',
    ])
    expect(defaults.map((skill) => skill.name)).toEqual([
      '聊需求',
      '立项开工',
      '和 Leader 沟通',
      '看 Frame 和验收',
      '带 Boss 看页面',
    ])
    // Non-CoS manifest entries (leader/niuma defaults) are excluded.
    expect(defaults.map((skill) => skill.id)).not.toContain('lead-niuma')
    expect(defaults.map((skill) => skill.id)).not.toContain('task-execution')
  })

  it('uses manifest titles and order, not a local hardcoded list', async () => {
    const customManifest: SkillManifestEntry[] = [
      { id: 'review-frame', title: '新名字：验收', description: '', defaultRoles: ['cos'], order: 1 },
      { id: 'chat-requirements', title: '聊需求', description: '', defaultRoles: ['cos'], order: 2 },
      { id: 'lead-niuma', title: 'Leader 专属', description: '', defaultRoles: ['leader'], order: 3 },
    ]
    expect(cosDefaults(customManifest)).toEqual([
      { id: 'review-frame', name: '新名字：验收' },
      { id: 'chat-requirements', name: '聊需求' },
    ])
    const { wrapper } = await mountSettings('cos', {
      manifest: customManifest,
      skills: [skillFixture('review-frame', '新名字：验收', false), skillFixture('chat-requirements', '聊需求')],
    })
    const warning = wrapper.get('[data-testid="cos-default-skill-warning"]')
    expect(warning.text()).toContain('2 个 CoS 默认 skill')
    expect(warning.text()).toContain('新名字：验收（review-frame）')
    expect(warning.text()).toContain('聊需求（chat-requirements）')
    expect(warning.text()).not.toContain('Leader 专属')
  })

  it('shows an error and no hardcoded fallback names when the manifest fails to load', async () => {
    const { wrapper } = await mountSettings('cos', { manifest: null })
    const cos = wrapper.get('[data-testid="settings-section-cos"]')
    expect(cos.find('[data-testid="cos-default-skill-error"]').exists()).toBe(true)
    expect(cos.find('[data-testid="cos-default-skill-warning"]').exists()).toBe(false)
    // No manifest-derived `name（id）` label is fabricated locally.
    expect(cos.text()).not.toContain('带 Boss 看页面（show-boss-page）')
  })

  it('CoSSection warns when any one of the five default skills is not enabled', async () => {
    const { wrapper } = await mountSettings('cos', {
      skills: COS_SKILLS.map((skill) => (skill.id === 'review-frame' ? { ...skill, enabled: false } : skill)),
    })
    const cos = wrapper.get('[data-testid="settings-section-cos"]')
    const warning = cos.get('[data-testid="cos-default-skill-warning"]')
    for (const skill of cosDefaults()) {
      expect(warning.text()).toContain(skill.name)
      expect(warning.text()).toContain(skill.id)
    }
    expect(warning.text()).toContain('5 个 CoS 默认 skill')
    expect(warning.text()).toContain('下一轮不再注入')
    expect(warning.text()).not.toContain('下次启动')
  })

  async function mountCreateDialog(
    skillsFixture: Skill[] = COS_SKILLS,
    promptDefaults: MetaInfo['promptDefaults'] = PROMPT_DEFAULTS,
    manifest: SkillManifestEntry[] | null = COS_SKILL_MANIFEST,
  ) {
    const pinia = createPinia()
    setActivePinia(pinia)
    mocks.getMeta.mockResolvedValue(metaFixture(promptDefaults))
    mocks.listAgents.mockResolvedValue([])
    mocks.listSkills.mockResolvedValue(skillsFixture)
    if (manifest === null) {
      mocks.getSkillManifest.mockRejectedValue(new Error('manifest unavailable'))
    } else {
      mocks.getSkillManifest.mockResolvedValue(manifest)
    }
    mocks.getCoS.mockResolvedValue(cosFixture())
    mocks.createCoS.mockResolvedValue({ agent: cosFixture().agent, token: 'tok', roomId: 'room-boss' })
    mocks.startAgent.mockResolvedValue(cosFixture().agent)
    const wrapper = mount(CoSCreateDialog, {
      props: { onClose: vi.fn(), onNavigate: vi.fn() },
      global: { plugins: [pinia] },
      attachTo: document.body,
    })
    await flushPromises()
    await nextTick()
    await flushPromises()
    return wrapper
  }

  it('CoSCreateDialog selects and submits all five enabled default skills', async () => {
    const wrapper = await mountCreateDialog()
    expect(wrapper.get('label[for="cos-create-prompt"]').text()).toBe('Persona')
    expect(wrapper.get('[data-testid="cos-create-prompt"]').attributes('aria-label')).toBe('Persona')
    expect(wrapper.text()).toContain('Chief of Staff 定位')
    expect(wrapper.text()).not.toContain('助理 / 文书')
    for (const id of COS_DEFAULT_IDS) {
      expect((wrapper.get(`[data-testid="cos-create-skill-${id}"]`).element as HTMLInputElement).checked).toBe(true)
    }
    expect(wrapper.find('[data-testid="cos-create-default-skill-warning"]').exists()).toBe(false)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.createCoS.mock.calls[0][0].skills).toEqual([...COS_DEFAULT_IDS])
    wrapper.unmount()
  })

  it('CoSCreateDialog shows common + CoS role prompts once and warns on missing/disabled default skills', async () => {
    const ok = await mountCreateDialog()
    expect(ok.get('[data-testid="cos-create-fixed-common"]').text()).toBe('共同提示词正文')
    expect(ok.get('[data-testid="cos-create-fixed-role"]').text()).toBe('CoS 角色提示词正文')
    expect(ok.get('[data-testid="cos-create-fixed-hardrules"]').text()).toBe('硬规则正文')
    expect(ok.text().split('共同提示词正文').length - 1).toBe(1)
    ok.unmount()

    const legacy = await mountCreateDialog(COS_SKILLS, {
      platformIntro: '旧平台介绍',
      collaborationWorkflow: '旧协作流程',
      hardRules: '旧硬规则',
    })
    expect(legacy.get('[data-testid="cos-create-fixed-common"]').text()).toBe('旧平台介绍')
    expect(legacy.find('[data-testid="cos-create-fixed-role"]').exists()).toBe(false)
    expect(legacy.text().split('旧平台介绍').length - 1).toBe(1)
    legacy.unmount()
  })

  it('CoSCreateDialog warns on missing/disabled default skills and only preselects enabled ones', async () => {
    const skillsFixture = COS_SKILLS.filter((skill) => skill.id !== 'kickoff-project').map((skill) =>
      skill.id === 'show-boss-page' ? { ...skill, enabled: false } : skill,
    )
    const wrapper = await mountCreateDialog(skillsFixture)
    const warning = wrapper.get('[data-testid="cos-create-default-skill-warning"]')
    for (const skill of cosDefaults()) {
      expect(warning.text()).toContain(skill.name)
      expect(warning.text()).toContain(skill.id)
    }
    expect(warning.text()).toContain('5 个 CoS 默认 skill')

    expect((wrapper.get('[data-testid="cos-create-skill-chat-requirements"]').element as HTMLInputElement).checked).toBe(true)
    expect(wrapper.find('[data-testid="cos-create-skill-kickoff-project"]').exists()).toBe(false)
    expect((wrapper.get('[data-testid="cos-create-skill-show-boss-page"]').element as HTMLInputElement).checked).toBe(false)
    expect((wrapper.get('[data-testid="cos-create-skill-show-boss-page"]').element as HTMLInputElement).disabled).toBe(true)
    expect((wrapper.get('[data-testid="cos-create-skill-review-frame"]').element as HTMLInputElement).checked).toBe(true)

    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.createCoS.mock.calls[0][0].skills).toEqual([
      'chat-requirements',
      'talk-to-leaders',
      'review-frame',
    ])
    wrapper.unmount()
  })

  it('CoSCreateDialog preselects the manifest CoS defaults (order from manifest) and skips non-CoS roles', async () => {
    const customManifest: SkillManifestEntry[] = [
      { id: 'review-frame', title: '看 Frame 和验收', description: '', defaultRoles: ['cos'], order: 1 },
      { id: 'chat-requirements', title: '聊需求', description: '', defaultRoles: ['cos'], order: 2 },
      { id: 'lead-niuma', title: 'Leader 专属', description: '', defaultRoles: ['leader'], order: 3 },
    ]
    const wrapper = await mountCreateDialog(COS_SKILLS, PROMPT_DEFAULTS, customManifest)
    expect((wrapper.get('[data-testid="cos-create-skill-review-frame"]').element as HTMLInputElement).checked).toBe(true)
    expect((wrapper.get('[data-testid="cos-create-skill-chat-requirements"]').element as HTMLInputElement).checked).toBe(true)
    for (const id of ['kickoff-project', 'talk-to-leaders', 'show-boss-page']) {
      expect((wrapper.get(`[data-testid="cos-create-skill-${id}"]`).element as HTMLInputElement).checked).toBe(false)
    }
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.createCoS.mock.calls[0][0].skills).toEqual(['review-frame', 'chat-requirements'])
    wrapper.unmount()
  })

  it('CoSCreateDialog shows a manifest error (no hardcoded fallback) when the manifest fails to load', async () => {
    const wrapper = await mountCreateDialog(COS_SKILLS, PROMPT_DEFAULTS, null)
    expect(wrapper.find('[data-testid="cos-create-default-skill-error"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="cos-create-default-skill-warning"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('带 Boss 看页面（show-boss-page）')
    wrapper.unmount()
  })

  it('CoSCreateDialog enters the boss room via /rooms and opens CoS Chat', async () => {
    const { useCosChatStore } = await import('../../src/stores/cosChat')
    const pinia = createPinia()
    setActivePinia(pinia)
    mocks.getMeta.mockResolvedValue(metaFixture(PROMPT_DEFAULTS))
    mocks.listAgents.mockResolvedValue([])
    mocks.listSkills.mockResolvedValue(COS_SKILLS)
    mocks.getSkillManifest.mockResolvedValue(COS_SKILL_MANIFEST)
    mocks.getCoS.mockResolvedValue(cosFixture())
    mocks.createCoS.mockResolvedValue({ agent: cosFixture().agent, token: 'tok', roomId: 'room-boss' })
    mocks.startAgent.mockResolvedValue(cosFixture().agent)
    const onClose = vi.fn()
    const onNavigate = vi.fn()
    const wrapper = mount(CoSCreateDialog, {
      props: { onClose, onNavigate },
      global: { plugins: [pinia] },
      attachTo: document.body,
    })
    await flushPromises()
    await nextTick()
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    await flushPromises()
    const enter = wrapper.get('[data-testid="cos-create-enter"]')
    const chat = useCosChatStore(pinia)
    chat.setOpen(false)
    await enter.trigger('click')
    expect(onClose).toHaveBeenCalled()
    expect(onNavigate).toHaveBeenCalledWith('/rooms')
    expect(chat.open).toBe(true)
    wrapper.unmount()
  })
})

describe('Settings 通知节', () => {
  it('keeps only the CoS-speaking browser notification item with permission status', async () => {
    const { wrapper } = await mountSettings('notifications')
    const section = wrapper.get('[data-testid="settings-notifications"]')
    expect(section.findAll('.ui-row')).toHaveLength(1)
    expect(section.text()).toContain('CoS 说话时弹出浏览器通知')
    expect(section.text()).not.toContain('新消息通知')
    expect(section.find('[data-testid="settings-notifications-permission"]').exists()).toBe(true)
    expect(section.find('[data-testid="settings-notifications-toggle"]').exists()).toBe(true)
  })
})


describe('Settings 反馈 154–163：CoS 控件与分区细节', () => {
  it('154/161: settings shell uses compact section heads and a narrow label column', async () => {
    const { wrapper } = await mountSettings('cos')
    const head = wrapper.get('[data-testid="settings-section-cos"] .ui-section-head')
    expect(head.find('.set-head .set-num').text()).toBe('02')
    expect(head.find('.set-head .set-title').text()).toBe('CoS')
    // CSS contract: tight number→title gap and a 72–88px label column.
    // The values are defined once in tokens.css; settings.css must consume them via var().
    const tokens = readFileSync(resolve(__dirname, '../../src/styles/tokens.css'), 'utf8')
    const css = readFileSync(resolve(__dirname, '../../src/styles/settings.css'), 'utf8')
    expect(tokens).toMatch(/--settings-head-num:\s*18px;/)
    expect(tokens).toMatch(/--settings-head-gap:\s*6px;/)
    expect(css).toMatch(/var\(--settings-head-num\)/)
    expect(css).toMatch(/var\(--settings-head-gap\)/)
    expect(tokens).toMatch(/--settings-label-col:\s*\d+px;/)
    const labelCol = Number(tokens.match(/--settings-label-col:\s*(\d+)px;/)?.[1])
    expect(labelCol).toBeGreaterThanOrEqual(72)
    expect(labelCol).toBeLessThanOrEqual(88)
  })

  it('155: settings inputs are underline-only and turn copper on focus', () => {
    const css = readFileSync(resolve(__dirname, '../../src/styles/settings.css'), 'utf8')
    const rule = css.slice(css.indexOf('/* --- controls: input / select / textarea ---'), css.indexOf('/* --- inline text actions'))
    expect(rule).toContain('border: 0;')
    expect(rule).toContain('border-bottom: 1px solid var(--hair-strong);')
    expect(rule).toContain('border-radius: 0;')
    expect(rule).toContain('background-color: transparent;')
    expect(rule).toMatch(/\.settings-shell \.input:focus,[\s\S]*border-bottom-color: var\(--copper\);/)
    expect(rule).toMatch(/:disabled[\s\S]*border-bottom-color: var\(--hair-strong\);/)
    expect(rule).toMatch(/:disabled[\s\S]*opacity/);
    expect(rule).toMatch(/is-error[\s\S]*border-bottom-color: var\(--red\);/)
    expect(rule).not.toContain('border: 1px solid var(--hair-strong);')
  })

  it('156: CoS prompt label is Persona', async () => {
    const { wrapper } = await mountSettings('cos')
    const cos = wrapper.get('[data-testid="settings-section-cos"]')
    expect(cos.get('label[for="cos-prompt"]').text()).toBe('Persona')
    expect(cos.text()).not.toContain('CoS 人格（Persona）')
    expect(cos.get('[data-testid="cos-prompt"]').attributes('aria-label')).toBe('Persona')
  })

  it('157: restore-default persona is a small text action and restores the meta default', async () => {
    const { wrapper } = await mountSettings('cos')
    const cos = wrapper.get('[data-testid="settings-section-cos"]')
    const restore = cos.get('[data-testid="cos-prompt-restore-default"]')
    expect(restore.classes()).toContain('settings-text-btn')
    expect(restore.text()).toBe('恢复默认人格')
    expect(restore.attributes('disabled')).toBeUndefined()
    await restore.trigger('click')
    await nextTick()
    expect((cos.get('[data-testid="cos-prompt"]').element as HTMLTextAreaElement).value).toBe(PROMPT_DEFAULTS.defaultCoSPersona)
    expect(cos.find('[data-testid="cos-dirty"]').exists()).toBe(true)

    const css = readFileSync(resolve(__dirname, '../../src/styles/settings.css'), 'utf8')
    const rule = css.slice(css.indexOf('.settings-shell .settings-text-btn {'), css.indexOf('/* --- buttons + icon buttons'))
    expect(rule).toContain('font-size: 11px;')
    expect(rule).toContain('line-height: 1.5;')
    expect(rule).toContain('padding: 0;')
  })

  it('162: regenerate CoS name is a refresh icon button', async () => {
    mocks.suggestAgentName.mockResolvedValue({ slug: 'noble-kayla', name: 'Noble Kayla' })
    const { wrapper } = await mountSettings('cos')
    const refresh = wrapper.get('[data-testid="cos-name-refresh"]')
    expect(refresh.element.tagName).toBe('BUTTON')
    expect(refresh.text().trim()).toBe('')
    expect(refresh.attributes('title')).toBe('重新生成')
    expect(refresh.attributes('aria-label')).toBe('重新生成')
    expect(refresh.classes()).toEqual(expect.arrayContaining(['icon-btn', 'ui-icon-btn']))
    expect(refresh.find('svg').exists()).toBe(true)
    await refresh.trigger('click')
    await flushPromises()
    expect(mocks.suggestAgentName).toHaveBeenCalledTimes(1)
    expect((wrapper.get('[data-testid="cos-name"]').element as HTMLInputElement).value).toBe('Noble Kayla')
  })
})
