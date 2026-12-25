import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageThread from '../../src/components/ui/MessageThread.vue'
import { clearChatImageCache } from '../../src/lib/chatImages'
import { messageViews } from '../../src/lib/leaderView'

function response(blob = new Blob(['png'], { type: 'image/png' })): Response {
  return {
    ok: true,
    status: 200,
    text: async () => '',
    blob: async () => blob,
  } as unknown as Response
}

describe('chat message images', () => {
  beforeEach(() => {
    clearChatImageCache()
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: vi.fn(() => 'blob:pooled-1'),
    })
  })
  afterEach(() => {
    clearChatImageCache()
    delete (URL as unknown as Record<string, unknown>).createObjectURL
  })

  it('renders legacy inline data URLs directly', () => {
    const legacy = 'data:image/png;base64,AAAA'
    const wrapper = mount(MessageBubble, {
      props: { name: 'leader', text: '', images: [{ url: legacy }] },
    })
    const img = wrapper.get('[data-testid="msg-image"] img')
    expect(img.attributes('src')).toBe(legacy)
  })

  it('fetches a pool reference and opens the large view', async () => {
    const fetchMock = vi.fn().mockResolvedValue(response())
    vi.stubGlobal('fetch', fetchMock)

    const wrapper = mount(MessageBubble, {
      props: {
        name: 'leader',
        text: '',
        images: [{ id: 'img-1', url: '/api/v1/images/img-1' }],
      },
    })
    await flushPromises()

    const button = wrapper.get('[data-testid="msg-image"]')
    expect(button.get('img').attributes('src')).toBe('blob:pooled-1')
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/images/img-1', expect.anything())

    await button.trigger('click')
    const viewer = document.body.querySelector('[data-testid="msg-image-viewer"]')
    expect(viewer).toBeTruthy()
    expect(viewer?.querySelector('img')?.getAttribute('src')).toBe('blob:pooled-1')

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(document.body.querySelector('[data-testid="msg-image-viewer"]')).toBeNull()
  })

  it('shows a failure placeholder instead of a broken image', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')))
    const wrapper = mount(MessageBubble, {
      props: { name: 'leader', text: '', images: [{ id: 'img-2', url: '/api/v1/images/img-2' }] },
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="msg-image-error"]').text()).toBe('图片加载失败')
    expect(wrapper.find('[data-testid="msg-image"]').exists()).toBe(false)
  })

  it('renders images in thread replies too', () => {
    const legacy = 'data:image/png;base64,BBBB'
    const wrapper = mount(MessageThread, {
      props: {
        replies: [{ id: 'r1', name: 'leader', text: 'see', images: [{ url: legacy }] }],
      },
    })
    expect(wrapper.get('[data-testid="msg-image"] img').attributes('src')).toBe(legacy)
  })

  it('renders no image block when a message has none', () => {
    const wrapper = mount(MessageBubble, { props: { name: 'leader', text: 'hi' } })
    expect(wrapper.find('[data-testid="msg-images"]').exists()).toBe(false)
  })

  it('maps API message images into the leader view model', () => {
    const { top } = messageViews(
      [
        {
          id: 'm1',
          seq: 1,
          author: 'leader-1',
          kind: 'text',
          content: [],
          data: {},
          images: [{ id: 'img-1', url: '/api/v1/images/img-1' }],
        },
      ],
      { leaderId: 'leader-1', leaderName: 'Leader' },
    )
    expect(top[0]?.images).toEqual([{ id: 'img-1', url: '/api/v1/images/img-1' }])
  })
})
