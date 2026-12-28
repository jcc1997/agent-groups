import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import LeaderConfig from '../../src/components/LeaderConfig.vue'
import { useUiStore } from '../../src/stores/ui'
import { ApiError } from '../../src/api/client'
import { clearPageSettled, waitForPageSettled } from '../../src/lib/pageSettled'
import type { Agent, EffectiveAgentConfig } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'

const mocks = vi.hoisted(() => ({
  getAgentDetail: vi.fn(),
  listAgents: vi.fn(),
  patchAgentConfigResult: vi.fn(),
  restartAgent: vi.fn(),
  patchAgentConfig: vi.fn(),
  retryAgent: vi.fn(),
  stopAgent: vi.fn(),
  resetAgentSession: vi.fn(),
  getPromptPreview: vi.fn(),
  listNodes: vi.fn(),
  refreshNodeModels: vi.fn(),
  listProjects: vi.fn(),
  listSites: vi.fn(),
  listSkills: vi.fn(),
  listPersonaTemplates: vi.fn(),
  getMeta: vi.fn(),
  team: {
    workersFor: vi.fn(() => []),
    loadingByLeader: {} as Record<string, boolean>,
    errorByLeader: {} as Record<string, string>,
    actionError: '',
    actingId: '',
    savingId: '',
    load: vi.fn(async () => {}),
    loadDetails: vi.fn(async () => {}),
    configure: vi.fn(),
    start: vi.fn(),
    stop: vi.fn(),
  },
}))

vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return {
    ...actual,
    getAgentDetail: mocks.getAgentDetail,
    listAgents: mocks.listAgents,
    patchAgentConfigResult: mocks.patchAgentConfigResult,
    restartAgent: mocks.restartAgent,
    patchAgentConfig: mocks.patchAgentConfig,
    retryAgent: mocks.retryAgent,
    stopAgent: mocks.stopAgent,
    resetAgentSession: mocks.resetAgentSession,
  }
})
vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return {
    ...actual,
    listNodes: mocks.listNodes,
    refreshNodeModels: mocks.refreshNodeModels,
  }
})
vi.mock('../../src/api/personaTemplates', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/personaTemplates')>()
  return {
    ...actual,
    getPromptPreview: mocks.getPromptPreview,
    listPersonaTemplates: mocks.listPersonaTemplates,
  }
})
vi.mock('../../src/api/projects', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/projects')>()
  return { ...actual, listProjects: mocks.listProjects }
})
vi.mock('../../src/api/sites', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/sites')>()
  return { ...actual, listSites: mocks.listSites }
})
vi.mock('../../src/api/skills', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/skills')>()
  return { ...actual, listSkills: mocks.listSkills }
})
vi.mock('../../src/api/meta', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/meta')>()
  return { ...actual, getMeta: mocks.getMeta }
})
vi.mock('../../src/stores/team', () => ({
  useTeamStore: () => mocks.team,
}))

const NODE: ExecutionNode = {
  id: 'node-a',
  name: 'Node A',
  status: 'online',
  version: '1.2.0',
  platform: 'linux',
  arch: 'amd64',
  compatible: true,
  compatRange: '',
  updateAvailable: false,
  latestVersion: '',
  modelsRefresh: true,
  runtimes: [
    {
      id: 'opencode',
      version: '1.0.0',
      models: ['model-a', 'model-b'],
      modelsSource: 'probe',
      modelsStatus: 'ok',
    },
    {
      id: 'claude',
      version: '2.0.0',
      models: ['sonnet'],
      modelsSource: 'catalog',
      modelsStatus: 'ok',
    },
  ],
}

function baseAgent(overrides: Partial<Agent> = {}): Agent {
  const effectiveConfig: EffectiveAgentConfig = {
    role: 'leader',
    runtime: 'opencode',
    model: 'model-a',
    prompt: '基础人格',
    permissions: {
      allowCreateNiuma: true,
      workspaceAccess: true,
      networkAccess: true,
      maxNiuma: 5,
    },
    inheritLeaderConfig: true,
  }
  return {
    id: 'leader-1',
    name: 'Brave Alice',
    role: 'leader',
    runtime: 'OpenCode',
    model: 'model-a',
    status: 'idle',
    statusRaw: 'idle',
    nodeId: 'node-a',
    currentTask: '完成 Agent 页',
    currentTaskId: 'task-9',
    lastError: 'TURN_TIMEOUT: 上次回复超时',
    effectiveConfig,
    ...overrides,
  }
}

function detailFor(agent: Agent, configPrompt = '基础人格', personaTemplateId = '') {
  return {
    agent,
    config: {
      prompt: configPrompt,
      provider: '',
      runtime: 'opencode',
      model: agent.model ?? '',
      ...(personaTemplateId ? { personaTemplateId } : {}),
    },
    effectiveConfig: agent.effectiveConfig,
    inherited: {},
  }
}

