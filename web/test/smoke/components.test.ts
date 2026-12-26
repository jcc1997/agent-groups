import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ToastHost from '../../src/components/ui/ToastHost.vue'
import Tabs from '../../src/components/ui/Tabs.vue'
import Switch from '../../src/components/ui/Switch.vue'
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

describe('Switch.vue (shared pill switch)', () => {
  it('renders a switch button with the ui-switch class and toggles modelValue', async () => {
    const wrapper = mount(Switch, {
      props: { modelValue: false },
      attrs: { 'data-testid': 'sample-switch', 'aria-label': '示例开关' },
    })
    const button = wrapper.get('[data-testid="sample-switch"]')
    expect(button.element.tagName).toBe('BUTTON')
    expect(button.classes()).toEqual(expect.arrayContaining(['switch', 'ui-switch']))
    expect(button.attributes('role')).toBe('switch')
    expect(button.attributes('aria-checked')).toBe('false')
    await button.trigger('click')
    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual([true])
  })

  it('reflects checked and disabled states and ignores clicks while disabled', async () => {
    const wrapper = mount(Switch, { props: { modelValue: true, disabled: true } })
    const button = wrapper.get('button')
    expect(button.attributes('aria-checked')).toBe('true')
    expect(button.attributes('disabled')).toBeDefined()
    await button.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })
})
