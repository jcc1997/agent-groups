import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent } from '../../src/api/types'
import type { ExecutionNode } from '../../src/api/nodes'
import type { WorkingAgentEntry } from '../../src/lib/workingAgents'
import { selectWorkingAgents, workingAgentPath } from '../../src/lib/workingAgents'
import GlobalNav from '../../src/components/GlobalNav.vue'
import WorkingAgentsPill from '../../src/components/ui/WorkingAgentsPill.vue'
import { useAgentsStore } from '../../src/stores/agents'
import { useNodesStore } from '../../src/stores/nodes'
import { useWorkingStore } from '../../src/stores/working'

function agent(overrides: Partial<Agent> & { id: string }): Agent {
  return {
    name: overrides.id,
    role: 'leader',
    runtime: 'claude',
    status: 'idle',
    statusRaw: 'ready',
    ...overrides,
  } as Agent
}

function entry(overrides: Partial<WorkingAgentEntry> & { agentId: string }): WorkingAgentEntry {
  return {
    agentName: overrides.agentId,
    role: 'leader',
    roomId: 'room-a',
    ...overrides,
  }
}

function node(overrides: Partial<ExecutionNode> & { id: string }): ExecutionNode {
  return {
    name: overrides.id,
    status: 'online',
    version: '1.0.0',
    platform: 'darwin',
    arch: 'arm64',
    compatible: true,
    compatRange: '>=0.2.0',
    updateAvailable: false,
    latestVersion: '1.0.0',
    runtimes: [],
    ...overrides,
  } as ExecutionNode
}

function startWorking(
  working: ReturnType<typeof useWorkingStore>,
  input: { agentId: string; agentName: string; role: string; roomId?: string },
): void {
  working.applyEvent({
    agentId: input.agentId,
    agentName: input.agentName,
    role: input.role,
    roomId: input.roomId ?? 'room-a',
    working: true,
    reason: 'turn.started',
  })
}

describe('selectWorkingAgents (pure selector)', () => {
  it('excludes CoS by role or id and Boss, keeps Leader/Niuma sorted with count', () => {
    const entries: WorkingAgentEntry[] = [
      entry({ agentId: 'cos-1', agentName: 'CoS', role: 'cos', roomId: 'room-cos' }),
      entry({ agentId: 'cos-id', agentName: 'CoS By Id', role: 'leader', roomId: 'room-x' }),
      entry({ agentId: 'boss-1', agentName: 'Boss', role: 'boss', roomId: 'room-boss' }),
      entry({ agentId: 'niuma-1', agentName: 'Niuma One', role: 'niuma', roomId: 'room-b' }),
      entry({ agentId: 'leader-1', agentName: 'Leader One', role: 'leader', roomId: 'room-a' }),
    ]
    const agents = new Map<string, Agent>([
      ['cos-1', agent({ id: 'cos-1', name: 'CoS', role: 'cos' })],
      ['cos-id', agent({ id: 'cos-id', name: 'CoS By Id', role: 'leader' })],
      ['boss-1', agent({ id: 'boss-1', name: 'Boss', role: 'boss' })],
      ['niuma-1', agent({ id: 'niuma-1', name: 'Niuma One', role: 'niuma' })],
      ['leader-1', agent({ id: 'leader-1', name: 'Leader One', role: 'leader' })],
    ])

    const result = selectWorkingAgents({
      entries,
      agents,
      nodes: [],
      cosId: 'cos-id',
      now: Date.parse('2026-12-29T08:00:00Z'),
    })

    expect(result.count).toBe(2)
    expect(result.items.map((item) => item.agentId)).toEqual(['leader-1', 'niuma-1'])
    expect(result.items.map((item) => item.path)).toEqual(['/rooms/room-a', '/rooms/room-b'])
    expect(result.items.some((item) => item.agentId === 'cos-1')).toBe(false)
    expect(result.items.some((item) => item.agentId === 'cos-id')).toBe(false)
    expect(result.items.some((item) => item.agentId === 'boss-1')).toBe(false)
  })

  it('excludes error, stopped, archived and offline agents', () => {
    const entries: WorkingAgentEntry[] = [
      entry({ agentId: 'a-ok', agentName: 'Alpha' }),
      entry({ agentId: 'a-error', agentName: 'Error' }),
      entry({ agentId: 'a-stopped', agentName: 'Stopped' }),
      entry({ agentId: 'a-archived', agentName: 'Archived' }),
      entry({ agentId: 'a-status-offline', agentName: 'Status Offline' }),
      entry({ agentId: 'a-node-offline', agentName: 'Node Offline' }),
    ]
    const agents = new Map<string, Agent>([
      ['a-ok', agent({ id: 'a-ok', name: 'Alpha' })],
      ['a-error', agent({ id: 'a-error', name: 'Error', status: 'error', statusRaw: 'error' })],
      ['a-stopped', agent({ id: 'a-stopped', name: 'Stopped', status: 'stopped', statusRaw: 'stopped' })],
      ['a-archived', agent({ id: 'a-archived', name: 'Archived', status: 'unknown', statusRaw: 'archived' })],
      ['a-status-offline', agent({ id: 'a-status-offline', name: 'Status Offline', status: 'offline', statusRaw: 'offline' })],
      ['a-node-offline', agent({ id: 'a-node-offline', name: 'Node Offline', nodeId: 'node-2' })],
    ])
    const nodes = [node({ id: 'node-1' }), node({ id: 'node-2', status: 'offline' })]

    const result = selectWorkingAgents({
      entries,
      agents,
      nodes,
      now: Date.parse('2026-12-29T08:00:00Z'),
    })

    expect(result.count).toBe(1)
    expect(result.items.map((item) => item.agentId)).toEqual(['a-ok'])
  })

  it('keeps working entries without a loaded agent row and handles empty input', () => {
    const entries = [entry({ agentId: 'fresh-1', agentName: 'Fresh', role: '' })]
    const result = selectWorkingAgents({ entries, agents: new Map(), nodes: [] })
    expect(result.count).toBe(1)
    expect(result.items[0]?.agentName).toBe('Fresh')

    expect(selectWorkingAgents({ entries: [], agents: new Map(), nodes: [] })).toEqual({
      items: [],
      count: 0,
    })
    expect(selectWorkingAgents({ entries: null, agents: null })).toEqual({ items: [], count: 0 })
  })

  it('builds the room route from roomId and marks empty roomId as unclickable', () => {
    expect(workingAgentPath({ agentId: 'a1', roomId: 'room-42' })).toBe('/rooms/room-42')
    expect(workingAgentPath({ agentId: 'a1', roomId: '' })).toBeNull()
    expect(workingAgentPath({ agentId: 'a1', roomId: '   ' })).toBeNull()

    const result = selectWorkingAgents({
      entries: [entry({ agentId: 'a1', roomId: '' })],
      agents: new Map([['a1', agent({ id: 'a1' })]]),
      nodes: [],
    })
    expect(result.count).toBe(1)
    expect(result.items[0]?.path).toBeNull()
  })
})

