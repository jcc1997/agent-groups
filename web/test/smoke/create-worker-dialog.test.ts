import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listNodes, type ExecutionNode } from '../../src/api/nodes'
import { suggestAgentName } from '../../src/api/agents'
import type { Agent, RuntimeInfo } from '../../src/api/types'
import CreateWorkerDialog from '../../src/components/leader/CreateWorkerDialog.vue'

vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return { ...actual, listNodes: vi.fn() }
})

vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return { ...actual, suggestAgentName: vi.fn() }
})

const listNodesMock = vi.mocked(listNodes)
const suggestMock = vi.mocked(suggestAgentName)

const METAS: RuntimeInfo[] = [
  { id: 'opencode', name: 'OpenCode', state: 'ready', stateRaw: 'ready', models: [] },
  { id: 'claude', name: 'Claude Code', state: 'ready', stateRaw: 'ready', models: [] },
]

function node(id: string, name: string, runtimes: ExecutionNode['runtimes']): ExecutionNode {
  return {
    id,
    name,
    status: 'online',
    version: '1.2.0',
    platform: 'linux',
    arch: 'amd64',
    compatible: true,
    compatRange: '',
    updateAvailable: false,
    latestVersion: '',
    modelsRefresh: true,
    runtimes,
  }
}

async function mountDialog(nodes: ExecutionNode[]) {
  const pinia = createPinia()
  setActivePinia(pinia)
  listNodesMock.mockResolvedValue(nodes)
  const wrapper = mount(CreateWorkerDialog, {
    props: {
      leader: {
        id: 'leader-1',
        name: 'Leader',
        role: 'leader',
        nodeId: 'node-a',
        runtime: 'opencode',
      } as unknown as Agent,
      runtimes: METAS,
      onClose: vi.fn(),
    },
    global: { plugins: [pinia] },
  })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  suggestMock.mockResolvedValue({ slug: 'gen', name: 'Generated' })
})

describe('CreateWorkerDialog node/runtime/model selection', () => {
  it('switches node to that node runtimes/models and clears old model; empty node explains', async () => {
    const wrapper = await mountDialog([
      node('node-a', 'Node A', [
        { id: 'opencode', models: ['model-a'], modelsSource: 'probe', modelsStatus: 'ok' },
      ]),
      node('node-b', 'Node B', [
        { id: 'claude', models: ['sonnet'], modelsSource: 'catalog', modelsStatus: 'ok' },
      ]),
      node('node-c', 'Node C', []),
    ])
    await wrapper.get('[data-testid="model-option"][data-model-id="model-a"]').trigger('click')
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('model-a')

    await wrapper.get('[data-testid="worker-node-select"]').setValue('node-b')
    await flushPromises()
    expect(wrapper.find('[data-testid="model-selected"]').exists()).toBe(false)
    expect((wrapper.get('[data-testid="worker-runtime-select"]').element as HTMLSelectElement).value).toBe('claude')
    expect(wrapper.get('[data-testid="model-option"][data-model-id="sonnet"]').exists()).toBe(true)

    await wrapper.get('[data-testid="worker-node-select"]').setValue('node-c')
    await flushPromises()
    expect(wrapper.get('[data-testid="worker-node-no-runtime"]').text()).toContain('没有上报任何 runtime')
    const labels = wrapper.get('[data-testid="worker-runtime-select"]').findAll('option').map((item) => item.text())
    expect(labels).toHaveLength(1)
    expect(labels.join(' ')).not.toContain('Claude')
    expect(labels.join(' ')).not.toContain('OpenCode')
  })
})
