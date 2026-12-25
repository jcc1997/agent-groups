import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import Skeleton from '../../src/components/ui/Skeleton.vue'

describe('Skeleton.vue', () => {
  it('renders text lines with aria-hidden, short last line and a test id', () => {
    const wrapper = mount(Skeleton, { props: { variant: 'text', lines: 3, short: true, testId: 'demo-loading' } })
    const root = wrapper.get('[data-testid="demo-loading"]')
    expect(root.attributes('aria-hidden')).toBe('true')
    expect(root.attributes('data-variant')).toBe('text')
    expect(root.classes()).toContain('ui-skeleton--text')
    const lines = wrapper.findAll('.ui-skeleton__line')
    expect(lines).toHaveLength(3)
    expect(lines[2].classes()).toContain('is-short')
    expect(lines[0].classes()).not.toContain('is-short')
  })

  it('renders row, chat and card variants with the requested counts', () => {
    const row = mount(Skeleton, { props: { variant: 'row', count: 2 } })
    expect(row.attributes('aria-hidden')).toBe('true')
    expect(row.attributes('data-testid')).toBe('skeleton')
    expect(row.findAll('.ui-skeleton__row')).toHaveLength(2)

    const chat = mount(Skeleton, { props: { variant: 'chat', count: 3 } })
    expect(chat.classes()).toContain('ui-skeleton--chat')
    expect(chat.findAll('.ui-skeleton__chat')).toHaveLength(3)

    const card = mount(Skeleton, { props: { variant: 'card', count: 2 } })
    expect(card.classes()).toContain('ui-skeleton--card')
    expect(card.findAll('.ui-skeleton__card')).toHaveLength(2)
  })

  it('defaults to one line and clamps invalid counts', () => {
    const wrapper = mount(Skeleton)
    expect(wrapper.findAll('.ui-skeleton__line')).toHaveLength(1)
    expect(wrapper.attributes('data-testid')).toBe('skeleton')

    const zero = mount(Skeleton, { props: { variant: 'row', count: 0 } })
    expect(zero.findAll('.ui-skeleton__row')).toHaveLength(1)
  })
})
