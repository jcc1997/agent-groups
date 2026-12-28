import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import Icon from '../../src/components/ui/Icon.vue'

describe('ui/Icon unified icon set', () => {
  it('keeps the default 16px size, aria-hidden and data-icon marker', () => {
    const wrapper = mount(Icon, { props: { name: 'gear' } })
    const svg = wrapper.get('svg')
    expect(svg.attributes('width')).toBe('16')
    expect(svg.attributes('height')).toBe('16')
    expect(svg.attributes('aria-hidden')).toBe('true')
    expect(svg.attributes('data-icon')).toBe('gear')

    const sized = mount(Icon, { props: { name: 'gear', size: 20 } })
    expect(sized.get('svg').attributes('width')).toBe('20')
    expect(sized.get('svg').attributes('height')).toBe('20')
  })

  it('renders icons that previously existed only in the legacy Icon (gear/site/send/task/info/status-*)', () => {
    const cases: Array<[string, string]> = [
      ['gear', 'circle[cx="12"][cy="12"][r="3"]'],
      ['site', 'path'],
      ['send', 'path'],
      ['task', 'rect[x="4"][y="4"][width="16"][height="16"]'],
      ['info', 'circle[cx="12"][cy="12"][r="8.5"]'],
      ['status-idle', 'path'],
      ['status-working', 'path'],
      ['status-stopped', 'rect[width="6.8"]'],
    ]
    for (const [name, selector] of cases) {
      const wrapper = mount(Icon, { props: { name } })
      expect(wrapper.get('svg').attributes('data-icon')).toBe(name)
      expect(wrapper.find(selector).exists(), name).toBe(true)
    }
  })

  it('falls back to the generic circle for unknown names', () => {
    const wrapper = mount(Icon, { props: { name: 'not-an-icon' } })
    expect(wrapper.get('svg').attributes('data-icon')).toBe('not-an-icon')
    const circle = wrapper.get('circle')
    expect(circle.attributes('r')).toBe('8')
  })
})
