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

describe('SkillChecklist splits skills into unselected / selected columns', () => {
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
      id: 'lead-niuma',
      name: '带 Niuma',
      description: '派 task、写 Brief、按 Handback 看结果并安排独立复核',
      body: '## 带 Niuma\n\n正文说明',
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

  it('shows unselected skills on the left and selected skills on the right with no detail pane', () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: { skills, modelValue: ['lead-niuma'], testIdPrefix: 'leader-skill', onUpdate },
    })
    const root = wrapper.get('[data-testid="leader-skill"]')
    expect(root.classes()).toContain('skill-checklist')
    expect(root.find('.skill-detail').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leader-skill-detail"]').exists()).toBe(false)

    const unselected = wrapper.get('[data-testid="leader-skill-unselected"]')
    const selected = wrapper.get('[data-testid="leader-skill-selected"]')
    expect(unselected.classes()).toContain('skill-col--unselected')
    expect(selected.classes()).toContain('skill-col--selected')
    expect(unselected.text()).toContain('未启用')
    expect(selected.text()).toContain('已启用')

    // Left column: everything not in modelValue (repo order).
    expect(unselected.find('[data-testid="leader-skill-show-boss-page"]').exists()).toBe(true)
    expect(unselected.find('[data-testid="leader-skill-do-task"]').exists()).toBe(true)
    expect(unselected.find('[data-testid="leader-skill-lead-niuma"]').exists()).toBe(false)
    expect(selected.find('[data-testid="leader-skill-lead-niuma"]').exists()).toBe(true)
    expect(selected.find('[data-testid="leader-skill-show-boss-page"]').exists()).toBe(false)

    // Row data + attributes + concise description stay visible.
    const leftRow = unselected.get('[data-testid="leader-skill-show-boss-page"]')
    expect(leftRow.attributes('data-skill-id')).toBe('show-boss-page')
    expect(leftRow.attributes('data-enabled')).toBe('true')
    expect(leftRow.attributes('data-created-by-kind')).toBe('platform')
    expect(leftRow.attributes('data-default-selected')).toBe('true')
    expect(leftRow.text()).toContain('带 Boss 看页面')
    expect(leftRow.text()).toContain('show-boss-page')
    expect(leftRow.text()).toContain('平台自带')
    expect(leftRow.text()).toContain('新 leader 默认')
    expect(leftRow.text()).toContain('page_router')
    const disabledRow = unselected.get('[data-testid="leader-skill-do-task"]')
    expect(disabledRow.attributes('data-enabled')).toBe('false')
    expect(disabledRow.text()).toContain('已停用')

    // Right column checkboxes are checked; left column ones are not.
    expect(
      (selected.get('[data-testid="leader-skill-lead-niuma"] input[type="checkbox"]').element as HTMLInputElement)
        .checked,
    ).toBe(true)
    expect(
      (leftRow.get('input[type="checkbox"]').element as HTMLInputElement).checked,
    ).toBe(false)
  })

  it('moves rows between columns when toggled and keeps repo order stable', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: { skills, modelValue: ['lead-niuma'], testIdPrefix: 'leader-skill', onUpdate },
    })

    // Checking an unselected skill emits the added id.
    const leftInput = wrapper.get(
      '[data-testid="leader-skill-unselected"] [data-testid="leader-skill-show-boss-page"] input[type="checkbox"]',
    )
    await leftInput.setValue(true)
    expect(onUpdate).toHaveBeenLastCalledWith(['lead-niuma', 'show-boss-page'])

    // Parent applies the new selection: the row moves to the right column and
    // keeps the repo order (show-boss-page before lead-niuma).
    await wrapper.setProps({ modelValue: ['lead-niuma', 'show-boss-page'] })
    const selectedIds = wrapper
      .get('[data-testid="leader-skill-selected"]')
      .findAll('.skill-row')
      .map((row) => row.attributes('data-skill-id'))
    expect(selectedIds).toEqual(['show-boss-page', 'lead-niuma'])
    const unselectedIds = wrapper
      .get('[data-testid="leader-skill-unselected"]')
      .findAll('.skill-row')
      .map((row) => row.attributes('data-skill-id'))
    expect(unselectedIds).toEqual(['do-task'])

    // Unchecking in the right column emits the removal.
    const rightInput = wrapper.get(
      '[data-testid="leader-skill-selected"] [data-testid="leader-skill-lead-niuma"] input[type="checkbox"]',
    )
    await rightInput.setValue(false)
    expect(onUpdate).toHaveBeenLastCalledWith(['show-boss-page'])
  })

  it('does not toggle when the row text or blank area is clicked', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: { skills, modelValue: ['lead-niuma'], testIdPrefix: 'leader-skill', onUpdate },
    })
    const row = wrapper.get('[data-testid="leader-skill-show-boss-page"]')
    expect(row.element.tagName).not.toBe('LABEL')
    expect(row.find('label').exists()).toBe(false)

    await row.trigger('click')
    await row.get('.skill-name').trigger('click')
    await row.get('.skill-copy').trigger('click')
    expect(onUpdate).not.toHaveBeenCalled()

    // The right column text does not untick either.
    const selectedRow = wrapper.get('[data-testid="leader-skill-lead-niuma"]')
    await selectedRow.trigger('click')
    await selectedRow.get('.skill-name').trigger('click')
    expect(onUpdate).not.toHaveBeenCalled()

    // Only the checkbox itself toggles.
    await row.get('input[type="checkbox"]').setValue(true)
    expect(onUpdate).toHaveBeenLastCalledWith(['lead-niuma', 'show-boss-page'])
    expect(onUpdate).toHaveBeenCalledTimes(1)
  })

  it('keeps the checkbox focusable and keyboard-operable with an accessible name', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: { skills, modelValue: ['lead-niuma'], testIdPrefix: 'leader-skill', onUpdate },
      attachTo: document.body,
    })
    const row = wrapper.get('[data-testid="leader-skill-show-boss-page"]')
    const input = row.get('input[type="checkbox"]')
    expect(input.attributes('tabindex')).toBeUndefined()
    expect(input.attributes('aria-label')).toContain('带 Boss 看页面')
    ;(input.element as HTMLInputElement).focus()
    expect(document.activeElement).toBe(input.element)
    // Space on a native checkbox fires change; the same handler toggles.
    await input.setValue(true)
    expect(onUpdate).toHaveBeenLastCalledWith(['lead-niuma', 'show-boss-page'])
    wrapper.unmount()
  })

  it('keeps disabled repo entries visible but not selectable', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: { skills, modelValue: [], testIdPrefix: 'leader-skill', onUpdate },
    })
    const disabledRow = wrapper.get('[data-testid="leader-skill-do-task"]')
    const disabledInput = disabledRow.get('input[type="checkbox"]')
    expect((disabledInput.element as HTMLInputElement).disabled).toBe(true)
    await disabledInput.setValue(true)
    await disabledRow.trigger('click')
    expect(onUpdate).not.toHaveBeenCalled()
  })

  it('shows per-column empty states and filters both columns with search', async () => {
    // Everything selected → left column empty.
    const wrapper = mount(SkillChecklist, {
      props: {
        skills,
        modelValue: ['show-boss-page', 'lead-niuma', 'do-task'],
        testIdPrefix: 'leader-skill',
        onUpdate: vi.fn(),
      },
    })
    const unselected = wrapper.get('[data-testid="leader-skill-unselected"]')
    expect(unselected.text()).toContain('未启用')
    expect(unselected.find('.skill-row').exists()).toBe(false)
    expect(unselected.find('[data-testid="leader-skill-unselected-empty"]').exists()).toBe(true)

    // Nothing selected → right column empty.
    await wrapper.setProps({ modelValue: [] })
    const selected = wrapper.get('[data-testid="leader-skill-selected"]')
    expect(selected.find('.skill-row').exists()).toBe(false)
    expect(selected.find('[data-testid="leader-skill-selected-empty"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="leader-skill-unselected"]').findAll('.skill-row')).toHaveLength(3)

    // Search filters both columns; matches by description too.
    const search = wrapper.get('[data-testid="leader-skill-search"]')
    await search.setValue('page_router')
    expect(wrapper.find('[data-testid="leader-skill-show-boss-page"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="leader-skill-lead-niuma"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leader-skill-do-task"]').exists()).toBe(false)

    await search.setValue('lead-niuma')
    await wrapper.setProps({ modelValue: ['lead-niuma'] })
    expect(
      wrapper
        .get('[data-testid="leader-skill-selected"]')
        .find('[data-testid="leader-skill-lead-niuma"]')
        .exists(),
    ).toBe(true)
    expect(wrapper.find('[data-testid="leader-skill-unselected"] .skill-row').exists()).toBe(false)

    await search.setValue('不存在的关键字')
    expect(wrapper.find('[data-testid="leader-skill-show-boss-page"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leader-skill-no-match"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="leader-skill-unselected"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="leader-skill-selected"]').exists()).toBe(false)
  })

  it('shows the repository empty state when there are no skills', () => {
    const wrapper = mount(SkillChecklist, {
      props: { skills: [], modelValue: [], testIdPrefix: 'leader-skill', onUpdate: vi.fn() },
    })
    expect(wrapper.get('[data-testid="leader-skill-empty"]').exists()).toBe(true)
  })

  it('keeps missing ids in the selected column and removes them by checkbox', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(SkillChecklist, {
      props: {
        skills,
        modelValue: ['lead-niuma', 'gone-skill'],
        testIdPrefix: 'leader-skill',
        onUpdate,
      },
    })
    const selected = wrapper.get('[data-testid="leader-skill-selected"]')
    const missing = selected.get('[data-testid="leader-skill-gone-skill"]')
    expect(missing.attributes('data-missing')).toBe('true')
    expect(missing.attributes('data-skill-id')).toBe('gone-skill')
    expect(missing.text()).toContain('已删除/不可用')
    expect(
      (missing.get('input[type="checkbox"]').element as HTMLInputElement).checked,
    ).toBe(true)
    // Clicking the missing row text does not remove it.
    await missing.trigger('click')
    expect(onUpdate).not.toHaveBeenCalled()
    await missing.get('input[type="checkbox"]').setValue(false)
    expect(onUpdate).toHaveBeenLastCalledWith(['lead-niuma'])
  })
})
