import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import BossConversation from '../../src/components/BossConversation.vue'
import type { LeaderMessage } from '../../src/lib/leaderView'
import type { CoS } from '../../src/types'

/**
 * Boss ↔ CoS chat scrolling (req_20261217T140447_1219716b): the room
 * opens on the newest message, follows new ones only from the bottom, hints
 * instead of jumping while the boss reads older messages, and asks for an
 * earlier page when scrolled near the top.
 */
const cos: CoS = {
  id: 'sec_1',
  name: 'CoS',
  runtime: 'dsh',
  skills: [],
  status: 'idle',
  messages: [],
}

function message(seq: number): LeaderMessage {
  return { id: `m-${seq}`, from: 'cos', name: 'CoS', text: `message ${seq}`, seq }
}

function messages(count: number): LeaderMessage[] {
  return Array.from({ length: count }, (_, index) => message(index + 1))
}

const CLIENT_HEIGHT = 200

/** Deterministic scroll metrics for a jsdom element without layout. */
function mockScroll(element: HTMLElement, height: () => number) {
  let scrollTop = 0
  Object.defineProperty(element, 'clientHeight', { configurable: true, get: () => CLIENT_HEIGHT })
  Object.defineProperty(element, 'scrollHeight', { configurable: true, get: height })
  Object.defineProperty(element, 'scrollTop', {
    configurable: true,
    get: () => scrollTop,
    set: (value: number) => {
      scrollTop = Math.max(0, Math.min(value, height() - CLIENT_HEIGHT))
    },
  })
  return { scrollTop: () => scrollTop }
}

function setupBossConversation(extra: Record<string, unknown> = {}, count = 20) {
  let height = count * 50
  const wrapper = mount(BossConversation, {
    props: { cos, messages: messages(count), onSend: vi.fn(), ...extra },
    attachTo: document.body,
  })
  const element = wrapper.get('.cos-chat-body').element as HTMLElement
  const scroll = mockScroll(element, () => height)
  return {
    wrapper,
    element,
    scrollTop: scroll.scrollTop,
    grow: (by: number) => {
      height += by
    },
  }
}

describe('Boss conversation chat scrolling', () => {
  it('opens on the newest message', async () => {
    const { scrollTop } = setupBossConversation()
    await nextTick()
    expect(scrollTop()).toBe(20 * 50 - CLIENT_HEIGHT)
  })

  it('follows new messages while at the bottom', async () => {
    const { wrapper, scrollTop, grow } = setupBossConversation()
    await nextTick()

    grow(50)
    await wrapper.setProps({ messages: messages(21) })
    await nextTick()

    expect(scrollTop()).toBe(21 * 50 - CLIENT_HEIGHT)
    expect(wrapper.find('[data-testid="new-messages"]').exists()).toBe(false)
  })

  it('does not jump and shows a hint when a message arrives while reading', async () => {
    const { wrapper, element, scrollTop, grow } = setupBossConversation()
    await nextTick()

    element.scrollTop = 100
    await wrapper.get('.cos-chat-body').trigger('scroll')

    grow(50)
    await wrapper.setProps({ messages: messages(21) })
    await nextTick()

    expect(scrollTop()).toBe(100)
    expect(wrapper.get('[data-testid="new-messages"]').text()).toContain('1 条新消息')

    await wrapper.get('[data-testid="new-messages"]').trigger('click')
    expect(scrollTop()).toBe(21 * 50 - CLIENT_HEIGHT)
    expect(wrapper.find('[data-testid="new-messages"]').exists()).toBe(false)
  })

  it('asks for an earlier page near the top, once per page', async () => {
    const onLoadEarlier = vi.fn()
    const { wrapper, element } = setupBossConversation({ hasEarlier: true, onLoadEarlier })
    await nextTick()

    element.scrollTop = 0
    await wrapper.get('.cos-chat-body').trigger('scroll')
    expect(onLoadEarlier).toHaveBeenCalledTimes(1)

    await wrapper.setProps({ loadingEarlier: true })
    element.scrollTop = 0
    await wrapper.get('.cos-chat-body').trigger('scroll')
    expect(onLoadEarlier).toHaveBeenCalledTimes(1)
  })
})
