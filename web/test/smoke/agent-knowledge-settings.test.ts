import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../src/api/client'
import type { Agent, AgentKnowledgeHit, CoSInfo, KnowledgeFile } from '../../src/api/types'
import AgentKnowledgeSection from '../../src/components/settings/AgentKnowledgeSection.vue'
import SettingsPage from '../../src/components/SettingsPage.vue'
import { useAgentsStore } from '../../src/stores/agents'
import { useCoSStore } from '../../src/stores/cos'

const mocks = vi.hoisted(() => ({
  getAgentKnowledgeTree: vi.fn(),
  getAgentKnowledgeFile: vi.fn(),
  searchAgentKnowledge: vi.fn(),
  listAgents: vi.fn(),
  getMeta: vi.fn(),
  listSites: vi.fn(),
  getCoS: vi.fn(),
  getSettings: vi.fn(),
  patchSettings: vi.fn(),
  getAutoGitStatus: vi.fn(),
  listSkills: vi.fn(),
  listPersonaTemplates: vi.fn(),
  listNodes: vi.fn(),
  refreshNodeModels: vi.fn(),
}))

vi.mock('../../src/api/knowledge', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/knowledge')>()
  return {
    ...actual,
    getAgentKnowledgeTree: mocks.getAgentKnowledgeTree,
    getAgentKnowledgeFile: mocks.getAgentKnowledgeFile,
    searchAgentKnowledge: mocks.searchAgentKnowledge,
  }
})
vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return {
    ...actual,
    listAgents: mocks.listAgents,
    startAgent: vi.fn(),
    suggestAgentName: vi.fn(),
  }
})
vi.mock('../../src/api/meta', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/meta')>()
  return { ...actual, getMeta: mocks.getMeta }
})
vi.mock('../../src/api/sites', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/sites')>()
  return { ...actual, listSites: mocks.listSites }
})
vi.mock('../../src/api/cos', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/cos')>()
  return { ...actual, getCoS: mocks.getCoS, createCoS: vi.fn() }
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
  return { ...actual, listSkills: mocks.listSkills }
})
vi.mock('../../src/api/personaTemplates', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/personaTemplates')>()
  return { ...actual, listPersonaTemplates: mocks.listPersonaTemplates }
})
vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return { ...actual, listNodes: mocks.listNodes, refreshNodeModels: mocks.refreshNodeModels }
})

function agent(id: string, name: string, role: string): Agent {
  return { id, name, role, runtime: 'fake', status: 'idle', statusRaw: 'idle' }
}

const COS: Agent = agent('cos-1', 'Old Humpy', 'cos')
const LEADER: Agent = agent('leader-1', '小周', 'leader')
const NIUMA: Agent = agent('niuma-1', '阿牛', 'niuma')

function cosInfo(): CoSInfo {
  return {
    agent: COS,
    config: { runtime: 'opencode', model: 'gpt-x' },
    prompt: '',
    skills: [],
    currentRoomId: 'room-boss',
    roomId: 'room-boss',
    unreadCount: 0,
  }
}

const FILES: KnowledgeFile[] = [
  { path: 'memory/notes.md', bytes: 24, modifiedAt: '2026-12-30T04:00:00Z' },
  { path: 'memory/prefs.md', bytes: 8 },
]

async function mountSection() {
  const pinia = createPinia()
  setActivePinia(pinia)
  useCoSStore().info = cosInfo()
  useAgentsStore().agents = [LEADER, NIUMA]
  const wrapper = mount(AgentKnowledgeSection, {
    global: { plugins: [pinia] },
    attachTo: document.body,
  })
  await flushPromises()
  return wrapper
}

