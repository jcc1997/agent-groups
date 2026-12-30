import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Onboarding from '../../src/components/Onboarding.vue'
import InfoCarousel from '../../src/components/ui/InfoCarousel.vue'
import { setupRedirect, shouldShowSetup } from '../../src/lib/setupGate'
import { ApiError } from '../../src/api/client'
import type { Agent, CoSInfo, CreateCoSInput, MetaInfo } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'

const mocks = vi.hoisted(() => ({
  getMeta: vi.fn(),
  listNodes: vi.fn(),
  refreshNodeModels: vi.fn(),
  renameNode: vi.fn(),
  issueNodeJoinToken: vi.fn(),
  getCoS: vi.fn(),
  createCoS: vi.fn(),
  startAgent: vi.fn(),
  patchAgentConfigResult: vi.fn(),
  patchSettings: vi.fn(),
}))

vi.mock('../../src/api/meta', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/meta')>()
  return { ...actual, getMeta: mocks.getMeta }
})
vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return {
    ...actual,
    listNodes: mocks.listNodes,
    refreshNodeModels: mocks.refreshNodeModels,
    renameNode: mocks.renameNode,
    issueNodeJoinToken: mocks.issueNodeJoinToken,
  }
})
vi.mock('../../src/api/cos', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/cos')>()
  return { ...actual, getCoS: mocks.getCoS, createCoS: mocks.createCoS }
})
vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return {
    ...actual,
    startAgent: mocks.startAgent,
    patchAgentConfigResult: mocks.patchAgentConfigResult,
  }
})
vi.mock('../../src/api/settings', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/settings')>()
  return { ...actual, patchSettings: mocks.patchSettings }
})

function metaFixture(overrides: Partial<MetaInfo> = {}): MetaInfo {
  return {
    version: '1.2.3',
    apiVersion: 'v1',
    dbSchemaVersion: 100,
    dataDir: '/tmp/setup-test-data',
    logDir: '/tmp/setup-test-data/logs',
    logs: {},
    publicUrl: 'http://hub.test',
    runtimes: [],
    onboardingCompleted: false,
    needsCoS: false,
    ...overrides,
  }
}

function nodeFixture(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
    id: 'local-node',
    name: 'MacBook Pro',
    status: 'online',
    local: true,
    version: '1.0.0',
    platform: 'darwin',
    arch: 'arm64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    runtimes: [
      {
        id: 'claude',
        version: '2.0.0',
        models: ['claude-sonnet', 'claude-haiku', 'claude-opus'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
      },
    ],
    ...overrides,
  }
}

function cosAgentFixture(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'cos',
    name: 'Old Humpy',
    role: 'cos',
    runtime: 'Claude Code',
    model: 'claude-sonnet',
    provider: '',
    status: 'idle',
    statusRaw: 'created',
    nodeId: 'local-node',
    ...overrides,
  }
}

function cosInfoFixture(agentOverrides: Partial<Agent> = {}): CoSInfo {
  const agent = cosAgentFixture(agentOverrides)
  const runtime = agent.runtime === 'OpenCode' ? 'opencode' : agent.runtime === 'Claude Code' ? 'claude' : agent.runtime.toLowerCase()
  const config = { runtime, model: agent.model ?? '', provider: agent.provider ?? '' }
  return {
    agent,
    config,
    effectiveConfig: { runtime, model: agent.model ?? '', provider: agent.provider ?? '' },
    prompt: '',
    skills: ['managing-up'],
    currentRoomId: 'room-boss',
    roomId: 'room-boss',
    unreadCount: 0,
  }
}

function cosFromCreateInput(input: CreateCoSInput): CoSInfo {
  const agent = cosAgentFixture({
    name: input.name || 'Old Humpy',
    runtime: input.runtime,
    model: input.model ?? '',
    provider: input.provider ?? '',
    status: 'idle',
    statusRaw: 'created',
    nodeId: input.nodeId ?? 'local-node',
  })
  return {
    agent,
    config: { runtime: input.runtime, model: input.model ?? '', provider: input.provider ?? '' },
    effectiveConfig: { runtime: input.runtime, model: input.model ?? '', provider: input.provider ?? '' },
    prompt: '',
    skills: ['managing-up'],
    currentRoomId: 'room-boss',
    roomId: 'room-boss',
    unreadCount: 0,
  }
}

let metaState: MetaInfo
let cosState: CoSInfo | null

function setCos(agentOverrides: Partial<Agent>): void {
  const info = cosInfoFixture(agentOverrides)
  // Keep the raw runtime id in config/effectiveConfig aligned with the agent fixture.
  cosState = info
}

async function mountSetup() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/setup', name: 'setup', component: { template: '<div />' } },
      { path: '/rooms', name: 'leaders', component: { template: '<div />' } },
    ],
  })
  await router.push('/setup')
  await router.isReady()
  const pinia = createPinia()
  setActivePinia(pinia)
  const wrapper = mount(Onboarding, { global: { plugins: [pinia, router] } })
  await settle()
  return { wrapper, router }
}

async function settle(): Promise<void> {
  await flushPromises()
  await nextTick()
  await flushPromises()
}

async function clickNext(wrapper: ReturnType<typeof mount>): Promise<void> {
  await wrapper.get('[data-testid="setup-next"]').trigger('click')
  await settle()
}

async function clickPrimary(wrapper: ReturnType<typeof mount>): Promise<void> {
  await wrapper.get('[data-testid="setup-cos-create"]').trigger('click')
  await settle()
  await settle()
}

async function pickModel(wrapper: ReturnType<typeof mount>, modelId: string): Promise<void> {
  const option = wrapper
    .findAll('[data-testid="model-option"]')
    .find((item) => item.attributes('data-model-id') === modelId)
  expect(option, `model option ${modelId}`).toBeTruthy()
  await option!.trigger('click')
  await settle()
}

