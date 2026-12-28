import { nextTick, defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'
import { normalizeCoSInfo } from '../../src/api/cos'
import { useCosModelControl, type CosModelControl } from '../../src/composables/useCosModelControl'
import { matchNodeRuntime, type NodeRuntimeOption } from '../../src/lib/nodeRuntimes'
import { useCoSStore } from '../../src/stores/cos'
import { useNodesStore } from '../../src/stores/nodes'

const mocks = vi.hoisted(() => ({
  restartAgent: vi.fn(),
  patchAgentConfig: vi.fn(),
  refreshNodeModels: vi.fn(),
  listNodes: vi.fn(),
  getCoS: vi.fn(),
}))

vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return {
    ...actual,
    restartAgent: mocks.restartAgent,
    patchAgentConfig: mocks.patchAgentConfig,
  }
})
vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return {
    ...actual,
    refreshNodeModels: mocks.refreshNodeModels,
    listNodes: mocks.listNodes,
  }
})
vi.mock('../../src/api/cos', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/cos')>()
  return { ...actual, getCoS: mocks.getCoS }
})

function baseAgent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'cos-1',
    name: 'CoS',
    role: 'cos',
    runtime: 'OpenCode',
    model: 'model-a',
    status: 'error',
    statusRaw: 'error',
    nodeId: 'node-a',
    lastError: 'provider rejected the request',
    lastErrorKind: 'model_unavailable',
    lastErrorCode: 'MODEL_UNAVAILABLE',
    lastErrorAt: new Date(Date.now() - 60_000).toISOString(),
    ...overrides,
  }
}

function baseNode(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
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
    lastSeenAt: new Date().toISOString(),
    runtimes: [
      {
        id: 'opencode',
        version: '1.0.0',
        models: ['model-a', 'model-b'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
      },
    ],
    ...overrides,
  }
}

function seedCos(agentOverrides: Partial<Agent> = {}, info: Record<string, unknown> = {}): void {
  const agent = baseAgent(agentOverrides)
  const cos = useCoSStore()
  cos.info = normalizeCoSInfo({
    agent,
    roomId: 'room-boss',
    currentRoomId: 'room-boss',
    config: { runtime: 'opencode', model: agent.model ?? 'model-a' },
    effectiveConfig: { runtime: 'opencode', model: agent.model ?? 'model-a' },
    prompt: '',
    skills: [],
    ...info,
  })
  cos.loaded = true
  cos.notCreated = false
}

function seedNodes(nodes: ExecutionNode[] = [baseNode()]): void {
  const store = useNodesStore()
  store.nodes = nodes
  store.loaded = true
  store.error = ''
}

function mountControl(resetKeyPrefix = 'cos') {
  let control!: CosModelControl
  const Harness = defineComponent({
    setup() {
      control = useCosModelControl({ resetKeyPrefix })
      return () => h('div')
    },
  })
  const wrapper = mount(Harness)
  return { control, wrapper }
}

function runtimeOption(
  id: string,
  overrides: Partial<NodeRuntimeOption> = {},
): NodeRuntimeOption {
  return {
    id,
    name: overrides.name ?? id,
    state: 'ready',
    stateRaw: 'ready',
    models: [],
    ...overrides,
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  const cos = useCoSStore()
  mocks.getCoS.mockImplementation(async () => cos.info)
  mocks.listNodes.mockResolvedValue([])
  mocks.restartAgent.mockResolvedValue(undefined)
  mocks.patchAgentConfig.mockResolvedValue(undefined)
  mocks.refreshNodeModels.mockResolvedValue(undefined)
})

describe('matchNodeRuntime', () => {
  it('matches runtime ids/display names case-insensitively, maps legacy claude aliases and only falls back to a lone runtime', () => {
    const options = [
      runtimeOption('claude', { name: 'Claude Code' }),
      runtimeOption('opencode', { name: 'OpenCode' }),
    ]
    expect(matchNodeRuntime(options, ['claude-code'])?.id).toBe('claude')
    expect(matchNodeRuntime(options, ['ClaudeCode'])?.id).toBe('claude')
    expect(matchNodeRuntime(options, ['  OpenCode '])?.id).toBe('opencode')
    expect(matchNodeRuntime(options, ['unknown'])).toBeUndefined()
    expect(matchNodeRuntime([options[0]!], ['unknown'])?.id).toBe('claude')
    expect(matchNodeRuntime([], ['opencode'])).toBeUndefined()
  })
})