async function mountSettingsPage() {
  const pinia = createPinia()
  setActivePinia(pinia)
  mocks.getMeta.mockResolvedValue({
    version: '1.2.3',
    apiVersion: 'v1',
    dbSchemaVersion: 100,
    dataDir: '/data',
    logDir: '/data/logs',
    logs: { hub: '/data/logs/hub.log' },
    publicUrl: 'http://hub.test',
    runtimes: [],
    promptDefaults: {},
  })
  mocks.listAgents.mockResolvedValue([LEADER, NIUMA])
  mocks.listSites.mockResolvedValue([])
  mocks.getCoS.mockResolvedValue(cosInfo())
  mocks.getSettings.mockResolvedValue({
    server: { host: '127.0.0.1', port: 4517 },
    obs: { enabled: true, logLevel: 'info', retentionDays: 7, maxTotalMB: 500 },
    mcp: { toolTimeoutMs: 30000 },
    autogit: { enabled: true, debounceMs: 5000 },
    onboarding: { completed: true },
  })
  mocks.getAutoGitStatus.mockResolvedValue({ enabled: true, initialized: true })
  mocks.listSkills.mockResolvedValue([])
  mocks.listPersonaTemplates.mockResolvedValue([])
  mocks.listNodes.mockResolvedValue([])
  mocks.refreshNodeModels.mockResolvedValue(undefined)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/settings/:section?', name: 'settings', component: { template: '<div />' } },
      { path: '/rooms', name: 'leaders', component: { template: '<div />' } },
    ],
  })
  await router.push('/settings/data')
  await router.isReady()
  const wrapper = mount(SettingsPage, {
    props: { route: { name: 'settings', section: 'data' }, mobile: false, onNavigate: vi.fn() },
    global: { plugins: [pinia, router] },
    attachTo: document.body,
  })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    callback(0)
    return 1
  })
  vi.stubGlobal('cancelAnimationFrame', () => {})
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
    configurable: true,
    writable: true,
    value: vi.fn(),
  })
  mocks.listAgents.mockResolvedValue([LEADER, NIUMA])
  mocks.getAgentKnowledgeTree.mockResolvedValue({ agentId: 'cos-1', files: FILES })
  mocks.getAgentKnowledgeFile.mockImplementation(async (_agentId: string, path: string) => ({
    path,
    content: `# 记忆\n\n${path} 的正文 ALPHA`,
    bytes: 24,
  }))
  mocks.searchAgentKnowledge.mockResolvedValue({
    agentId: 'cos-1',
    query: 'ALPHA',
    hits: [{ path: 'memory/prefs.md', snippet: '…ALPHA 片段…', line: 3 }] as AgentKnowledgeHit[],
  })
})