beforeEach(() => {
  vi.clearAllMocks()
  metaState = metaFixture()
  cosState = null
  mocks.getMeta.mockImplementation(async () => metaState)
  mocks.getCoS.mockImplementation(async () => cosState)
  mocks.listNodes.mockResolvedValue([nodeFixture()])
  mocks.refreshNodeModels.mockResolvedValue(undefined)
  mocks.renameNode.mockImplementation(async (id: string, name: string) => {
    const list = (await mocks.listNodes()) as ExecutionNode[]
    const current = list.find((node) => node.id === id)
    return current ? { ...current, name } : undefined
  })
  mocks.issueNodeJoinToken.mockResolvedValue({
    token: 'join-token-secret-value',
    expiresAt: '2026-12-26T12:00:00Z',
  })
  mocks.createCoS.mockImplementation(async (input: CreateCoSInput) => {
    cosState = cosFromCreateInput(input)
    return { agent: cosState.agent, roomId: 'room-boss' }
  })
  mocks.startAgent.mockImplementation(async (id: string) => {
    if (id !== 'cos' || !cosState) {
      throw new ApiError('NOT_FOUND', 'agent not found', { status: 404 })
    }
    cosState = {
      ...cosState,
      agent: { ...cosState.agent, status: 'idle', statusRaw: 'idle', lastError: undefined },
    }
    return cosState.agent
  })
  mocks.patchAgentConfigResult.mockImplementation(async (id: string, patch: Record<string, unknown>) => {
    if (id !== 'cos' || !cosState) {
      throw new ApiError('NOT_FOUND', 'agent not found', { status: 404 })
    }
    const nextAgent: Agent = { ...cosState.agent }
    if (typeof patch.name === 'string') nextAgent.name = patch.name
    if (typeof patch.runtime === 'string') nextAgent.runtime = patch.runtime
    if (typeof patch.model === 'string') nextAgent.model = patch.model
    if (typeof patch.provider === 'string') nextAgent.provider = patch.provider
    if (typeof patch.nodeId === 'string') nextAgent.nodeId = patch.nodeId
    cosState = {
      ...cosState,
      agent: nextAgent,
      config: { ...cosState.config, ...patch },
      effectiveConfig: { ...(cosState.effectiveConfig ?? {}), ...patch },
    }
    return { agent: cosState.agent, config: cosState.config }
  })
  mocks.patchSettings.mockImplementation(async (patch: Record<string, unknown>) => {
    const onboarding = patch.onboarding as { completed?: boolean } | undefined
    if (onboarding?.completed === true) {
      if (!cosState) throw new ApiError('COS_REQUIRED', 'cos is required', { status: 409 })
      metaState = { ...metaState, onboardingCompleted: true, needsCoS: false }
    }
    return { settings: {} as never, restartRequired: false }
  })
})

afterEach(() => {
  delete (window.navigator as unknown as { clipboard?: unknown }).clipboard
})

describe('listNodes additive local field', () => {
  it('reads local / isLocal / is_local and leaves older nodes undefined', async () => {
    const actual = await vi.importActual<typeof import('../../src/api/nodes')>('../../src/api/nodes')
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      text: async () =>
        JSON.stringify({
          ok: true,
          data: {
            nodes: [
              { id: 'a', name: 'A', status: 'online', local: true },
              { id: 'b', name: 'B', status: 'online', isLocal: true },
              { id: 'c', name: 'C', status: 'online' },
            ],
          },
        }),
    } as unknown as Response)
    vi.stubGlobal('fetch', fetchMock)

    const nodes = await actual.listNodes()

    expect(nodes.map((node) => node.local)).toEqual([true, true, undefined])
  })
})

