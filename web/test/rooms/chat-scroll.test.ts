import { defineComponent, h, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { useChatScroll } from '../../src/composables/useChatScroll'

/**
 * Chat scroll behaviour (req_20261217T140447_1219716b): open at the bottom,
 * follow only when already there, hint instead of jumping while reading, keep
 * the reading position when an earlier page is prepended, and ask for earlier
 * pages near the top.
 */
const Harness = defineComponent({
  props: {
    count: { type: Number, required: true },
    lastId: { type: String, default: undefined },
    hasEarlier: Boolean,
    loadingEarlier: Boolean,
    loadEarlier: Function,
  },
  setup(props, { expose }) {
    const scroll = useChatScroll({
      count: () => props.count,
      lastId: () => props.lastId,
      hasEarlier: () => props.hasEarlier,
      loadingEarlier: () => props.loadingEarlier,
      loadEarlier: () => props.loadEarlier?.(),
    })
    expose({ scroll })
    return () =>
      h('div', { ref: scroll.el, onScroll: scroll.onScroll, 'data-testid': 'scroller' }, [
        scroll.hasNewMessages.value
          ? h('button', { 'data-testid': 'new-pill', onClick: scroll.scrollToBottom }, '有新消息')
          : null,
      ])
  },
})

const CLIENT_HEIGHT = 200

/** Mount the harness and give the scroller deterministic jsdom metrics. */
function setup(initial: { count: number; lastId?: string; hasEarlier?: boolean; loadingEarlier?: boolean; loadEarlier?: () => void }) {
  const wrapper = mount(Harness, {
    props: { hasEarlier: false, loadingEarlier: false, ...initial },
    attachTo: document.body,
  })
  const element = wrapper.get('[data-testid="scroller"]').element as HTMLElement
  const metrics = { scrollHeight: initial.count * 50 }
  let scrollTop = 0
  Object.defineProperty(element, 'clientHeight', { configurable: true, get: () => CLIENT_HEIGHT })
  Object.defineProperty(element, 'scrollHeight', { configurable: true, get: () => metrics.scrollHeight })
  Object.defineProperty(element, 'scrollTop', {
    configurable: true,
    get: () => scrollTop,
    set: (value: number) => {
      scrollTop = Math.max(0, Math.min(value, metrics.scrollHeight - CLIENT_HEIGHT))
    },
  })
  const scroll = (wrapper.vm as unknown as { scroll: ReturnType<typeof useChatScroll> }).scroll
  scroll.resetToBottom()
  return { wrapper, element, metrics, scroll, scrollTop: () => scrollTop, scrollApi: scroll }
}

describe('useChatScroll', () => {
  it('lands on the newest message when a room opens', async () => {
    const { scrollTop, metrics } = setup({ count: 20, lastId: 'm20' })
    await nextTick()
    expect(scrollTop()).toBe(metrics.scrollHeight - CLIENT_HEIGHT)
  })

  it('follows new messages while the reader is at the bottom', async () => {
    const { wrapper, metrics, scrollTop } = setup({ count: 20, lastId: 'm20' })
    await nextTick()

    metrics.scrollHeight += 50
    await wrapper.setProps({ count: 21, lastId: 'm21' })
    await nextTick()

    expect(scrollTop()).toBe(metrics.scrollHeight - CLIENT_HEIGHT)
    expect(wrapper.find('[data-testid="new-pill"]').exists()).toBe(false)
  })

  it('does not jump and shows the hint when a message arrives while reading older history', async () => {
    const { wrapper, element, metrics, scrollTop } = setup({ count: 20, lastId: 'm20' })
    await nextTick()

    element.scrollTop = 300
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    expect(scrollTop()).toBe(300)

    metrics.scrollHeight += 50
    await wrapper.setProps({ count: 21, lastId: 'm21' })
    await nextTick()

    // The viewport stays where the reader put it; the pill carries the news.
    expect(scrollTop()).toBe(300)
    expect(wrapper.get('[data-testid="new-pill"]').text()).toContain('有新消息')

    await wrapper.get('[data-testid="new-pill"]').trigger('click')
    expect(scrollTop()).toBe(metrics.scrollHeight - CLIENT_HEIGHT)
    expect(wrapper.find('[data-testid="new-pill"]').exists()).toBe(false)
  })

  it('keeps the reading position when an earlier page is prepended', async () => {
    const { wrapper, element, metrics, scrollTop } = setup({ count: 20, lastId: 'm20' })
    await nextTick()

    element.scrollTop = 300
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    const distance = metrics.scrollHeight - scrollTop()

    metrics.scrollHeight += 500 // ten earlier messages above the window
    await wrapper.setProps({ count: 30 }) // same newest message: a prepend
    await nextTick()

    expect(metrics.scrollHeight - scrollTop()).toBe(distance)
    expect(wrapper.find('[data-testid="new-pill"]').exists()).toBe(false)
  })

  it('asks for one earlier page near the top, never twice while loading', async () => {
    const loadEarlier = vi.fn()
    const { wrapper, element, scrollApi } = setup({ count: 20, lastId: 'm20', hasEarlier: true, loadEarlier })

    element.scrollTop = 0
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    expect(loadEarlier).toHaveBeenCalledTimes(1)

    await wrapper.setProps({ loadingEarlier: true })
    element.scrollTop = 0
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    expect(loadEarlier).toHaveBeenCalledTimes(1)
    expect(scrollApi.hasNewMessages.value).toBe(false)
  })

  it('does not ask for earlier pages when history is exhausted', async () => {
    const loadEarlier = vi.fn()
    const { wrapper, element } = setup({ count: 20, lastId: 'm20', hasEarlier: false, loadEarlier })

    element.scrollTop = 0
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')

    expect(loadEarlier).not.toHaveBeenCalled()
  })
})
