import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import Composer from '../../src/components/ui/Composer.vue'
import {
  IMAGE_LIMITS,
  formatBytes,
  prepareImage,
  totalImageBytes,
  validateImageFile,
} from '../../src/lib/imageAttachments'

function pngFile(content = 'tiny', name = 'tiny.png'): File {
  return new File([content], name, { type: 'image/png' })
}

describe('imageAttachments (chat image limits)', () => {
  it('accepts png/jpeg/webp and rejects other types', () => {
    expect(validateImageFile(pngFile())).toBeNull()
    expect(validateImageFile(new File(['x'], 'a.webp', { type: 'image/webp' }))).toBeNull()
    expect(validateImageFile(new File(['x'], 'a.txt', { type: 'text/plain' }))).toContain('不支持的图片格式')
  })

  it('rejects files above the raw size limit', () => {
    const big = new File([new Uint8Array(IMAGE_LIMITS.maxFileBytes + 1)], 'big.png', { type: 'image/png' })
    expect(validateImageFile(big)).toContain('太大')
  })

  it('reads a small file into a bounded data URL', async () => {
    const prepared = await prepareImage(pngFile())
    expect(prepared.error).toBeUndefined()
    expect(prepared.dataUrl?.startsWith('data:image/png;base64,')).toBe(true)

    const bad = await prepareImage(new File(['x'], 'a.txt', { type: 'text/plain' }))
    expect(bad.dataUrl).toBeUndefined()
    expect(bad.error).toContain('不支持的图片格式')
  })

  it('sums encoded sizes and formats them for the error copy', () => {
    expect(totalImageBytes(['abc', 'de'])).toBe(5)
    expect(formatBytes(2048)).toBe('2 KB')
    expect(formatBytes(2 * 1024 * 1024)).toBe('2.0 MB')
  })
})

describe('ui/Composer.vue image input', () => {
  it('attaches a pasted image as a data URL and sends it with the payload', async () => {
    const onSend = vi.fn()
    const wrapper = mount(Composer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend },
    })
    await wrapper.get('.composer-editor').trigger('paste', {
      clipboardData: { files: [pngFile()] },
    })
    await flushPromises()
    await vi.waitFor(() => expect(wrapper.findAll('.composer-attachment')).toHaveLength(1))
    expect(wrapper.get('.composer-attachment img').attributes('src')).toMatch(/^data:image\/png;base64,/)

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    expect(onSend).toHaveBeenCalledTimes(1)
    const payload = onSend.mock.calls[0]?.[0] as { images: string[]; text: string }
    expect(payload.images).toHaveLength(1)
    expect(payload.text).toBe('')
  })

  it('shows a clear error instead of silently dropping an unsupported file', async () => {
    const wrapper = mount(Composer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend: vi.fn() },
    })
    await wrapper.get('.composer-editor').trigger('paste', {
      clipboardData: { files: [new File(['x'], 'a.txt', { type: 'text/plain' })] },
    })
    await flushPromises()
    const error = wrapper.get('[data-testid="composer-image-error"]')
    expect(error.text()).toContain('不支持的图片格式')
    expect(wrapper.findAll('.composer-attachment')).toHaveLength(0)
  })
})
