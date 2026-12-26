import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import Onboarding from '../../src/components/Onboarding.vue'
import { setupRedirect, shouldShowSetup } from '../../src/lib/setupGate'
import { ApiError } from '../../src/api/client'
import type { Agent, CoSInfo, CreateCoSInput, MetaInfo } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'

const mocks = vi.hoisted(() => ({
  getMeta: vi.fn(),
  listNodes: vi.fn(),
  refreshNodeModels: vi.fn(),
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
  it('shows the local machine and runtime/model summary, and advances to step 2', async () => {
    const { wrapper } = await mountSetup()

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('1 / 2')
    expect(wrapper.text()).toContain('这台 Mac')
    expect(wrapper.get('[data-testid="setup-local-summary"]').text()).toContain('Claude Code 可用，3 个模型')
    expect(wrapper.text()).toContain('3 个模型')
    expect(wrapper.text()).not.toContain('/ 08')
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeUndefined()

    await clickNext(wrapper)

    expect(wrapper.get('[data-testid="setup-step-label"]').text()).toBe('2 / 2')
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
    expect(wrapper.get('[data-testid="setup-local-summary"]').text()).toContain('3 个模型')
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

  it('keeps the summary plate to readiness and next step without repeating details', async () => {
    const { wrapper } = await mountSetup()

    const plate = wrapper.get('[data-testid="setup-summary-plate"]')
    expect(plate.text()).toContain('本机 / 01')
    expect(plate.text()).toContain('已就绪')
    expect(plate.get('[data-testid="setup-summary-check"][data-check="node"]').text()).toContain('已接入')
    expect(plate.get('[data-testid="setup-summary-check"][data-check="runtime"]').text()).toContain('可用')
    expect(plate.get('[data-testid="setup-summary-next"]').text()).toContain('下一步')
    // Node / runtime / model details stay in the main column only.
    expect(plate.text()).not.toContain('MacBook Pro')
    expect(plate.text()).not.toContain('darwin')
    expect(plate.text()).not.toContain('arm64')
    expect(plate.text()).not.toContain('Claude Code')
    expect(plate.text()).not.toContain('3 个模型')

    await clickNext(wrapper)
    const step2Plate = wrapper.get('[data-testid="setup-summary-plate"]')
    expect(step2Plate.text()).toContain('CoS / 02')
    expect(step2Plate.text()).toContain('待创建')
    expect(step2Plate.get('[data-testid="setup-summary-check"][data-check="config"]').text()).toContain('已就绪')
    expect(step2Plate.get('[data-testid="setup-summary-next"]').text()).toContain('下一步')
    expect(step2Plate.text()).not.toContain('Old Humpy')
    expect(step2Plate.text()).not.toContain('MacBook Pro')
    expect(step2Plate.text()).not.toContain('Claude Code')
    expect(step2Plate.text()).not.toContain('claude-sonnet')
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

    expect(wrapper.get('[data-testid="setup-local-node-name"]').text()).toBe('这台 Mac（Studio）')
    expect(wrapper.get('[data-testid="setup-local-summary"]').text()).toContain('Claude Code 可用，3 个模型')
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

  it('generates and copies an optional join command/token without blocking step 1', async () => {
    const writeText = vi.fn(async (_text: string) => undefined)
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    })

    const { wrapper } = await mountSetup()
    expect(wrapper.get('[data-testid="setup-next"]').attributes('disabled')).toBeUndefined()

    await wrapper.get('[data-testid="setup-other-machine"]').trigger('click')
    await settle()

    expect(mocks.issueNodeJoinToken).toHaveBeenCalledTimes(1)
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
