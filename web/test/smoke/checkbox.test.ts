import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import Checkbox from '../../src/components/ui/Checkbox.vue'
import SkillChecklist from '../../src/components/ui/SkillChecklist.vue'
import type { Skill } from '../../src/api/types'

describe('ui/Checkbox', () => {
  it('renders a native checkbox controlled by modelValue and emits on change', async () => {
    const wrapper = mount(Checkbox, {
      props: { modelValue: false },
      attrs: { 'data-testid': 'checkbox-input' },
    })
    const input = wrapper.get('input[type="checkbox"]')
    expect((input.element as HTMLInputElement).checked).toBe(false)
    expect(input.attributes('data-testid')).toBe('checkbox-input')

    await input.setValue(true)
    expect(wrapper.emitted('update:modelValue')).toEqual([[true]])

    await wrapper.setProps({ modelValue: true })
    expect((input.element as HTMLInputElement).checked).toBe(true)
    await input.setValue(false)
    expect(wrapper.emitted('update:modelValue')).toEqual([[true], [false]])
  })

  it('supports disabled and label text', async () => {
    const wrapper = mount(Checkbox, {
      props: { modelValue: false, disabled: true, label: '允许创建' },
    })
    const input = wrapper.get('input[type="checkbox"]')
    expect(input.attributes('disabled')).toBeDefined()
    expect((input.element as HTMLInputElement).disabled).toBe(true)
    expect(wrapper.text()).toContain('允许创建')

    await input.setValue(true)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('keeps the native input focusable and keyboard-operable', async () => {
    const wrapper = mount(Checkbox, { props: { modelValue: false }, attachTo: document.body })
    const input = wrapper.get('input[type="checkbox"]')
    ;(input.element as HTMLInputElement).focus()
    expect(document.activeElement).toBe(input.element)
    expect(input.attributes('tabindex')).toBeUndefined()
    wrapper.unmount()
  })
})

describe('SkillChecklist uses the shared Checkbox', () => {
  const skills: Skill[] = [
    {
      id: 'show-boss-page',
      name: '带 Boss 看页面',
      description: '在 Boss 正聊这件事时，用 page_router 把页面带到对应位置',
      body: '## 带 Boss 看页面\n\n正文说明',
      enabled: true,
      createdByKind: 'platform',
      defaultSelected: true,
    },
    {
      id: 'do-task',
      name: '做 task',
      description: '执行任务',
      body: '做 task 正文',
      enabled: false,
    },
  ]

  it('replaces native checkboxes and toggles selection through modelValue', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: { skills, modelValue: ['show-boss-page'], testIdPrefix: 'leader-skill', onUpdate },
    })
    const first = wrapper.get('[data-testid="leader-skill-show-boss-page"]')
    const input = first.get('input[type="checkbox"]')
    expect(first.find('.ui-checkbox').exists()).toBe(true)
    expect((input.element as HTMLInputElement).checked).toBe(true)

    await input.setValue(false)
    expect(onUpdate).toHaveBeenLastCalledWith([])

    const disabledRow = wrapper.get('[data-testid="leader-skill-do-task"]')
    const disabledInput = disabledRow.get('input[type="checkbox"]')
    expect((disabledInput.element as HTMLInputElement).disabled).toBe(true)
    await disabledInput.setValue(true)
    expect(onUpdate).toHaveBeenCalledTimes(1)
  })

  it('lays out the library on the left with search and the active skill detail on the right', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: { skills, modelValue: ['show-boss-page'], testIdPrefix: 'leader-skill', onUpdate },
    })
    const root = wrapper.get('[data-testid="leader-skill"]')
    expect(root.classes()).toContain('skill-checklist')
    expect(root.find('.skill-lib').exists()).toBe(true)
    expect(root.find('.skill-lib-list').exists()).toBe(true)
    expect(root.find('.skill-detail').exists()).toBe(true)

    // Search filters name / id / description.
    const search = wrapper.get('[data-testid="leader-skill-search"]')
    await search.setValue('do-task')
    expect(wrapper.find('[data-testid="leader-skill-show-boss-page"]').exists()).toBe(false)
    const only = wrapper.get('[data-testid="leader-skill-do-task"]')
    expect(only.attributes('data-skill-id')).toBe('do-task')
    expect(only.attributes('data-enabled')).toBe('false')
    await search.setValue('page_router')
    expect(wrapper.find('[data-testid="leader-skill-show-boss-page"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="leader-skill-do-task"]').exists()).toBe(false)
    await search.setValue('不存在的关键字')
    expect(wrapper.find('[data-testid="leader-skill-show-boss-page"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leader-skill-no-match"]').exists()).toBe(true)
    await search.setValue('')

    // Left click selects the row for the detail pane while the checkbox keeps toggling.
    const detail = wrapper.get('.skill-detail')
    expect(detail.text()).toContain('带 Boss 看页面')
    expect(detail.text()).toContain('带 Boss 看页面')
    expect(detail.text()).toContain('正文说明')
    await wrapper.get('[data-testid="leader-skill-do-task"]').trigger('click')
    expect(wrapper.get('.skill-detail').text()).toContain('做 task')
    expect(wrapper.get('.skill-detail').text()).toContain('已停用')
    expect(wrapper.get('.skill-detail').text()).toContain('做 task 正文')
  })

  it('keeps missing ids visible and removable and shows their detail', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: { skills, modelValue: ['show-boss-page', 'gone-skill'], testIdPrefix: 'leader-skill', onUpdate },
    })
    const missing = wrapper.get('[data-testid="leader-skill-gone-skill"]')
    expect(missing.attributes('data-missing')).toBe('true')
    expect(missing.attributes('data-skill-id')).toBe('gone-skill')
    await missing.get('input[type="checkbox"]').setValue(false)
    expect(onUpdate).toHaveBeenLastCalledWith(['show-boss-page'])
    await missing.trigger('click')
    expect(wrapper.get('.skill-detail').text()).toContain('gone-skill')
    expect(wrapper.get('.skill-detail').text()).toContain('已删除/不可用')
  })
})