describe('WorkingAgentsPill.vue', () => {
  let working: ReturnType<typeof useWorkingStore>
  let agents: ReturnType<typeof useAgentsStore>
  let nodes: ReturnType<typeof useNodesStore>

  beforeEach(() => {
    working = useWorkingStore()
    agents = useAgentsStore()
    nodes = useNodesStore()
    working.reset()
    agents.reset()
    nodes.reset()
  })

  function seed() {
    startWorking(working, { agentId: 'cos-1', agentName: 'CoS', role: 'cos', roomId: 'room-cos' })
    startWorking(working, { agentId: 'leader-1', agentName: 'Leader One', role: 'leader', roomId: 'room-a' })
    startWorking(working, { agentId: 'niuma-1', agentName: 'Niuma One', role: 'niuma', roomId: 'room-b' })
    agents.upsert(agent({ id: 'cos-1', name: 'CoS', role: 'cos' }))
    agents.upsert(agent({ id: 'leader-1', name: 'Leader One', role: 'leader' }))
    agents.upsert(agent({ id: 'niuma-1', name: 'Niuma One', role: 'niuma' }))
  }

  it('shows the non-CoS working count, expands the list, and navigates then collapses', async () => {
    seed()
    const onNavigate = vi.fn()
    const wrapper = mount(WorkingAgentsPill, { props: { onNavigate } })

    const pill = wrapper.get('[data-testid="working-agents-pill"]')
    expect(pill.text()).toContain('2 个 Agent 工作中')
    expect(pill.attributes('aria-expanded')).toBe('false')
    expect(pill.attributes('aria-controls')).toBe('working-agents-list')
    expect(wrapper.find('[data-testid="working-agents-list"]').exists()).toBe(false)

    await pill.trigger('click')
    expect(pill.attributes('aria-expanded')).toBe('true')
    const list = wrapper.get('[data-testid="working-agents-list"]')
    const items = list.findAll('[data-testid="working-agent-item"]')
    expect(items).toHaveLength(2)
    expect(items.map((item) => item.get('.working-pill__name').text())).toEqual([
      'Leader One',
      'Niuma One',
    ])
    expect(list.text()).not.toContain('CoS')

    await items[0]!.trigger('click')
    expect(onNavigate).toHaveBeenCalledTimes(1)
    expect(onNavigate).toHaveBeenCalledWith('/rooms/room-a')
    expect(wrapper.find('[data-testid="working-agents-list"]').exists()).toBe(false)

    // Re-open and collapse by clicking the pill again.
    await pill.trigger('click')
    expect(wrapper.find('[data-testid="working-agents-list"]').exists()).toBe(true)
    await pill.trigger('click')
    expect(wrapper.find('[data-testid="working-agents-list"]').exists()).toBe(false)
  })

  it('stays visible with a muted zero state and an empty list message', async () => {
    const wrapper = mount(WorkingAgentsPill, { props: { onNavigate: vi.fn() } })
    const pill = wrapper.get('[data-testid="working-agents-pill"]')
    expect(pill.text()).toContain('0 个 Agent 工作中')
    expect(wrapper.get('[data-testid="working-agents"]').classes()).toContain('working-pill--zero')

    await pill.trigger('click')
    expect(wrapper.find('[data-testid="working-agent-item"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="working-agents-empty"]').text()).toBe('当前没有 Agent 在工作')
  })

  it('updates live when an agent stops working or errors', async () => {
    seed()
    const wrapper = mount(WorkingAgentsPill, { props: { onNavigate: vi.fn() } })
    const pill = wrapper.get('[data-testid="working-agents-pill"]')
    expect(pill.text()).toContain('2 个 Agent 工作中')

    working.applyEvent({ agentId: 'niuma-1', working: false })
    await nextTick()
    expect(pill.text()).toContain('1 个 Agent 工作中')

    agents.upsert(agent({ id: 'leader-1', name: 'Leader One', role: 'leader', status: 'error', statusRaw: 'error' }))
    await nextTick()
    expect(pill.text()).toContain('0 个 Agent 工作中')
  })

  it('does not navigate for entries without a roomId', async () => {
    const onNavigate = vi.fn()
    // A working entry without a room id (abnormal projection): listed but not clickable.
    working.byAgent = {
      'leader-1': { agentId: 'leader-1', agentName: 'Leader One', role: 'leader', roomId: '' },
    }
    const wrapper = mount(WorkingAgentsPill, { props: { onNavigate } })
    expect(wrapper.get('[data-testid="working-agents-pill"]').text()).toContain('1 个 Agent 工作中')
    await wrapper.get('[data-testid="working-agents-pill"]').trigger('click')
    const item = wrapper.get('[data-testid="working-agent-item"]')
    expect(item.attributes('disabled')).toBeDefined()
    await item.trigger('click')
    expect(onNavigate).not.toHaveBeenCalled()
  })

  it('shows a compact count badge in the icon-only sidebar', () => {
    seed()
    const wrapper = mount(WorkingAgentsPill, { props: { onNavigate: vi.fn(), compact: true } })
    expect(wrapper.get('.working-pill__badge').text()).toBe('2')
  })
})

