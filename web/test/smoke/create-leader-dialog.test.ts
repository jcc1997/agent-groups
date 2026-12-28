import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { listNodes, refreshNodeModels, type ExecutionNode } from '../../src/api/nodes'
import { suggestAgentName } from '../../src/api/agents'
import type { RuntimeInfo } from '../../src/api/types'
import CreateLeaderDialog from '../../src/components/leader/CreateLeaderDialog.vue'
import { useNodesStore } from '../../src/stores/nodes'

vi.mock('../../src/api/nodes', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/nodes')>()
  return { ...actual, listNodes: vi.fn(), refreshNodeModels: vi.fn() }
})

vi.mock('../../src/api/agents', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/api/agents')>()
  return { ...actual, suggestAgentName: vi.fn() }
})

const listNodesMock = vi.mocked(listNodes)
const refreshMock = vi.mocked(refreshNodeModels)
const suggestMock = vi.mocked(suggestAgentName)

const META_RUNTIMES: RuntimeInfo[] = [
  { id: 'opencode', name: 'OpenCode', state: 'ready', stateRaw: 'ready', models: [] },
  { id: 'claude', name: 'Claude Code', state: 'ready', stateRaw: 'ready', models: [] },
  { id: 'fake', name: 'Fake', state: 'ready', stateRaw: 'ready', models: [] },
]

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
    modelsRefresh: true,
    runtimes: [
      {
        id: 'opencode',
        version: '1.0.0',
        models: ['opencode-go/hy4-flash', 'opencode-go/deepseek-v4.1-flash-free'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
        modelsFetchedAt: '2026-12-24T08:30:00Z',
      },
      {
        id: 'claude',
        version: '2.0.0',
        models: ['sonnet', 'opus', 'haiku'],
        modelsSource: 'catalog',
        modelsStatus: 'ok',
      },
    ],
    ...overrides,
  }
}

function nodeB(): ExecutionNode {
  return node({
    id: 'node-b',
    name: 'Node B',
    runtimes: [
      { id: 'opencode', models: ['other/model-x'], modelsSource: 'probe', modelsStatus: 'ok' },
      { id: 'fake', models: [], modelsSource: 'none', modelsStatus: 'unsupported' },
    ],
  })
}

async function mountDialog(nodes: ExecutionNode[]) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const store = useNodesStore(pinia)
  store.nodes = nodes
  store.loaded = true
  listNodesMock.mockResolvedValue(nodes)
  const onSubmit = vi.fn()
  const onClose = vi.fn()
  const wrapper = mount(CreateLeaderDialog, {
    props: { runtimes: META_RUNTIMES, submitting: false, error: '', onClose, onSubmit },
    global: { plugins: [pinia] },
  })
  await flushPromises()
  return { wrapper, onSubmit }
}