describe('useCosModelControl runtime matching and model reasons', () => {
  it('resolves the CoS runtime from node capabilities, config and legacy aliases', () => {
    seedCos(
      {},
      {
        config: { runtime: 'claude-code', model: 'model-a' },
        effectiveConfig: { runtime: 'claude-code', model: 'model-a' },
      },
    )
    seedNodes([
      baseNode({
        runtimes: [
          { id: 'claude', models: ['sonnet-x'], modelsSource: 'catalog', modelsStatus: 'ok' },
          { id: 'opencode', models: ['model-a'], modelsSource: 'probe', modelsStatus: 'ok' },
        ],
      }),
    ])
    const { control } = mountControl()
    expect(control.cosRuntime.value?.id).toBe('claude')
    expect(control.modelOptions.value.map((option) => option.id)).toEqual(['sonnet-x'])
    expect(control.modelSource.value).toBe('catalog')
    expect(control.modelResetKey.value).toBe('cos:node-a:claude')
    expect(control.modelError.value).toBe('')
    expect(control.modelHintText.value).toBe('列表为候选目录，尚未逐一实测。')

    const { control: prefixed } = mountControl('cos-chat')
    expect(prefixed.modelResetKey.value).toBe('cos-chat:node-a:claude')
  })

  it('falls back to the sole node runtime when no configured runtime matches', () => {
    seedCos(
      {},
      {
        config: { model: 'model-a' },
        effectiveConfig: { model: 'model-a' },
      },
    )
    seedNodes([baseNode({ runtimes: [{ id: 'dsh', models: ['dsh-model'], modelsStatus: 'ok' }] })])
    const { control } = mountControl()
    expect(control.cosRuntime.value?.id).toBe('dsh')
    expect(control.modelOptions.value.map((option) => option.id)).toEqual(['dsh-model'])
  })

  it('explains missing node, missing runtime and missing/unsupported/failed model lists', async () => {
    const { control } = mountControl()

    seedCos({ nodeId: undefined })
    seedNodes()
    await nextTick()
    expect(control.modelError.value).toBe('CoS 所在执行节点未知，无法获取模型列表。')

    seedCos()
    seedNodes([])
    await nextTick()
    expect(control.modelError.value).toBe('找不到 CoS 所在执行节点，无法获取模型列表。')

    seedNodes([baseNode({ runtimes: [] })])
    await nextTick()
    expect(control.modelError.value).toBe('该节点没有上报 CoS 使用的 Runtime，无法获取模型列表。')

    seedNodes([
      baseNode({
        runtimes: [{ id: 'opencode', models: [], modelsStatus: 'unsupported', modelsSource: 'none' }],
      }),
    ])
    await nextTick()
    expect(control.modelError.value).toBe('该 runtime 不支持自动获取模型列表，无法换模型。')

    seedNodes([baseNode({ runtimes: [{ id: 'opencode', models: [], modelsStatus: 'ok' }] })])
    await nextTick()
    expect(control.modelError.value).toBe('模型列表获取失败：节点暂未上报模型列表。')

    seedNodes([
      baseNode({
        runtimes: [
          { id: 'opencode', models: [], modelsStatus: 'error', modelsError: '探测超时' },
        ],
      }),
    ])
    await nextTick()
    expect(control.modelError.value).toBe('模型列表获取失败：探测超时')

    seedNodes()
    useNodesStore().error = 'nodes boom'
    await nextTick()
    expect(control.modelError.value).toBe('节点模型列表刷新失败：nodes boom')
  })

  it('replaces the runtime hint with the offline machine reason when no models are available', async () => {
    seedCos({
      status: 'idle',
      statusRaw: 'idle',
      lastError: undefined,
      lastErrorKind: undefined,
    })
    seedNodes([
      baseNode({
        status: 'offline',
        runtimes: [{ id: 'opencode', models: [], modelsSource: 'probe', modelsStatus: 'ok' }],
      }),
    ])
    const { control } = mountControl()
    await nextTick()
    expect(control.status.value.state).toBe('offline')
    expect(control.modelHintText.value).toBe(
      'CoS 所在机器 Node A 离线，且没有可用模型列表，暂时不能换模型。',
    )
  })
})

