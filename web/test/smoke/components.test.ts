import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ToastHost from '../../src/components/ui/ToastHost.vue'
import Tabs from '../../src/components/ui/Tabs.vue'
import Composer from '../../src/components/room/Composer.vue'
import AcceptanceCard from '../../src/components/room/AcceptanceCard.vue'
import { useUiStore } from '../../src/stores/ui'

describe('ToastHost.vue (real Pinia store + DOM events)', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  it('renders store toasts through Teleport and dismisses the clicked toast', async () => {
    const ui = useUiStore()
    const wrapper = mount(ToastHost, { attachTo: document.body })
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(0)

    ui.toast('已保存', 'ok')
    ui.toast('保存失败', 'error')
    await nextTick()

    const rendered = Array.from(document.body.querySelectorAll<HTMLElement>('[data-testid="toast"]'))
    expect(rendered.map((element) => element.textContent?.trim())).toEqual(['已保存', '保存失败'])
    expect(rendered[0]?.classList.contains('toast--ok')).toBe(true)
    expect(rendered[1]?.classList.contains('toast--error')).toBe(true)

    rendered[0]?.click()
    await nextTick()

    const remaining = Array.from(document.body.querySelectorAll<HTMLElement>('[data-testid="toast"]'))
    expect(remaining.map((element) => element.textContent?.trim())).toEqual(['保存失败'])
    expect(ui.toasts.map((item) => item.id)).toEqual([2])
    expect(wrapper.exists()).toBe(true)
  })

  it('auto-dismisses a toast after 2.6s and removes it from the DOM', async () => {
    const ui = useUiStore()
    mount(ToastHost, { attachTo: document.body })

    ui.toast('稍后消失')
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(1)

    vi.advanceTimersByTime(2599)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(1)

    vi.advanceTimersByTime(1)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(0)
    expect(ui.toasts).toEqual([])
  })
})

describe('Composer.vue (user input and keyboard interaction)', () => {
  it('reports input through onUpdate and sends via the button once modelValue is fed back', async () => {
    const onUpdate = vi.fn()
    const onSend = vi.fn()
    const wrapper = mount(Composer, { props: { modelValue: '', onUpdate, onSend } })
    const input = wrapper.get<HTMLTextAreaElement>('[data-testid="chat-composer"]')
    const send = wrapper.get<HTMLButtonElement>('[data-testid="chat-send"]')

    expect(send.element.disabled).toBe(true)

    await input.setValue('检查构建结果')
    expect(onUpdate).toHaveBeenCalledTimes(1)
    expect(onUpdate).toHaveBeenLastCalledWith('检查构建结果')
    expect(onSend).not.toHaveBeenCalled()

    // The parent feeding the new value back through v-model enables sending.
    await wrapper.setProps({ modelValue: '检查构建结果' })
    expect(send.element.disabled).toBe(false)

    await send.trigger('click')
    expect(onSend).toHaveBeenCalledTimes(1)
  })

  it('sends on Enter, ignores Shift+Enter, and blocks send while disabled or sending', async () => {
    const onUpdate = vi.fn()
    const onSend = vi.fn()
    const wrapper = mount(Composer, { props: { modelValue: 'ping', onUpdate, onSend } })
    const input = wrapper.get('[data-testid="chat-composer"]')

    await input.trigger('keydown', { key: 'Enter', shiftKey: true })
    expect(onSend).not.toHaveBeenCalled()

    await input.trigger('keydown', { key: 'Enter' })
    expect(onSend).toHaveBeenCalledTimes(1)

    await wrapper.setProps({ disabled: true })
    await input.trigger('keydown', { key: 'Enter' })
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    expect(onSend).toHaveBeenCalledTimes(1)

    await wrapper.setProps({ disabled: false, sending: true })
    await input.trigger('keydown', { key: 'Enter' })
    expect(onSend).toHaveBeenCalledTimes(1)
  })

  it('keeps the send button disabled for whitespace-only input', async () => {
    const onUpdate = vi.fn()
    const onSend = vi.fn()
    const wrapper = mount(Composer, { props: { modelValue: '   ', onUpdate, onSend } })

    expect(wrapper.get<HTMLButtonElement>('[data-testid="chat-send"]').element.disabled).toBe(true)

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await wrapper.get('[data-testid="chat-composer"]').trigger('keydown', { key: 'Enter' })
    expect(onSend).not.toHaveBeenCalled()
  })

  it('keeps internal line breaks in a multiline draft and sends it', async () => {
    const onUpdate = vi.fn()
    const onSend = vi.fn()
    const wrapper = mount(Composer, { props: { modelValue: '', onUpdate, onSend } })
    const input = wrapper.get<HTMLTextAreaElement>('[data-testid="chat-composer"]')

    await input.setValue('第一行\n第二行')
    expect(onUpdate).toHaveBeenLastCalledWith('第一行\n第二行')

    // The parent feeds the multiline draft back through v-model.
    await wrapper.setProps({ modelValue: '第一行\n第二行' })
    expect(wrapper.get<HTMLButtonElement>('[data-testid="chat-send"]').element.disabled).toBe(false)

    await input.trigger('keydown', { key: 'Enter' })
    expect(onSend).toHaveBeenCalledTimes(1)
  })
})

