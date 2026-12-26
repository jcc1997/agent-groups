import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'
import AppTopbar from '../../src/components/AppTopbar.vue'
import DesktopShell from '../../src/components/DesktopShell.vue'
import { normalizeCoSInfo } from '../../src/api/cos'
import { resolveCosStatus } from '../../src/lib/cosStatus'
import { useCoSStore } from '../../src/stores/cos'
import { useCosChatStore } from '../../src/stores/cosChat'
import { useNodesStore } from '../../src/stores/nodes'

const mocks = vi.hoisted(() => ({
  restartAgent: vi.fn(),
  patchAgentConfig: vi.fn(),
  refreshNodeModels: vi.fn(),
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
  return { ...actual, refreshNodeModels: mocks.refreshNodeModels }
})

const NOW = Date.now()

function cosAgent(overrides: Partial<Agent> = {}): Agent {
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
    lastErrorAt: new Date(NOW - 60_000).toISOString(),
    ...overrides,
  }
}

function node(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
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
    lastSeenAt: new Date(NOW).toISOString(),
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

function seedCos(agentOverrides: Partial<Agent> = {}): void {
  const agent = cosAgent(agentOverrides)
  const cos = useCoSStore()
  cos.info = normalizeCoSInfo({
    agent,
    roomId: 'room-boss',
    currentRoomId: 'room-boss',
    config: { runtime: 'opencode', model: agent.model ?? 'model-a' },
    effectiveConfig: { runtime: 'opencode', model: agent.model ?? 'model-a' },
    prompt: '',
    skills: [],
  })
  cos.loaded = true
  cos.notCreated = false
}

function seedNodes(nodes: ExecutionNode[] = [node()]): void {
  const store = useNodesStore()
  store.nodes = nodes
  store.loaded = true
  store.error = ''
}

function mountShell(page: 'leaders' | 'settings' | 'projects' = 'leaders', onNavigate = vi.fn()) {
  return {
    onNavigate,
    wrapper: mount(DesktopShell, {
      props: {
        detail: false,
        page,
        section: page === 'settings' ? 'settings' : page === 'projects' ? 'projects' : 'leaders',
        active: page === 'settings' ? 'settings' : page === 'projects' ? 'projects' : 'leaders',
        connected: true,
        connectionStatus: 'live' as const,
        onTheme: vi.fn(),
        onNavigate,
      },
      slots: { default: '<div data-testid="page-content">page</div>' },
    }),
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.restartAgent.mockResolvedValue(undefined)
  mocks.patchAgentConfig.mockResolvedValue(undefined)
  mocks.refreshNodeModels.mockResolvedValue(undefined)
})

describe('normalizeCoSInfo T5a fields', () => {
  it('keeps lastError classification, statusRaw and nodeId on the CoS agent', () => {
    const info = normalizeCoSInfo({
      agent: {
        id: 'cos-1',
        name: 'CoS',
        role: 'cos',
        runtime: 'opencode',
        status: 'error',
        statusRaw: 'error',
        nodeId: 'node-a',
        lastError: 'raw failure',
        lastErrorKind: 'auth',
        lastErrorCode: 'AUTH_FAILED',
        lastErrorAt: '2026-12-25T10:00:00Z',
      },
      config: {},
      effectiveConfig: { runtime: 'opencode' },
      prompt: '',
      skills: [],
    })
    expect(info.agent).toMatchObject({
      status: 'error',
      statusRaw: 'error',
      nodeId: 'node-a',
      lastError: 'raw failure',
      lastErrorKind: 'auth',
      lastErrorCode: 'AUTH_FAILED',
      lastErrorAt: '2026-12-25T10:00:00Z',
    })
  })
})

describe('CoS error reason wording', () => {
  it('maps each lastErrorKind to a clear reason and keeps raw lastError detail', () => {
    const cases: Array<[string, Partial<Agent>, string]> = [
      ['model_unavailable', { model: 'gpt-x' }, 'CoS 出错了：模型 gpt-x 不可用'],
      ['timeout', {}, 'CoS 这一轮超时了'],
      ['auth', {}, 'CoS 认证失败'],
      ['runtime_unavailable', {}, 'CoS 的 Runtime 不可用'],
      ['node_offline', { lastError: 'machine vanished' }, 'machine vanished'],
      ['other', { lastError: 'raw unknown failure' }, 'raw unknown failure'],
    ]
    for (const [kind, overrides, expected] of cases) {
      const status = resolveCosStatus(
        cosAgent({ lastErrorKind: kind, lastError: 'raw detail', ...overrides }),
        [node()],
      )
      expect(status.state).toBe('error')
      expect(status.message).toBe(expected)
    }
    const modelStatus = resolveCosStatus(cosAgent({ lastErrorKind: 'model_unavailable' }), [node()])
    expect(modelStatus.detail).toContain('provider rejected the request')
  })
})

describe('global CoS alert in the desktop shell', () => {
  it.each(['leaders', 'settings', 'projects'] as const)(
    'shows the error reason on every shell page (%s)',
    async (page) => {
      seedCos({ lastErrorKind: 'model_unavailable', model: 'gpt-x' })
      seedNodes()
      const { wrapper } = mountShell(page)
      const alert = wrapper.get('[data-testid="cos-alert"]')
      expect(alert.text()).toContain('CoS 出错了：模型 gpt-x 不可用')
      expect(alert.text()).toContain('provider rejected the request')
      expect(wrapper.find('[data-testid="page-content"]').exists()).toBe(true)
    },
  )

  it('restarts CoS, shows progress, clears the alert on recovery and shows failure reason', async () => {
    seedCos({ lastErrorKind: 'timeout' })
    seedNodes()
    let resolveRestart!: (value: Agent) => void
    mocks.restartAgent.mockImplementationOnce(
      () => new Promise<Agent>((resolve) => { resolveRestart = resolve }),
    )
    const { wrapper } = mountShell()
    const button = wrapper.get('[data-testid="cos-alert-restart"]')
    await button.trigger('click')
    expect(mocks.restartAgent).toHaveBeenCalledWith('cos-1')
    expect(button.text()).toContain('正在重启…')
    expect(button.attributes('disabled')).toBeDefined()
    resolveRestart(cosAgent({ status: 'idle', statusRaw: 'idle', lastError: undefined, lastErrorKind: undefined }))
    await flushPromises()
    expect(wrapper.find('[data-testid="cos-alert"]').exists()).toBe(false)

    seedCos({ lastErrorKind: 'auth' })
    await nextTick()
    mocks.restartAgent.mockRejectedValueOnce(new Error('restart boom'))
    await wrapper.get('[data-testid="cos-alert-restart"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="cos-alert"]').text()).toContain('restart boom')
    expect(wrapper.get('[data-testid="cos-alert"]').text()).toContain('CoS 认证失败')
  })

  it('changes model through the picker then restarts, and reports patch/restart failures', async () => {
    seedCos({ lastErrorKind: 'model_unavailable', model: 'model-a' })
    seedNodes()
    mocks.patchAgentConfig.mockResolvedValue(
      cosAgent({ model: 'model-b', lastErrorKind: 'model_unavailable' }),
    )
    mocks.restartAgent.mockResolvedValue(
      cosAgent({ model: 'model-b', status: 'idle', statusRaw: 'idle', lastError: undefined, lastErrorKind: undefined }),
    )
    const { wrapper } = mountShell()
    await wrapper.get('[data-testid="cos-alert-change-model"]').trigger('click')
    const panel = wrapper.get('[data-testid="cos-model-panel"]')
    expect(panel.get('[data-testid="model-option"][data-model-id="model-b"]').exists()).toBe(true)
    await panel.get('[data-testid="model-option"][data-model-id="model-b"]').trigger('click')
    await flushPromises()
    expect(mocks.patchAgentConfig).toHaveBeenCalledWith('cos-1', { model: 'model-b' })
    expect(mocks.restartAgent).toHaveBeenCalledWith('cos-1')
    expect(mocks.patchAgentConfig.mock.invocationCallOrder[0]).toBeLessThan(
      mocks.restartAgent.mock.invocationCallOrder[0],
    )
    expect(wrapper.find('[data-testid="cos-alert"]').exists()).toBe(false)

    seedCos({ lastErrorKind: 'model_unavailable', model: 'model-a' })
    await nextTick()
    mocks.patchAgentConfig.mockRejectedValueOnce(new Error('patch boom'))
    await wrapper.get('[data-testid="cos-alert-change-model"]').trigger('click')
    await wrapper
      .get('[data-testid="cos-model-panel"] [data-testid="model-option"][data-model-id="model-b"]')
      .trigger('click')
    await flushPromises()
    expect(mocks.restartAgent).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="cos-alert"]').text()).toContain('patch boom')
  })

  it('shows model-list failure and retries refreshNodeModels', async () => {
    seedCos({ lastErrorKind: 'model_unavailable', model: 'model-a' })
    seedNodes([
      node({
        runtimes: [
          {
            id: 'opencode',
            models: [],
            modelsStatus: 'error',
            modelsError: '探测超时',
          },
        ],
      }),
    ])
    mocks.refreshNodeModels.mockResolvedValue(
      node({
        runtimes: [
          {
            id: 'opencode',
            models: ['fresh-model'],
            modelsSource: 'probe',
            modelsStatus: 'ok',
          },
        ],
      }),
    )
    const { wrapper } = mountShell()
    await wrapper.get('[data-testid="cos-alert-change-model"]').trigger('click')
    expect(wrapper.get('[data-testid="cos-model-panel"]').text()).toContain('探测超时')
    await wrapper.get('[data-testid="cos-model-panel"] [data-testid="model-retry"]').trigger('click')
    await flushPromises()
    expect(mocks.refreshNodeModels).toHaveBeenCalledWith('node-a', 'opencode')
    expect(wrapper.find('[data-testid="cos-model-panel"] [data-model-id="fresh-model"]').exists()).toBe(true)
  })

  it('shows offline machine/duration, gives resync recovery and error precedence', async () => {
    seedCos({
      status: 'idle',
      statusRaw: 'idle',
      lastError: undefined,
      lastErrorKind: undefined,
      nodeStatus: undefined,
    })
    seedNodes([
      node({
        status: 'offline',
        lastSeenAt: new Date(NOW - 5 * 60_000 - 30_000).toISOString(),
      }),
    ])
    const { wrapper } = mountShell()
    const alert = wrapper.get('[data-testid="cos-alert"]')
    expect(alert.text()).toContain('CoS 离线：机器 Node A 断开了')
    expect(alert.text()).toContain('5 分钟')

    // Error wins over offline while still noting the offline node.
    seedCos({ lastErrorKind: 'timeout' })
    await nextTick()
    expect(wrapper.get('[data-testid="cos-alert"]').text()).toContain('CoS 这一轮超时了')
    expect(wrapper.get('[data-testid="cos-alert"]').text()).toContain('也离线了')

    // Node comes back online and the agent recovers: alert disappears live.
    seedCos({ status: 'idle', statusRaw: 'idle', lastError: undefined, lastErrorKind: undefined })
    useNodesStore().nodes[0]!.status = 'online'
    await nextTick()
    expect(wrapper.find('[data-testid="cos-alert"]').exists()).toBe(false)
  })
})

