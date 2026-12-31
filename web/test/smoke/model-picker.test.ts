import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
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

  it('36: centres the clear × on the right of the selected chip', () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: 'opencode-go/hy4-flash', source: 'probe' },
    })
    const chip = wrapper.get('[data-testid="model-selected"]')
    const main = chip.get('.model-selected-main')
    const clear = chip.get('[data-testid="model-clear"]')
    // The text group wraps inside the chip; the clear button stays a direct
    // flex child so align-items:center centres it on the full chip height.
    expect(main.element.parentElement).toBe(chip.element)
    expect(clear.element.parentElement).toBe(chip.element)
    expect(main.text()).toContain('HY4 Flash')

    const sfc = readFileSync(resolve(process.cwd(), 'src/components/ui/ModelPicker.vue'), 'utf8')
    const selectedRule = sfc.slice(sfc.indexOf('.model-selected {'), sfc.indexOf('.model-selected-main {'))
    expect(selectedRule).toContain('align-items: center;')
    expect(sfc).toMatch(/\.model-selected-main\s*\{[^}]*flex-wrap:\s*wrap;/)
    expect(sfc).toMatch(/\.model-selected-label\s*\{[^}]*text-overflow:\s*ellipsis;/)
    expect(sfc).toMatch(/\.model-clear\s*\{[^}]*flex:\s*0 0 auto;/)
  })
})

describe('ModelPicker.vue background refresh (issue #1)', () => {
  it('keeps the typed search when the parent passes an equivalent new options array', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', source: 'probe' },
    })
    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('hy4')
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(1)

    // Parent re-fetches nodes/models: same content, brand-new array identity.
    await wrapper.setProps({ options: PROBE_OPTIONS.map((option) => ({ ...option })) })
    await nextTick()
    expect(input.element.value).toBe('hy4')
    const rows = wrapper.findAll('[data-testid="model-option"]')
    expect(rows).toHaveLength(1)
    expect(rows[0]!.text()).toContain('HY4 Flash')
  })

  it('keeps the typed search when options gain a model and filters by the current query', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', source: 'probe' },
    })
    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('hy4')

    await wrapper.setProps({
      options: [...PROBE_OPTIONS, { id: 'sonnet', label: modelLabel('sonnet') }],
    })
    await nextTick()
    expect(input.element.value).toBe('hy4')
    const rows = wrapper.findAll('[data-testid="model-option"]')
    expect(rows).toHaveLength(1)
    expect(rows[0]!.text()).toContain('HY4 Flash')

    // Clearing the search later reveals the refreshed full list.
    await input.setValue('')
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(3)
  })

  it('keeps the typed search when options shrink and re-anchors an out-of-range active row', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', source: 'probe' },
    })
    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('hy4')
    await nextTick()
    // default + HY4 match + custom "hy4" row; move the active row to the custom row (index 2).
    await input.trigger('keydown', { key: 'ArrowDown' })
    expect(input.attributes('aria-activedescendant')).toBe(
      wrapper.get('[data-testid="model-option-custom"]').attributes('id'),
    )

    // Refreshed list no longer contains any hy4 match: rows shrink to default + custom.
    await wrapper.setProps({ options: PROBE_OPTIONS.filter((option) => !option.id.includes('hy4')) })
    await nextTick()
    expect(input.element.value).toBe('hy4')
    expect(wrapper.findAll('[role="option"]')).toHaveLength(2)
    const activeId = input.attributes('aria-activedescendant')
    expect(activeId).toBeTruthy()
    const active = wrapper.get(`[id="${activeId}"]`)
    expect(active.exists()).toBe(true)
    expect(active.attributes('role')).toBe('option')
  })

  it('never emits update:modelValue or rewrites the selection while options refresh', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: 'opencode-go/hy4-flash', source: 'probe' },
    })
    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('hy4')

    await wrapper.setProps({ options: PROBE_OPTIONS.map((option) => ({ ...option })) })
    await wrapper.setProps({
      options: [...PROBE_OPTIONS, { id: 'sonnet', label: modelLabel('sonnet') }],
    })
    await wrapper.setProps({
      options: PROBE_OPTIONS.filter((option) => option.id !== 'opencode-go/hy4-flash'),
    })
    await nextTick()

    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.props('modelValue')).toBe('opencode-go/hy4-flash')
    expect(input.element.value).toBe('hy4')
    // The vanished selection is still shown, falling back to the raw model id.
    expect(wrapper.get('[data-testid="model-selected"]').text()).toContain('opencode-go/hy4-flash')
  })

  it('still resets search and active row to the default row when resetKey changes', async () => {
    const wrapper = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', source: 'probe', resetKey: 'node-a|opencode' },
    })
    const input = wrapper.get<HTMLInputElement>('[data-testid="model-search-input"]')
    await input.setValue('hy4')
    await nextTick()
    await input.trigger('keydown', { key: 'ArrowDown' })
    expect(wrapper.get('[data-testid="model-option-custom"]').classes()).toContain('is-active')

    await wrapper.setProps({ resetKey: 'node-b|claude' })
    await nextTick()
    expect(input.element.value).toBe('')
    expect(wrapper.findAll('[data-testid="model-option"]')).toHaveLength(2)
    expect(input.attributes('aria-activedescendant')).toBe(
      wrapper.get('[data-testid="model-option-default"]').attributes('id'),
    )
  })
})

