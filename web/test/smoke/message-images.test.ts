import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageImages from '../../src/components/ui/MessageImages.vue'
import { normalizeMessage } from '../../src/api/rooms'
import { messageViews } from '../../src/lib/leaderView'

const IMG = 'data:image/png;base64,iVBORw0KGgo='

describe('MessageImages.vue (thumbnails + large preview)', () => {
  it('renders each image and opens/closes the large preview', async () => {
    const wrapper = mount(MessageImages, { props: { images: [IMG, `${IMG}AA`] } })
    const thumbs = wrapper.findAll('[data-testid="msg-image"]')
    expect(thumbs).toHaveLength(2)
    expect(document.querySelector('[data-testid="msg-image-viewer"]')).toBeNull()

    await thumbs[0]?.trigger('click')
    const viewer = document.querySelector<HTMLElement>('[data-testid="msg-image-viewer"]')
    expect(viewer).not.toBeNull()
    expect(viewer?.querySelector('img')?.getAttribute('src')).toBe(IMG)

    viewer?.click()
    await wrapper.vm.$nextTick()
    expect(document.querySelector('[data-testid="msg-image-viewer"]')).toBeNull()
  })
})

describe('image messages (data → view → render)', () => {
  it('normalizes data.images onto the message and keeps them in data for retry', () => {
    const message = normalizeMessage({
      id: 'msg_1',
      seq: 3,
      author: 'boss',
      authorKind: 'boss',
      kind: 'text',
      text: '',
      data: { images: [IMG], note: 'caption' },
    })
    expect(message.images).toEqual([IMG])
    expect(message.data).toEqual({ images: [IMG], note: 'caption' })
  })

  it('passes images through the leader view adapter into MessageBubble', async () => {
    const raw = normalizeMessage({
      id: 'msg_1',
      seq: 3,
      author: 'boss',
      authorKind: 'boss',
      kind: 'text',
      text: '看图',
      data: { images: [IMG] },
    })
    const views = messageViews([raw], { leaderId: 'ag_1', leaderName: 'Leader' })
    expect(views.top[0]?.images).toEqual([IMG])

    const wrapper = mount(MessageBubble, {
      props: { name: '你', text: views.top[0]?.text ?? '', images: views.top[0]?.images },
    })
    expect(wrapper.findAll('[data-testid="msg-image"]')).toHaveLength(1)
  })

  it('image-only message skips the empty text bubble and its gap', () => {
    const wrapper = mount(MessageBubble, {
      props: { name: '你', text: '', images: [IMG], tone: 'boss' },
    })
    expect(wrapper.find('.msg-text').exists()).toBe(false)
    expect(wrapper.classes()).toContain('images-only')
    expect(wrapper.findAll('[data-testid="msg-image"]')).toHaveLength(1)
  })

  it('text + image keeps the text bubble', () => {
    const wrapper = mount(MessageBubble, { props: { name: '你', text: '看图', images: [IMG] } })
    expect(wrapper.find('.msg-text').text()).toBe('看图')
    expect(wrapper.classes()).not.toContain('images-only')
  })
})
