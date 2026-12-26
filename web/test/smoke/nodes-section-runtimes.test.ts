import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import NodesSection from '../../src/components/settings/NodesSection.vue'
import { useEventsStore } from '../../src/stores/events'
import { listNodes, refreshNodeModels, type ExecutionNode } from '../../src/api/nodes'

const mocks = vi.hoisted(() => ({
  listAgents: vi.fn(async () => []),
}))

vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return { ...actual, listNodes: vi.fn(), refreshNodeModels: vi.fn() }
})
vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return { ...actual, listAgents: mocks.listAgents }
})

const listNodesMock = vi.mocked(listNodes)
const refreshMock = vi.mocked(refreshNodeModels)

function node(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
    id: 'node-a',
    name: 'Node A',
    status: 'online',
    version: '1.2.3',
    platform: 'darwin',
    arch: 'arm64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    modelsRefresh: true,
    runtimes: [
      {
        id: 'opencode',
        version: '1.0.0',
        models: ['m1', 'm2', 'm3', 'm4', 'm5', 'm6', 'm7', 'm8'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
      },
      {
        id: 'claude',
        version: '2.0.0',
        models: [],
        modelsSource: 'catalog',
        modelsStatus: 'error',
        modelsError: '探测超时',
      },
      {
        id: 'fake',
        models: [],
        modelsSource: 'none',
        modelsStatus: 'unsupported',
      },
      { id: 'pi' },
    ],
    ...overrides,
  }
}