describe('AgentKnowledgeSection', () => {
  it('defaults to CoS, opens a tree file, searches, and opens a search hit', async () => {
    const wrapper = await mountSection()
    expect(wrapper.get('[data-testid="agent-knowledge-title"]').text()).toBe('Old Humpy · 私有知识')
    expect(
      (wrapper.get('[data-testid="agent-knowledge-agent-select"]').element as HTMLSelectElement).value,
    ).toBe('cos-1')
    expect(mocks.getAgentKnowledgeTree).toHaveBeenCalledWith('cos-1')

    const fileLink = wrapper.get('[data-testid="knowledge-file-link"][data-file-path="memory/notes.md"]')
    await fileLink.trigger('click')
    await flushPromises()
    expect(mocks.getAgentKnowledgeFile).toHaveBeenCalledWith('cos-1', 'memory/notes.md')
    expect(wrapper.get('[data-testid="agent-knowledge-file-path"]').text()).toBe('memory/notes.md')
    expect(wrapper.get('[data-testid="agent-knowledge-file-content"]').text()).toContain('ALPHA')

    await wrapper.get('[data-testid="agent-knowledge-search"]').setValue('ALPHA')
    await wrapper.get('[data-testid="agent-knowledge-search-submit"]').trigger('click')
    await flushPromises()
    expect(mocks.searchAgentKnowledge).toHaveBeenCalledWith('cos-1', 'ALPHA', 20)
    expect(wrapper.get('[data-testid="agent-knowledge-search-count"]').text()).toBe('1 篇')

    const hit = wrapper.get('[data-testid="agent-knowledge-search-hit"]')
    expect(hit.text()).toContain('memory/prefs.md')
    expect(hit.text()).toContain('ALPHA 片段')
    await hit.trigger('click')
    await flushPromises()
    expect(mocks.getAgentKnowledgeFile).toHaveBeenLastCalledWith('cos-1', 'memory/prefs.md')
    expect(wrapper.get('[data-testid="agent-knowledge-file-path"]').text()).toBe('memory/prefs.md')
    wrapper.unmount()
  })

  it('switches Agent and shows that Agent private title', async () => {
    const wrapper = await mountSection()
    await wrapper.get('[data-testid="agent-knowledge-agent-select"]').setValue('leader-1')
    await flushPromises()
    expect(mocks.getAgentKnowledgeTree).toHaveBeenLastCalledWith('leader-1')
    expect(wrapper.get('[data-testid="agent-knowledge-title"]').text()).toBe('小周 · 私有知识')
    wrapper.unmount()
  })

  it('shows an empty state when the Agent has no private knowledge', async () => {
    mocks.getAgentKnowledgeTree.mockResolvedValue({ agentId: 'cos-1', files: [] })
    const wrapper = await mountSection()
    expect(wrapper.get('[data-testid="knowledge-empty"]').text()).toContain('该 Agent 还没有私有知识')
    expect(wrapper.find('[data-testid="knowledge-tree"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows 403 and 404 messages for unauthorized or missing resources', async () => {
    mocks.getAgentKnowledgeTree.mockRejectedValueOnce(
      new ApiError('FORBIDDEN', 'forbidden', { status: 403 }),
    )
    const forbidden = await mountSection()
    expect(forbidden.get('[data-testid="knowledge-error"]').text()).toContain(
      '没有权限查看该 Agent 的私有知识。',
    )
    forbidden.unmount()

    mocks.getAgentKnowledgeFile.mockRejectedValueOnce(
      new ApiError('NOT_FOUND', 'missing', { status: 404 }),
    )
    const missingFile = await mountSection()
    await missingFile.get('[data-testid="knowledge-file-link"][data-file-path="memory/notes.md"]').trigger('click')
    await flushPromises()
    expect(missingFile.get('[data-testid="agent-knowledge-file-error"]').text()).toContain(
      '文档不存在或已被删除。',
    )
    missingFile.unmount()

    mocks.searchAgentKnowledge.mockRejectedValueOnce(
      new ApiError('FORBIDDEN', 'forbidden', { status: 403 }),
    )
    const forbiddenSearch = await mountSection()
    await forbiddenSearch.get('[data-testid="agent-knowledge-search"]').setValue('ALPHA')
    await forbiddenSearch.get('[data-testid="agent-knowledge-search-submit"]').trigger('click')
    await flushPromises()
    expect(forbiddenSearch.get('[data-testid="agent-knowledge-search-error"]').text()).toContain(
      '没有权限查看该 Agent 的私有知识。',
    )
    forbiddenSearch.unmount()
  })

  it('shows a no-match empty state when search returns no hits', async () => {
    mocks.searchAgentKnowledge.mockResolvedValue({ agentId: 'cos-1', query: 'NOPE', hits: [] })
    const wrapper = await mountSection()
    await wrapper.get('[data-testid="agent-knowledge-search"]').setValue('NOPE')
    await wrapper.get('[data-testid="agent-knowledge-search-submit"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="agent-knowledge-search-empty"]').text()).toContain('没有匹配的文档')
    wrapper.unmount()
  })
})

describe('SettingsPage 私有知识入口', () => {
  it('renders the read-only private knowledge block in the data section with CoS selected', async () => {
    const wrapper = await mountSettingsPage()
    const dataSection = wrapper.get('[data-testid="settings-section-data"]')
    expect(dataSection.find('[data-testid="agent-knowledge-section"]').exists()).toBe(true)
    expect(dataSection.get('[data-testid="agent-knowledge-title"]').text()).toBe('Old Humpy · 私有知识')
    const options = Array.from(
      dataSection.get('[data-testid="agent-knowledge-agent-select"]').element.querySelectorAll('option'),
    ).map((option) => option.textContent?.trim())
    expect(options).toEqual(['Old Humpy · CoS', '小周 · Leader', '阿牛 · Niuma'])
    wrapper.unmount()
  })
})
