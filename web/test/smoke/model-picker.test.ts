import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { listNodes, refreshNodeModels } from '../../src/api/nodes'
import { matchesModelQuery, modelLabel, modelSourceBadge, type ModelOption } from '../../src/lib/models'
import ModelPicker from '../../src/components/ui/ModelPicker.vue'

const PROBE_OPTIONS: ModelOption[] = [
  { id: 'opencode-go/hy4-flash', label: modelLabel('opencode-go/hy4-flash') },
  { id: 'opencode-go/deepseek-v4.1-flash-free', label: modelLabel('opencode-go/deepseek-v4.1-flash-free') },
]

describe('models lib helpers', () => {
  it('derives friendly labels while keeping the raw id as the submit value', () => {
    expect(modelLabel('opencode-go/hy4-flash')).toBe('HY4 Flash')
    expect(modelLabel('sonnet')).toBe('Sonnet')
    expect(modelLabel('claude/sonnet-4-5')).toBe('Sonnet 4.5')
    expect(modelLabel('deepseek-v4.1-flash-free')).toBe('Deepseek V4.1 Flash Free')
  })

  it('matches multi-token queries against both id and label', () => {
    expect(matchesModelQuery('opencode-go/hy4-flash', 'HY4 Flash', 'hy4')).toBe(true)
    expect(matchesModelQuery('claude/sonnet-4-5', 'Claude Sonnet 4.5', 'sonnet 4')).toBe(true)
    expect(matchesModelQuery('sonnet', 'Sonnet', 'opus')).toBe(false)
    expect(matchesModelQuery('sonnet', 'Sonnet', '')).toBe(true)
  })

  it('maps contract sources to badge copy and degrades unknown sources to empty', () => {
    expect(modelSourceBadge('probe')).toBe('节点实测')
    expect(modelSourceBadge('catalog')).toBe('候选')
    expect(modelSourceBadge(undefined)).toBe('')
  })
})

describe('ModelPicker.vue', () => {
  it('searches hy4, shows the probe badge, and emits the raw model id on click', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', source: 'probe' },
    })
    await wrapper.get('[data-testid="model-search-input"]').setValue('hy4')

    const rows = wrapper.findAll('[data-testid="model-option"]')
    expect(rows).toHaveLength(1)
    expect(rows[0]!.text()).toContain('HY4 Flash')
    expect(rows[0]!.text()).toContain('节点实测')

    await rows[0]!.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['opencode-go/hy4-flash']])
  })

  it('picks the first match on Enter after searching', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', source: 'probe' },
    })
    const input = wrapper.get('[data-testid="model-search-input"]')
    await input.setValue('hy4')
    await nextTick()
    await input.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:modelValue')).toEqual([['opencode-go/hy4-flash']])
  })

  it('shows the catalog badge for candidate lists and emits the default row as empty', async () => {
    const wrapper = mount(ModelPicker, {
      props: {
        options: [
          { id: 'sonnet', label: 'Sonnet' },
          { id: 'opus', label: 'Opus' },
        ],
        modelValue: '',
        source: 'catalog',
      },
    })
    expect(wrapper.get('[data-testid="model-source-badge"]').text()).toBe('候选')

    await wrapper.get('[data-testid="model-option-default"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['']])
  })

  it('offers unmatched search text as a custom value', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', source: 'probe' },
    })
    await wrapper.get('[data-testid="model-search-input"]').setValue('acme/custom-1')
    await wrapper.get('[data-testid="model-option-custom"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['acme/custom-1']])
  })

  it('keeps the candidate list usable behind the error + retry affordance', async () => {
    const wrapper = mount(ModelPicker, {
      props: {
        options: PROBE_OPTIONS,
        modelValue: '',
        source: 'probe',
        error: '模型列表获取失败：探测超时',
      },
    })
    expect(wrapper.get('[data-testid="model-fetch-error"]').text()).toContain('探测超时')
    // Default + candidates stay visible/selectable while the error shows.
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(2)
    expect(wrapper.get('[data-testid="model-option-default"]').exists()).toBe(true)

    await wrapper.get('[data-testid="model-retry"]').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
  })

  it('clears the search box when the reset key changes (node/runtime switch)', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', source: 'probe', resetKey: 'node-a|opencode' },
    })
    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('hy4')
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(1)

    await wrapper.setProps({ resetKey: 'node-b|claude' })
    expect(input.element.value).toBe('')
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(2)
  })

  it('selected chip shows label + raw id, badges candidates only, and clears to default', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: 'opencode-go/hy4-flash', source: 'probe' },
    })
    const chip = wrapper.get('[data-testid="model-selected"]')
    expect(chip.text()).toContain('HY4 Flash')
    expect(chip.text()).toContain('opencode-go/hy4-flash')
    expect(chip.get('[data-testid="model-source-badge"]').text()).toBe('节点实测')

    await wrapper.get('[data-testid="model-clear"]').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['']])
  })

  it('does not stamp a source badge on a custom (non-candidate) selection', () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: 'acme/custom-1', source: 'probe' },
    })
    const chip = wrapper.get('[data-testid="model-selected"]')
    expect(chip.text()).toContain('acme/custom-1')
    expect(chip.findAll('[data-testid="model-source-badge"]')).toHaveLength(0)
  })
})