describe('useCosModelControl model list refresh', () => {
  it('refreshes models through the node endpoint and updates the node store', async () => {
    seedCos()
    seedNodes([
      baseNode({
        runtimes: [
          { id: 'opencode', models: [], modelsStatus: 'error', modelsError: '探测超时' },
        ],
      }),
    ])
    const refreshed = baseNode({
      runtimes: [
        { id: 'opencode', models: ['fresh-model'], modelsSource: 'probe', modelsStatus: 'ok' },
      ],
    })
    mocks.refreshNodeModels.mockResolvedValueOnce(refreshed)
    const { control } = mountControl()
    expect(control.modelError.value).toBe('模型列表获取失败：探测超时')

    await control.retryCosModels()
    expect(mocks.refreshNodeModels).toHaveBeenCalledWith('node-a', 'opencode')
    expect(control.modelOptions.value.map((option) => option.id)).toEqual(['fresh-model'])
    expect(control.modelError.value).toBe('')
    expect(control.modelsRetrying.value).toBe(false)
    expect(useNodesStore().nodes[0]?.runtimes[0]?.models).toEqual(['fresh-model'])
  })

  it('reports refresh failures and reloads nodes when no node was known yet', async () => {
    seedCos()
    seedNodes()
    mocks.refreshNodeModels.mockRejectedValueOnce(new Error('refresh boom'))
    const { control } = mountControl()
    await control.retryCosModels()
    expect(control.modelError.value).toBe('模型列表刷新失败：refresh boom')

    seedNodes([])
    mocks.listNodes.mockResolvedValueOnce([baseNode()])
    mocks.refreshNodeModels.mockResolvedValueOnce(baseNode())
    await control.retryCosModels()
    expect(mocks.listNodes).toHaveBeenCalledWith()
    expect(mocks.refreshNodeModels).toHaveBeenLastCalledWith('node-a', 'opencode')
  })

  it('falls back to loading nodes when the refresh response has no node', async () => {
    seedCos()
    seedNodes([baseNode()])
    mocks.refreshNodeModels.mockResolvedValueOnce(undefined)
    mocks.listNodes.mockResolvedValueOnce([
      baseNode({
        runtimes: [
          { id: 'opencode', models: ['loaded-model'], modelsSource: 'probe', modelsStatus: 'ok' },
        ],
      }),
    ])
    const { control } = mountControl()
    await control.retryCosModels()
    expect(mocks.listNodes).toHaveBeenCalledWith()
    expect(control.modelOptions.value.map((option) => option.id)).toEqual(['loaded-model'])
  })
})

