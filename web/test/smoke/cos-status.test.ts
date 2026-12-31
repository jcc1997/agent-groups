import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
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
import { useViewContextStore } from '../../src/stores/viewContext'
import { useWorkingStore } from '../../src/stores/working'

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

type SeedRoom = { id: string; kind: string; title?: string }
const BOSS_ROOM: SeedRoom = { id: 'room-boss', kind: 'boss', title: '老板房' }

function seedCos(agentOverrides: Partial<Agent> = {}, currentRoom: SeedRoom = BOSS_ROOM): void {
  const agent = cosAgent(agentOverrides)
  const cos = useCoSStore()
  cos.info = normalizeCoSInfo({
    agent,
    roomId: 'room-boss',
    currentRoomId: currentRoom.id,
    currentRoom,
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
    // NOW is captured at module load; freeze Date.now so a slow run cannot
    // drift the 5m30s fixture into "6 分钟".
    const nowSpy = vi.spyOn(Date, 'now').mockReturnValue(NOW)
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
    nowSpy.mockRestore()
  })
})

describe('CoS status toggle in the topbar (164)', () => {
  const handlers = { connected: true, onTheme: vi.fn() }
  const shortcutLabel = () => {
    const platform = `${(navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData?.platform ?? ''} ${navigator.platform ?? ''}`.toLowerCase()
    if (platform.includes('mac')) return '⌘ + K'
    if (platform.includes('win') || platform.includes('linux')) return 'Ctrl + K'
    const ua = navigator.userAgent.toLowerCase()
    return /mac|darwin|iphone|ipad/.test(ua) ? '⌘ + K' : 'Ctrl + K'
  }

  function resetChat(): void {
    const chat = useCosChatStore()
    chat.setReady(true)
    chat.hide()
    chat.clearUnread()
  }

  function seedIdleCos(overrides: Partial<Agent> = {}, room: SeedRoom = BOSS_ROOM): void {
    seedCos(
      { status: 'idle', statusRaw: 'idle', lastError: undefined, lastErrorKind: undefined, ...overrides },
      room,
    )
    seedNodes()
  }

  it('renders a centered CoS pill with keycap shortcut, name, site chip, separator and phase', () => {
    resetChat()
    seedIdleCos()
    const wrapper = mount(AppTopbar, { props: { ...handlers, onNavigate: vi.fn() } })
    const toggle = wrapper.get('[data-testid="cos-status-toggle"]')

    expect(toggle.element.tagName).toBe('BUTTON')
    expect(toggle.attributes('data-state')).toBe('ok')
    expect(toggle.attributes('data-phase')).toBe('idle')
    expect(toggle.classes()).not.toContain('is-bad')
    // 192: shortcut keeps the + and site drops the old <> pseudo-brackets.
    expect(toggle.text()).toBe(`${shortcutLabel()} CoS site: 老板房 · Idle`)
    expect(toggle.text()).not.toContain('<')
    expect(toggle.text()).not.toContain('>')
    expect(toggle.text()).not.toContain(': Idle')
    expect(shortcutLabel()).toMatch(/^(⌘ \+ K|Ctrl \+ K)$/)

    // Shortcut and site are tag/chip elements (spans, not an independent kbd).
    const shortcutTag = toggle.get('[data-testid="cos-shortcut-tag"]')
    expect(shortcutTag.element.tagName).toBe('SPAN')
    expect(shortcutTag.text()).toBe(shortcutLabel())
    expect(shortcutTag.classes()).toContain('cos-status-tag')
    expect(shortcutTag.classes()).toContain('cos-status-shortcut')
    const siteTag = toggle.get('[data-testid="cos-site-tag"]')
    expect(siteTag.element.tagName).toBe('SPAN')
    expect(siteTag.text()).toBe('site: 老板房')
    expect(siteTag.classes()).toContain('cos-status-tag')
    expect(siteTag.classes()).toContain('cos-status-site')
    // 197: hierarchy is keycap -> name -> site chip -> dot separator -> dot + phase.
    const text = toggle.get('[data-testid="cos-status-text"]')
    expect(text.element.tagName).toBe('SPAN')
    expect(text.classes()).toContain('cos-status-text')
    expect(text.findAll(':scope > *').map((el) => el.classes()[0])).toEqual([
      'cos-status-tag',
      'cos-status-name',
      'cos-status-tag',
      'cos-status-sep',
      'cos-status-phase',
    ])
    expect(toggle.get('.cos-status-name').text()).toBe('CoS')
    const sep = toggle.get('.cos-status-sep')
    expect(sep.text()).toBe('·')
    expect(sep.attributes('aria-hidden')).toBe('true')
    const phaseEl = toggle.get('[data-testid="cos-phase"]')
    expect(phaseEl.text()).toBe('Idle')
    expect(phaseEl.find('.cos-status-dot').exists()).toBe(true)
    expect(phaseEl.find('.cos-status-dot').attributes('aria-hidden')).toBe('true')
    expect(toggle.find('.ui-avatar').exists()).toBe(false)
    expect(toggle.find('img').exists()).toBe(false)
    expect(toggle.find('.cos-toggle-status-dot').exists()).toBe(false)
    expect(wrapper.find('[data-testid="cos-chat-shortcut"]').exists()).toBe(false)
    expect(wrapper.find('kbd').exists()).toBe(false)
    expect(toggle.attributes('aria-label')).toBe(`CoS 状态：${toggle.attributes('title')}`)

    // Centered at the top: absolute 50% left/top with translate(-50%, -50%).
    const source = readFileSync(resolve(process.cwd(), 'src/components/AppTopbar.vue'), 'utf8')
    const statusRule = /\.cos-status\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(statusRule).toMatch(/position:\s*absolute/)
    expect(statusRule).toMatch(/left:\s*50%/)
    expect(statusRule).toMatch(/top:\s*50%/)
    expect(statusRule).toMatch(/transform:\s*translate\(-50%,\s*-50%\)/)
    // 192: readable 13-14px ink text, constrained so it never overlaps brand/right.
    expect(statusRule).toMatch(/font-size:\s*1[34]px/)
    expect(statusRule).toMatch(/color:\s*var\(--ink\)/)
    expect(statusRule).toMatch(/max-width:\s*calc\(100% - \d+px\)/)
    const tagRule = /\.cos-status-tag\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(tagRule).toMatch(/border:\s*1px solid var\(--hair/)
    expect(tagRule).toMatch(/border-radius:/)
    expect(tagRule).toMatch(/background:\s*var\(--sheet-2\)/)
    // 197: unified 32px pill with hairline border, sheet background and hover.
    expect(statusRule).toMatch(/height:\s*32px/)
    expect(statusRule).toMatch(/border:\s*1px solid var\(--hair\)/)
    expect(statusRule).toMatch(/border-radius:\s*999px/)
    expect(statusRule).toMatch(/background:\s*var\(--sheet\)/)
    expect(source).toMatch(/\.cos-status:hover\s*\{[^}]*border-color:\s*var\(--hair-strong\)/)
    const textRule = /\.cos-status-text\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(textRule).toMatch(/display:\s*(inline-)?flex/)
    expect(textRule).toMatch(/align-items:\s*center/)
    expect(textRule).toMatch(/gap:/)
    const shortcutRule = /\.cos-status-shortcut\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(shortcutRule).toMatch(/font-family:\s*var\(--mono\)/)
    expect(shortcutRule).toMatch(/box-shadow:/)
    const nameRule = /\.cos-status-name\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(nameRule).toMatch(/color:\s*var\(--ink\)/)
    expect(nameRule).toMatch(/font-weight:\s*[56]00/)
    const siteRule = /\.cos-status-site\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(siteRule).toMatch(/max-width:/)
    expect(siteRule).toMatch(/text-overflow:\s*ellipsis/)
    expect(siteRule).toMatch(/border-radius:\s*999px/)
    expect(siteRule).toMatch(/color:\s*var\(--muted\)/)
    const phaseRule = /\.cos-status-phase\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(phaseRule).toMatch(/display:\s*(inline-)?flex/)
    expect(phaseRule).toMatch(/font-weight:\s*[56]00/)
    const dotRule = /\.cos-status-dot\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(dotRule).toMatch(/border-radius:\s*50%/)
    expect(source).toMatch(/\.cos-status\.is-thinking\s+\.cos-status-dot[^{]*\{[^}]*background:/)
    expect(source).toMatch(/\.cos-status\.is-working\s+\.cos-status-phase[^{]*\{[^}]*color:\s*var\(--copper-ink\)/)
    expect(source).toMatch(/\.cos-status\.is-bad\s+\.cos-status-dot[^{]*\{[^}]*background:\s*var\(--red\)/)
    expect(source).toContain('@media (prefers-reduced-motion: reduce)')
    expect(source).not.toContain("import Avatar from './ui/Avatar.vue'")
  })

  it('shows the CoS current room site, ignores the boss page viewContext, and keeps brand/right intact (230)', async () => {
    resetChat()
    seedIdleCos()
    const viewContext = useViewContextStore()
    const cos = useCoSStore()
    const wrapper = mount(AppTopbar, { props: { ...handlers, status: 'live' as const, onNavigate: vi.fn() } })
    const siteTag = () => wrapper.get('[data-testid="cos-site-tag"]')
    expect(siteTag().text()).toBe('site: 老板房')

    // Boss navigating elsewhere must not change the CoS site chip.
    viewContext.setPageLabel('小周 直聊')
    await nextTick()
    expect(siteTag().text()).toBe('site: 老板房')
    expect(wrapper.get('[data-testid="cos-status-toggle"]').text()).toBe(
      `${shortcutLabel()} CoS site: 老板房 · Idle`,
    )

    // CoS moving to another room updates the chip from cos.currentRoom.
    seedIdleCos({}, { id: 'room-leader-1', kind: 'leader', title: '小周 直聊' })
    await nextTick()
    expect(siteTag().text()).toBe('site: 小周 直聊')
    expect(wrapper.get('[data-testid="cos-status-toggle"]').text()).toBe(
      `${shortcutLabel()} CoS site: 小周 直聊 · Idle`,
    )

    // No currentRoom (partial payload) falls back to the generic page label.
    cos.info = normalizeCoSInfo({
      agent: cosAgent({ status: 'idle', statusRaw: 'idle', lastError: undefined, lastErrorKind: undefined }),
      roomId: 'room-boss',
      currentRoomId: 'room-boss',
      config: { runtime: 'opencode', model: 'model-a' },
      effectiveConfig: { runtime: 'opencode', model: 'model-a' },
      prompt: '',
      skills: [],
    })
    await nextTick()
    expect(siteTag().text()).toBe('site: 页面')

    // Brand stays left, connection status + theme stay on the right.
    const brand = wrapper.get('.brand')
    expect(brand.text()).toContain('Agent Groups')
    expect(wrapper.get('[data-testid="sse-status"]').text()).toContain('已连接')
    expect(wrapper.get('[data-testid="theme-toggle"]').exists()).toBe(true)
    expect(wrapper.get('header').classes()).toContain('app-topbar')
  })

  it('shows Thinking/Working/Idle from cos.status, resolveCosStatus and the chat state', async () => {
    resetChat()
    seedIdleCos()
    const chat = useCosChatStore()
    const working = useWorkingStore()
    const wrapper = mount(AppTopbar, { props: { ...handlers, onNavigate: vi.fn() } })
    const statusText = () => wrapper.get('[data-testid="cos-status-toggle"]').text()
    const phase = () => wrapper.get('[data-testid="cos-status-toggle"]').attributes('data-phase')

    // Idle: CoS is ok and neither busy nor in the working projection.
    expect(phase()).toBe('idle')
    expect(statusText()).toBe(`${shortcutLabel()} CoS site: 老板房 · Idle`)

    // Busy with the chat closed: Working.
    seedIdleCos({ status: 'busy', statusRaw: 'busy' })
    await nextTick()
    expect(phase()).toBe('working')
    expect(wrapper.get('[data-testid="cos-status-toggle"]').classes()).toContain('is-working')
    expect(statusText()).toBe(`${shortcutLabel()} CoS site: 老板房 · Working`)

    // Busy with the chat open in front of the boss: Thinking ... (the chat shows 正在整理…).
    chat.setOpen(true)
    await nextTick()
    expect(phase()).toBe('thinking')
    expect(wrapper.get('[data-testid="cos-status-toggle"]').classes()).toContain('is-thinking')
    expect(statusText()).toBe(`${shortcutLabel()} CoS site: 老板房 · Thinking ...`)

    // Starting is also thinking while the chat is open.
    seedIdleCos({ status: 'starting', statusRaw: 'starting' })
    await nextTick()
    expect(phase()).toBe('thinking')
    chat.hide()
    await nextTick()
    expect(phase()).toBe('working')

    // The hub's live working projection marks CoS Working even while status lags idle.
    seedIdleCos()
    working.applyEvent({ agentId: 'cos-1', working: true, roomId: 'room-boss', agentName: '小智', role: 'cos' })
    await nextTick()
    expect(phase()).toBe('working')
    expect(statusText()).toBe(`${shortcutLabel()} CoS site: 老板房 · Working`)

    working.clearAgent('cos-1')
    await nextTick()
    expect(phase()).toBe('idle')
    expect(statusText()).toBe(`${shortcutLabel()} CoS site: 老板房 · Idle`)
  })

  it('shows Working instead of Thinking when CoS is not in the boss room (231)', async () => {
    resetChat()
    seedIdleCos(
      { status: 'busy', statusRaw: 'busy' },
      { id: 'room-leader-1', kind: 'leader', title: '小周 直聊' },
    )
    const chat = useCosChatStore()
    const wrapper = mount(AppTopbar, { props: { ...handlers, onNavigate: vi.fn() } })
    const toggle = () => wrapper.get('[data-testid="cos-status-toggle"]')
    const phase = () => toggle().attributes('data-phase')

    // Chat open while CoS is busy in another room: no Thinking ... in the topbar.
    chat.setOpen(true)
    await nextTick()
    expect(chat.open).toBe(true)
    expect(phase()).toBe('working')
    expect(toggle().classes()).not.toContain('is-thinking')
    expect(toggle().text()).toBe(`${shortcutLabel()} CoS site: 小周 直聊 · Working`)

    // Back in the boss room with the chat open: Thinking ... again.
    seedIdleCos({ status: 'busy', statusRaw: 'busy' })
    await nextTick()
    expect(phase()).toBe('thinking')
    expect(toggle().classes()).toContain('is-thinking')

    // Chat closed: Working even in the boss room.
    chat.hide()
    await nextTick()
    expect(phase()).toBe('working')

    // A busy CoS on another site still shows Working from the live projection.
    seedIdleCos(
      { status: 'idle', statusRaw: 'idle' },
      { id: 'room-team-1', kind: 'team', title: '小周团队房' },
    )
    useWorkingStore().applyEvent({ agentId: 'cos-1', working: true, roomId: 'room-team-1', agentName: 'CoS', role: 'cos' })
    chat.setOpen(true)
    await nextTick()
    expect(phase()).toBe('working')
    expect(toggle().text()).toBe(`${shortcutLabel()} CoS site: 小周团队房 · Working`)
  })

  it('toggles CoS Chat from the outer status button and the inner cos-chat-toggle, keeps unread inline', async () => {
    resetChat()
    seedIdleCos()
    const onNavigate = vi.fn()
    const chat = useCosChatStore()
    const wrapper = mount(AppTopbar, { props: { ...handlers, onNavigate } })
    let toggle = wrapper.get('[data-testid="cos-status-toggle"]')
    const inner = wrapper.get('[data-testid="cos-chat-toggle"]')
    expect(inner.text()).toContain('CoS site: 老板房')

    // Default state is hidden (refreshing never pops the window open).
    expect(chat.open).toBe(false)
    expect(chat.visible).toBe(false)
    await toggle.trigger('click')
    expect(chat.open).toBe(true)
    expect(chat.focusNonce).toBe(1)
    expect(onNavigate).not.toHaveBeenCalled()
    // Clicking the inner cos-chat-toggle span toggles once (stopPropagation, no double toggle).
    await inner.trigger('click')
    expect(chat.open).toBe(false)
    expect(onNavigate).not.toHaveBeenCalled()

    chat.addUnread(2)
    await nextTick()
    toggle = wrapper.get('[data-testid="cos-status-toggle"]')
    expect(wrapper.get('[data-testid="cos-chat-unread"]').text()).toBe('2')
    expect(toggle.text()).toContain('CoS site: 老板房 · Idle')
    await toggle.trigger('click')
    expect(chat.open).toBe(true)
    expect(chat.unreadCount).toBe(0)
    expect(wrapper.find('[data-testid="cos-chat-unread"]').exists()).toBe(false)
    expect(onNavigate).not.toHaveBeenCalled()
  })

  it('keeps error/offline state hooks, tooltip reasons and Idle phase text', async () => {
    // Freeze Date.now for the 3m01s offline fixture so the tooltip duration is
    // deterministic regardless of how long the spec has been running.
    const nowSpy = vi.spyOn(Date, 'now').mockReturnValue(NOW)
    resetChat()
    seedIdleCos()
    const wrapper = mount(AppTopbar, { props: { ...handlers, onNavigate: vi.fn() } })
    let toggle = wrapper.get('[data-testid="cos-status-toggle"]')

    seedCos({ lastErrorKind: 'timeout', lastError: 'turn timeout raw' })
    await nextTick()
    toggle = wrapper.get('[data-testid="cos-status-toggle"]')
    expect(toggle.attributes('data-state')).toBe('error')
    expect(toggle.classes()).toContain('is-bad')
    expect(toggle.attributes('data-phase')).toBe('idle')
    expect(toggle.text()).toBe(`${shortcutLabel()} CoS site: 老板房 · Idle`)
    expect(toggle.attributes('title')).toContain('CoS 这一轮超时了')
    expect(toggle.attributes('title')).toContain('turn timeout raw')

    seedCos({ status: 'idle', statusRaw: 'idle', lastError: undefined, lastErrorKind: undefined })
    seedNodes([node({ status: 'offline', lastSeenAt: new Date(NOW - 3 * 60_000 - 1000).toISOString() })])
    await nextTick()
    toggle = wrapper.get('[data-testid="cos-status-toggle"]')
    expect(toggle.attributes('data-state')).toBe('offline')
    expect(toggle.classes()).toContain('is-bad')
    expect(toggle.text()).toBe(`${shortcutLabel()} CoS site: 老板房 · Idle`)
    expect(toggle.attributes('title')).toContain('CoS 离线')
    expect(toggle.attributes('title')).toContain('Node A')
    nowSpy.mockRestore()
  })
})