async function mountSection(nodes: ExecutionNode[]) {
  const pinia = createPinia()
  setActivePinia(pinia)
  listNodesMock.mockResolvedValue(nodes)
  const wrapper = mount(NodesSection, { global: { plugins: [pinia] } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.listAgents.mockResolvedValue([])
})

describe('Settings 节点节：Runtime 与模型', () => {
  it('lists each runtime models, truncates long lists, and handles error/unsupported/legacy', async () => {
    const wrapper = await mountSection([node()])
    const rows = wrapper.findAll('[data-testid="node-runtime-row"]')
    expect(rows).toHaveLength(4)

    const opencode = wrapper.get('[data-testid="node-runtime-row"][data-runtime-id="opencode"]')
    expect(opencode.findAll('[data-testid="node-model"]')).toHaveLength(6)
    expect(opencode.get('[data-testid="node-model-more"]').text()).toContain('等共 8 个')
    expect(opencode.get('[data-testid="node-runtime-source"]').text()).toContain('节点实测')
    expect(opencode.text()).toContain('m1')

    const claude = wrapper.get('[data-testid="node-runtime-row"][data-runtime-id="claude"]')
    expect(claude.get('[data-testid="node-runtime-error"]').text()).toContain('探测超时')
    expect(claude.get('[data-testid="node-runtime-status"]').attributes('data-status')).toBe('error')
    expect(claude.get('[data-testid="node-runtime-source"]').text()).toContain('候选目录')

    const fake = wrapper.get('[data-testid="node-runtime-row"][data-runtime-id="fake"]')
    expect(fake.get('[data-testid="node-runtime-empty"]').text()).toContain('不支持自动获取模型列表')
    expect(fake.get('[data-testid="node-runtime-status"]').text()).toContain('不支持自动获取')

    const pi = wrapper.get('[data-testid="node-runtime-row"][data-runtime-id="pi"]')
    expect(pi.get('[data-testid="node-runtime-empty"]').text()).toContain('旧节点可能未提供')
    expect(pi.get('[data-testid="node-runtime-source"]').text()).toContain('未标注')
  })

  it('refresh model button calls refreshNodeModels and updates the list', async () => {
    const refreshed = node({
      runtimes: [
        { id: 'opencode', models: ['fresh-model'], modelsSource: 'probe', modelsStatus: 'ok' },
      ],
    })
    refreshMock.mockResolvedValue(refreshed)
    const wrapper = await mountSection([node()])
    const button = wrapper.get('[data-testid="node-models-refresh"]')
    await button.trigger('click')
    await flushPromises()
    expect(refreshMock).toHaveBeenCalledWith('node-a')
    expect(wrapper.text()).toContain('fresh-model')
    expect(wrapper.text()).not.toContain('m1')
  })

  it('uses icon-only node actions with accessible labels and omits the status legend', async () => {
    const wrapper = await mountSection([node()])
    const add = wrapper.get('[data-testid="nodes-add"]')
    expect(add.text().trim()).toBe('')
    expect(add.attributes('title')).toBe('添加节点')
    expect(add.attributes('aria-label')).toBe('添加节点')
    expect(add.find('svg').exists()).toBe(true)

    const refresh = wrapper.get('[data-testid="nodes-refresh"]')
    expect(refresh.text().trim()).toBe('')
    expect(refresh.attributes('title')).toBe('刷新')
    expect(refresh.attributes('aria-label')).toBe('刷新')
    expect(refresh.find('svg').exists()).toBe(true)
    await refresh.trigger('click')
    await flushPromises()
    expect(listNodesMock).toHaveBeenCalledTimes(2)

    const models = wrapper.get('[data-testid="node-models-refresh"]')
    expect(models.text().trim()).toBe('')
    expect(models.attributes('title')).toBe('刷新模型')
    expect(models.attributes('aria-label')).toBe('刷新模型')
    expect(models.find('svg').exists()).toBe(true)

    // 024: the online/recently-lost/offline/revoked legend is gone.
    expect(wrapper.find('.node-legend').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('最近失联')
  })

  it('shows no refresh button on old nodes without modelsRefresh and supports empty state', async () => {
    const wrapper = await mountSection([
      node({ id: 'old', modelsRefresh: undefined, runtimes: [{ id: 'pi' }] }),
    ])
    expect(wrapper.find('[data-testid="node-models-refresh"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="node-runtime-empty"]').text()).toContain('旧节点可能未提供')

    const empty = await mountSection([])
    expect(empty.get('[data-testid="nodes-empty"]').text()).toContain('还没有执行节点')
  })
})

describe('Settings 节点节：刷新与计数（反馈 158 / 163）', () => {
  it('does not poll the node list on a timer; manual refresh and SSE reconnect still reload', async () => {
    vi.useFakeTimers()
    try {
      const pinia = createPinia()
      setActivePinia(pinia)
      listNodesMock.mockResolvedValue([node()])
      const wrapper = mount(NodesSection, { global: { plugins: [pinia] } })
      await flushPromises()
      await nextTick()
      expect(listNodesMock).toHaveBeenCalledTimes(1)

      // No background interval: 60s of idle time never refetches.
      await vi.advanceTimersByTimeAsync(60_000)
      await flushPromises()
      expect(listNodesMock).toHaveBeenCalledTimes(1)

      // Manual refresh icon button still reloads.
      await wrapper.get('[data-testid="nodes-refresh"]').trigger('click')
      await flushPromises()
      expect(listNodesMock).toHaveBeenCalledTimes(2)

      // SSE reconnect catch-up still reloads.
      useEventsStore(pinia).resyncEpoch += 1
      await nextTick()
      await flushPromises()
      expect(listNodesMock).toHaveBeenCalledTimes(3)
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('toolbar shows online/total node counts without an agent total', async () => {
    mocks.listAgents.mockResolvedValue([
      { id: 'a1', name: 'Leader A', role: 'leader', runtime: 'opencode', status: 'idle', statusRaw: 'idle', nodeId: 'node-a' },
    ] as never)
    const wrapper = await mountSection([node()])
    const count = wrapper.get('[data-testid="nodes-count"]')
    expect(count.text().replace(/\s+/g, ' ').trim()).toBe('1 / 1 在线')
    expect(count.text()).not.toContain('个 agent')
    expect(wrapper.get('.node-toolbar').text()).not.toContain('个 agent')
    // The per-node agents meta line stays.
    expect(wrapper.get('[data-testid="node-row"]').text()).not.toContain('个 agent')
  })
})
