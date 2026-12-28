import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageImages from '../../src/components/ui/MessageImages.vue'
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

function legacyInline(marker: string): { url: string } {
  return { url: `data:image/png;base64,${marker}` }
}

function viewerImage(): HTMLImageElement | null {
  return document.body.querySelector<HTMLImageElement>('[data-testid="msg-image-viewer"] img')
}

function viewerButton(testId: string): HTMLButtonElement | null {
  return document.body.querySelector<HTMLButtonElement>(`[data-testid="${testId}"]`)
}

function viewerCount(): string | null {
  return document.body.querySelector('[data-testid="msg-image-viewer-count"]')?.textContent?.trim() ?? null
}

function fireLoad(target: HTMLElement, naturalWidth: number, naturalHeight: number): void {
  Object.defineProperty(target, 'naturalWidth', { configurable: true, value: naturalWidth })
  Object.defineProperty(target, 'naturalHeight', { configurable: true, value: naturalHeight })
  target.dispatchEvent(new Event('load'))
}

describe('chat image viewer gallery and thumbnail ratio', () => {
  it('opens a single image without navigation controls', async () => {
    const wrapper = mount(MessageImages, { props: { images: [legacyInline('ONE')] }, attachTo: document.body })
    await wrapper.get('[data-testid="msg-image"]').trigger('click')
    await nextTick()

    const viewer = document.body.querySelector('[data-testid="msg-image-viewer"]')
    expect(viewer).toBeTruthy()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,ONE')
    expect(viewerImage()?.getAttribute('alt')).toBe('附件图片大图')
    expect(viewerButton('msg-image-viewer-prev')).toBeNull()
    expect(viewerButton('msg-image-viewer-next')).toBeNull()
    expect(viewerCount()).toBeNull()
  })

  it('opens the clicked image and switches with prev/next buttons and arrow keys', async () => {
    const images = [legacyInline('ONE'), legacyInline('TWO'), legacyInline('THREE')]
    const wrapper = mount(MessageImages, { props: { images }, attachTo: document.body })
    const thumbs = wrapper.findAll('[data-testid="msg-image"]')
    expect(thumbs).toHaveLength(3)

    await thumbs[1]!.trigger('click')
    await nextTick()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,TWO')
    expect(viewerCount()).toBe('2 / 3')
    expect(viewerImage()?.getAttribute('alt')).toBe('附件图片大图（2/3）')
    expect(viewerButton('msg-image-viewer-prev')?.disabled).toBe(false)
    expect(viewerButton('msg-image-viewer-next')?.disabled).toBe(false)

    viewerButton('msg-image-viewer-prev')!.click()
    await nextTick()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,ONE')
    expect(viewerCount()).toBe('1 / 3')
    expect(viewerImage()?.getAttribute('alt')).toBe('附件图片大图（1/3）')
    expect(viewerButton('msg-image-viewer-prev')?.disabled).toBe(true)
    expect(viewerButton('msg-image-viewer-next')?.disabled).toBe(false)

    // First image boundary: ArrowLeft does not wrap around.
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft' }))
    await nextTick()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,ONE')

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
    await nextTick()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,TWO')

    viewerButton('msg-image-viewer-next')!.click()
    await nextTick()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,THREE')
    expect(viewerCount()).toBe('3 / 3')
    expect(viewerButton('msg-image-viewer-prev')?.disabled).toBe(false)
    expect(viewerButton('msg-image-viewer-next')?.disabled).toBe(true)

    // Last image boundary: ArrowRight does not wrap around.
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
    await nextTick()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,THREE')
  })

  it('resets the viewer to the clicked image after closing with Escape', async () => {
    const images = [legacyInline('ONE'), legacyInline('TWO')]
    const wrapper = mount(MessageImages, { props: { images }, attachTo: document.body })
    const thumbs = wrapper.findAll('[data-testid="msg-image"]')

    await thumbs[0]!.trigger('click')
    await nextTick()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight' }))
    await nextTick()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,TWO')

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(document.body.querySelector('[data-testid="msg-image-viewer"]')).toBeNull()

    await thumbs[0]!.trigger('click')
    await nextTick()
    expect(viewerImage()?.getAttribute('src')).toBe('data:image/png;base64,ONE')
    expect(viewerCount()).toBe('1 / 2')
  })

  it('reserves placeholder space and applies the natural aspect ratio after load', async () => {
    const wrapper = mount(MessageImages, { props: { images: [legacyInline('LANDSCAPE')] }, attachTo: document.body })
    const button = wrapper.get('[data-testid="msg-image"]')
    expect(button.attributes('style')).toContain('aspect-ratio: 4 / 3')
    expect(button.attributes('style')).toContain('width: 96px')
    expect(button.get('img').classes()).not.toContain('msg-image-thumb-loaded')

    fireLoad(button.get('img').element as HTMLImageElement, 800, 400)
    await nextTick()
    expect(button.attributes('style')).toContain('aspect-ratio: 800 / 400')
    expect(button.attributes('style')).toContain('width: 220px')
    expect(button.get('img').classes()).toContain('msg-image-thumb-loaded')
  })

  it('caps tall thumbnails by height while preserving their aspect ratio', async () => {
    const wrapper = mount(MessageImages, { props: { images: [legacyInline('PORTRAIT')] }, attachTo: document.body })
    const button = wrapper.get('[data-testid="msg-image"]')

    fireLoad(button.get('img').element as HTMLImageElement, 400, 800)
    await nextTick()
    expect(button.attributes('style')).toContain('aspect-ratio: 400 / 800')
    expect(button.attributes('style')).toContain('width: 90px')
  })
})

  it('moves focus into the viewer and restores it to the thumbnail on close', async () => {
    const images = [legacyInline('ONE'), legacyInline('TWO')]
    const wrapper = mount(MessageImages, { props: { images }, attachTo: document.body })
    const thumb = wrapper.get('[data-testid="msg-image"]')
    ;(thumb.element as HTMLElement).focus()
    await thumb.trigger('click')
    await flushPromises()
    await nextTick()

    const viewer = document.body.querySelector('[data-testid="msg-image-viewer"]')
    expect(viewer?.contains(document.activeElement)).toBe(true)
    expect(viewer?.getAttribute('role')).toBe('dialog')
    expect(viewer?.getAttribute('aria-modal')).toBe('true')

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    await nextTick()
    expect(document.body.querySelector('[data-testid="msg-image-viewer"]')).toBeNull()
    expect(document.activeElement).toBe(thumb.element)
  })
})
