import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { beforeEach, describe, expect, it } from 'vitest'
import type { Agent } from '../../src/api/types'
import MarkdownView from '../../src/components/ui/MarkdownView.vue'
import router from '../../src/router'
import { useAgentsStore } from '../../src/stores/agents'
import { useCoSStore } from '../../src/stores/cos'

function agent(id: string, name: string, role = 'leader'): Agent {
  return { id, name, role, runtime: 'fake', status: 'idle', statusRaw: 'idle' }
}

beforeEach(async () => {
  useAgentsStore().agents = []
  useCoSStore().info = null
  await router.replace('/rooms')
})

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

  it('shows the normalized language label once beside the copy button', async () => {
    const wrapper = mount(MarkdownView, {
      props: { source: '```ts\nconst x = 1\n```' },
    })
    await flushPromises()
    expect(wrapper.findAll('pre .md-code-lang')).toHaveLength(1)
    expect(wrapper.get('pre .md-code-lang').text()).toBe('typescript')
    expect(wrapper.findAll('pre button.md-copy-btn')).toHaveLength(1)
  })

  it('navigates leader mentions but treats niuma mentions as inert chips', async () => {
    useAgentsStore().agents = [agent('leader-1', '小周'), agent('niuma-1', '阿牛', 'niuma')]
    const wrapper = mount(MarkdownView, {
      attachTo: document.body,
      props: { source: '找 @阿牛 和 @小周' },
      global: { plugins: [router] },
    })
    const niuma = wrapper.get('[data-testid="mention-chip"][data-agent-id="niuma-1"]')
    expect(niuma.text()).toBe('@阿牛')
    expect(niuma.attributes('data-navigable')).toBe('false')
    await niuma.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('leaders')

    const leader = wrapper.get('[data-testid="mention-chip"][data-agent-id="leader-1"]')
    expect(leader.attributes('data-navigable')).toBe('true')
    await leader.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/agents/leader-1')
    wrapper.unmount()
  })

  it('navigates CoS mentions through the existing CoS route', async () => {
    useCoSStore().info = {
      agent: agent('cos-1', '幕僚长', 'cos'),
      config: {},
      prompt: '',
      skills: [],
      currentRoomId: 'room-cos',
      roomId: 'room-cos',
      unreadCount: 0,
    }
    await router.replace('/rooms/room-1')
    const wrapper = mount(MarkdownView, {
      attachTo: document.body,
      props: { source: '找 @幕僚长' },
      global: { plugins: [router] },
    })
    const chip = wrapper.get('[data-testid="mention-chip"][data-agent-id="cos-1"]')
    expect(chip.attributes('data-navigable')).toBe('true')
    await chip.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/rooms')
    wrapper.unmount()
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
    expect(wrapper.find('.md-code-lang').exists()).toBe(false)
  })
})