async function mountPage(options: {
  hash?: string
  agent?: Agent
  node?: ExecutionNode
  detailError?: unknown
  configPrompt?: string
  personaTemplateId?: string
  templates?: unknown[]
} = {}) {
  const agent = options.agent ?? baseAgent()
  const pinia = createPinia()
  setActivePinia(pinia)
  mocks.getAgentDetail.mockReset()
  if (options.detailError) mocks.getAgentDetail.mockRejectedValue(options.detailError)
  else mocks.getAgentDetail.mockResolvedValue(detailFor(agent, options.configPrompt, options.personaTemplateId))
  mocks.listAgents.mockResolvedValue([agent])
  mocks.listNodes.mockResolvedValue([options.node ?? NODE])
  mocks.listProjects.mockResolvedValue([])
  mocks.listSites.mockResolvedValue([])
  mocks.listSkills.mockResolvedValue([])
  mocks.listPersonaTemplates.mockResolvedValue(options.templates ?? [])
  mocks.getMeta.mockResolvedValue({
    version: 'test',
    runtimes: [],
    promptDefaults: {
      commonPrompt: '共同提示词正文',
      cosPrompt: 'CoS 角色提示词',
      leaderPrompt: 'Leader 角色提示词',
      niumaPrompt: 'Niuma 角色提示词',
      platformIntro: '共同提示词正文',
      collaborationWorkflow: '共同提示词正文',
      hardRules: '硬规则正文',
      promptVersion: 'prompt-v10',
    },
  })
  mocks.getPromptPreview.mockResolvedValue({
    agentId: agent.id,
    role: 'leader',
    promptVersion: 'prompt-v10',
    personaSource: 'builtin',
    layers: [
      { key: 'commonPrompt', title: '共同提示词', source: 'fixed', text: '共同提示词正文' },
      { key: 'rolePrompt', title: '角色提示词', source: 'fixed', text: 'Leader 预览角色提示词' },
      { key: 'persona', title: '角色人格', source: 'default', text: '默认 Leader 人格回退正文' },
      { key: 'hardRules', title: '硬规则', source: 'fixed', text: '硬规则正文' },
    ],
  })
  mocks.patchAgentConfigResult.mockResolvedValue({
    agent,
    config: {},
    effectiveConfig: agent.effectiveConfig,
  })
  mocks.restartAgent.mockResolvedValue({ ...agent, status: 'idle' })
  mocks.patchAgentConfig.mockResolvedValue({ ...agent })
  mocks.retryAgent.mockResolvedValue({ ...agent, status: 'idle' })
  mocks.stopAgent.mockResolvedValue({ ...agent, status: 'stopped' })
  mocks.resetAgentSession.mockResolvedValue({ ...agent })

  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/agents/:id', component: { template: '<div />' } }],
  })
  const path = `/agents/${agent.id}${options.hash ? `#${options.hash}` : ''}`
  await router.push(path)
  await router.isReady()
  const onBack = vi.fn()
  const wrapper = mount(LeaderConfig, {
    props: { leaderId: agent.id, onBack },
    attachTo: document.body,
    global: { plugins: [pinia, router] },
  })
  await flushPromises()
  await nextTick()
  await flushPromises()
  return { wrapper, pinia, router, onBack }
}

let scrolledIds: string[] = []

beforeEach(() => {
  vi.clearAllMocks()
  mocks.team.workersFor.mockReturnValue([])
  mocks.team.load.mockResolvedValue(undefined)
  mocks.team.loadDetails.mockResolvedValue(undefined)
  scrolledIds = []
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
    configurable: true,
    writable: true,
    value: vi.fn(function (this: HTMLElement) {
      scrolledIds.push(this.id)
    }),
  })
})

describe('Agent 页：现在节', () => {
  it('shows current task, node and last error, and stop/restart/reset call their APIs', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    expect(wrapper.get('[data-testid="config-section-now"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="config-now-task"]').text()).toContain('完成 Agent 页')
    expect(wrapper.get('[data-testid="config-now-task"]').text()).toContain('task-9')
    const nowSection = wrapper.get('[data-testid="config-section-now"]')
    expect(nowSection.find('[data-testid="config-now-node"]').exists()).toBe(false)
    expect(nowSection.text()).not.toContain('所在机器')
    const basicSection = wrapper.get('[data-testid="config-section-basic"]')
    expect(basicSection.text()).toContain('Node A')
    expect(basicSection.text()).toContain('node-a')
    const lastError = wrapper.get('[data-testid="config-now-last-error"]')
    expect(lastError.text()).toContain('TURN_TIMEOUT')
    expect(lastError.classes()).toContain('config-now-error')

    await wrapper.get('[data-testid="config-now-stop"]').trigger('click')
    await flushPromises()
    expect(ui.confirmRequest?.confirmTestId).toBe('config-now-stop-confirm')
    ui.resolveConfirm({ ok: true })
    await flushPromises()
    expect(mocks.stopAgent).toHaveBeenCalledWith('leader-1')
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('Leader 已停止')

    await wrapper.get('[data-testid="config-now-reset-session"]').trigger('click')
    await flushPromises()
    expect(ui.confirmRequest?.confirmTestId).toBe('config-now-reset-confirm')
    ui.resolveConfirm({ ok: true })
    await flushPromises()
    expect(mocks.resetAgentSession).toHaveBeenCalledWith('leader-1')
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('会话已清空')

    await wrapper.get('[data-testid="config-now-restart"]').trigger('click')
    await flushPromises()
    expect(ui.confirmRequest?.confirmTestId).toBe('config-restart-confirm')
    ui.resolveConfirm({ ok: true })
    await flushPromises()
    expect(mocks.restartAgent).toHaveBeenCalledWith('leader-1')
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('Leader 已重启')
  })

  it('shows — when task/node/error are absent', async () => {
    const { wrapper } = await mountPage({
      agent: baseAgent({ currentTask: undefined, currentTaskId: undefined, lastError: undefined, nodeId: undefined }),
    })
    expect(wrapper.get('[data-testid="config-now-task"]').text()).toBe('—')
    expect(wrapper.get('[data-testid="config-now-last-error"]').text()).toBe('—')
  })
})

describe('Agent 页：锚点与目录', () => {
  it.each([
    ['model', 'basic', 'model'],
    ['prompt', 'prompt', 'cfg-prompt'],
    ['now', 'now', 'cfg-now'],
    ['skills', 'skills', 'cfg-skills'],
    ['team', 'team', 'cfg-team'],
  ])('hash #%s scrolls to %s and highlights its directory item', async (hash, sectionId, targetId) => {
    const { wrapper } = await mountPage({ hash })
    expect(scrolledIds).toContain(targetId)
    expect(wrapper.get(`[data-testid="config-tab-${sectionId}"]`).attributes('aria-current')).toBe('true')
  })

  it('reports settled ok for #model and not_found when GET /agents/{id} returns 404', async () => {
    clearPageSettled()
    const found = await mountPage({ hash: 'model' })
    expect(await waitForPageSettled('/agents/leader-1#model', { timeoutMs: 1000 })).toBe('ok')
    expect(found.wrapper.find('#model').exists()).toBe(true)
    expect(scrolledIds).toContain('model')
    found.wrapper.unmount()

    clearPageSettled()
    const missing = await mountPage({
      hash: 'model',
      detailError: new ApiError('NOT_FOUND', 'agent not found', { status: 404 }),
    })
    expect(await waitForPageSettled('/agents/leader-1#model', { timeoutMs: 1000 })).toBe('not_found')
    missing.wrapper.unmount()
  })

  it('directory click scrolls to the section anchor and highlights it', async () => {
    const { wrapper } = await mountPage()
    await wrapper.get('[data-testid="config-tab-skills"]').trigger('click')
    expect(scrolledIds).toContain('cfg-skills')
    expect(wrapper.get('[data-testid="config-tab-skills"]').attributes('aria-current')).toBe('true')
  })
})

