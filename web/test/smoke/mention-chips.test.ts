import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent } from '../../src/api/types'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageContent from '../../src/components/ui/MessageContent.vue'
import MessageThread from '../../src/components/ui/MessageThread.vue'
import { messageViews } from '../../src/lib/leaderView'
import router from '../../src/router'
import { useAgentsStore } from '../../src/stores/agents'
import { useCoSStore } from '../../src/stores/cos'

function agent(id: string, name: string, role = 'leader'): Agent {
  return { id, name, role, runtime: 'fake', status: 'idle', statusRaw: 'idle' }
}

function seedAgents(...list: Agent[]): void {
  useAgentsStore().agents = list
}

beforeEach(async () => {
  await router.replace('/rooms')
})

describe('mention chips in rendered messages', () => {
  it('renders known @name mentions as tinted chips with agent ids', () => {
    seedAgents(agent('leader-1', '小周'))
    const wrapper = mount(MessageBubble, {
      props: {
        name: 'Leader',
        text: '你好 @小周，请看 **@小周** 和 @小周周 以及 @路人。',
      },
    })
    const chips = wrapper.findAll('[data-testid="mention-chip"]')
    expect(chips).toHaveLength(2)
    for (const chip of chips) {
      expect(chip.classes()).toContain('mention-chip')
      expect(chip.attributes('data-agent-id')).toBe('leader-1')
      expect(chip.text()).toBe('@小周')
    }
    const body = wrapper.get('[data-testid="message-text"]')
    expect(body.text()).toContain('@小周周')
    expect(body.text()).toContain('@路人')
    expect(body.get('strong').find('[data-testid="mention-chip"]').exists()).toBe(true)
  })

  it('matches the longest known name first and respects punctuation boundaries', () => {
    seedAgents(agent('leader-1', '小周'), agent('leader-2', '小周周'))
    const wrapper = mount(MessageBubble, {
      props: { name: 'Leader', text: '@小周周、@小周，@小周周周' },
    })
    const chips = wrapper.findAll('[data-testid="mention-chip"]')
    expect(chips.map((chip) => chip.text())).toEqual(['@小周周', '@小周'])
    expect(chips.map((chip) => chip.attributes('data-agent-id'))).toEqual(['leader-2', 'leader-1'])
    expect(wrapper.get('[data-testid="message-text"]').text()).toContain('@小周周周')
  })

  it('keeps code, inline code, pre blocks and links untouched', () => {
    seedAgents(agent('leader-1', '小周'))
    const text = [
      '正常 @小周',
      '行内 `@小周` 与 [链接 @小周](https://example.com/@小周)',
      '```',
      'const x = "@小周"',
      '```',
    ].join('\n')
    const wrapper = mount(MessageContent, { props: { text } })
    expect(wrapper.findAll('[data-testid="mention-chip"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="mention-chip"]').element.parentElement?.tagName).toBe('P')
    expect(wrapper.findAll('code').map((code) => code.text())).toContain('@小周')
    expect(wrapper.get('pre').find('[data-testid="mention-chip"]').exists()).toBe(false)
    expect(wrapper.get('pre').text()).toContain('@小周')
    const link = wrapper.get('a')
    expect(link.text()).toContain('@小周')
    expect(link.find('[data-testid="mention-chip"]').exists()).toBe(false)
    expect(link.attributes('href')).toContain('https://example.com/@')
  })

  it('clicking a chip navigates to /agents/{id} and does not bubble or open thread actions', async () => {
    seedAgents(agent('leader-1', '小周'))
    const outer = vi.fn()
    const onReply = vi.fn()
    const onOpenThread = vi.fn()
    const wrapper = mount(MessageBubble, {
      attachTo: document.body,
      props: {
        messageId: 'm1',
        name: 'Leader',
        text: '找 @小周',
        threadEnabled: true,
        onReply,
        onOpenThread,
      },
      global: { plugins: [router] },
    })
    document.body.addEventListener('click', outer)
    try {
      await wrapper.get('[data-testid="mention-chip"]').trigger('click')
      await flushPromises()
      expect(router.currentRoute.value.path).toBe('/agents/leader-1')
      expect(router.currentRoute.value.name).toBe('leader-config')
      expect(outer).not.toHaveBeenCalled()
      expect(onReply).not.toHaveBeenCalled()
      expect(onOpenThread).not.toHaveBeenCalled()
    } finally {
      document.body.removeEventListener('click', outer)
    }
  })

  it('keeps non-navigable niuma mentions as inert chips instead of opening a missing room', async () => {
    seedAgents(agent('leader-1', '小周'), agent('niuma-1', '阿牛', 'niuma'))
    const outer = vi.fn()
    const wrapper = mount(MessageBubble, {
      attachTo: document.body,
      props: { messageId: 'm1', name: 'Leader', text: '找 @阿牛 或 @小周' },
      global: { plugins: [router] },
    })
    document.body.addEventListener('click', outer)
    try {
      const chips = wrapper.findAll('[data-testid="mention-chip"]')
      expect(chips.map((chip) => chip.text())).toEqual(['@阿牛', '@小周'])
      const niuma = wrapper.get('[data-agent-id="niuma-1"]')
      expect(niuma.attributes('data-navigable')).toBe('false')
      expect(niuma.attributes('aria-disabled')).toBe('true')
      await niuma.trigger('click')
      await flushPromises()
      expect(router.currentRoute.value.name).toBe('leaders')
      expect(outer).not.toHaveBeenCalled()

      const leader = wrapper.get('[data-agent-id="leader-1"]')
      expect(leader.attributes('data-navigable')).toBe('true')
      await leader.trigger('click')
      await flushPromises()
      expect(router.currentRoute.value.path).toBe('/agents/leader-1')
    } finally {
      document.body.removeEventListener('click', outer)
    }
  })

  it('prefers message.mentions ids over the fallback name table', () => {
    seedAgents(agent('leader-1', '小周'), agent('leader-2', '小周'), agent('leader-3', '阿花'))
    const fallback = mount(MessageBubble, {
      props: { name: 'Leader', text: '找 @小周' },
    })
    expect(fallback.get('[data-testid="mention-chip"]').attributes('data-agent-id')).toBe(
      'leader-1',
    )

    const prioritized = mount(MessageBubble, {
      props: { name: 'Leader', text: '找 @小周 和 @阿花', mentions: ['leader-2'] },
    })
    expect(
      prioritized
        .findAll('[data-testid="mention-chip"]')
        .map((chip) => chip.attributes('data-agent-id')),
    ).toEqual(['leader-2', 'leader-3'])
  })

  it('recognizes agents and mention chips added after the message rendered', async () => {
    const agents = useAgentsStore()
    agents.agents = [agent('leader-1', '小周')]
    const wrapper = mount(MessageBubble, {
      props: { name: 'Leader', text: '@小周 和 @阿花' },
    })
    expect(wrapper.findAll('[data-testid="mention-chip"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="mention-chip"]').attributes('data-agent-id')).toBe(
      'leader-1',
    )

    agents.upsert(agent('leader-2', '阿花'))
    await nextTick()
    await flushPromises()
    expect(
      wrapper
        .findAll('[data-testid="mention-chip"]')
        .map((chip) => chip.attributes('data-agent-id')),
    ).toEqual(['leader-1', 'leader-2'])
  })

  it('uses the CoS store name and keeps mentions on thread replies and view messages', async () => {
    const cosStore = useCoSStore()
    cosStore.info = {
      agent: agent('cos-1', '幕僚长', 'cos'),
      config: {},
      prompt: '',
      skills: [],
      currentRoomId: 'room-cos',
      roomId: 'room-cos',
      unreadCount: 0,
    }
    const cosBubble = mount(MessageBubble, {
      props: { name: 'CoS', text: '收到 @幕僚长', mentions: ['cos-1'] },
    })
    expect(cosBubble.get('[data-testid="mention-chip"]').attributes('data-agent-id')).toBe('cos-1')

    const views = messageViews(
      [
        {
          id: 'm1',
          seq: 1,
          author: 'leader-1',
          authorName: '小周',
          authorKind: 'leader',
          kind: 'text',
          content: ['找 @小周'],
          data: {},
          mentions: ['leader-2'],
        },
      ],
      { leaderId: 'leader-1', leaderName: '小周' },
    )
    expect(views.top[0]?.mentions).toEqual(['leader-2'])

    seedAgents(agent('leader-1', '小周'), agent('leader-2', '阿花'))
    const thread = mount(MessageThread, {
      props: {
        replies: [
          {
            id: 'r1',
            name: '你',
            text: '@小周 看下',
            content: ['@小周 看下'],
            mentions: ['leader-1'],
          },
        ],
      },
    })
    expect(thread.get('[data-testid="mention-chip"]').attributes('data-agent-id')).toBe('leader-1')
  })
})