/* nodes API contract v1 over the real client (fetch stubbed per test). */
interface FetchCall {
  url: string
  method: string
  body: unknown
}

function stubApiFetch(data: unknown): FetchCall[] {
  const calls: FetchCall[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({
        url: String(url),
        method: init?.method ?? 'GET',
        body: init?.body ? (JSON.parse(String(init.body)) as unknown) : undefined,
      })
      return {
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ ok: true, data }),
      } as Response
    }),
  )
  return calls
}

const RAW_NODE = {
  id: 'n1',
  name: 'Node A',
  status: 'online',
  version: '1.2.0',
  platform: 'linux',
  arch: 'amd64',
  capabilities: {
    modelsRefresh: true,
    runtimes: [
      {
        id: 'opencode',
        version: '1.0.0',
        models: ['opencode-go/hy4-flash'],
        modelsSource: 'probe',
        modelsStatus: 'ok',
        modelsFetchedAt: '2026-12-24T08:30:00Z',
      },
      { id: 'claude', models: ['sonnet'], modelsSource: 'catalog', modelsStatus: 'ok' },
      { id: 'dsh', modelsSource: 'bogus', modelsStatus: 'weird' },
    ],
  },
}

describe('nodes api contract v1', () => {
  it('normalizes models* fields + capabilities.modelsRefresh and degrades unknown values', async () => {
    stubApiFetch({ nodes: [RAW_NODE] })
    const nodes = await listNodes()
    expect(nodes).toHaveLength(1)
    expect(nodes[0]?.modelsRefresh).toBe(true)
    expect(nodes[0]?.runtimes[0]).toMatchObject({
      id: 'opencode',
      models: ['opencode-go/hy4-flash'],
      modelsSource: 'probe',
      modelsStatus: 'ok',
      modelsFetchedAt: '2026-12-24T08:30:00Z',
    })
    expect(nodes[0]?.runtimes[1]?.modelsSource).toBe('catalog')
    // Unknown contract values degrade to undefined instead of breaking the UI.
    expect(nodes[0]?.runtimes[2]?.modelsSource).toBeUndefined()
    expect(nodes[0]?.runtimes[2]?.modelsStatus).toBeUndefined()
  })

  it('refreshNodeModels posts the runtime scope and returns the normalized node', async () => {
    const calls = stubApiFetch({ node: RAW_NODE })
    const node = await refreshNodeModels('n1', 'opencode')
    expect(calls).toHaveLength(1)
    expect(calls[0]?.url).toContain('/api/v1/nodes/n1/models/refresh')
    expect(calls[0]?.method).toBe('POST')
    expect(calls[0]?.body).toEqual({ runtime: 'opencode' })
    expect(node?.id).toBe('n1')
    expect(node?.runtimes[0]?.models).toEqual(['opencode-go/hy4-flash'])
  })

  it('refreshNodeModels without a runtime refreshes all runtimes (empty body scope)', async () => {
    const calls = stubApiFetch({ node: RAW_NODE })
    await refreshNodeModels('n1')
    expect(calls[0]?.body).toEqual({})
  })
})
