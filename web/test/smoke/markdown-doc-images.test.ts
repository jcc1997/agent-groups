import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import MarkdownView from '../../src/components/ui/MarkdownView.vue'
import { clearChatImageCache } from '../../src/lib/chatImages'
import { isLocalImagePath, renderMarkdown } from '../../src/lib/markdown'

function parse(html: string): Document {
  return new DOMParser().parseFromString(html, 'text/html')
}

function pngResponse(): Response {
  return {
    ok: true,
    status: 200,
    text: async () => '',
    blob: async () => new Blob(['png'], { type: 'image/png' }),
  } as unknown as Response
}

describe('renderMarkdown document images', () => {
  it('defers Hub pool images to an authenticated fetch without an initial src', () => {
    const doc = parse(renderMarkdown('![验收截图](/api/v1/images/img_1)', { poolImages: true }))
    const img = doc.querySelector('img')
    expect(img).not.toBeNull()
    expect(img!.hasAttribute('src')).toBe(false)
    expect(img!.getAttribute('data-md-pool-src')).toBe('/api/v1/images/img_1')
    expect(img!.getAttribute('alt')).toBe('验收截图')
    expect(img!.classList.contains('md-image-pool')).toBe(true)
  })

  it('treats same-origin absolute pool URLs as pool images and leaves external images alone', () => {
    const same = parse(renderMarkdown('![a](http://localhost/api/v1/images/img_2)', { poolImages: true }))
    expect(same.querySelector('img')!.getAttribute('data-md-pool-src')).toBe('http://localhost/api/v1/images/img_2')
    expect(same.querySelector('img')!.hasAttribute('src')).toBe(false)

    const cross = parse(renderMarkdown('![a](https://cdn.example/x.png)', { poolImages: true }))
    expect(cross.querySelector('img')!.getAttribute('src')).toBe('https://cdn.example/x.png')
    expect(cross.querySelector('img')!.hasAttribute('data-md-pool-src')).toBe(false)
  })

  it('never renders local filesystem paths or protocol-relative URLs as images, keeping alt text', () => {
    const sources = [
      '![本机截图](/Users/me/.dev/evidence/shot.png)',
      '![本机截图](file:///Users/me/shot.png)',
      '![本机截图](//host/shot.png)',
    ]
    for (const source of sources) {
      const doc = parse(renderMarkdown(source, { poolImages: true }))
      expect(doc.querySelector('img')).toBeNull()
      expect(doc.body.textContent).toContain('本机截图')
    }
    expect(isLocalImagePath('/Users/me/shot.png')).toBe(true)
    expect(isLocalImagePath('/api/v1/images/img_1')).toBe(false)
  })

  it('keeps chat markdown image rendering unchanged unless document images are enabled', () => {
    expect(renderMarkdown('![var](/api/v1/images/img_1)')).toContain(
      '<img src="/api/v1/images/img_1" alt="var">',
    )
  })
})

describe('MarkdownView document images', () => {
  beforeEach(() => {
    clearChatImageCache()
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: vi.fn(() => 'blob:doc-1'),
    })
  })

  afterEach(() => {
    clearChatImageCache()
    delete (URL as unknown as Record<string, unknown>).createObjectURL
  })

  it('fetches Hub images through the authenticated client and opens a lightbox on click', async () => {
    const fetchMock = vi.fn().mockResolvedValue(pngResponse())
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(MarkdownView, {
      attachTo: document.body,
      props: { source: '![验收截图](/api/v1/images/img_1)', documentImages: true },
    })
    await flushPromises()
    const img = wrapper.get('img.md-image')
    expect(img.attributes('src')).toBe('blob:doc-1')
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/images/img_1', expect.objectContaining({ method: 'GET' }))

    await img.trigger('click')
    const lightbox = document.body.querySelector('[data-testid="md-image-lightbox"]')
    expect(lightbox).toBeTruthy()
    expect(lightbox?.querySelector('img')?.getAttribute('src')).toBe('blob:doc-1')

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(document.body.querySelector('[data-testid="md-image-lightbox"]')).toBeNull()
    wrapper.unmount()
  })

  it('shows the alt text when an image fails to load', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('offline')))
    const wrapper = mount(MarkdownView, {
      attachTo: document.body,
      props: { source: '![断链截图](/api/v1/images/img_2)', documentImages: true },
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="md-image-error"]').text()).toBe('断链截图')
    expect(wrapper.find('img').exists()).toBe(false)
    wrapper.unmount()
  })

  it('never requests local paths and does not render them as images', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(MarkdownView, {
      props: {
        source: '![本机截图](/Users/me/.dev/evidence/shot.png)\n\n![file](file:///Users/me/shot.png)',
        documentImages: true,
      },
    })
    await flushPromises()
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.text()).toContain('本机截图')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('keeps chat markdown images untouched when documentImages is not set', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(MarkdownView, { props: { source: '![var](/api/v1/images/img_3)' } })
    await flushPromises()
    expect(wrapper.get('img').attributes('src')).toBe('/api/v1/images/img_3')
    expect(fetchMock).not.toHaveBeenCalled()
  })
})
