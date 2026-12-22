import { describe, expect, it, vi } from 'vitest'
import { listNodes, type ExecutionNode } from '../../src/api/nodes'
import { useNodesStore } from '../../src/stores/nodes'

vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return { ...actual, listNodes: vi.fn() }
})

const listNodesMock = vi.mocked(listNodes)

function node(overrides: Partial<ExecutionNode> = {}): ExecutionNode {
  return {
    id: 'n1',
    name: 'Node',
    status: 'online',
    version: '1.0.0',
    platform: 'linux',
    arch: 'amd64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    runtimes: [],
    ...overrides,
  }
}

describe('nodes store', () => {
  it('loads once, caches the list and refetches on force', async () => {
    listNodesMock.mockResolvedValue([node()])
    const nodes = useNodesStore()

    expect(await nodes.load()).toHaveLength(1)
    await nodes.load()
    expect(listNodesMock).toHaveBeenCalledTimes(1)

    listNodesMock.mockResolvedValue([node({ id: 'n2', status: 'offline' })])
    await nodes.load(true)
    expect(listNodesMock).toHaveBeenCalledTimes(2)
    expect(nodes.nodes.map((item) => item.id)).toEqual(['n2'])
    expect(nodes.activeNodes).toHaveLength(1)
  })

  it('keeps the last list and records the error when loading fails', async () => {
    listNodesMock.mockRejectedValueOnce(new Error('boom'))
    const nodes = useNodesStore()
    expect(await nodes.load()).toEqual([])
    expect(nodes.error).toBe('boom')
    expect(nodes.loaded).toBe(false)
  })

  it('patches node.health transitions in place', () => {
    const nodes = useNodesStore()
    nodes.nodes = [node({ id: 'n1', status: 'online' }), node({ id: 'n2', status: 'online' })]

    nodes.applyHealthEvent({ nodeId: 'n1', state: 'offline' })
    expect(nodes.nodes[0]!.status).toBe('offline')

    nodes.applyHealthEvent({ nodeId: 'n2', state: 'stale' })
    expect(nodes.nodes[1]!.status).toBe('recently_lost')

    // Unknown states and unknown nodes keep the current projection.
    nodes.applyHealthEvent({ nodeId: 'n1', state: 'mystery' })
    expect(nodes.nodes[0]!.status).toBe('offline')
    nodes.applyHealthEvent({ nodeId: 'missing', state: 'online' })
    expect(nodes.nodes).toHaveLength(2)
    nodes.applyHealthEvent({ state: 'online' })
    expect(nodes.nodes).toHaveLength(2)
  })

  it('resets the projection', () => {
    const nodes = useNodesStore()
    nodes.nodes = [node()]
    nodes.reset()
    expect(nodes.nodes).toEqual([])
    expect(nodes.loaded).toBe(false)
  })
})