describe('GlobalNav working agents pill mount', () => {
  beforeEach(() => {
    useWorkingStore().reset()
    useAgentsStore().reset()
    useNodesStore().reset()
  })

  it('renders the pill between nav items and footer and routes item clicks', async () => {
    const working = useWorkingStore()
    startWorking(working, { agentId: 'leader-1', agentName: 'Leader One', role: 'leader', roomId: 'room-a' })
    useAgentsStore().upsert(agent({ id: 'leader-1', name: 'Leader One', role: 'leader' }))

    const onNavigate = vi.fn()
    const wrapper = mount(GlobalNav, {
      props: { active: 'leaders', onNavigate, version: '1.2.3', offline: 0 },
    })

    const nav = wrapper.get('aside.global-nav')
    const pill = wrapper.get('[data-testid="working-agents-pill"]')
    const foot = wrapper.get('[data-testid="side-foot"]')
    expect(pill.text()).toContain('1 个 Agent 工作中')
    // Pill sits after the last nav item and before the footer.
    const children = Array.from(nav.element.children)
    const itemIndex = children.findIndex((el) => el.getAttribute('data-testid') === 'working-agents')
    const footIndex = children.findIndex((el) => el === foot.element)
    expect(itemIndex).toBeGreaterThan(0)
    expect(footIndex).toBeGreaterThan(itemIndex)

    await pill.trigger('click')
    await wrapper.get('[data-testid="working-agent-item"]').trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/rooms/room-a')
  })
})

