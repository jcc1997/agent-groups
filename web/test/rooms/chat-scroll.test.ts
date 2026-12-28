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
    autoScroll: { type: Boolean, default: true },
  },
  setup(props, { expose }) {
    const scroll = useChatScroll({
      count: () => props.count,
      lastId: () => props.lastId,
      hasEarlier: () => props.hasEarlier,
      loadingEarlier: () => props.loadingEarlier,
      loadEarlier: () => props.loadEarlier?.(),
      autoScroll: () => props.autoScroll,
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

  it('stays pinned when the bottom content grows before the scroll event fires', async () => {
    const { wrapper, element, metrics, scrollTop } = setup({ count: 20, lastId: 'm20' })
    await nextTick()
    const pinned = metrics.scrollHeight - CLIENT_HEIGHT
    expect(scrollTop()).toBe(pinned)

    // New message arrives and is followed; then its image loads and raises the
    // content height before the browser delivers the scroll event.
    metrics.scrollHeight += 50
    await wrapper.setProps({ count: 21, lastId: 'm21' })
    await nextTick()
    metrics.scrollHeight += 141
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    await nextTick()

    expect(scrollTop()).toBe(metrics.scrollHeight - CLIENT_HEIGHT)
    expect(wrapper.find('[data-testid="new-pill"]').exists()).toBe(false)
    // The reader still follows later messages afterwards.
    metrics.scrollHeight += 50
    await wrapper.setProps({ count: 22, lastId: 'm22' })
    await nextTick()
    expect(scrollTop()).toBe(metrics.scrollHeight - CLIENT_HEIGHT)
  })

  it('leaves a hash-scrolled form alone while auto-scroll is off', async () => {
    const loadEarlier = vi.fn()
    const { wrapper, element, metrics, scrollTop } = setup({
      count: 6,
      lastId: 'm6',
      hasEarlier: true,
      loadEarlier,
    })
    await nextTick()
    expect(scrollTop()).toBe(100)

    await wrapper.setProps({ autoScroll: false })
    // Config content replaces the timeline: taller page, anchor scroll to the
    // model field. This must not look like "content grew while pinned".
    metrics.scrollHeight = 1000
    element.scrollTop = 200
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    await nextTick()
    expect(scrollTop()).toBe(200)

    // Scrolling near the top of the config form must not pull older chat pages.
    element.scrollTop = 0
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')
    expect(scrollTop()).toBe(0)
    expect(loadEarlier).not.toHaveBeenCalled()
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

  it('starts observing a scroller that renders after the composable mounts', async () => {
    const previous = globalThis.ResizeObserver
    const observers: { target?: Element }[] = []
    globalThis.ResizeObserver = class {
      target?: Element
      constructor(_cb: ResizeObserverCallback) {}
      observe(target: Element) {
        this.target = target
        observers.push(this)
      }
      unobserve() {}
      disconnect() {}
    } as unknown as typeof ResizeObserver
    try {
      const Late = defineComponent({
        props: { show: Boolean },
        setup(props) {
          const scroll = useChatScroll({
            count: () => 1,
            lastId: () => 'm1',
            hasEarlier: () => false,
            loadingEarlier: () => false,
            loadEarlier: () => {},
          })
          return () => (props.show ? h('div', { ref: scroll.el }) : null)
        },
      })
      const wrapper = mount(Late, { props: { show: false }, attachTo: document.body })
      await nextTick()
      expect(observers).toHaveLength(0)

      await wrapper.setProps({ show: true })
      await nextTick()
      const element = wrapper.get('div').element
      expect(observers.some((observer) => observer.target === element)).toBe(true)
      wrapper.unmount()
    } finally {
      globalThis.ResizeObserver = previous
    }
  })

  it('does not ask for earlier pages when history is exhausted', async () => {
    const loadEarlier = vi.fn()
    const { wrapper, element } = setup({ count: 20, lastId: 'm20', hasEarlier: false, loadEarlier })

    element.scrollTop = 0
    await wrapper.get('[data-testid="scroller"]').trigger('scroll')

    expect(loadEarlier).not.toHaveBeenCalled()
  })
})
