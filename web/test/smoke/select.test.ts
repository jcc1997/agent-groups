import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import Select, { type SelectOption } from '../../src/components/ui/Select.vue'

const OPTIONS: SelectOption[] = [
  { value: 'high', label: '高' },
  { value: 'medium', label: '中', disabled: true },
  { value: 'low', label: '低' },
]

describe('Select.vue (shared select control)', () => {
  it('shows the selected label or placeholder and exposes combobox accessibility', () => {
    const wrapper = mount(Select, {
      props: { modelValue: 'high', options: OPTIONS, 'aria-label': '优先级' },
    })
    const trigger = wrapper.get('[role="combobox"]')
    expect(trigger.element.tagName).toBe('BUTTON')
    expect(trigger.attributes('aria-label')).toBe('优先级')
    expect(trigger.attributes('aria-haspopup')).toBe('listbox')
    expect(trigger.attributes('aria-expanded')).toBe('false')
    expect(trigger.text()).toBe('高')

    const placeholder = mount(Select, {
      props: { modelValue: '', options: OPTIONS, placeholder: '未设置' },
    })
    expect(placeholder.get('[role="combobox"]').text()).toBe('未设置')
    expect(placeholder.find('[role="listbox"]').exists()).toBe(false)
  })

  it('opens on click, skips disabled options, and emits update/change for an enabled choice', async () => {
    const wrapper = mount(Select, {
      props: { modelValue: 'high', options: OPTIONS },
    })
    const trigger = wrapper.get('[role="combobox"]')
    await trigger.trigger('click')
    expect(trigger.attributes('aria-expanded')).toBe('true')
    const menu = wrapper.get('[role="listbox"]')
    expect(trigger.attributes('aria-controls')).toBe(menu.attributes('id'))
    const rendered = wrapper.findAll('[role="option"]')
    expect(rendered.map((option) => option.text())).toEqual(['高', '中', '低'])
    expect(rendered[0]?.attributes('aria-selected')).toBe('true')
    expect(rendered[1]?.attributes('aria-disabled')).toBe('true')

    await rendered[1]!.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(wrapper.emitted('change')).toBeUndefined()
    expect(wrapper.find('[role="listbox"]').exists()).toBe(true)

    await rendered[2]!.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['low']])
    expect(wrapper.emitted('change')).toEqual([['low']])
    expect(trigger.attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('[role="listbox"]').exists()).toBe(false)
  })

  it('supports keyboard navigation, selection, escape and home/end', async () => {
    const wrapper = mount(Select, {
      props: { modelValue: 'high', options: OPTIONS },
    })
    const trigger = wrapper.get('[role="combobox"]')

    await trigger.trigger('keydown', { key: 'ArrowDown' })
    expect(trigger.attributes('aria-expanded')).toBe('true')
    const optionIds = wrapper.findAll('[role="option"]').map((option) => option.attributes('id'))
    expect(trigger.attributes('aria-activedescendant')).toBe(optionIds[0])

    await trigger.trigger('keydown', { key: 'ArrowDown' })
    expect(trigger.attributes('aria-activedescendant')).toBe(optionIds[2])

    await trigger.trigger('keydown', { key: 'ArrowUp' })
    expect(trigger.attributes('aria-activedescendant')).toBe(optionIds[0])

    await trigger.trigger('keydown', { key: 'End' })
    expect(trigger.attributes('aria-activedescendant')).toBe(optionIds[2])
    await trigger.trigger('keydown', { key: 'Home' })
    expect(trigger.attributes('aria-activedescendant')).toBe(optionIds[0])
    await trigger.trigger('keydown', { key: 'ArrowDown' })

    await trigger.trigger('keydown', { key: 'Enter' })
    expect(wrapper.emitted('update:modelValue')).toEqual([['low']])
    expect(wrapper.emitted('change')).toEqual([['low']])
    expect(wrapper.find('[role="listbox"]').exists()).toBe(false)

    await trigger.trigger('keydown', { key: ' ' })
    await nextTick()
    expect(wrapper.find('[role="listbox"]').exists()).toBe(true)
    await trigger.trigger('keydown', { key: 'Escape' })
    expect(wrapper.find('[role="listbox"]').exists()).toBe(false)
    expect(wrapper.emitted('update:modelValue')).toHaveLength(1)
  })

  it('stays closed when disabled and closes on an outside mousedown', async () => {
    const disabled = mount(Select, { props: { modelValue: 'high', options: OPTIONS, disabled: true } })
    const disabledTrigger = disabled.get('[role="combobox"]')
    expect(disabledTrigger.attributes('disabled')).toBeDefined()
    await disabledTrigger.trigger('click')
    expect(disabled.find('[role="listbox"]').exists()).toBe(false)
    disabled.unmount()

    const wrapper = mount(Select, { props: { modelValue: 'high', options: OPTIONS } })
    await wrapper.get('[role="combobox"]').trigger('click')
    expect(wrapper.find('[role="listbox"]').exists()).toBe(true)
    document.body.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    await nextTick()
    expect(wrapper.find('[role="listbox"]').exists()).toBe(false)
    wrapper.unmount()
  })
})
