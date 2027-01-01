import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import NodesSection from '../../src/components/settings/NodesSection.vue'
import { listNodes, type ExecutionNode } from '../../src/api/nodes'
import type { Agent } from '../../src/api/types'

const mocks = vi.hoisted(() => ({
  listAgents: vi.fn(async (): Promise<Agent[]> => []),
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
    modelsRefresh: false,
    runtimes: [],
    ...overrides,
  }
}

function agent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'ag-1',
    name: 'Agent',
    role: 'leader',
    runtime: 'claude',
    status: 'idle',
    statusRaw: 'idle',
    nodeId: 'node-a',
    ...overrides,
  }
}

async function mountSection(agents: Agent[]) {
  const pinia = createPinia()
  setActivePinia(pinia)
  listNodesMock.mockResolvedValue([node()])
  mocks.listAgents.mockResolvedValue(agents)
  const wrapper = mount(NodesSection, { global: { plugins: [pinia] } })
  await flushPromises()
  return wrapper
}

function shownAgentCount(wrapper: Awaited<ReturnType<typeof mountSection>>): string {
  return wrapper.get('[data-testid="node-agent-count"]').text().replace(/\s+/g, '')
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.listAgents.mockResolvedValue([])
})

describe('Settings 节点卡片：agents 计数排除已归档 (#144)', () => {
  it('excludes archived agents (2 active + 1 archived -> 2)', async () => {
    const wrapper = await mountSection([
      agent({ id: 'ag-active-1', name: 'A1' }),
      agent({ id: 'ag-active-2', name: 'A2', statusRaw: 'running' }),
      agent({ id: 'ag-archived-status', name: 'Arc1', statusRaw: 'archived', archivedAt: '2027-01-01T00:00:00Z' }),
      // archivedAt alone (status already moved) must also be excluded, matching the Dashboard rule.
      agent({ id: 'ag-archived-at', name: 'Arc2', statusRaw: 'stopped', archivedAt: '2027-01-01T00:00:00Z' }),
    ])
    expect(shownAgentCount(wrapper)).toBe('agents2')
  })

  it('keeps the count unchanged when nothing is archived (2 active -> 2)', async () => {
    const wrapper = await mountSection([
      agent({ id: 'ag-1', name: 'A1' }),
      agent({ id: 'ag-2', name: 'A2', statusRaw: 'running' }),
    ])
    expect(shownAgentCount(wrapper)).toBe('agents2')
  })

  it('only counts agents placed on that node', async () => {
    const wrapper = await mountSection([
      agent({ id: 'ag-1', name: 'A1' }),
      agent({ id: 'ag-2', name: 'A2' }),
      agent({ id: 'ag-other', name: 'A3', nodeId: 'node-b' }),
      agent({ id: 'ag-archived', name: 'Arc', statusRaw: 'archived' }),
    ])
    expect(shownAgentCount(wrapper)).toBe('agents2')
  })
})