describe('WorkingAgentsPill compact flyout (#141)', () => {
  beforeEach(() => {
    useWorkingStore().reset()
    useAgentsStore().reset()
    useNodesStore().reset()
  })

  function seed() {
    const working = useWorkingStore()
    startWorking(working, { agentId: 'leader-1', agentName: 'Leader One', role: 'leader', roomId: 'room-a' })
    startWorking(working, { agentId: 'niuma-1', agentName: 'Niuma One', role: 'niuma', roomId: 'room-b' })
    useAgentsStore().upsert(agent({ id: 'leader-1', name: 'Leader One', role: 'leader' }))
    useAgentsStore().upsert(agent({ id: 'niuma-1', name: 'Niuma One', role: 'niuma' }))
  }

  function rect(top: number) {
    return {
      x: 8,
      y: top,
      top,
      bottom: top + 30,
      left: 8,
      right: 48,
      width: 40,
      height: 30,
      toJSON: () => ({}),
    } as DOMRect
  }

  async function openFlyout(compact = true, top = 300) {
    const wrapper = mount(WorkingAgentsPill, {
      props: { onNavigate: vi.fn(), compact },
      attachTo: document.body,
    })
    const button = wrapper.get('[data-testid="working-agents-pill"]').element as HTMLButtonElement
    button.getBoundingClientRect = () => rect(top)
    await wrapper.get('[data-testid="working-agents-pill"]').trigger('click')
    await nextTick()
    await nextTick()
    return wrapper
  }

  it('flies the list out (fixed, 232px, clamped) in the icon-only sidebar', async () => {
    seed()
    const wrapper = await openFlyout(true, 300)
    const list = wrapper.get('[data-testid="working-agents-list"]')
    expect(list.classes()).toContain('working-pill__list--flyout')
    const style = list.attributes('style') ?? ''
    // Anchored 6px right of the pill (48 + 6), aligned with its top.
    expect(style).toContain('left: 54px')
    expect(style).toContain('top: 300px')
    expect(style).toContain('width: 232px')
    expect(style).toContain('max-height: 320px')
    // Rows keep a readable width instead of the 39px sidebar column.
    expect(list.findAll('[data-testid="working-agent-item"]')).toHaveLength(2)
    expect(wrapper.get('[data-testid="working-agents-pill"]').attributes('aria-haspopup')).toBe('true')
  })

  it('clamps the flyout into the viewport near the bottom edge', async () => {
    seed()
    const wrapper = await openFlyout(true, 700)
    const style = wrapper.get('[data-testid="working-agents-list"]').attributes('style') ?? ''
    // 768 (jsdom innerHeight) - 8 margin - 96 minimum height = 664.
    expect(style).toContain('top: 664px')
    expect(style).toContain('max-height: 96px')
  })

  it('keeps the current inline list in the wide sidebar (no flyout)', async () => {
    seed()
    const wrapper = await openFlyout(false, 300)
    const list = wrapper.get('[data-testid="working-agents-list"]')
    expect(list.classes()).not.toContain('working-pill__list--flyout')
    expect(list.attributes('style')).toBeUndefined()
    expect(wrapper.get('[data-testid="working-agents-pill"]').attributes('aria-haspopup')).toBeUndefined()
  })

  it('closes on an outside pointerdown but stays open for clicks inside', async () => {
    seed()
    const wrapper = await openFlyout(true, 300)
    const list = wrapper.get('[data-testid="working-agents-list"]')

    list.element.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await nextTick()
    expect(wrapper.find('[data-testid="working-agents-list"]').exists()).toBe(true)

    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
    await nextTick()
    expect(wrapper.find('[data-testid="working-agents-list"]').exists()).toBe(false)
  })

  it('closes on Escape and returns focus to the pill button', async () => {
    seed()
    const wrapper = await openFlyout(true, 300)
    const button = wrapper.get('[data-testid="working-agents-pill"]').element as HTMLButtonElement
    const first = wrapper.get('[data-testid="working-agent-item"]').element as HTMLButtonElement
    first.focus()
    await wrapper.get('[data-testid="working-agent-item"]').trigger('keydown', { key: 'Escape' })
    await nextTick()
    expect(wrapper.find('[data-testid="working-agents-list"]').exists()).toBe(false)
    expect(document.activeElement).toBe(button)
  })

  it('moves focus through the list with the arrow, Home and End keys', async () => {
    seed()
    const wrapper = await openFlyout(true, 300)
    const pill = wrapper.get('[data-testid="working-agents-pill"]')
    const names = () =>
      wrapper.findAll('[data-testid="working-agent-item"]').map((item) => item.get('.working-pill__name').text())
    const order = names()

    await pill.trigger('keydown', { key: 'ArrowDown' })
    expect((document.activeElement as HTMLElement).textContent).toContain(order[0]!)
    await pill.trigger('keydown', { key: 'ArrowDown' })
    expect((document.activeElement as HTMLElement).textContent).toContain(order[1]!)
    await pill.trigger('keydown', { key: 'ArrowDown' })
    expect((document.activeElement as HTMLElement).textContent).toContain(order[0]!)
    await pill.trigger('keydown', { key: 'ArrowUp' })
    expect((document.activeElement as HTMLElement).textContent).toContain(order[1]!)
    await pill.trigger('keydown', { key: 'Home' })
    expect((document.activeElement as HTMLElement).textContent).toContain(order[0]!)
    await pill.trigger('keydown', { key: 'End' })
    expect((document.activeElement as HTMLElement).textContent).toContain(order[1]!)
  })
})