async function submitForm(wrapper: ReturnType<typeof mount>) {
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

beforeEach(() => {
  suggestMock.mockResolvedValue({ slug: 'test-leader', name: 'Test Leader' })
})

describe('CreateLeaderDialog model selection', () => {
  it('searches hy4, selects HY4 Flash (probe badge) and submits the raw model id', async () => {
    const { wrapper, onSubmit } = await mountDialog([node(), nodeB()])
    expect(wrapper.get('[data-testid="dialog-node-select"]').element).toBeTruthy()
    expect(wrapper.get('[data-testid="model-search-input"]').attributes('aria-label')).toBe('搜索 Leader 模型')

    await wrapper.get('[data-testid="model-search-input"]').setValue('hy4')
    const row = wrapper.findAll('[data-testid="model-option"]').find((item) => item.attributes('data-model-id') === 'opencode-go/hy4-flash')
    expect(row?.text()).toContain('HY4 Flash')
    expect(row?.text()).toContain('节点实测')
    await row!.trigger('click')

    await submitForm(wrapper)
    expect(onSubmit).toHaveBeenCalledTimes(1)
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({
      runtime: 'opencode',
      model: 'opencode-go/hy4-flash',
      nodeId: 'node-a',
    }))
  })

  it('switching runtime clears the old model; Claude Sonnet submits with the catalog badge', async () => {
    const { wrapper, onSubmit } = await mountDialog([node(), nodeB()])
    await wrapper
      .findAll('[data-testid="model-option"]')
      .find((item) => item.attributes('data-model-id') === 'opencode-go/hy4-flash')!
      .trigger('click')
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('HY4 Flash')

    await wrapper.get('[data-testid="dialog-runtime-select"]').setValue('claude')
    await flushPromises()
    expect(wrapper.find('[data-testid="model-selected"]').exists()).toBe(false)

    await wrapper.get('[data-testid="model-search-input"]').setValue('sonnet')
    const row = wrapper.findAll('[data-testid="model-option"]').find((item) => item.attributes('data-model-id') === 'sonnet')
    expect(row?.text()).toContain('候选')
    await row!.trigger('click')

    await submitForm(wrapper)
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ runtime: 'claude', model: 'sonnet', nodeId: 'node-a' }))
  })

  it('switching node clears the old model; the default row submits no model', async () => {
    const { wrapper, onSubmit } = await mountDialog([node(), nodeB()])
    await wrapper
      .findAll('[data-testid="model-option"]')
      .find((item) => item.attributes('data-model-id') === 'opencode-go/hy4-flash')!
      .trigger('click')
    expect(wrapper.find('[data-testid="model-selected"]').exists()).toBe(true)

    await wrapper.get('[data-testid="dialog-node-select"]').setValue('node-b')
    await flushPromises()
    expect(wrapper.find('[data-testid="model-selected"]').exists()).toBe(false)

    await wrapper.get('[data-testid="model-option-default"]').trigger('click')
    await submitForm(wrapper)
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({
      runtime: 'opencode',
      model: undefined,
      nodeId: 'node-b',
    }))
  })

  it('unsupported runtime falls back to default + custom text entry', async () => {
    const { wrapper, onSubmit } = await mountDialog([nodeB()])
    await wrapper.get('[data-testid="dialog-runtime-select"]').setValue('fake')
    await flushPromises()

    const input = wrapper.get('[data-testid="dialog-model-input"]')
    expect(input.text()).toBeDefined()
    await input.setValue('acme/custom-1')
    expect(wrapper.text()).toContain('暂不支持自动获取模型列表')

    await submitForm(wrapper)
    expect(onSubmit).toHaveBeenCalledWith(expect.objectContaining({ runtime: 'fake', model: 'acme/custom-1', nodeId: 'node-b' }))
  })

  it('probe failure shows the error with retry; explicit refresh recovers the list', async () => {
    const failing = node({
      runtimes: [
        { id: 'opencode', models: [], modelsSource: 'probe', modelsStatus: 'error', modelsError: '探测超时' },
      ],
    })
    const recovered = node()
    const { wrapper } = await mountDialog([failing])
    expect(wrapper.get('[data-testid="model-fetch-error"]').text()).toContain('探测超时')
    // Custom entry remains available behind the failure.
    expect(wrapper.get('[data-testid="dialog-model-input"]').exists()).toBe(true)

    // First retry: the node is offline — the explicit refresh rejects, the
    // failure stays visible and the retry affordance remains.
    refreshMock.mockRejectedValueOnce(new Error('节点离线'))
    listNodesMock.mockResolvedValue([failing])
    await wrapper.get('[data-testid="model-retry"]').trigger('click')
    await flushPromises()
    expect(refreshMock).toHaveBeenCalledWith('node-a', 'opencode')
    expect(wrapper.get('[data-testid="model-fetch-error"]').text()).toContain('探测超时')
    expect(wrapper.get('[data-testid="model-retry"]').exists()).toBe(true)

    // Second retry: refresh succeeds and the reloaded list offers HY4 Flash.
    refreshMock.mockResolvedValueOnce(recovered)
    listNodesMock.mockResolvedValue([recovered])
    await wrapper.get('[data-testid="model-retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="model-fetch-error"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="model-search-input"]').exists()).toBe(true)
    const row = wrapper.findAll('[data-testid="model-option"]').find((item) => item.attributes('data-model-id') === 'opencode-go/hy4-flash')
    expect(row?.text()).toContain('HY4 Flash')
  })
})

describe('CreateLeaderDialog prompt-v10 persona hint', () => {
  it('says persona changes take effect on the next message, not after a restart', async () => {
    const { wrapper } = await mountDialog([node()])
    const text = wrapper.text()
    expect(text).toContain('共同提示词、角色提示词、硬规则')
    expect(text).toContain('下一条消息自动生效')
    expect(text).not.toMatch(/下次启动|重启/)
  })
})