describe('Agent 页：保存后重启询问', () => {
  it('changing model asks now-restart vs wait; now-restart calls restartAgent', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    await wrapper.get('[data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()

    expect(mocks.patchAgentConfigResult).toHaveBeenCalledWith(
      'leader-1',
      expect.objectContaining({ model: 'model-b' }),
    )
    expect(ui.confirmRequest).toMatchObject({
      confirmLabel: '现在重启',
      cancelLabel: '等它空下来',
      confirmTestId: 'config-save-restart-confirm',
      cancelTestId: 'config-save-restart-cancel',
    })
    ui.resolveConfirm({ ok: true })
    await flushPromises()
    expect(mocks.restartAgent).toHaveBeenCalledWith('leader-1')
  })

  it('changing runtime and choosing wait schedules when=idle and shows the scheduled hint', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    mocks.restartAgent.mockResolvedValueOnce({
      ...baseAgent({ status: 'busy', statusRaw: 'running', restartPending: true }),
    })
    await wrapper.get('[data-testid="config-runtime-select"]').setValue('claude')
    await flushPromises()
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()

    expect(mocks.patchAgentConfigResult).toHaveBeenCalledWith(
      'leader-1',
      expect.objectContaining({ runtime: 'claude' }),
    )
    expect(ui.confirmRequest).toMatchObject({
      confirmLabel: '现在重启',
      cancelLabel: '等它空下来',
      confirmTestId: 'config-save-restart-confirm',
      cancelTestId: 'config-save-restart-cancel',
    })
    // Explicit "等它空下来" button click (as opposed to closing the dialog).
    ui.resolveConfirm({ ok: false })
    await flushPromises()
    expect(mocks.restartAgent).toHaveBeenCalledTimes(1)
    expect(mocks.restartAgent).toHaveBeenCalledWith('leader-1', { when: 'idle' })
    const feedback = wrapper.get('[data-testid="config-feedback"]').text()
    expect(feedback).toContain('已安排：等 Leader 空下来后自动重启生效')
    expect(feedback).not.toContain('Leader 已重启')
  })

  it('wait choice on an idle agent treats the immediate restart as done, not pending', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    mocks.restartAgent.mockResolvedValueOnce({
      ...baseAgent({ status: 'idle', statusRaw: 'idle' }),
    })
    await wrapper.get('[data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()
    ui.resolveConfirm({ ok: false })
    await flushPromises()

    expect(mocks.restartAgent).toHaveBeenCalledWith('leader-1', { when: 'idle' })
    const feedback = wrapper.get('[data-testid="config-feedback"]').text()
    expect(feedback).toContain('Leader 已重启')
    expect(feedback).not.toContain('已安排')
  })

  it('dismissing the restart prompt (close/escape) does not call the restart API', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    await wrapper.get('[data-testid="config-name-input"]').setValue('New Name')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()
    expect(ui.confirmRequest?.confirmTestId).toBe('config-save-restart-confirm')

    ui.confirmRequest?.onDismiss?.()
    ui.resolveConfirm({ ok: false })
    await flushPromises()
    expect(mocks.restartAgent).not.toHaveBeenCalled()
    const feedback = wrapper.get('[data-testid="config-feedback"]').text()
    expect(feedback).toContain('配置已保存')
    expect(feedback).not.toContain('已安排')
    expect(feedback).not.toContain('已重启')
  })

  it('scheduling failure reports config saved but restart failed, and the retry button works', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    mocks.restartAgent.mockRejectedValueOnce(new Error('network down'))
    await wrapper.get('[data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()
    ui.resolveConfirm({ ok: false })
    await flushPromises()

    expect(wrapper.get('[data-testid="config-error"]').text()).toContain(
      '配置已保存，但安排重启失败：network down',
    )
    expect(wrapper.find('[data-testid="config-feedback"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('已安排')

    mocks.restartAgent.mockResolvedValueOnce({
      ...baseAgent({ status: 'busy', statusRaw: 'running', restartPending: true }),
    })
    await wrapper.get('[data-testid="config-restart-retry"]').trigger('click')
    await flushPromises()
    expect(mocks.restartAgent).toHaveBeenLastCalledWith('leader-1', { when: 'idle' })
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('已安排')
    expect(wrapper.find('[data-testid="config-restart-retry"]').exists()).toBe(false)
  })

  it('changing only name asks to restart; now-restart calls restartAgent and removed fields are not submitted', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    await wrapper.get('[data-testid="config-name-input"]').setValue('New Name')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()

    expect(mocks.patchAgentConfigResult).toHaveBeenCalledTimes(1)
    const patch = mocks.patchAgentConfigResult.mock.calls[0][1] as Record<string, unknown>
    expect(patch.name).toBe('New Name')
    expect(patch).not.toHaveProperty('defaultProjectId')
    expect(patch.permissions).not.toHaveProperty('requireApproval')
    expect(ui.confirmRequest).toMatchObject({
      confirmLabel: '现在重启',
      cancelLabel: '等它空下来',
      confirmTestId: 'config-save-restart-confirm',
      cancelTestId: 'config-save-restart-cancel',
    })
    ui.resolveConfirm({ ok: true })
    await flushPromises()
    expect(mocks.restartAgent).toHaveBeenCalledWith('leader-1')
  })

  it('saving with unchanged name does not ask to restart', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()

    expect(mocks.patchAgentConfigResult).toHaveBeenCalledTimes(1)
    const patch = mocks.patchAgentConfigResult.mock.calls[0][1] as Record<string, unknown>
    expect(patch).not.toHaveProperty('name')
    expect(ui.confirmRequest).toBeNull()
    expect(mocks.restartAgent).not.toHaveBeenCalled()
  })

  it('restart failure after save shows the reason', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    mocks.restartAgent.mockRejectedValueOnce(new Error('process exited 1'))
    await wrapper.get('[data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()
    ui.resolveConfirm({ ok: true })
    await flushPromises()
    expect(wrapper.get('[data-testid="config-error"]').text()).toContain('重启失败：process exited 1')
  })

  it('removes default project and dangerous-approval controls', async () => {
    const { wrapper } = await mountPage()
    expect(wrapper.find('[data-testid="config-project-select"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="config-require-approval"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="config-section-basic"]').text()).not.toContain('默认项目')
    expect(wrapper.get('[data-testid="config-section-tools"]').text()).not.toContain('危险操作需审批')
  })
})

