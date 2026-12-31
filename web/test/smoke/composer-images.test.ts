import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { IMAGE_LIMITS } from '../../src/api/images'
import Composer from '../../src/components/ui/Composer.vue'
import type { ComposerPayload } from '../../src/types'

function imageFile(name = 'shot.png', type = 'image/png', size = 3): File {
  return new File([new Uint8Array(size)], name, { type })
}

type ComposerVm = { addFiles: (files: File[]) => void }

function mountComposer(
  options: { modelValue?: string; onSend?: (payload: ComposerPayload) => unknown } = {},
): { wrapper: VueWrapper; onSend: ReturnType<typeof vi.fn> } {
  const onSend = vi.fn(options.onSend ?? (() => null))
  const wrapper = mount(Composer, {
    props: {
      modelValue: options.modelValue ?? '',
      allowImages: true,
      onUpdate: vi.fn(),
      onSend,
    },
  })
  return { wrapper, onSend }
}

function addFiles(wrapper: VueWrapper, files: File[]): void {
  ;(wrapper.vm as unknown as ComposerVm).addFiles(files)
}

describe('Composer image attachments', () => {
  it('attaches a valid image and sends the file to onSend', async () => {
    const { wrapper, onSend } = mountComposer({ modelValue: 'hello' })
    const file = imageFile()
    addFiles(wrapper, [file])
    await flushPromises()

    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(onSend).toHaveBeenCalledTimes(1)
    const payload = onSend.mock.calls[0]![0] as ComposerPayload
    expect(payload.images).toHaveLength(1)
    expect(payload.images[0]!.name).toBe(file.name)
    // A successful send (null) clears the attachment tray.
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)
  })

  it('shows type and size errors and keeps send disabled for invalid-only attachments', async () => {
    const { wrapper } = mountComposer()
    addFiles(wrapper, [
      imageFile('notes.txt', 'text/plain'),
      { name: 'huge.png', type: 'image/png', size: IMAGE_LIMITS.maxFileBytes + 1 } as File,
    ])
    await flushPromises()

    const errors = wrapper.findAll('[data-testid="composer-attachment-error"]').map((item) => item.text())
    expect(errors.some((text) => text.includes('不支持的图片格式'))).toBe(true)
    expect(errors.some((text) => text.includes('太大'))).toBe(true)
    expect(wrapper.get('[data-testid="chat-send"]').attributes('disabled')).toBeDefined()
  })

  it('keeps the attachment when the send fails', async () => {
    const { wrapper } = mountComposer({ modelValue: 'hi', onSend: () => '图片上传失败：网络错误' })
    addFiles(wrapper, [imageFile()])
    await flushPromises()

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
  })

  it('caps one message at the configured image count', async () => {
    const { wrapper } = mountComposer()
    addFiles(
      wrapper,
      Array.from({ length: IMAGE_LIMITS.maxPerMessage + 1 }, (_, index) => imageFile(`shot-${index}.png`)),
    )
    await flushPromises()

    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(IMAGE_LIMITS.maxPerMessage)
    expect(wrapper.get('[data-testid="composer-error"]').text()).toContain('最多')
  })

  it('accepts images pasted into the editor', async () => {
    const { wrapper } = mountComposer()
    const file = imageFile('pasted.png')
    await wrapper.get('[data-testid="chat-composer"]').trigger('paste', {
      clipboardData: { files: [file], getData: () => '' },
    })
    await flushPromises()

    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
  })

  it('accepts images dropped on the composer box', async () => {
    const { wrapper } = mountComposer()
    await wrapper.get('.composer-box').trigger('drop', {
      dataTransfer: { files: [imageFile('dropped.png')] },
    })
    await flushPromises()

    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(1)
  })

  it('removes an attachment without sending', async () => {
    const { wrapper, onSend } = mountComposer({ modelValue: 'keep text' })
    addFiles(wrapper, [imageFile()])
    await flushPromises()

    await wrapper.get('[data-testid="composer-attachment-remove"]').trigger('click')
    expect(wrapper.findAll('[data-testid="composer-attachment"]')).toHaveLength(0)
    expect(onSend).not.toHaveBeenCalled()
  })

  it('centers the remove cross in its round button (198)', async () => {
    const { wrapper } = mountComposer()
    addFiles(wrapper, [imageFile()])
    await flushPromises()

    const remove = wrapper.get('[data-testid="composer-attachment-remove"]')
    expect(remove.attributes('type')).toBe('button')
    expect(remove.attributes('aria-label')).toBe('移除图片')
    // SVG cross (not a text glyph) so the mark is geometrically centered.
    const icon = remove.get('svg')
    expect(icon.attributes('aria-hidden')).toBe('true')
    expect(icon.attributes('viewBox')).toBe('0 0 12 12')
    expect(icon.findAll('path, line').length).toBeGreaterThan(0)
    expect(remove.findAll('svg').length).toBe(1)

    const css = readFileSync(resolve(process.cwd(), 'src/styles/composer.css'), 'utf8')
    const buttonRule = /\.composer-attachment button\s*\{([^}]*)\}/.exec(css)?.[1] ?? ''
    expect(buttonRule).toMatch(/display:\s*(inline-)?flex/)
    expect(buttonRule).toMatch(/align-items:\s*center/)
    expect(buttonRule).toMatch(/justify-content:\s*center/)
    expect(buttonRule).toMatch(/width:\s*18px/)
    expect(buttonRule).toMatch(/height:\s*18px/)
    expect(buttonRule).toMatch(/padding:\s*0/)
    expect(buttonRule).toMatch(/border-radius:\s*var\(--radius-circle\)/)
    expect(buttonRule).toMatch(/line-height:\s*var\(--line-height-1\)/)
    const iconRule = /\.composer-attachment button svg\s*\{([^}]*)\}/.exec(css)?.[1] ?? ''
    expect(iconRule).toMatch(/display:\s*block/)
    expect(css).toMatch(/\.composer-attachment button:hover[^{]*\{[^}]*background:/)
  })
})