describe('Tabs.vue (click callback and rendered selection)', () => {
  it('reports the clicked tab and reflects the new modelValue with aria-selected', async () => {
    const onSelect = vi.fn()
    const wrapper = mount(Tabs, {
      props: {
        items: [
          { id: 'overview', label: '总览' },
          { id: 'activity', label: '动态', badge: '2' },
        ],
        modelValue: 'overview',
        onSelect,
      },
    })

    let tabs = wrapper.findAll('[role="tab"]')
    expect(tabs).toHaveLength(2)
    expect(tabs[0]?.attributes('aria-selected')).toBe('true')
    expect(tabs[1]?.attributes('aria-selected')).toBe('false')

    await tabs[1]!.trigger('click')
    expect(onSelect).toHaveBeenCalledTimes(1)
    expect(onSelect).toHaveBeenCalledWith('activity')

    await wrapper.setProps({ modelValue: 'activity' })
    tabs = wrapper.findAll('[role="tab"]')
    expect(tabs[0]?.attributes('aria-selected')).toBe('false')
    expect(tabs[1]?.attributes('aria-selected')).toBe('true')
    expect(tabs[1]?.text()).toContain('动态')
    expect(tabs[1]?.text()).toContain('2')
  })
})

describe('AcceptanceCard.vue (acceptance result note)', () => {
  const resultCard = {
    kind: 'acceptance' as const,
    id: 'msg_result',
    title: '验收：H5 结果卡',
    status: 'approved' as const,
    requirementId: 'req_1',
    note: '验收通过，辛苦',
  }

  it('shows the Boss note on an approved result card', () => {
    const wrapper = mount(AcceptanceCard, { props: { card: resultCard } })
    expect(wrapper.get('[data-testid="acceptance-card"]').attributes('data-status')).toBe('approved')
    const note = wrapper.get('[data-testid="acceptance-decision-note"]')
    expect(note.text()).toContain('Boss 备注')
    expect(note.text()).toContain('验收通过，辛苦')
  })

  it('shows the reject reason on a rejected result card', () => {
    const wrapper = mount(AcceptanceCard, {
      props: { card: { ...resultCard, status: 'rejected' as const, note: '证据不足，请补测试' } },
    })
    expect(wrapper.get('[data-testid="acceptance-card"]').attributes('data-status')).toBe('rejected')
    const note = wrapper.get('[data-testid="acceptance-decision-note"]')
    expect(note.text()).toContain('打回原因')
    expect(note.text()).toContain('证据不足，请补测试')
  })

  it('renders no note line when the result has no note', () => {
    const wrapper = mount(AcceptanceCard, { props: { card: { ...resultCard, note: undefined } } })
    expect(wrapper.find('[data-testid="acceptance-decision-note"]').exists()).toBe(false)
  })

  it('lists every requirement of an n:1 acceptance card', () => {
    const wrapper = mount(AcceptanceCard, {
      props: { card: { ...resultCard, requirementIds: ['req_1', 'req_2'] } },
    })
    const refs = wrapper.get('[data-testid="acceptance-requirement-ids"]').text()
    expect(refs).toContain('req_1')
    expect(refs).toContain('req_2')
  })
})