describe('two-step first-run setup', () => {
  it('shows the local node and its runtime/model info, and advances to step 2', async () => {
    const { wrapper } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('1 / 2')
    expect(wrapper.get('h1').text()).toBe('接入 Node')
    expect(wrapper.get('[data-testid="setup-local-node"]').text()).toContain('MacBook Pro')
    expect(wrapper.get('[data-testid="setup-local-node"]').text()).toContain('在线')
    const claudeRow = wrapper.get('[data-testid="setup-runtime-row"][data-runtime-id="claude"]')
    expect(claudeRow.text()).toContain('Claude Code')
    expect(claudeRow.text()).toContain('3 个模型')
    expect(wrapper.text()).toContain('3 个模型')
    expect(wrapper.text()).not.toContain('/ 08')
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeUndefined()

    await clickNext(wrapper)

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect(wrapper.get('h1').text()).toBe('创建 Chief of Stuffs')
    expect(wrapper.find('[data-testid="setup-cos-step"]').exists()).toBe(true)
    const runtime = wrapper.get('[data-testid="setup-cos-runtime"]').element as HTMLSelectElement
    expect(runtime.value).toBe('claude')
    expect(wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))).toEqual([
      'claude-sonnet',
      'claude-haiku',
      'claude-opus',
    ])
    expect(wrapper.find('[data-testid="setup-next"]').exists()).toBe(false)
  })

  it('explains missing runtimes, rechecks via /meta + /nodes, then allows continuing', async () => {
    metaState = metaFixture({
      runtimes: [
        { id: 'claude', name: 'Claude Code', state: 'missing', stateRaw: 'missing', models: [] },
        {
          id: 'codex',
          name: 'Codex',
          state: 'unsupported',
          stateRaw: 'unsupported',
          models: [],
          message: '版本过旧',
        },
      ],
    })
    mocks.listNodes.mockResolvedValue([
      nodeFixture({ runtimes: [], modelsRefresh: true }),
    ])

    const { wrapper } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('1 / 2')
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="setup-no-runtime"]').text()).toContain('没有检测到可用 Runtime')
    expect(wrapper.get('[data-testid="setup-install-hints"]').text()).toContain('Claude Code 未安装')
    expect(wrapper.get('[data-testid="setup-install-hints"]').text()).toContain('Codex 版本不支持')
    expect(
      wrapper.get('[data-testid="setup-runtime-row"][data-runtime-id="claude"]').text(),
    ).toContain('未安装')
    expect(
      wrapper.get('[data-testid="setup-runtime-row"][data-runtime-id="codex"]').text(),
    ).toContain('版本不支持')

    // User installs Claude Code; recheck pulls fresh /meta + /nodes.
    metaState = metaFixture({
      runtimes: [{ id: 'claude', name: 'Claude Code', state: 'ready', stateRaw: 'ready', models: ['m1', 'm2', 'm3'] }],
    })
    mocks.listNodes.mockResolvedValue([
      nodeFixture({
        runtimes: [
          {
            id: 'claude',
            version: '2.0.0',
            models: ['m1', 'm2', 'm3'],
            modelsSource: 'probe',
            modelsStatus: 'ok',
          },
        ],
      }),
    ])
    mocks.refreshNodeModels.mockClear()

    await wrapper.get('[data-testid="setup-recheck"]').trigger('click')
    await settle()

    expect(mocks.getMeta).toHaveBeenCalledTimes(2)
    expect(mocks.listNodes.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeUndefined()
    expect(
      wrapper.get('[data-testid="setup-runtime-row"][data-runtime-id="claude"]').text(),
    ).toContain('3 个模型')
    expect(wrapper.find('[data-testid="setup-no-runtime"]').exists()).toBe(false)

    // The node has models already, so no model refresh is forced.
    expect(mocks.refreshNodeModels).not.toHaveBeenCalled()

    await clickNext(wrapper)
    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect(wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))).toEqual([
      'm1',
      'm2',
      'm3',
    ])
  })

  it('calls refreshNodeModels during recheck when a runtime model probe failed', async () => {
    const brokenNode = nodeFixture({
      modelsRefresh: true,
      runtimes: [
        {
          id: 'claude',
          version: '2.0.0',
          models: [],
          modelsSource: 'probe',
          modelsStatus: 'error',
          modelsError: 'probe timeout',
        },
      ],
    })
    const fixedNode = nodeFixture({
      runtimes: [
        {
          id: 'claude',
          version: '2.0.0',
          models: ['fresh-model'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    mocks.listNodes.mockResolvedValue([brokenNode])
    mocks.refreshNodeModels.mockImplementation(async () => {
      mocks.listNodes.mockResolvedValue([fixedNode])
      return fixedNode
    })

    const { wrapper } = await mountSetup()

    await wrapper.get('[data-testid="setup-recheck"]').trigger('click')
    await settle()

    expect(mocks.refreshNodeModels).toHaveBeenCalledWith('local-node')
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeUndefined()
    await clickNext(wrapper)
    expect(wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))).toEqual([
      'fresh-model',
    ])
  })

  it('renders the new step 1 layout with real Hub info and a footer hint, then the CoS step', async () => {
    const { wrapper } = await mountSetup()

    // Step 1: title, Hub + Node carousel, real Hub meta, node list below.
    expect(wrapper.get('h1').text()).toBe('接入 Node')
    expect(wrapper.text()).toContain('Agent Groups 由 Hub 和 Node 组成')
    const nodeCarousel = wrapper.get('[data-testid="setup-node-carousel"]')
    expect(nodeCarousel.text()).toContain('Agent Groups = Hub + Node')
    expect(nodeCarousel.text()).toContain('Hub 负责团队')
    await nodeCarousel.get('[data-testid="info-carousel-next"]').trigger('click')
    expect(nodeCarousel.text()).toContain('本机 Node')
    await nodeCarousel.get('[data-testid="info-carousel-next"]').trigger('click')
    expect(nodeCarousel.text()).toContain('由 Hub 统一遥控')
    expect(wrapper.get('[data-testid="setup-hub-version"]').text()).toBe('1.2.3')
    expect(wrapper.get('[data-testid="setup-hub-data-dir"]').text()).toBe('/tmp/setup-test-data')
    expect(wrapper.get('[data-testid="setup-hub-url"]').text()).toBe('http://hub.test')
    expect(wrapper.find('[data-testid="setup-local-node"]').exists()).toBe(true)
    // The old ambiguous summary plate / footer meta / duplicate summary are gone.
    expect(wrapper.find('[data-testid="setup-summary-plate"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="setup-summary-check"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="setup-summary-next"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="setup-local-summary"]').exists()).toBe(false)
    expect(wrapper.find('.ob-foot-meta').exists()).toBe(false)
    // Next-step hint sits in the footer next to the next button, not centred alone.
    const hint = wrapper.get('footer [data-testid="setup-next-hint"]')
    expect(hint.text()).toContain('下一步')
    expect(wrapper.find('footer .ob-foot-actions [data-testid="setup-next"]').exists()).toBe(true)

    await clickNext(wrapper)
    // Step 2: 创建 Chief of Stuffs + CoS carousel + 3-column form.
    expect(wrapper.get('h1').text()).toBe('创建 Chief of Stuffs')
    const cosCarousel = wrapper.get('[data-testid="setup-cos-carousel"]')
    expect(cosCarousel.text()).toContain('Chief of Stuffs')
    expect(cosCarousel.text()).toContain('Boss')
    expect(cosCarousel.text()).toContain('Leader')
    await cosCarousel.get('[data-testid="info-carousel-next"]').trigger('click')
    expect(cosCarousel.text()).toContain('Boss → CoS → Leader / Niuma')
    expect(cosCarousel.text()).toContain('Niuma')

    const form = wrapper.get('[data-testid="setup-cos-form"]')
    expect(form.attributes('data-columns')).toBe('3')
    // Three columns: [name + Node] [Runtime] [model].
    expect(form.element.children).toHaveLength(3)
    const nameCol = form.element.children[0] as HTMLElement
    expect(nameCol.querySelector('[data-testid="setup-cos-name"]')).toBeTruthy()
    expect(nameCol.querySelector('[data-testid="setup-cos-machine"]')).toBeTruthy()
    expect(form.element.children[1].querySelector('[data-testid="setup-cos-runtime"]')).toBeTruthy()
    expect(form.element.children[2].getAttribute('data-testid')).toBe('setup-cos-model-field')
    expect(wrapper.find('footer [data-testid="setup-cos-create"]').exists()).toBe(true)
    expect(wrapper.find('footer [data-testid="setup-next-hint"]').text()).toContain('下一步')
  })

  it('keeps the model input, default placeholder and runtime hint for fake runtimes', async () => {
    mocks.listNodes.mockResolvedValue([
      nodeFixture({
        runtimes: [{ id: 'fake', version: '0.1.0', models: [], modelsSource: 'none', modelsStatus: 'unsupported' }],
      }),
    ])
    const { wrapper } = await mountSetup()
    await clickNext(wrapper)

    const model = wrapper.get('[data-testid="setup-cos-model"]')
    expect(model.attributes('placeholder')).toBe('runtime 默认')
    expect(wrapper.get('[data-testid="setup-cos-model-hint"]').text()).toContain('不支持自动获取模型列表')
    expect(wrapper.get('[data-testid="setup-cos-runtime"]').text()).toContain('可用')
    expect(wrapper.get('[data-testid="setup-cos-create"]').attributes('disabled')).toBeUndefined()
  })

  it('lists every node as a card and shows a second node once it joins', async () => {
    const local = nodeFixture({ id: 'local-node', name: 'MacBook Pro', local: true })
    const offlineB = nodeFixture({
      id: 'node-b',
      name: 'Node B',
      local: false,
      platform: 'linux',
      arch: 'amd64',
      status: 'offline',
      runtimes: [],
    })
    mocks.listNodes.mockResolvedValue([local, offlineB])

    const { wrapper } = await mountSetup()
    expect(wrapper.find('[data-testid="setup-local-node"][data-node-id="local-node"]').exists()).toBe(true)
    const offlineCard = wrapper.get('[data-testid="setup-node-card"][data-node-id="node-b"]')
    expect(offlineCard.text()).toContain('Node B')
    expect(offlineCard.text()).toContain('离线')

    // Another machine joins; the refreshed list renders it as a second card.
    const onlineB = nodeFixture({
      id: 'node-b',
      name: 'Node B',
      local: false,
      platform: 'linux',
      arch: 'amd64',
      runtimes: [
        {
          id: 'claude',
          version: '2.0.0',
          models: ['claude-sonnet', 'claude-haiku'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    mocks.listNodes.mockResolvedValue([local, onlineB])
    await wrapper.get('[data-testid="setup-refresh"]').trigger('click')
    await settle()

    const joinedCard = wrapper.get('[data-testid="setup-node-card"][data-node-id="node-b"]')
    expect(joinedCard.text()).toContain('Node B')
    expect(joinedCard.text()).toContain('在线')
    expect(joinedCard.text()).toContain('Claude Code')
    expect(joinedCard.text()).toContain('2 个模型')
  })

  it('renames a node inline from its card via PATCH /nodes/{id}', async () => {
    const { wrapper } = await mountSetup()
    const card = wrapper.get('[data-testid="setup-local-node"]')

    await card.get('[data-testid="setup-node-rename"]').trigger('click')
    const input = card.get('[data-testid="setup-node-rename-input"]')
    expect((input.element as HTMLInputElement).value).toBe('MacBook Pro')
    await input.setValue('书房 Mac')
    await card.get('[data-testid="setup-node-rename-save"]').trigger('click')
    await settle()

    expect(mocks.renameNode).toHaveBeenCalledTimes(1)
    expect(mocks.renameNode).toHaveBeenCalledWith('local-node', '书房 Mac')
    expect(wrapper.get('[data-testid="setup-local-node-name"]').text()).toBe('书房 Mac')
    expect(wrapper.find('[data-testid="setup-node-rename-input"]').exists()).toBe(false)
  })

  it('rejects an empty node name without calling the rename API', async () => {
    const { wrapper } = await mountSetup()
    const card = wrapper.get('[data-testid="setup-local-node"]')

    await card.get('[data-testid="setup-node-rename"]').trigger('click')
    await card.get('[data-testid="setup-node-rename-input"]').setValue('   ')
    await card.get('[data-testid="setup-node-rename-save"]').trigger('click')
    await settle()

    expect(mocks.renameNode).not.toHaveBeenCalled()
    expect(card.get('[data-testid="setup-node-rename-error"]').text()).toContain('名称不能为空')
  })

  it('shows a loading state on the header refresh button while refreshing', async () => {
    const { wrapper } = await mountSetup()
    let resolveNodes!: (nodes: ExecutionNode[]) => void
    mocks.listNodes.mockImplementationOnce(
      () =>
        new Promise<ExecutionNode[]>((resolve) => {
          resolveNodes = resolve
        }),
    )

    const button = wrapper.get('[data-testid="setup-refresh"]')
    expect(button.attributes('type')).toBe('button')
    expect(button.attributes('aria-label')).toBeTruthy()
    expect(button.attributes('title')).toBeTruthy()
    expect(button.attributes('disabled')).toBeUndefined()
    expect(button.attributes('aria-busy')).toBeUndefined()

    await button.trigger('click')
    await nextTick()

    expect(button.attributes('disabled')).toBeDefined()
    expect(button.attributes('aria-busy')).toBe('true')

    resolveNodes([nodeFixture()])
    await settle()

    expect(button.attributes('disabled')).toBeUndefined()
    expect(button.attributes('aria-busy')).toBeUndefined()
    expect(mocks.getMeta).toHaveBeenCalledTimes(2)
  })

  it('refreshes the selected node models from the header button and keeps step 2 input', async () => {
    const localNode = nodeFixture({ id: 'local-node' })
    const nodeB = nodeFixture({
      id: 'node-b',
      name: 'Node B',
      local: false,
      platform: 'linux',
      modelsRefresh: true,
      runtimes: [
        {
          id: 'opencode',
          version: '1.0.0',
          models: [],
          modelsSource: 'probe',
          modelsStatus: 'error',
          modelsError: 'probe timeout',
        },
      ],
    })
    const fixedNodeB = nodeFixture({
      id: 'node-b',
      name: 'Node B',
      local: false,
      platform: 'linux',
      modelsRefresh: true,
      runtimes: [
        {
          id: 'opencode',
          version: '1.0.0',
          models: ['fresh-a', 'fresh-b'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    mocks.listNodes.mockResolvedValue([localNode, nodeB])
    mocks.refreshNodeModels.mockImplementation(async () => {
      mocks.listNodes.mockResolvedValue([localNode, fixedNodeB])
      return fixedNodeB
    })

    const { wrapper, router } = await mountSetup()
    await clickNext(wrapper)
    await wrapper.get('[data-testid="setup-cos-machine"]').setValue('node-b')
    await settle()
    await wrapper.get('[data-testid="setup-cos-name"]').setValue('小老板')
    await wrapper.get('[data-testid="setup-cos-model"]').setValue('my-model')
    await settle()

    mocks.getMeta.mockClear()
    mocks.listNodes.mockClear()
    mocks.refreshNodeModels.mockClear()

    await wrapper.get('[data-testid="setup-refresh"]').trigger('click')
    await settle()
    await settle()

    expect(mocks.getMeta).toHaveBeenCalledTimes(1)
    expect(mocks.refreshNodeModels).toHaveBeenCalledWith('node-b')
    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect((wrapper.get('[data-testid="setup-cos-name"]').element as HTMLInputElement).value).toBe('小老板')
    expect(wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))).toEqual([
      'fresh-a',
      'fresh-b',
    ])
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('my-model')
    expect(router.currentRoute.value.path).toBe('/setup')
  })

  it('keeps the typed model filter when a background node refresh returns equivalent data (issue #1)', async () => {
    // Every listNodes call builds a fresh object graph, like the 4s join poll
    // or a manual recheck: new nodes/options array references, same content.
    mocks.listNodes.mockImplementation(async () => [nodeFixture()])

    const { wrapper } = await mountSetup()
    await clickNext(wrapper)

    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('haiku')
    await settle()
    expect(wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))).toEqual([
      'claude-haiku',
    ])

    // Pick the filtered model, then let a refresh land while the filter is active.
    await pickModel(wrapper, 'claude-haiku')
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('claude-haiku')
    await input.setValue('haiku')
    await settle()

    await wrapper.get('[data-testid="setup-refresh"]').trigger('click')
    await settle()
    await settle()

    expect(input.element.value).toBe('haiku')
    expect(wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))).toEqual([
      'claude-haiku',
    ])
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('claude-haiku')
  })

  it('keeps the typed model filter when a refresh adds a model to the list (issue #1)', async () => {
    const refreshedNode = nodeFixture({
      runtimes: [
        {
          id: 'claude',
          version: '2.0.0',
          models: ['claude-sonnet', 'claude-haiku', 'claude-opus', 'claude-sonnet-4-5'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    mocks.listNodes.mockResolvedValueOnce([nodeFixture()]).mockResolvedValue([refreshedNode])

    const { wrapper } = await mountSetup()
    await clickNext(wrapper)
    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('haiku')
    await settle()
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(1)

    await wrapper.get('[data-testid="setup-refresh"]').trigger('click')
    await settle()
    await settle()

    expect(input.element.value).toBe('haiku')
    expect(wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))).toEqual([
      'claude-haiku',
    ])
    // Clearing the filter afterwards reveals the refreshed full list.
    await input.setValue('')
    await settle()
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(4)
  })

  it('clears the typed model filter when switching Node on step 2 (issue #1)', async () => {
    const nodeA = nodeFixture({ id: 'node-a', name: 'Node A' })
    const nodeB = nodeFixture({
      id: 'node-b',
      name: 'Node B',
      local: false,
      platform: 'linux',
      runtimes: [
        {
          id: 'claude',
          version: '2.0.0',
          models: ['model-b1', 'model-b2'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    mocks.listNodes.mockResolvedValue([nodeA, nodeB])

    const { wrapper } = await mountSetup()
    await clickNext(wrapper)
    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('haiku')
    await settle()
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(1)

    await wrapper.get('[data-testid="setup-cos-machine"]').setValue('node-b')
    await settle()

    expect(input.element.value).toBe('')
    expect(wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))).toEqual([
      'model-b1',
      'model-b2',
    ])
  })

  it('creates, starts, completes onboarding, and enters the shell at /rooms', async () => {
    const { wrapper, router } = await mountSetup()
    await clickNext(wrapper)

    await wrapper.get('[data-testid="setup-cos-name"]').setValue('小老板')
    await pickModel(wrapper, 'claude-haiku')
    await clickPrimary(wrapper)

    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.createCoS).toHaveBeenCalledWith({
      name: '小老板',
      nodeId: 'local-node',
      runtime: 'claude',
      model: 'claude-haiku',
      provider: undefined,
    })
    expect(mocks.startAgent).toHaveBeenCalledTimes(1)
    expect(mocks.startAgent).toHaveBeenCalledWith('cos')
    expect(mocks.patchSettings).toHaveBeenCalledWith({ onboarding: { completed: true } })
    expect(router.currentRoute.value.path).toBe('/rooms')
    expect(mocks.getMeta.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(mocks.getCoS.mock.calls.length).toBeGreaterThanOrEqual(3)
  })

  it('uses the default CoS name and validates its length', async () => {
    const { wrapper } = await mountSetup()
    await clickNext(wrapper)

    const nameInput = wrapper.get('[data-testid="setup-cos-name"]').element as HTMLInputElement
    expect(nameInput.value).toBe('Old Humpy')

    // Bypass maxlength the way paste/script writes can, and check explicit validation.
    await wrapper.get('[data-testid="setup-cos-name"]').setValue('x'.repeat(121))
    expect(wrapper.find('[data-testid="setup-cos-name-error"]').text()).toContain('120')
    expect(wrapper.get('[data-testid="setup-cos-create"]').attributes('disabled')).toBeDefined()
    expect(mocks.createCoS).not.toHaveBeenCalled()
  })

  it('stays on step 2 after create failure and retries with another machine/model', async () => {
    const nodeA = nodeFixture({
      id: 'node-a',
      name: 'Node A',
      local: true,
      runtimes: [
        { id: 'opencode', version: '1.0.0', models: ['model-a'], modelsSource: 'probe', modelsStatus: 'ok' },
      ],
    })
    const nodeB = nodeFixture({
      id: 'node-b',
      name: 'Node B',
      local: false,
      platform: 'linux',
      runtimes: [
        {
          id: 'claude',
          version: '2.0.0',
          models: ['model-b1', 'model-b2'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    mocks.listNodes.mockResolvedValue([nodeA, nodeB])
    mocks.createCoS.mockRejectedValueOnce(
      new ApiError('RUNTIME_UNAVAILABLE', 'runtime spawn failed: model-a unavailable', { status: 500 }),
    )

    const { wrapper, router } = await mountSetup()
    await clickNext(wrapper)

    await clickPrimary(wrapper)

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect(wrapper.get('[data-testid="setup-error"]').text()).toContain('创建 CoS 失败')
    expect(wrapper.get('[data-testid="setup-error"]').text()).toContain('model-a unavailable')
    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.startAgent).not.toHaveBeenCalled()
    expect(mocks.patchSettings).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/setup')

    // Changing the machine resets runtime/model defaults for the target node.
    await wrapper.get('[data-testid="setup-cos-machine"]').setValue('node-b')
    await settle()
    expect((wrapper.get('[data-testid="setup-cos-runtime"]').element as HTMLSelectElement).value).toBe('claude')
    await pickModel(wrapper, 'model-b2')
    await clickPrimary(wrapper)

    expect(mocks.createCoS).toHaveBeenCalledTimes(2)
    expect(mocks.createCoS).toHaveBeenLastCalledWith({
      name: 'Old Humpy',
      nodeId: 'node-b',
      runtime: 'claude',
      model: 'model-b2',
      provider: undefined,
    })
    expect(mocks.startAgent).toHaveBeenCalledWith('cos')
    expect(mocks.patchSettings).toHaveBeenCalledWith({ onboarding: { completed: true } })
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('adopts an existing CoS on COS_EXISTS, starts it, and completes without creating twice', async () => {
    mocks.createCoS.mockImplementationOnce(async () => {
      cosState = cosInfoFixture({
        name: 'Existing CoS',
        runtime: 'Claude Code',
        model: 'claude-sonnet',
        status: 'idle',
        statusRaw: 'created',
        nodeId: 'local-node',
      })
      throw new ApiError('COS_EXISTS', 'cos already exists', { status: 409 })
    })

    const { wrapper, router } = await mountSetup()
    await clickNext(wrapper)
    await clickPrimary(wrapper)

    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.getCoS.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(mocks.startAgent).toHaveBeenCalledTimes(1)
    expect(mocks.startAgent).toHaveBeenCalledWith('cos')
    expect(mocks.patchSettings).toHaveBeenCalledWith({ onboarding: { completed: true } })
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('shows 已创建但启动失败 after create succeeds but start fails, and retries start only', async () => {
    mocks.startAgent.mockRejectedValueOnce(
      new ApiError('RUNTIME_UNAVAILABLE', 'spawn failed: model rejected', { status: 503 }),
    )

    const { wrapper, router } = await mountSetup()
    await clickNext(wrapper)
    await clickPrimary(wrapper)

    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.startAgent).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect(wrapper.get('[data-testid="setup-error"]').text()).toContain('已创建但启动失败')
    expect(wrapper.get('[data-testid="setup-error"]').text()).toContain('model rejected')
    expect(wrapper.get('[data-testid="setup-cos-status"]').text()).toContain('已创建但启动失败')
    expect(wrapper.get('[data-testid="setup-cos-status-error"]').text()).toContain('model rejected')
    expect(wrapper.get('[data-testid="setup-cos-create"]').text()).toContain('重试启动')
    expect(mocks.patchSettings).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/setup')

    await clickPrimary(wrapper)

    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.patchAgentConfigResult).not.toHaveBeenCalled()
    expect(mocks.startAgent).toHaveBeenCalledTimes(2)
    expect(mocks.patchSettings).toHaveBeenCalledWith({ onboarding: { completed: true } })
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('saves changed machine/runtime/model via PATCH config before retrying start', async () => {
    const localNode = nodeFixture({
      id: 'local-node',
      runtimes: [
        {
          id: 'opencode',
          version: '1.0.0',
          models: ['model-a1', 'model-a2'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    const otherNode = nodeFixture({
      id: 'node-b',
      name: 'Node B',
      local: false,
      platform: 'linux',
      runtimes: [
        {
          id: 'claude',
          version: '2.0.0',
          models: ['model-b1', 'model-b2'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    mocks.listNodes.mockResolvedValue([localNode, otherNode])
    mocks.startAgent.mockRejectedValueOnce(new ApiError('RUNTIME_UNAVAILABLE', 'bad model', { status: 500 }))

    const { wrapper, router } = await mountSetup()
    await clickNext(wrapper)
    await clickPrimary(wrapper)

    expect(wrapper.get('[data-testid="setup-error"]').text()).toContain('已创建但启动失败')

    await wrapper.get('[data-testid="setup-cos-machine"]').setValue('node-b')
    await settle()
    await pickModel(wrapper, 'model-b2')
    await settle()
    expect(wrapper.get('[data-testid="setup-cos-create"]').text()).toContain('保存配置并启动')

    await clickPrimary(wrapper)

    expect(mocks.patchAgentConfigResult).toHaveBeenCalledTimes(1)
    expect(mocks.patchAgentConfigResult).toHaveBeenCalledWith('cos', {
      runtime: 'claude',
      model: 'model-b2',
      nodeId: 'node-b',
    })
    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.startAgent).toHaveBeenCalledTimes(2)
    expect(mocks.patchSettings).toHaveBeenCalledWith({ onboarding: { completed: true } })
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('retries the onboarding settings save after start succeeds without creating/starting again', async () => {
    mocks.patchSettings.mockRejectedValueOnce(new ApiError('INTERNAL', 'settings write failed', { status: 500 }))

    const { wrapper, router } = await mountSetup()
    await clickNext(wrapper)
    await clickPrimary(wrapper)

    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.startAgent).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect(wrapper.get('[data-testid="setup-error"]').text()).toContain('保存引导完成状态失败')
    expect(wrapper.get('[data-testid="setup-error"]').text()).toContain('settings write failed')
    expect(wrapper.get('[data-testid="setup-cos-status"]').text()).toContain('CoS 已启动')
    expect(wrapper.get('[data-testid="setup-cos-create"]').text()).toContain('完成设置并进入')
    expect(router.currentRoute.value.path).toBe('/setup')

    await clickPrimary(wrapper)

    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(mocks.startAgent).toHaveBeenCalledTimes(1)
    expect(mocks.patchSettings).toHaveBeenCalledTimes(2)
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('saves only the changed model via PATCH config and then retries start', async () => {
    const localNode = nodeFixture({
      runtimes: [
        {
          id: 'claude',
          version: '2.0.0',
          models: ['model-1', 'model-2'],
          modelsSource: 'probe',
          modelsStatus: 'ok',
        },
      ],
    })
    mocks.listNodes.mockResolvedValue([localNode])
    mocks.startAgent.mockRejectedValueOnce(new ApiError('RUNTIME_UNAVAILABLE', 'model unavailable', { status: 500 }))

    const { wrapper, router } = await mountSetup()
    await clickNext(wrapper)
    await clickPrimary(wrapper)
    expect(wrapper.get('[data-testid="setup-error"]').text()).toContain('已创建但启动失败')

    await pickModel(wrapper, 'model-2')
    await settle()
    expect(wrapper.get('[data-testid="setup-cos-create"]').text()).toContain('保存配置并启动')

    await clickPrimary(wrapper)

    expect(mocks.patchAgentConfigResult).toHaveBeenCalledWith('cos', { model: 'model-2' })
    expect(mocks.startAgent).toHaveBeenCalledTimes(2)
    expect(mocks.createCoS).toHaveBeenCalledTimes(1)
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('falls back to the first online non-revoked node when the hub omits the additive local field', async () => {
    mocks.listNodes.mockResolvedValue([
      nodeFixture({ id: 'offline-node', name: 'Old Mac', status: 'offline', local: undefined }),
      nodeFixture({ id: 'online-node', name: 'Studio', status: 'online', local: undefined }),
      nodeFixture({ id: 'revoked-node', name: 'Revoked', status: 'revoked', local: undefined }),
    ])

    const { wrapper } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-local-node-name"]').text()).toBe('Studio')
    expect(
      wrapper.get('[data-testid="setup-runtime-row"][data-runtime-id="claude"]').text(),
    ).toContain('3 个模型')
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeUndefined()
  })

  it('resumes an already started existing CoS and completes onboarding automatically', async () => {
    setCos({ status: 'idle', statusRaw: 'running', name: 'Running CoS' })

    const { wrapper, router } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect((wrapper.get('[data-testid="setup-cos-name"]').element as HTMLInputElement).value).toBe('Running CoS')
    expect(wrapper.get('[data-testid="setup-cos-status"]').text()).toContain('CoS 已启动')
    expect(mocks.createCoS).not.toHaveBeenCalled()
    expect(mocks.startAgent).not.toHaveBeenCalled()
    expect(mocks.patchSettings).toHaveBeenCalledWith({ onboarding: { completed: true } })
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('keeps a created (not started) existing CoS on step 2 without auto-completing', async () => {
    // normalizeAgentStatus maps raw "created" to normalized "idle"; the raw
    // status must still be treated as not started.
    setCos({ status: 'idle', statusRaw: 'created', name: 'Created CoS' })

    const { wrapper, router } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect(wrapper.get('[data-testid="setup-cos-status"]').text()).toContain('已创建，尚未启动')
    expect(wrapper.get('[data-testid="setup-cos-status"]').text()).not.toContain('CoS 已启动')
    expect(wrapper.get('[data-testid="setup-cos-create"]').text()).toContain('重试启动')
    expect(mocks.patchSettings).not.toHaveBeenCalled()
    expect(mocks.createCoS).not.toHaveBeenCalled()
    expect(mocks.startAgent).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/setup')

    await clickPrimary(wrapper)

    expect(mocks.createCoS).not.toHaveBeenCalled()
    expect(mocks.patchAgentConfigResult).not.toHaveBeenCalled()
    expect(mocks.startAgent).toHaveBeenCalledWith('cos')
    expect(mocks.patchSettings).toHaveBeenCalledWith({ onboarding: { completed: true } })
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('shows an existing errored CoS reason on step 2 and can retry start', async () => {
    setCos({
      status: 'error',
      statusRaw: 'error',
      name: 'Broken CoS',
      lastError: 'provider rejected the request',
      lastErrorCode: 'MODEL_UNAVAILABLE',
    })

    const { wrapper, router } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect(wrapper.get('[data-testid="setup-cos-status"]').text()).toContain('已创建但启动失败')
    expect(wrapper.get('[data-testid="setup-cos-status-error"]').text()).toContain('provider rejected the request')
    expect(mocks.patchSettings).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/setup')

    await clickPrimary(wrapper)

    expect(mocks.startAgent).toHaveBeenCalledWith('cos')
    expect(mocks.patchSettings).toHaveBeenCalledWith({ onboarding: { completed: true } })
    expect(router.currentRoute.value.path).toBe('/rooms')
  })

  it('expands the "+ 接入更多 node" install and join instructions with a copyable command', async () => {
    const writeText = vi.fn(async (_text: string) => undefined)
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    })

    const { wrapper } = await mountSetup()
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeUndefined()
    const addNode = wrapper.get('[data-testid="setup-add-node"]')
    expect(addNode.text()).toContain('接入更多 node')
    expect(wrapper.find('[data-testid="setup-join-panel"]').exists()).toBe(false)

    await addNode.trigger('click')
    await settle()

    expect(mocks.issueNodeJoinToken).toHaveBeenCalledTimes(1)
    const panel = wrapper.get('[data-testid="setup-join-panel"]')
    expect(panel.text()).toContain('1. 如何安装')
    expect(panel.text()).toContain('2. 输入接入命令')
    expect(panel.text()).toContain('ag node run')
    const command = wrapper.get('[data-testid="setup-join-command"]').text()
    expect(command).toBe(
      'ag node join --hub http://hub.test --token join-token-secret-value --name <node-name>',
    )
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeUndefined()

    await wrapper.get('[data-testid="setup-join-copy-token"]').trigger('click')
    await settle()
    expect(writeText).toHaveBeenLastCalledWith('join-token-secret-value')
    expect(wrapper.get('[data-testid="setup-join-copy-token"]').text()).toBe('已复制')

    await wrapper.get('[data-testid="setup-join-copy-command"]').trigger('click')
    await settle()
    expect(writeText).toHaveBeenLastCalledWith(command)

    await wrapper.get('[data-testid="setup-join-generate"]').trigger('click')
    await settle()
    expect(mocks.issueNodeJoinToken).toHaveBeenCalledTimes(2)
  })

  it('persists step 2 progress to localStorage and resumes after the tab session is gone', async () => {
    const first = await mountSetup()
    await clickNext(first.wrapper)
    await first.wrapper.get('[data-testid="setup-cos-name"]').setValue('续跑老板')
    await pickModel(first.wrapper, 'claude-haiku')
    await settle()

    const stored = JSON.parse(localStorage.getItem('ag.onboarding.progress.v2') ?? 'null')
    expect(stored).toMatchObject({
      step: 2,
      nodeId: 'local-node',
      runtime: 'claude',
      model: 'claude-haiku',
      name: '续跑老板',
    })

    // New tab / reopened browser: sessionStorage is empty, localStorage survives.
    first.wrapper.unmount()
    sessionStorage.clear()
    const second = await mountSetup()

    expect(second.wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect((second.wrapper.get('[data-testid="setup-cos-name"]').element as HTMLInputElement).value).toBe(
      '续跑老板',
    )
    expect(second.wrapper.get('[data-testid="model-selected"]').text()).toContain('claude-haiku')
  })

  it('migrates legacy sessionStorage-only progress to localStorage', async () => {
    sessionStorage.setItem(
      'ag.onboarding.progress.v2',
      JSON.stringify({
        step: 2,
        nodeId: 'local-node',
        runtime: 'claude',
        model: 'claude-opus',
        name: '旧会话',
      }),
    )

    const { wrapper } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect((wrapper.get('[data-testid="setup-cos-name"]').element as HTMLInputElement).value).toBe('旧会话')
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('claude-opus')
    expect(localStorage.getItem('ag.onboarding.progress.v2')).not.toBeNull()
  })

  it('clears persisted progress from both storages once onboarding completes', async () => {
    localStorage.setItem(
      'ag.onboarding.progress.v2',
      JSON.stringify({
        step: 2,
        nodeId: 'local-node',
        runtime: 'claude',
        model: 'claude-sonnet',
        name: '草稿',
      }),
    )
    localStorage.setItem('ag.onboarding.progress', JSON.stringify({ step: 2 }))

    const { wrapper, router } = await mountSetup()
    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')

    await clickPrimary(wrapper)

    expect(router.currentRoute.value.path).toBe('/rooms')
    expect(localStorage.getItem('ag.onboarding.progress.v2')).toBeNull()
    expect(localStorage.getItem('ag.onboarding.progress')).toBeNull()
    expect(sessionStorage.getItem('ag.onboarding.progress.v2')).toBeNull()
    expect(sessionStorage.getItem('ag.onboarding.progress')).toBeNull()
  })

  it('lets an existing server-side CoS override saved localStorage progress', async () => {
    localStorage.setItem(
      'ag.onboarding.progress.v2',
      JSON.stringify({
        step: 2,
        nodeId: 'local-node',
        runtime: 'claude',
        model: 'claude-haiku',
        name: '本地草稿',
      }),
    )
    setCos({ status: 'idle', statusRaw: 'created', name: '已存在的 CoS', model: 'claude-opus' })

    const { wrapper } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
    expect((wrapper.get('[data-testid="setup-cos-name"]').element as HTMLInputElement).value).toBe(
      '已存在的 CoS',
    )
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('claude-opus')
  })

  it('ignores corrupt saved progress and keeps a step 1 draft name', async () => {
    localStorage.setItem('ag.onboarding.progress.v2', '{not-json')
    const broken = await mountSetup()
    expect(broken.wrapper.get('[data-testid="setup-step-label"]').text()).toBe('1 / 2')
    broken.wrapper.unmount()

    localStorage.setItem(
      'ag.onboarding.progress.v2',
      JSON.stringify({ step: 1, nodeId: 'local-node', runtime: 'claude', name: '第一步草稿' }),
    )
    const saved = await mountSetup()
    expect(saved.wrapper.get('[data-testid="setup-step-label"]').text()).toBe('1 / 2')
    await clickNext(saved.wrapper)
    expect((saved.wrapper.get('[data-testid="setup-cos-name"]').element as HTMLInputElement).value).toBe(
      '第一步草稿',
    )
  })

  it('degrades gracefully when storage access throws', async () => {
    const getItem = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    const removeItem = vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    try {
      const { wrapper, router } = await mountSetup()
      expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('1 / 2')

      await clickNext(wrapper)
      await pickModel(wrapper, 'claude-haiku')
      await clickPrimary(wrapper)

      expect(router.currentRoute.value.path).toBe('/rooms')
    } finally {
      getItem.mockRestore()
      setItem.mockRestore()
      removeItem.mockRestore()
    }
  })

  it('falls back to sessionStorage when localStorage throws', async () => {
    const originalGet = Storage.prototype.getItem
    const originalSet = Storage.prototype.setItem
    const originalRemove = Storage.prototype.removeItem
    const getItem = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(function (
      this: Storage,
      key: string,
    ) {
      if (this === localStorage) throw new Error('localStorage blocked')
      return originalGet.call(this, key)
    })
    const setItem = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (
      this: Storage,
      key: string,
      value: string,
    ) {
      if (this === localStorage) throw new Error('localStorage blocked')
      return originalSet.call(this, key, value)
    })
    const removeItem = vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(function (
      this: Storage,
      key: string,
    ) {
      if (this === localStorage) throw new Error('localStorage blocked')
      return originalRemove.call(this, key)
    })
    try {
      const first = await mountSetup()
      await clickNext(first.wrapper)
      await pickModel(first.wrapper, 'claude-haiku')
      await settle()

      expect(sessionStorage.getItem('ag.onboarding.progress.v2')).not.toBeNull()

      first.wrapper.unmount()
      const second = await mountSetup()
      expect(second.wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
      expect(second.wrapper.get('[data-testid="model-selected"]').text()).toContain('claude-haiku')
    } finally {
      getItem.mockRestore()
      setItem.mockRestore()
      removeItem.mockRestore()
    }
  })
})

describe('InfoCarousel', () => {
  const slides = [
    { kicker: '一', title: '第一页', body: '说明一' },
    { kicker: '二', title: '第二页', body: '说明二', points: ['要点 A', '要点 B'] },
    { kicker: '三', title: '第三页', body: '说明三' },
  ]

  it('renders slide content from props with dots, prev/next and wrapping', async () => {
    const wrapper = mount(InfoCarousel, {
      props: { slides, testId: 'demo-carousel', ariaLabel: '演示说明' },
    })

    expect(wrapper.find('[data-testid="demo-carousel"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="info-carousel-title"]').text()).toBe('第一页')
    expect(wrapper.get('[data-testid="info-carousel-body"]').text()).toBe('说明一')
    expect(wrapper.get('[data-testid="info-carousel-count"]').text()).toBe('1 / 3')
    expect(wrapper.findAll('[data-testid="info-carousel-dot"]')).toHaveLength(3)
    expect(wrapper.get('[data-testid="info-carousel-dot"][data-index="0"]').attributes('aria-selected')).toBe('true')
    expect(wrapper.get('[data-testid="info-carousel-dot"][data-index="1"]').attributes('aria-selected')).toBe('false')

    await wrapper.get('[data-testid="info-carousel-next"]').trigger('click')
    expect(wrapper.get('[data-testid="info-carousel-title"]').text()).toBe('第二页')
    expect(wrapper.get('[data-testid="info-carousel-body"]').text()).toBe('说明二')
    expect(wrapper.get('[data-testid="info-carousel-points"]').text()).toContain('要点 A')
    expect(wrapper.get('[data-testid="info-carousel-count"]').text()).toBe('2 / 3')
    expect(wrapper.get('[data-testid="info-carousel-dot"][data-index="1"]').attributes('aria-selected')).toBe('true')
    expect(wrapper.emitted('update:index')?.at(-1)).toEqual([1])

    await wrapper.get('[data-testid="info-carousel-prev"]').trigger('click')
    expect(wrapper.get('[data-testid="info-carousel-title"]').text()).toBe('第一页')

    // Wrapping: previous from the first slide lands on the last one.
    await wrapper.get('[data-testid="info-carousel-prev"]').trigger('click')
    expect(wrapper.get('[data-testid="info-carousel-title"]').text()).toBe('第三页')

    // Dots jump directly to a slide.
    await wrapper.get('[data-testid="info-carousel-dot"][data-index="1"]').trigger('click')
    expect(wrapper.get('[data-testid="info-carousel-title"]').text()).toBe('第二页')
    expect(wrapper.emitted('update:index')?.at(-1)).toEqual([1])
  })

  it('handles a single slide and respects the initial index', async () => {
    const single = mount(InfoCarousel, { props: { slides: [slides[0]] } })
    expect(single.get('[data-testid="info-carousel-count"]').text()).toBe('1 / 1')
    expect(single.get('[data-testid="info-carousel-prev"]').attributes('disabled')).toBeDefined()
    expect(single.get('[data-testid="info-carousel-next"]').attributes('disabled')).toBeDefined()

    const second = mount(InfoCarousel, { props: { slides, initial: 1 } })
    expect(second.get('[data-testid="info-carousel-title"]').text()).toBe('第二页')
    expect(second.get('[data-testid="info-carousel-count"]').text()).toBe('2 / 3')
  })
})

describe('setup route gate (legacy needsCoS behaviour)', () => {
  it('never shows setup again for needsCoS instances and redirects /setup to /rooms', () => {
    expect(shouldShowSetup(true, true, false)).toBe(false)
    expect(shouldShowSetup(true, true, true)).toBe(false)
    expect(shouldShowSetup(true, true, undefined)).toBe(false)
    expect(setupRedirect('setup', true, false)).toBe('/rooms')
    expect(setupRedirect('leaders', true, false)).toBeNull()
  })

  it('keeps first-run and completed/legacy gate rules intact', () => {
    expect(shouldShowSetup(true, false, false)).toBe(true)
    expect(setupRedirect('leaders', false, false)).toBe('/setup')
    expect(setupRedirect('setup', false, false)).toBeNull()

    expect(shouldShowSetup(true, false, true)).toBe(false)
    expect(setupRedirect('setup', false, true)).toBe('/rooms')
    expect(setupRedirect('leaders', false, true)).toBeNull()

    // Old hubs without onboardingCompleted keep the legacy no-redirect path.
    expect(shouldShowSetup(true, false, undefined)).toBe(true)
    expect(setupRedirect('leaders', false, undefined)).toBeNull()
    expect(setupRedirect('setup', false, undefined)).toBeNull()
  })
})