describe('CoS status toggle in the topbar', () => {
  const handlers = { connected: true, onTheme: vi.fn() }

  it('shows normal/error/offline states, tooltip reason and toggles CoS Chat without navigating', async () => {
    seedCos({ status: 'idle', statusRaw: 'idle', lastError: undefined, lastErrorKind: undefined })
    seedNodes()
    const onNavigate = vi.fn()
    const chat = useCosChatStore()
    const wrapper = mount(AppTopbar, { props: { ...handlers, onNavigate } })
    let toggle = wrapper.get('[data-testid="cos-status-toggle"]')
    expect(toggle.attributes('data-state')).toBe('ok')
    expect(toggle.classes()).not.toContain('is-bad')
    // 012: the trigger is an avatar button with a status dot, not a name pill.
    expect(toggle.find('.ui-avatar img').exists()).toBe(true)
    expect(toggle.find('.cos-toggle-status-dot').exists()).toBe(true)
    expect(toggle.get('.cos-toggle-status-dot').classes()).not.toContain('off')
    expect(toggle.attributes('aria-label')).toContain('CoS')
    expect(toggle.text()).not.toContain('CoS')
    const shortcut = wrapper.get('[data-testid="cos-chat-shortcut"]')
    expect(['⌘K', 'Ctrl K']).toContain(shortcut.text())
    // Default state is hidden (refreshing never pops the window open).
    expect(chat.open).toBe(false)
    expect(chat.visible).toBe(false)
    await toggle.trigger('click')
    expect(chat.open).toBe(true)
    expect(chat.focusNonce).toBe(1)
    expect(onNavigate).not.toHaveBeenCalled()
    await toggle.trigger('click')
    expect(chat.open).toBe(false)
    chat.addUnread(2)
    await nextTick()
    toggle = wrapper.get('[data-testid="cos-status-toggle"]')
    expect(wrapper.get('[data-testid="cos-chat-unread"]').text()).toBe('2')
    await toggle.trigger('click')
    expect(chat.open).toBe(true)
    expect(chat.unreadCount).toBe(0)
    expect(wrapper.find('[data-testid="cos-chat-unread"]').exists()).toBe(false)
    expect(onNavigate).not.toHaveBeenCalled()

    seedCos({ lastErrorKind: 'timeout', lastError: 'turn timeout raw' })
    await nextTick()
    toggle = wrapper.get('[data-testid="cos-status-toggle"]')
    expect(toggle.attributes('data-state')).toBe('error')
    expect(toggle.classes()).toContain('is-bad')
    expect(toggle.get('.cos-toggle-status-dot').classes()).toContain('off')
    expect(toggle.attributes('title')).toContain('CoS 这一轮超时了')
    expect(toggle.attributes('title')).toContain('turn timeout raw')

    seedCos({ status: 'idle', statusRaw: 'idle', lastError: undefined, lastErrorKind: undefined })
    seedNodes([node({ status: 'offline', lastSeenAt: new Date(NOW - 3 * 60_000 - 1000).toISOString() })])
    await nextTick()
    toggle = wrapper.get('[data-testid="cos-status-toggle"]')
    expect(toggle.attributes('data-state')).toBe('offline')
    expect(toggle.classes()).toContain('is-bad')
    expect(toggle.attributes('title')).toContain('CoS 离线')
    expect(toggle.attributes('title')).toContain('Node A')
  })
})
