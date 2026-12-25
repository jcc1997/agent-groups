import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import NotFoundPage from '../../src/components/NotFoundPage.vue'

describe('NotFoundPage.vue', () => {
  it('shows 没有这一页 and navigates to projects or rooms', async () => {
    const onNavigate = vi.fn()
    const wrapper = mount(NotFoundPage, { props: { onNavigate } })

    expect(wrapper.text()).toContain('没有这一页')
    const buttons = wrapper.findAll('button')
    expect(buttons.map((button) => button.text())).toEqual(['回项目', '回房间'])

    await buttons[0]!.trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/projects')
    await buttons[1]!.trigger('click')
    expect(onNavigate).toHaveBeenLastCalledWith('/rooms')
  })
})