describe('Agent 页：prompt-v10 固定层与生效提示', () => {
  it('renders commonPrompt and the preview rolePrompt instead of the legacy split layers', async () => {
    const { wrapper } = await mountPage()
    const common = wrapper.get('[data-testid="config-layer-common"]')
    expect(common.text()).toContain('共同提示词')
    expect(common.text()).toContain('共同提示词正文')
    const role = wrapper.get('[data-testid="config-layer-role"]')
    expect(role.text()).toContain('角色提示词')
    expect(role.text()).toContain('Leader 预览角色提示词')
    expect(wrapper.get('[data-testid="config-layer-hardrules"]').text()).toContain('硬规则正文')
    expect(wrapper.find('[data-testid="config-layer-platform"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="config-layer-workflow"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="config-section-prompt"]').text()).not.toContain('平台介绍')
    expect(wrapper.get('[data-testid="config-section-prompt"]').text()).not.toContain('协作流程')
    expect(wrapper.get('[data-testid="config-prompt-version"]').text()).toBe('prompt-v10')
  })

  it('shows next-message feedback for persona and skills saves instead of restart hints', async () => {
    const { wrapper } = await mountPage()
    const promptSection = wrapper.get('[data-testid="config-section-prompt"]')
    // 104: drop the long explanatory hints; keep labels, flags and read-only markers.
    expect(promptSection.text()).not.toContain('选择模板会把人格正文填入')
    expect(promptSection.text()).not.toContain('只对该 leader 生效')
    expect(promptSection.text()).not.toContain('共同提示词、角色提示词、硬规则由产品固定')
    expect(promptSection.text()).not.toMatch(/下次启动|停止 → 启动|重启该 leader/)
    expect(promptSection.text()).toContain('固定层（只读）')

    await wrapper.get('[data-testid="config-prompt-input"]').setValue('新的 Leader 人格')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()
    const feedback = wrapper.get('[data-testid="config-feedback"]').text()
    expect(feedback).toContain('配置已保存')
    expect(feedback).toContain('下一条消息自动生效')
    expect(feedback).not.toMatch(/下次启动|重启/)

    await wrapper.get('[data-testid="config-skills-save"]').trigger('click')
    await flushPromises()
    const skillsSection = wrapper.get('[data-testid="config-section-skills"]')
    expect(skillsSection.text()).toContain('下一条消息自动生效')
    expect(skillsSection.text()).not.toMatch(/下次启动|重启/)
  })

  it('keeps restart hints when runtime/model/name changes are saved', async () => {
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    await wrapper.get('[data-testid="config-name-input"]').setValue('Renamed Leader')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()
    expect(ui.confirmRequest?.confirmTestId).toBe('config-save-restart-confirm')
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('重启该 Leader 后生效')
  })
})