describe('ModelPicker accessible names and combobox relationships (UI-18)', () => {
  it('names the search box by default and links it to the listbox via aria-controls', () => {
    const wrapper = mount(ModelPicker, { props: { options: PROBE_OPTIONS, modelValue: '' } })
    const input = wrapper.get('[data-testid="model-search-input"]')
    expect(input.attributes('aria-label')).toBe('搜索模型')
    expect(input.attributes('role')).toBe('combobox')
    expect(input.attributes('aria-haspopup')).toBe('listbox')
    expect(input.attributes('aria-expanded')).toBe('true')
    const listbox = wrapper.get('[role="listbox"]')
    expect(listbox.attributes('id')).toBeTruthy()
    expect(input.attributes('aria-controls')).toBe(listbox.attributes('id'))
  })

  it('tracks the active option with aria-activedescendant through keyboard navigation and filtering', async () => {
    const wrapper = mount(ModelPicker, { props: { options: PROBE_OPTIONS, modelValue: '' } })
    const input = wrapper.get('[data-testid="model-search-input"]')
    const listbox = wrapper.get('[role="listbox"]')
    const defaultOption = wrapper.get('[data-testid="model-option-default"]')
    expect(defaultOption.attributes('id')).toBe(`${listbox.attributes('id')}-option-0`)
    expect(input.attributes('aria-activedescendant')).toBe(defaultOption.attributes('id'))

    await input.trigger('keydown', { key: 'ArrowDown' })
    const active = wrapper.get(`[id="${input.attributes('aria-activedescendant')}"]`)
    expect(active.attributes('data-model-id')).toBe('opencode-go/hy4-flash')
    expect(active.attributes('role')).toBe('option')

    await input.setValue('hy4')
    await nextTick()
    // Default row + HY4 match + the custom-value row for unmatched search text.
    expect(wrapper.findAll('[role="option"]')).toHaveLength(3)
    const filteredActive = wrapper.get(`[id="${input.attributes('aria-activedescendant')}"]`)
    expect(filteredActive.text()).toContain('HY4 Flash')
    expect(filteredActive.attributes('aria-selected')).toBe('false')
  })

  it('reflects a caller-provided inputLabel and keeps unique ids per instance', () => {
    const a = mount(ModelPicker, {
      props: { options: PROBE_OPTIONS, modelValue: '', inputLabel: '搜索 Leader 模型' },
    })
    const b = mount(ModelPicker, { props: { options: PROBE_OPTIONS, modelValue: '' } })
    expect(a.get('[data-testid="model-search-input"]').attributes('aria-label')).toBe('搜索 Leader 模型')
    const idA = a.get('[role="listbox"]').attributes('id')
    const idB = b.get('[role="listbox"]').attributes('id')
    expect(idA).toBeTruthy()
    expect(idA).not.toBe(idB)
    expect(a.get('[data-testid="model-search-input"]').attributes('aria-controls')).toBe(idA)
    expect(b.get('[data-testid="model-search-input"]').attributes('aria-controls')).toBe(idB)
  })

  it('does not point aria-activedescendant at a missing option while loading', () => {
    const wrapper = mount(ModelPicker, { props: { options: [], modelValue: '', loading: true } })
    expect(wrapper.get('[data-testid="model-search-input"]').attributes('aria-activedescendant')).toBeUndefined()
  })

  it('keeps accessible names on the retry and clear actions', () => {
    const wrapper = mount(ModelPicker, {
      props: {
        options: PROBE_OPTIONS,
        modelValue: 'opencode-go/hy4-flash',
        error: '模型列表获取失败：探测超时',
      },
    })
    expect(wrapper.get('[data-testid="model-retry"]').text()).toContain('重试获取模型列表')
    expect(wrapper.get('[data-testid="model-clear"]').attributes('aria-label')).toBe('清除已选模型')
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
