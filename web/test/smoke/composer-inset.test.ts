import { mount } from '@vue/test-utils'
import { computed, defineComponent, nextTick, type PropType } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useComposerInset } from '../../src/composables/useComposerInset'

class FakeResizeObserver {
  static instances: FakeResizeObserver[] = []
  callback: ResizeObserverCallback
  observed: Element[] = []
  constructor(callback: ResizeObserverCallback) {
    this.callback = callback
    FakeResizeObserver.instances.push(this)
  }
  observe(element: Element) {
    this.observed.push(element)
  }
  unobserve() {}
  disconnect() {
    this.observed = []
  }
  trigger() {
    this.callback([], this as unknown as ResizeObserver)
  }
}

const Harness = defineComponent({
  props: { element: { type: Object as PropType<HTMLElement | null>, default: null } },
  setup(props) {
    const target = computed(() => props.element)
    const { composerHeight, insetStyle } = useComposerInset(target)
    return { composerHeight, insetStyle }
  },
  template: `<div data-testid="host" :style="insetStyle"><span data-testid="height">{{ composerHeight }}</span></div>`,
})

function fakeElement(height: number) {
  const element = document.createElement('div')
  let current = height
  element.getBoundingClientRect = () =>
    ({
      width: 390,
      height: current,
      top: 0,
      left: 0,
      right: 390,
      bottom: current,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    }) as DOMRect
  return {
    element,
    setHeight(next: number) {
      current = next
    },
  }
}

beforeEach(() => {
  FakeResizeObserver.instances = []
})

describe('useComposerInset', () => {
  it('tracks the measured composer height and clears it when the composer unmounts', async () => {
    vi.stubGlobal('ResizeObserver', FakeResizeObserver)
    const { element, setHeight } = fakeElement(72.2)
    const wrapper = mount(Harness, { props: { element } })
    await nextTick()

    // Rounded up so the reserved space can never be 1px short.
    expect(wrapper.get('[data-testid="height"]').text()).toBe('73')
    expect(wrapper.get('[data-testid="host"]').attributes('style')).toContain('--mobile-composer-h: 73px')

    setHeight(148)
    FakeResizeObserver.instances.at(-1)?.trigger()
    await nextTick()
    expect(wrapper.get('[data-testid="height"]').text()).toBe('148')
    expect(wrapper.get('[data-testid="host"]').attributes('style')).toContain('--mobile-composer-h: 148px')

    await wrapper.setProps({ element: null })
    await nextTick()
    expect(wrapper.get('[data-testid="height"]').text()).toBe('0')
    expect(wrapper.get('[data-testid="host"]').attributes('style')).toBeUndefined()
  })

  it('falls back to window resize when ResizeObserver is unavailable', async () => {
    vi.stubGlobal('ResizeObserver', undefined)
    const { element, setHeight } = fakeElement(60)
    const wrapper = mount(Harness, { props: { element } })
    await nextTick()
    expect(wrapper.get('[data-testid="height"]').text()).toBe('60')

    setHeight(96)
    window.dispatchEvent(new Event('resize'))
    await nextTick()
    expect(wrapper.get('[data-testid="height"]').text()).toBe('96')
  })
})