describe('Agent 页：头部与布局反馈', () => {
  it('uses a back icon button at the far left and icon-only restart/save buttons', async () => {
    const { wrapper, onBack } = await mountPage()
    expect(wrapper.find('[data-testid="config-cancel"]').exists()).toBe(false)

    const back = wrapper.get('[data-testid="config-back"]')
    expect(back.attributes('aria-label')).toBeTruthy()
    expect(back.attributes('title')).toBeTruthy()
    expect(back.find('svg').exists()).toBe(true)
    await back.trigger('click')
    await flushPromises()
    expect(onBack).toHaveBeenCalledTimes(1)

    const restart = wrapper.get('[data-testid="config-restart"]')
    expect(restart.attributes('aria-label')).toContain('重启')
    expect(restart.attributes('title')).toContain('重启')
    expect(restart.text().trim()).toBe('')
    expect(restart.find('svg').exists()).toBe(true)

    const save = wrapper.get('[data-testid="config-save"]')
    expect(save.attributes('aria-label')).toBeTruthy()
    expect(save.attributes('title')).toBeTruthy()
    expect(save.text().trim()).toBe('')
    expect(save.find('svg').exists()).toBe(true)

    // Feedback 211: header icons render at ~18px inside square icon buttons.
    for (const testid of ['config-back', 'config-restart', 'config-save']) {
      const icon = wrapper.get(`[data-testid="${testid}"] svg`)
      expect(icon.attributes('width'), testid).toBe('18')
      expect(icon.attributes('height'), testid).toBe('18')
    }
    expect(restart.classes()).toContain('config-icon-btn')
    expect(save.classes()).toContain('config-icon-btn')
  })

  it('styles config header icon buttons square and centered with ~18px icons (feedback 211)', () => {
    const files = [
      'src/components/LeaderConfig.vue',
      'src/components/leader/LeaderConfigPanel.vue',
    ]
    for (const file of files) {
      const source = readFileSync(resolve(process.cwd(), file), 'utf8')
      const match = source.match(/\.config-icon-btn\s*\{([^}]*)\}/)
      expect(match, file).not.toBeNull()
      const rule = match?.[1] ?? ''
      expect(rule, file).toContain('width: 32px')
      expect(rule, file).toContain('height: 32px')
      expect(rule, file).toContain('padding: 0')
      expect(rule, file).toContain('display: inline-flex')
      expect(rule, file).toContain('align-items: center')
      expect(rule, file).toContain('justify-content: center')
    }
    // Feedback 209: switch rows keep the left label and the switch aligned on
    // the same center line.
    const settingsCss = readFileSync(resolve(process.cwd(), 'src/styles/settings.css'), 'utf8')
    expect(settingsCss).toMatch(/\.ui-field--row[^{]*\.switch[^{]*\{[^}]*align-items:\s*center/)
  })

  it('shows the now summary without repeating machine info, and keeps node info in basic', async () => {
    const { wrapper } = await mountPage()
    expect(wrapper.get('[data-testid="config-now-status"]').text()).toContain('空闲')
    expect(wrapper.find('[data-testid="config-sub"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="config-agent-status"]').exists()).toBe(false)
    expect(wrapper.find('.config-sub').exists()).toBe(false)
    const nowCard = wrapper.get('.config-now-card')
    expect(nowCard.classes()).toContain('ui-settings-card')
    // 046: no duplicated machine/node facts in the now card.
    expect(nowCard.text()).not.toContain('所在机器')
    expect(nowCard.find('[data-testid="config-now-node"]').exists()).toBe(false)
    // 045: restart uses the power icon.
    expect(wrapper.get('[data-testid="config-restart"] svg').attributes('data-icon')).toBe('power')
    // 047: basic uses left-label/right-control rows instead of the old 2-col grid.
    const basic = wrapper.get('[data-testid="config-section-basic"]')
    expect(basic.find('.form-grid').exists()).toBe(false)
    const rows = basic.findAll('.ui-field--row')
    // Feedback 209: the 继承上级配置 row was removed, leaving 7 editable rows.
    expect(rows).toHaveLength(7)
    expect(basic.get('[data-testid="config-agent-slug"]').text()).toBe('leader-1')
    expect(basic.text()).toContain('Node A')
    expect(basic.text()).toContain('node-a')
  })

  it('shows only meaningful workspace bindings and drops duplicated worktree/room/site rows', async () => {
    const { wrapper } = await mountPage()
    const basic = wrapper.get('[data-testid="config-section-basic"]')
    expect(basic.text()).toContain('工作区绑定（只读）')
    expect(basic.get('[data-testid="config-workspace-path"]').exists()).toBe(true)
    expect(basic.get('[data-testid="config-workspace-project"]').exists()).toBe(true)
    expect(basic.get('[data-testid="config-workspace-branch"]').exists()).toBe(true)
    const readonly = basic.get('.config-readonly')
    expect(readonly.text()).not.toContain('worktree')
    expect(readonly.text()).not.toContain('当前房间')
    expect(readonly.text()).not.toContain('site')
  })

  it('renders tools and permissions as shared setting rows with hints', async () => {
    const { wrapper } = await mountPage()
    const tools = wrapper.get('[data-testid="config-section-tools"]')
    const rows = tools.findAll('.ui-row--setting')
    expect(rows).toHaveLength(2)
    expect(rows[0].find('.ui-row-label .ui-hint').exists()).toBe(true)
    expect(rows[1].find('.ui-row-label .ui-hint').exists()).toBe(true)
    expect(tools.find('.switch-copy').exists()).toBe(false)
    expect(tools.get('[data-testid="config-allow-create-niuma"]').classes()).toContain('switch')
    expect(tools.get('[data-testid="config-max-niuma"]').classes()).toContain('input')
  })

  it('removes every Boss UI entry for creating niuma', async () => {
    const { wrapper } = await mountPage()
    const team = wrapper.get('[data-testid="team-panel"]')
    expect(team.find('[data-testid="niuma-create"]').exists()).toBe(false)
    expect(team.text()).not.toContain('创建 niuma')
    expect(team.find('[data-testid="team-empty"]').text()).toContain('niuma 由 leader 招聘')
  })

  it('keeps fixed prompt layers collapsible and closed by default, including the fallback body', async () => {
    const { wrapper } = await mountPage({ configPrompt: '' })
    for (const id of ['config-layer-common', 'config-layer-role', 'config-layer-hardrules']) {
      const layer = wrapper.get(`[data-testid="${id}"]`)
      expect(layer.element.tagName).toBe('DETAILS')
      expect(layer.classes()).toContain('ui-collapse')
      expect(layer.attributes('open')).toBeUndefined()
      expect(layer.find('summary').exists()).toBe(true)
    }
    expect(wrapper.get('[data-testid="config-layer-common"]').text()).toContain('共同提示词正文')
    expect(wrapper.get('[data-testid="config-layer-role"]').text()).toContain('Leader 预览角色提示词')
    expect(wrapper.get('[data-testid="config-layer-hardrules"]').text()).toContain('硬规则正文')
    const fallback = wrapper.get('[data-testid="config-persona-fallback-body"]')
    expect(fallback.element.tagName).toBe('DETAILS')
    expect(fallback.attributes('open')).toBeUndefined()
    expect(fallback.text()).toContain('默认 Leader 人格回退正文')
    ;(fallback.element as HTMLDetailsElement).open = true
    expect(fallback.attributes('open')).toBeDefined()
  })

  it('keeps every editable basic field while moving helper copy into tooltips', async () => {
    const { wrapper } = await mountPage()
    const basic = wrapper.get('[data-testid="config-section-basic"]')
    for (const testid of [
      'config-name-input',
      'config-agent-slug',
      'config-runtime-select',
      'config-provider-input',
      'config-language-select',
      'config-workspace-path',
      'config-workspace-project',
      'config-workspace-branch',
    ]) {
      expect(basic.find(`[data-testid="${testid}"]`).exists(), testid).toBe(true)
    }
    expect(basic.text()).not.toContain('显示名可改')
    expect(basic.text()).not.toContain('由创建时选择')
    expect(basic.text()).not.toContain('只列该 leader 所在节点上报的 runtime')
    expect(basic.text()).not.toContain('DSH 等可指定 provider')
    expect(basic.text()).not.toContain('继承` 标记来自 GET')
    expect(basic.get('[data-testid="config-name-input"]').attributes('title')).toContain('显示名可改')
    expect(basic.get('[data-testid="config-runtime-select"]').attributes('title')).toContain('runtime')
    expect(basic.get('[data-testid="config-provider-input"]').attributes('title')).toContain('provider')
    // Feedback 209: the confusing 继承上级配置 switch row is gone from the UI.
    expect(basic.find('[data-testid="config-inherit-toggle"]').exists()).toBe(false)
    expect(basic.text()).not.toContain('继承上级配置')
  })
})

describe('Agent 页：权限（去掉工作区/网络开关）', () => {
  it('hides workspace/network switches and keeps the server values in the save payload', async () => {
    const agent = baseAgent()
    agent.effectiveConfig = {
      ...agent.effectiveConfig,
      permissions: {
        allowCreateNiuma: true,
        workspaceAccess: false,
        networkAccess: false,
        maxNiuma: 5,
      },
    }
    const { wrapper } = await mountPage({ agent })
    const tools = wrapper.get('[data-testid="config-section-tools"]')
    expect(tools.find('[data-testid="config-workspace-access"]').exists()).toBe(false)
    expect(tools.find('[data-testid="config-network-access"]').exists()).toBe(false)
    expect(tools.text()).not.toContain('允许工作区操作')
    expect(tools.text()).not.toContain('允许网络访问')
    expect(tools.text()).not.toContain('权限只影响该 leader')
    expect(tools.find('[data-testid="config-allow-create-niuma"]').exists()).toBe(true)
    expect(tools.find('[data-testid="config-max-niuma"]').exists()).toBe(true)

    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()
    const patch = mocks.patchAgentConfigResult.mock.calls.at(-1)?.[1] as Record<string, unknown>
    expect(patch.permissions).toMatchObject({
      allowCreateNiuma: true,
      workspaceAccess: false,
      networkAccess: false,
    })
  })
})

describe('Agent 页：重启等待状态', () => {
  it('shows the pending-restart status in the now section and on niuma rows', async () => {
    const { wrapper } = await mountPage({
      agent: baseAgent({ status: 'busy', statusRaw: 'running', restartPending: true }),
    })
    expect(wrapper.get('[data-testid="config-now-restart-pending"]').text()).toContain('等待空下来后重启')

    const worker: Agent = {
      id: 'majestic-jerry',
      name: '阿牛',
      role: 'niuma',
      runtime: 'OpenCode',
      model: 'model-a',
      status: 'busy',
      statusRaw: 'running',
      leaderId: 'leader-1',
      nodeId: 'node-a',
      restartPending: true,
    }
    mocks.team.workersFor.mockReturnValue([worker])
    const pendingRow = await mountPage()
    expect(pendingRow.wrapper.get('[data-testid="niuma-restart-pending"]').text()).toContain(
      '等待空下来后重启',
    )
  })
})

describe('Agent 页：团队卡片重启', () => {
  const worker: Agent = {
    id: 'majestic-jerry',
    name: '阿牛',
    role: 'niuma',
    runtime: 'Fake (dev/E2E)',
    status: 'idle',
    statusRaw: 'idle',
    leaderId: 'leader-1',
    nodeId: 'node-a',
  }

  it('confirms then restarts a niuma through the existing restart API', async () => {
    mocks.team.workersFor.mockReturnValue([worker])
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    const row = wrapper.get('[data-testid="niuma-row"]')
    expect(row.text()).toContain('阿牛')

    await row.get('[data-testid="niuma-restart"]').trigger('click')
    await flushPromises()
    expect(ui.confirmRequest?.confirmTestId).toBe('niuma-restart-confirm')
    expect(mocks.restartAgent).not.toHaveBeenCalled()

    ui.resolveConfirm({ ok: true })
    await flushPromises()
    expect(mocks.restartAgent).toHaveBeenCalledWith('majestic-jerry')
  })

  it('does not restart when the confirmation is cancelled', async () => {
    mocks.team.workersFor.mockReturnValue([worker])
    const { wrapper, pinia } = await mountPage()
    const ui = useUiStore(pinia)
    await wrapper.get('[data-testid="niuma-restart"]').trigger('click')
    await flushPromises()
    ui.resolveConfirm({ ok: false })
    await flushPromises()
    expect(mocks.restartAgent).not.toHaveBeenCalled()
  })
})

describe('Agent 页：niuma 配置保存后重启选择', () => {
  const worker: Agent = {
    id: 'majestic-jerry',
    name: '阿牛',
    role: 'niuma',
    runtime: 'OpenCode',
    model: 'model-a',
    status: 'idle',
    statusRaw: 'idle',
    leaderId: 'leader-1',
    nodeId: 'node-a',
    effectiveConfig: {
      role: 'niuma',
      runtime: 'opencode',
      model: 'model-a',
      prompt: '负责实现与自测',
      skills: [],
      inheritLeaderConfig: true,
    },
  }

  function configuredResult(overrides: Partial<Agent> = {}, effective = worker.effectiveConfig) {
    const agent = { ...worker, ...overrides }
    return {
      agent,
      config: {},
      effectiveConfig: { ...effective, model: agent.model ?? effective?.model },
      hotReloaded: false,
    }
  }

  async function openNiumaConfig() {
    mocks.team.workersFor.mockReturnValue([worker])
    const mounted = await mountPage()
    await mounted.wrapper.get('[data-testid="niuma-config"]').trigger('click')
    await flushPromises()
    const dialog = mounted.wrapper.get('[data-testid="worker-dialog"]')
    return { ...mounted, dialog }
  }

  it('changing a niuma model asks now vs wait; wait schedules when=idle and shows the scheduled hint', async () => {
    const { wrapper, dialog, pinia } = await openNiumaConfig()
    const ui = useUiStore(pinia)
    mocks.team.configure.mockResolvedValueOnce(configuredResult({ model: 'model-b' }))
    mocks.restartAgent.mockResolvedValueOnce({
      ...worker,
      model: 'model-b',
      status: 'busy',
      statusRaw: 'running',
      restartPending: true,
    })

    await dialog.get('[data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await dialog.trigger('submit')
    await flushPromises()

    expect(mocks.team.configure).toHaveBeenCalledWith(
      'majestic-jerry',
      expect.objectContaining({ model: 'model-b' }),
    )
    expect(ui.confirmRequest).toMatchObject({
      confirmLabel: '现在重启',
      cancelLabel: '等它空下来',
      confirmTestId: 'niuma-config-save-restart-confirm',
      cancelTestId: 'niuma-config-save-restart-cancel',
    })
    ui.resolveConfirm({ ok: false })
    await flushPromises()
    expect(mocks.restartAgent).toHaveBeenCalledTimes(1)
    expect(mocks.restartAgent).toHaveBeenCalledWith('majestic-jerry', { when: 'idle' })
    const feedback = wrapper.get('[data-testid="config-feedback"]').text()
    expect(feedback).toContain('已安排：等 niuma「阿牛」空下来后自动重启生效')
  })

  it('choosing now restart on a niuma calls the immediate restart API', async () => {
    const { wrapper, dialog, pinia } = await openNiumaConfig()
    const ui = useUiStore(pinia)
    mocks.team.configure.mockResolvedValueOnce(configuredResult({ model: 'model-b' }))
    mocks.restartAgent.mockResolvedValueOnce({ ...worker, model: 'model-b', status: 'idle' })

    await dialog.get('[data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await dialog.trigger('submit')
    await flushPromises()
    expect(ui.confirmRequest?.confirmTestId).toBe('niuma-config-save-restart-confirm')
    ui.resolveConfirm({ ok: true })
    await flushPromises()

    expect(mocks.restartAgent).toHaveBeenCalledWith('majestic-jerry')
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('niuma「阿牛」已重启')
  })

  it('niuma scheduling failure shows config saved but restart failed and does not claim success', async () => {
    const { wrapper, dialog, pinia } = await openNiumaConfig()
    const ui = useUiStore(pinia)
    mocks.team.configure.mockResolvedValueOnce(configuredResult({ model: 'model-b' }))
    mocks.restartAgent.mockRejectedValueOnce(new Error('hub busy'))

    await dialog.get('[data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await dialog.trigger('submit')
    await flushPromises()
    ui.resolveConfirm({ ok: false })
    await flushPromises()

    expect(wrapper.get('[data-testid="config-error"]').text()).toContain(
      '配置已保存，但安排重启失败：hub busy',
    )
    expect(wrapper.find('[data-testid="config-feedback"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('已安排')
    expect(wrapper.find('[data-testid="config-restart-retry"]').exists()).toBe(true)
  })

  it('saving only a niuma prompt shows next-message feedback without asking to restart', async () => {
    const { wrapper, dialog, pinia } = await openNiumaConfig()
    const ui = useUiStore(pinia)
    mocks.team.configure.mockResolvedValueOnce(configuredResult())

    await dialog.get('[data-testid="niuma-config-prompt"]').setValue('新的职责')
    await dialog.trigger('submit')
    await flushPromises()

    expect(mocks.team.configure).toHaveBeenCalledWith(
      'majestic-jerry',
      expect.objectContaining({ prompt: '新的职责' }),
    )
    expect(ui.confirmRequest).toBeNull()
    expect(mocks.restartAgent).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('下一条消息自动生效')
  })
})

describe('Agent 页：出错/离线原因、重试与换模型', () => {
  it('shows classified error reason, raw detail and retries with refresh/failure reason', async () => {
    const errorAgent = baseAgent({
      status: 'error',
      statusRaw: 'error',
      model: 'model-b',
      lastError: 'provider said no',
      lastErrorKind: 'model_unavailable',
      lastErrorAt: '2026-12-25T10:00:00Z',
    })
    const { wrapper } = await mountPage({ agent: errorAgent })
    const lastError = wrapper.get('[data-testid="config-now-last-error"]')
    expect(lastError.text()).toContain('模型 model-b 不可用')
    expect(lastError.text()).toContain('provider said no')
    expect(lastError.attributes('title')).toBe('2026-12-25T10:00:00Z')
    expect(lastError.classes()).toContain('config-now-error')
    expect(wrapper.get('[data-testid="config-now-retry"]').exists()).toBe(true)

    const recovered = baseAgent({
      status: 'idle',
      statusRaw: 'idle',
      lastError: undefined,
      lastErrorKind: undefined,
    })
    mocks.getAgentDetail.mockResolvedValue(detailFor(recovered))
    mocks.retryAgent.mockResolvedValue(recovered)
    await wrapper.get('[data-testid="config-now-retry"]').trigger('click')
    await flushPromises()
    expect(mocks.retryAgent).toHaveBeenCalledWith('leader-1')
    expect(mocks.getAgentDetail.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(wrapper.get('[data-testid="config-now-last-error"]').text()).toBe('—')
    expect(wrapper.find('[data-testid="config-now-retry"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('已重试')

    mocks.retryAgent.mockRejectedValueOnce(new Error('retry boom'))
    const errorAgain = baseAgent({ status: 'error', statusRaw: 'error', lastErrorKind: 'timeout', lastError: 'turn stalled' })
    mocks.getAgentDetail.mockResolvedValue(detailFor(errorAgain))
    const mounted = await mountPage({ agent: errorAgain })
    await mounted.wrapper.get('[data-testid="config-now-retry"]').trigger('click')
    await flushPromises()
    expect(mounted.wrapper.get('[data-testid="config-error"]').text()).toContain('重试失败：retry boom')
  })

  it('shows offline machine/duration as the now error', async () => {
    const offlineNode: ExecutionNode = {
      ...NODE,
      status: 'offline',
      lastSeenAt: new Date(Date.now() - 5 * 60_000 - 30_000).toISOString(),
    }
    const { wrapper } = await mountPage({
      agent: baseAgent({ lastError: undefined, lastErrorKind: undefined }),
      node: offlineNode,
    })
    const lastError = wrapper.get('[data-testid="config-now-last-error"]')
    expect(lastError.text()).toContain('Node A')
    expect(lastError.text()).toContain('断开了')
    expect(lastError.text()).toContain('5 分钟')
    expect(lastError.classes()).toContain('config-now-error')
    expect(wrapper.get('[data-testid="config-now-retry"]').exists()).toBe(true)
  })

  it('now-section change model patches, auto-restarts, and reports failures', async () => {
    const errorAgent = baseAgent({
      status: 'error',
      statusRaw: 'error',
      lastError: 'model bad',
      lastErrorKind: 'model_unavailable',
      model: 'model-a',
    })
    const { wrapper } = await mountPage({ agent: errorAgent })
    const recovered = baseAgent({
      status: 'idle',
      statusRaw: 'idle',
      model: 'model-b',
      lastError: undefined,
      lastErrorKind: undefined,
    })
    mocks.getAgentDetail.mockResolvedValue(detailFor(recovered))
    mocks.patchAgentConfig.mockResolvedValue({ ...errorAgent, model: 'model-b' })
    mocks.restartAgent.mockResolvedValue(recovered)

    await wrapper.get('[data-testid="config-now-change-model"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="config-now-model-panel"]').exists()).toBe(true)
    await wrapper
      .get('[data-testid="config-now-model-panel"] [data-testid="model-option"][data-model-id="model-b"]')
      .trigger('click')
    await flushPromises()
    expect(mocks.patchAgentConfig).toHaveBeenCalledWith('leader-1', { model: 'model-b' })
    expect(mocks.restartAgent).toHaveBeenCalledWith('leader-1')
    expect(mocks.patchAgentConfig.mock.invocationCallOrder[0]).toBeLessThan(
      mocks.restartAgent.mock.invocationCallOrder[0],
    )
    expect(wrapper.get('[data-testid="config-now-last-error"]').text()).toBe('—')
    expect(wrapper.get('[data-testid="config-feedback"]').text()).toContain('换模型')

    mocks.restartAgent.mockClear()
    mocks.patchAgentConfig.mockClear()
    const failing = await mountPage({ agent: errorAgent })
    mocks.patchAgentConfig.mockRejectedValueOnce(new Error('patch boom'))
    await failing.wrapper.get('[data-testid="config-now-change-model"]').trigger('click')
    await flushPromises()
    await failing.wrapper
      .get('[data-testid="config-now-model-panel"] [data-testid="model-option"][data-model-id="model-b"]')
      .trigger('click')
    await flushPromises()
    expect(mocks.restartAgent).not.toHaveBeenCalled()
    expect(failing.wrapper.get('[data-testid="config-error"]').text()).toContain('换模型失败：patch boom')
  })
})

describe('Agent 页：视觉清理（反馈 098–106、131）', () => {
  it('drops the directory title and keeps the directory aligned with the first section', async () => {
    const { wrapper } = await mountPage()
    const index = wrapper.get('.settings-index')
    expect(index.attributes('role')).toBe('navigation')
    expect(index.find('.settings-index-title').exists()).toBe(false)
    expect(index.text()).not.toContain('配置')
    expect(wrapper.get('[data-testid="config-tab-now"]').exists()).toBe(true)
  })

  it('renders the shared split shell and section structure without the old index title', async () => {
    const { wrapper } = await mountPage()
    const root = wrapper.get('[data-testid="leader-config-panel"]')
    expect(root.classes()).toContain('settings-shell')
    expect(root.find('aside.split-index.ui-split__index').exists()).toBe(true)
    const nowSection = wrapper.get('[data-testid="config-section-now"]')
    expect(nowSection.classes()).toContain('set-section')
    // 104: the now section no longer explains itself with a long description.
    expect(nowSection.find('.config-section-desc').exists()).toBe(false)
  })

  it('removes the persona template description under the picker and the save-as description field', async () => {
    const template = {
      id: 'tpl-design',
      name: '设计型',
      description: '有产品审美的设计工程师型 Leader 风格',
      body: '设计人格正文',
      role: 'leader',
      builtin: true,
      enabled: true,
    }
    const { wrapper } = await mountPage({ personaTemplateId: 'tpl-design', templates: [template] })
    const picker = wrapper.get('[data-testid="config-template-picker"]')
    expect(picker.text()).toContain('设计型')
    expect(wrapper.find('[data-testid="config-template-desc"]').exists()).toBe(false)
    expect(picker.text()).not.toContain(template.description)

    await wrapper.get('[data-testid="config-save-template"]').trigger('click')
    await flushPromises()
    const dialog = document.body.querySelector<HTMLElement>('[data-testid="config-template-save-dialog"]')
    expect(dialog).not.toBeNull()
    expect(dialog?.querySelector('[data-testid="config-template-desc-input"]')).toBeNull()
    expect(dialog?.textContent).not.toContain('说明（可选）')
    expect(dialog?.textContent).not.toContain('把当前人格正文复制成一个自定义模板')
    expect(dialog?.querySelector('[data-testid="config-template-name"]')).not.toBeNull()
    expect(dialog?.querySelector('[data-testid="config-template-body"]')).not.toBeNull()
    wrapper.unmount()
  })

  it('inherits effective config without the removed toggle and saves edits as overrides (feedback 209)', async () => {
    const base = baseAgent()
    const agent = baseAgent({
      effectiveConfig: { ...base.effectiveConfig, language: 'en', inheritLeaderConfig: true },
    })
    const { wrapper } = await mountPage({ agent })
    const basic = wrapper.get('[data-testid="config-section-basic"]')
    expect(basic.find('[data-testid="config-inherit-toggle"]').exists()).toBe(false)
    expect(basic.text()).not.toContain('继承上级配置')
    // Unset stored language still shows the inherited effective value.
    const language = basic.get('[data-testid="config-language-select"]')
    expect((language.element as HTMLSelectElement).value).toBe('en')

    await language.setValue('zh')
    await wrapper.get('[data-testid="config-save"]').trigger('click')
    await flushPromises()
    const patch = mocks.patchAgentConfigResult.mock.calls.at(-1)?.[1] as Record<string, unknown>
    expect(patch.language).toBe('zh')
    // Internal round-trip keeps the stored inherit flag without exposing a switch.
    expect(patch.inheritLeaderConfig).toBe(true)
  })

  it('renders niuma stop as an icon-only button with stop label/title and keeps it clickable', async () => {
    const worker: Agent = {
      id: 'majestic-jerry',
      name: '阿牛',
      role: 'niuma',
      runtime: 'Fake (dev/E2E)',
      status: 'idle',
      statusRaw: 'idle',
      leaderId: 'leader-1',
      nodeId: 'node-a',
    }
    mocks.team.workersFor.mockReturnValue([worker])
    mocks.team.stop = vi.fn(async () => worker)
    const { wrapper } = await mountPage()
    const stop = wrapper.get('[data-testid="niuma-stop"]')
    expect(stop.text().trim()).toBe('')
    expect(stop.attributes('aria-label')).toBe('停止')
    expect(stop.attributes('title')).toBe('停止')
    expect(stop.find('svg').exists()).toBe(true)
    await stop.trigger('click')
    await flushPromises()
    expect(mocks.team.stop).toHaveBeenCalledWith('majestic-jerry')
  })
})
