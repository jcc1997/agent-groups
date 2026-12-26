import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listNodes, type ExecutionNode } from '../../src/api/nodes'
import { suggestAgentName } from '../../src/api/agents'
import type { Agent, RuntimeInfo } from '../../src/api/types'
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

function worker(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'worker-1',
    name: '阿牛',
    role: 'niuma',
    runtime: 'OpenCode',
    model: 'opencode-go/hy4-flash',
    status: 'idle',
    statusRaw: 'idle',
    nodeId: 'node-a',
    effectiveConfig: {
      role: 'niuma',
      runtime: 'opencode',
      model: 'opencode-go/hy4-flash',
      prompt: '负责实现与自测',
      skills: [],
      inheritLeaderConfig: true,
    },
    ...overrides,
  }
}

async function mountDialog(nodes: ExecutionNode[], member: Agent = worker()) {
  const pinia = createPinia()
  setActivePinia(pinia)
  listNodesMock.mockResolvedValue(nodes)
  const onSubmit = vi.fn()
  const onClose = vi.fn()
  const wrapper = mount(NiumaDialog, {
    props: {
      member,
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

describe('NiumaDialog edit-only node/runtime/model selection', () => {
  it('keeps the existing node locked and submits edited runtime/model/prompt', async () => {
    const { wrapper, onSubmit } = await mountDialog([nodeA(), nodeB()])
    const nodeSelect = wrapper.get('[data-testid="niuma-config-node"]')
    expect((nodeSelect.element as HTMLSelectElement).value).toBe('node-a')
    expect(nodeSelect.attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="worker-node-select"]').exists()).toBe(false)

    const hy4 = wrapper
      .findAll('[data-testid="model-option"]')
      .find((item) => item.attributes('data-model-id') === 'opencode-go/hy4-flash')
    expect(hy4).toBeTruthy()
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('HY4 Flash')

    await wrapper.get('[data-testid="model-option"][data-model-id="opencode-go/deepseek-v4.1-flash-free"]').trigger('click')
    await wrapper.get('[data-testid="niuma-config-prompt"]').setValue('新的职责')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({
      nodeId: 'node-a',
      runtime: 'opencode',
      model: 'opencode-go/deepseek-v4.1-flash-free',
      prompt: '新的职责',
    }))
  })

  it('node with no runtimes shows explanation and never lists another machine runtimes', async () => {
    const { wrapper } = await mountDialog([nodeA(), nodeNoRuntime()], worker({ nodeId: 'node-c' }))
    expect(wrapper.get('[data-testid="worker-node-no-runtime"]').text()).toContain('没有上报任何 runtime')
    const runtimeSelect = wrapper.get('[data-testid="niuma-config-runtime"]')
    const labels = runtimeSelect.findAll('option').map((item) => item.text())
    expect(labels).toHaveLength(1)
    expect(labels[0]).toContain('所选节点没有上报 runtime')
    expect(labels.join(' ')).not.toContain('Claude')
    expect(labels.join(' ')).not.toContain('OpenCode')
    expect(labels.join(' ')).not.toContain('Fake')
  })

  it('manual name regeneration applies the suggestion and never creates', async () => {
    suggestMock.mockResolvedValueOnce({ slug: 'regenerated', name: 'Regenerated Name' })
    const { wrapper, onSubmit } = await mountDialog([nodeA()])
    const input = wrapper.get('[data-testid="niuma-config-name"]')
    expect((input.element as HTMLInputElement).value).toBe('阿牛')
    expect(suggestMock).not.toHaveBeenCalled()

    await wrapper.get('[data-testid="worker-name-refresh"]').trigger('click')
    await flushPromises()
    expect((input.element as HTMLInputElement).value).toBe('Regenerated Name')

    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ name: 'Regenerated Name' }))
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