describe('useCosModelControl restart and model change', () => {
  it('restarts through the CoS store with a pending loading state and error text', async () => {
    seedCos()
    seedNodes()
    const { control } = mountControl()
    let resolveRestart!: (value: Agent | undefined) => void
    mocks.restartAgent.mockImplementationOnce(
      () => new Promise<Agent | undefined>((resolve) => { resolveRestart = resolve }),
    )
    const pending = control.restartCos()
    expect(control.restarting.value).toBe(true)
    expect(control.actionError.value).toBe('')
    await control.restartCos()
    expect(mocks.restartAgent).toHaveBeenCalledTimes(1)
    expect(mocks.restartAgent).toHaveBeenCalledWith('cos-1')
    resolveRestart(
      baseAgent({
        status: 'idle',
        statusRaw: 'idle',
        lastError: undefined,
        lastErrorKind: undefined,
      }),
    )
    await pending
    expect(control.restarting.value).toBe(false)
    expect(control.actionError.value).toBe('')

    seedCos()
    await nextTick()
    mocks.restartAgent.mockRejectedValueOnce(new Error('restart boom'))
    await control.restartCos()
    expect(control.actionError.value).toBe('重启失败：restart boom')
    expect(control.restarting.value).toBe(false)
  })

  it('applies the optimistic recovered projection when restart returns no agent body', async () => {
    seedCos()
    seedNodes()
    mocks.restartAgent.mockResolvedValueOnce(undefined)
    const { control } = mountControl()
    control.toggleModelPanel()
    expect(control.modelPanelOpen.value).toBe(true)
    await control.restartCos()
    const cos = useCoSStore()
    expect(cos.agent?.status).toBe('idle')
    expect(cos.agent?.statusRaw).toBe('idle')
    expect(cos.agent?.lastError).toBeUndefined()
    expect(cos.agent?.lastErrorKind).toBeUndefined()
    expect(control.status.value.state).toBe('ok')
    expect(control.modelPanelOpen.value).toBe(false)
    expect(control.actionError.value).toBe('')
  })

  it('patches the model then restarts, applying the agent projection and closing the panel', async () => {
    seedCos()
    seedNodes()
    mocks.patchAgentConfig.mockResolvedValueOnce(baseAgent({ model: 'model-b' }))
    mocks.restartAgent.mockResolvedValueOnce(
      baseAgent({
        model: 'model-b',
        status: 'idle',
        statusRaw: 'idle',
        lastError: undefined,
        lastErrorKind: undefined,
      }),
    )
    const { control } = mountControl()
    control.toggleModelPanel()
    expect(control.selectedModel.value).toBe('model-a')
    await control.chooseModel('model-b')
    expect(mocks.patchAgentConfig).toHaveBeenCalledWith('cos-1', { model: 'model-b' })
    expect(mocks.restartAgent).toHaveBeenCalledWith('cos-1')
    expect(mocks.patchAgentConfig.mock.invocationCallOrder[0]).toBeLessThan(
      mocks.restartAgent.mock.invocationCallOrder[0],
    )
    expect(useCoSStore().agent?.model).toBe('model-b')
    expect(useCoSStore().agent?.status).toBe('idle')
    expect(control.modelPanelOpen.value).toBe(false)
    expect(control.actionError.value).toBe('')
    expect(control.modelBusy.value).toBe(false)
  })

  it('reports patch and restart failures without closing the panel', async () => {
    seedCos()
    seedNodes()
    const { control } = mountControl()
    control.toggleModelPanel()

    mocks.patchAgentConfig.mockRejectedValueOnce(new Error('patch boom'))
    await control.chooseModel('model-b')
    expect(mocks.restartAgent).not.toHaveBeenCalled()
    expect(control.actionError.value).toBe('换模型失败：patch boom')
    expect(control.selectedModel.value).toBe('model-b')
    expect(control.modelPanelOpen.value).toBe(true)
    expect(control.modelBusy.value).toBe(false)

    mocks.patchAgentConfig.mockResolvedValueOnce(baseAgent({ model: 'model-b' }))
    mocks.restartAgent.mockRejectedValueOnce(new Error('restart boom'))
    await flushPromises()
    await control.chooseModel('model-b')
    expect(control.actionError.value).toBe('换模型失败：restart boom')
    expect(control.modelPanelOpen.value).toBe(true)
    expect(control.modelBusy.value).toBe(false)
  })

  it('blocks offline model changes with the offline hint and ignores empty/busy/unknown-CoS calls', async () => {
    seedCos({
      status: 'idle',
      statusRaw: 'idle',
      lastError: undefined,
      lastErrorKind: undefined,
    })
    seedNodes([
      baseNode({
        status: 'offline',
        runtimes: [{ id: 'opencode', models: [], modelsSource: 'probe', modelsStatus: 'ok' }],
      }),
    ])
    const { control } = mountControl()
    control.toggleModelPanel()
    await control.chooseModel('model-b')
    expect(mocks.patchAgentConfig).not.toHaveBeenCalled()
    expect(control.actionError.value).toBe(
      'CoS 所在机器 Node A 离线，且没有可用模型列表，暂时不能换模型。',
    )

    await control.chooseModel('')
    expect(mocks.patchAgentConfig).not.toHaveBeenCalled()

    useCoSStore().info = null
    await nextTick()
    await control.chooseModel('model-b')
    expect(mocks.patchAgentConfig).not.toHaveBeenCalled()

    seedCos({ model: 'model-a' })
    seedNodes()
    await nextTick()
    control.modelBusy.value = true
    await control.chooseModel('model-b')
    expect(mocks.patchAgentConfig).not.toHaveBeenCalled()
  })

  it('clears panel state and action errors when the CoS recovers to ok', async () => {
    seedCos()
    seedNodes()
    mocks.restartAgent.mockRejectedValueOnce(new Error('restart boom'))
    const { control } = mountControl()
    control.toggleModelPanel()
    await control.restartCos()
    expect(control.actionError.value).toBe('重启失败：restart boom')
    expect(control.modelPanelOpen.value).toBe(true)

    useCoSStore().applyAgentPatch({
      status: 'idle',
      statusRaw: 'idle',
      lastError: undefined,
      lastErrorKind: undefined,
    })
    await nextTick()
    expect(control.status.value.state).toBe('ok')
    expect(control.modelPanelOpen.value).toBe(false)
    expect(control.actionError.value).toBe('')
  })
})
