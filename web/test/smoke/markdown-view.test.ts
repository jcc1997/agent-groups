import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { describe, expect, it } from 'vitest'
import MarkdownView from '../../src/components/ui/MarkdownView.vue'

describe('MarkdownView', () => {
  it('renders Markdown and lets class/data attributes fall through to the root element', () => {
    const wrapper = mount(MarkdownView, {
      props: { source: '**加粗**\n\n- 一' },
      attrs: { class: 'msg-text msg-text-rich', 'data-testid': 'markdown-view' },
    })
    expect(wrapper.classes()).toEqual(expect.arrayContaining(['msg-text', 'msg-text-rich']))
    expect(wrapper.attributes('data-testid')).toBe('markdown-view')
    expect(wrapper.get('strong').text()).toBe('加粗')
    expect(wrapper.get('p').exists()).toBe(true)
    expect(wrapper.get('ul li').text()).toBe('一')
  })

  it('adds copy buttons to code blocks after mount', async () => {
    const wrapper = mount(MarkdownView, {
      props: { source: '```js\nconst x = 1\n```' },
    })
    await flushPromises()
    expect(wrapper.find('pre code').text()).toBe('const x = 1')
    expect(wrapper.findAll('pre button.md-copy-btn')).toHaveLength(1)
  })

  it('re-renders and re-enhances when the source changes', async () => {
    const wrapper = mount(MarkdownView, { props: { source: '普通 **文本**' } })
    await flushPromises()
    expect(wrapper.find('strong').text()).toBe('文本')
    expect(wrapper.find('pre').exists()).toBe(false)

    await wrapper.setProps({ source: '## 新标题\n\n```\nnext\n```' })
    await nextTick()
    await flushPromises()
    expect(wrapper.get('h2').text()).toBe('新标题')
    expect(wrapper.find('pre code').text()).toBe('next')
    expect(wrapper.findAll('pre button.md-copy-btn')).toHaveLength(1)
  })
})
