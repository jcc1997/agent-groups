import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listNodes, type ExecutionNode } from '../../src/api/nodes'
import { suggestAgentName } from '../../src/api/agents'
import type { RuntimeInfo } from '../../src/api/types'
import NiumaDialog from '../../src/components/skills/NiumaDialog.vue'
import { useNodesStore } from '../../src/stores/nodes'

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

const META_RUNTIMES: RuntimeInfo[] = [
  { id: 'opencode', name: 'OpenCode', state: 'ready', stateRaw: 'ready', models: [] },
  { id: 'claude', name: 'Claude Code', state: 'ready', stateRaw: 'ready', models: [] },
  { id: 'fake', name: 'Fake', state: 'ready', stateRaw: 'ready', models: [] },
]

function nodeA(): ExecutionNode {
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
    modelsRefresh: true,
    runtimes: [
      {
        id: 'opencode',
        version: '1.0.0',
        models: ['opencode-go/hy4-flash', 'opencode-go/deepseek-v4.1-flash-free'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
      },
      {
        id: 'claude',
        models: ['sonnet', 'opus'],
        modelsSource: 'catalog',
        modelsStatus: 'ok',
      },
    ],
  }
}

function nodeB(): ExecutionNode {
  return {
    ...nodeA(),
    id: 'node-b',
    name: 'Node B',
    runtimes: [
      {
        id: 'opencode',
        models: ['other/model-x'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
      },
    ],
  }
}

function nodeNoRuntime(): ExecutionNode {
  return { ...nodeA(), id: 'node-c', name: 'Node C', runtimes: [] }
}

async function mountDialog(nodes: ExecutionNode[]) {
  const pinia = createPinia()
  setActivePinia(pinia)
  listNodesMock.mockResolvedValue(nodes)
  const onSubmit = vi.fn()
  const onClose = vi.fn()
  const wrapper = mount(NiumaDialog, {
    props: {
      mode: 'create',
      member: null,
      leaderId: 'leader-1',
      leaderName: 'Leader',
      leaderNodeId: 'node-a',
      leaderRuntime: 'opencode',
      runtimes: META_RUNTIMES,
      projects: [],
      skills: [],
      submitting: false,
      error: '',
      onClose,
      onSubmit,
    },
    global: { plugins: [pinia] },
  })
  await flushPromises()
  return { wrapper, onSubmit, pinia }
}

beforeEach(() => {
  suggestMock.mockResolvedValue({ slug: 'brave-alice', name: 'Brave Alice' })
  useNodesStore().reset()
})

describe('NiumaDialog node/runtime/model selection', () => {
  it('switching node refreshes runtime/model options and clears the old model', async () => {
    const { wrapper, onSubmit } = await mountDialog([nodeA(), nodeB()])
    expect((wrapper.get('[data-testid="worker-node-select"]').element as HTMLSelectElement).value).toBe('node-a')

    const hy4 = wrapper
      .findAll('[data-testid="model-option"]')
      .find((item) => item.attributes('data-model-id') === 'opencode-go/hy4-flash')
    expect(hy4).toBeTruthy()
    await hy4!.trigger('click')
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('HY4 Flash')

    await wrapper.get('[data-testid="worker-node-select"]').setValue('node-b')
    await flushPromises()

    expect(wrapper.find('[data-testid="model-selected"]').exists()).toBe(false)
    const options = wrapper.findAll('[data-testid="model-option"]').map((item) => item.attributes('data-model-id'))
    expect(options).toContain('other/model-x')
    expect(options).not.toContain('opencode-go/hy4-flash')

    await wrapper.get('[data-testid="worker-prompt-input"]').setValue('负责实现与自测')
    await wrapper.get('[data-testid="model-option"][data-model-id="other/model-x"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({
      nodeId: 'node-b',
      runtime: 'opencode',
      model: 'other/model-x',
      prompt: '负责实现与自测',
    }))
  })

  it('node with no runtimes shows explanation and never lists another machine runtimes', async () => {
    const { wrapper } = await mountDialog([nodeA(), nodeNoRuntime()])
    await wrapper.get('[data-testid="worker-node-select"]').setValue('node-c')
    await flushPromises()

    expect(wrapper.get('[data-testid="worker-node-no-runtime"]').text()).toContain('没有上报任何 runtime')
    const runtimeSelect = wrapper.get('[data-testid="worker-runtime-select"]')
    const labels = runtimeSelect.findAll('option').map((item) => item.text())
    expect(labels).toHaveLength(1)
    expect(labels[0]).toContain('所选节点没有上报 runtime')
    expect(labels.join(' ')).not.toContain('Claude')
    expect(labels.join(' ')).not.toContain('OpenCode')
    expect(labels.join(' ')).not.toContain('Fake')
  })

  it('async name suggestion never overwrites typed name; manual regenerate still applies', async () => {
    let resolveSuggestion: (value: { slug: string; name: string }) => void = () => {}
    suggestMock.mockImplementationOnce(
      () => new Promise((resolve) => { resolveSuggestion = resolve }),
    )
    const { wrapper } = await mountDialog([nodeA(), nodeB()])
    const input = wrapper.get('[data-testid="worker-name-input"]')
    await input.setValue('我起好的名字')
    resolveSuggestion({ slug: 'generated-name', name: 'Generated Name' })
    await flushPromises()
    expect((input.element as HTMLInputElement).value).toBe('我起好的名字')

    suggestMock.mockResolvedValueOnce({ slug: 'regenerated', name: 'Regenerated Name' })
    await wrapper.get('[data-testid="worker-name-refresh"]').trigger('click')
    await flushPromises()
    expect((input.element as HTMLInputElement).value).toBe('Regenerated Name')
  })
})

describe('NiumaDialog prompt-v10 persona hint', () => {
  it('says persona changes take effect on the next message, not after stop/start', async () => {
    const { wrapper } = await mountDialog([nodeA()])
    const text = wrapper.text()
    expect(text).toContain('下一条消息自动生效')
    expect(text).not.toMatch(/下次启动|停止→再启动/)
  })
})
