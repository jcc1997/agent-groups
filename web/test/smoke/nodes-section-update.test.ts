import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import NodesSection from '../../src/components/settings/NodesSection.vue'
import type { ExecutionNode } from '../../src/api/nodes'
import { useUiStore } from '../../src/stores/ui'

const mocks = vi.hoisted(() => ({
  listNodes: vi.fn(),
  requestNodeUpdate: vi.fn(),
  listAgents: vi.fn(),
}))

vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return {
    ...actual,
    listNodes: mocks.listNodes,
    requestNodeUpdate: mocks.requestNodeUpdate,
  }
})

vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return { ...actual, listAgents: mocks.listAgents }
})

function nodeFixture(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
    id: 'node-1',
    name: 'work-mac',
    status: 'online',
    version: 'v0.2.0-alpha.1',
    platform: 'darwin',
    arch: 'arm64',
    compatible: false,
    compatRange: '>=0.2.0 <0.3.0',
    updateAvailable: true,
    latestVersion: 'v0.2.0-alpha.3',
    runtimes: [],
    ...overrides,
  }
}

describe('NodesSection update flow', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.listAgents.mockResolvedValue([])
  })

  it('polls after dispatch until the node reports the target version and hides update', async () => {
    vi.useFakeTimers()
    const stale = nodeFixture()
    const updated = nodeFixture({
      version: 'v0.2.0-alpha.3',
      compatible: true,
      updateAvailable: false,
      latestVersion: '',
    })
    mocks.listNodes
      .mockResolvedValueOnce([stale])
      .mockResolvedValueOnce([stale])
      .mockResolvedValue([updated])
    mocks.requestNodeUpdate.mockResolvedValue({
      nodeId: 'node-1',
      commandId: 'cmd-1',
      version: 'v0.2.0-alpha.3',
      platform: 'darwin-arm64',
      path: '/api/v1/node-dist/v0.2.0-alpha.3/darwin-arm64',
      sha256: 'abc',
      size: 1,
    })

    const wrapper = mount(NodesSection)
    await flushPromises()
    expect(wrapper.find('[data-testid="node-update"]').exists()).toBe(true)

    await wrapper.find('[data-testid="node-update"]').trigger('click')
    await flushPromises()
    expect(mocks.requestNodeUpdate).toHaveBeenCalledWith('node-1')

    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()
    expect(mocks.listNodes).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-testid="node-update"]').exists()).toBe(true)

    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()
    expect(mocks.listNodes).toHaveBeenCalledTimes(3)
    expect(wrapper.find('[data-testid="node-update"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('v0.2.0-alpha.3')
    expect(wrapper.find('[data-testid="node-incompat-badge"]').exists()).toBe(false)
  })

  it('refreshes a stale row and reports latest instead of a failure toast', async () => {
    const stale = nodeFixture()
    const updated = nodeFixture({
      version: 'v0.2.0-alpha.3',
      compatible: true,
      updateAvailable: false,
      latestVersion: '',
    })
    mocks.listNodes.mockResolvedValueOnce([stale]).mockResolvedValue([updated])
    mocks.requestNodeUpdate.mockRejectedValue(
      new Error('node "work-mac" is already on the latest compatible build v0.2.0-alpha.3 for darwin-arm64'),
    )

    const wrapper = mount(NodesSection)
    await flushPromises()
    await wrapper.find('[data-testid="node-update"]').trigger('click')
    await flushPromises()

    expect(mocks.listNodes).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-testid="nodes-error"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="node-update"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('v0.2.0-alpha.3')
    expect(useUiStore().toasts.some((toast) => toast.message === '节点已是最新版本')).toBe(true)
  })
})
