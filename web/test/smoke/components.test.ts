import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ToastHost from '../../src/components/ui/ToastHost.vue'
import Button from '../../src/components/ui/Button.vue'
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

    const host = document.body.querySelector('.toast-host')
    expect(host?.getAttribute('aria-live')).toBe('polite')

    const rendered = Array.from(document.body.querySelectorAll<HTMLElement>('[data-testid="toast"]'))
    expect(rendered.map((element) => element.querySelector('.toast__message')?.textContent?.trim())).toEqual([
      '已保存',
      '保存失败',
    ])
    expect(rendered[0]?.classList.contains('toast--ok')).toBe(true)
    expect(rendered[1]?.classList.contains('toast--error')).toBe(true)

    rendered[0]?.click()
    await nextTick()

    const remaining = Array.from(document.body.querySelectorAll<HTMLElement>('[data-testid="toast"]'))
    expect(remaining.map((element) => element.querySelector('.toast__message')?.textContent?.trim())).toEqual([
      '保存失败',
    ])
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

  it('keeps error toasts for 8s, exposes a labelled close button and clears the timer on close', async () => {
    const ui = useUiStore()
    mount(ToastHost, { attachTo: document.body })

    ui.toast('保存失败', 'error')
    await nextTick()
    const toast = document.body.querySelector<HTMLElement>('[data-testid="toast"]')
    const close = toast?.querySelector<HTMLButtonElement>('[data-testid="toast-close"]')
    expect(close).toBeTruthy()
    expect(close?.tagName).toBe('BUTTON')
    expect(close?.getAttribute('type')).toBe('button')
    expect(close?.getAttribute('aria-label')).toBe('关闭提示')

    vi.advanceTimersByTime(2600)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(1)

    close?.click()
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(0)
    expect(ui.toasts).toEqual([])

    vi.advanceTimersByTime(20_000)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(0)
  })

  it('pauses the countdown while hovered and resumes the remaining time on mouseleave', async () => {
    const ui = useUiStore()
    mount(ToastHost, { attachTo: document.body })

    ui.toast('悬停提示')
    await nextTick()
    const toast = document.body.querySelector<HTMLElement>('[data-testid="toast"]')!

    vi.advanceTimersByTime(1000)
    toast.dispatchEvent(new MouseEvent('mouseenter'))
    vi.advanceTimersByTime(10_000)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(1)

    toast.dispatchEvent(new MouseEvent('mouseleave'))
    vi.advanceTimersByTime(1599)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(1)

    vi.advanceTimersByTime(1)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(0)
    expect(ui.toasts).toEqual([])
  })

  it('pauses the countdown while focus is inside the toast and resumes on focusout', async () => {
    const ui = useUiStore()
    mount(ToastHost, { attachTo: document.body })

    ui.toast('聚焦提示', 'info')
    await nextTick()
    const toast = document.body.querySelector<HTMLElement>('[data-testid="toast"]')!
    const close = toast.querySelector<HTMLButtonElement>('[data-testid="toast-close"]')!

    vi.advanceTimersByTime(1000)
    close.dispatchEvent(new FocusEvent('focusin', { bubbles: true }))
    vi.advanceTimersByTime(10_000)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(1)

    close.dispatchEvent(new FocusEvent('focusout', { bubbles: true }))
    vi.advanceTimersByTime(2999)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(1)

    vi.advanceTimersByTime(1)
    await nextTick()
    expect(document.body.querySelectorAll('[data-testid="toast"]')).toHaveLength(0)
  })
})

describe('Button.vue loading state', () => {
  it('keeps aria-busy and a spinner while loading and blocks clicks', async () => {
    const onClick = vi.fn()
    const wrapper = mount(Button, {
      props: { loading: true, onClick },
      slots: { default: '保存' },
    })
    const button = wrapper.get('button')
    expect(button.attributes('aria-busy')).toBe('true')
    expect(button.attributes('disabled')).toBeDefined()
    const spinner = wrapper.get('.btn-spinner')
    expect(spinner.attributes('aria-hidden')).toBe('true')
    await button.trigger('click')
    expect(onClick).not.toHaveBeenCalled()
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
