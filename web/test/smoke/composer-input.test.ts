import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import UiComposer from '../../src/components/ui/Composer.vue'
import { createTokenElement, readTokens } from '../../src/lib/composerTokens'

/** jsdom does not implement innerText; define it like a real contenteditable. */
function setEditorValue(element: HTMLElement, html: string, text: string): void {
  element.innerHTML = html
  Object.defineProperty(element, 'innerText', {
    configurable: true,
    get: () => text,
  })
}

function pasteEvent(text: string): Event {
  const event = new Event('paste', { bubbles: true, cancelable: true })
  Object.defineProperty(event, 'clipboardData', {
    value: {
      files: [],
      items: [],
      getData: (type: string) => (type === 'text/plain' ? text : ''),
    },
  })
  return event
}

function selectEnd(element: HTMLElement): void {
  const range = document.createRange()
  range.selectNodeContents(element)
  range.collapse(false)
  const selection = window.getSelection()
  selection?.removeAllRanges()
  selection?.addRange(range)
}

describe('ui/Composer (plain-text multiline input)', () => {
  it('leaves Shift+Enter to the browser and sends on Enter', async () => {
    const onUpdate = vi.fn()
    const onSend = vi.fn()
    const wrapper = mount(UiComposer, { props: { modelValue: '一行', onUpdate, onSend } })
    const editor = wrapper.get('[data-testid="chat-composer"]')

    await editor.trigger('keydown', { key: 'Enter', shiftKey: true })
    expect(onSend).not.toHaveBeenCalled()

    await editor.trigger('keydown', { key: 'Enter' })
    expect(onSend).toHaveBeenCalledTimes(1)
  })

  it('submits internal line breaks as plain text', async () => {
    const onUpdate = vi.fn()
    const onSend = vi.fn()
    const wrapper = mount(UiComposer, { props: { modelValue: '', onUpdate, onSend } })
    const editor = wrapper.get('[data-testid="chat-composer"]')
    setEditorValue(editor.element as HTMLElement, '第一行<br>第二行', '第一行\n第二行')
    await wrapper.setProps({ modelValue: '第一行<br>第二行' })

    await wrapper.get('[data-testid="chat-send"]').trigger('click')

    expect(onSend).toHaveBeenCalledTimes(1)
    expect(onSend.mock.calls[0]?.[0]).toMatchObject({
      html: '第一行<br>第二行',
      text: '第一行\n第二行',
    })
  })

  it('drops the trailing line break a contenteditable leaves behind', async () => {
    const onSend = vi.fn()
    const wrapper = mount(UiComposer, {
      props: { modelValue: 'a<br>b', onUpdate: vi.fn(), onSend },
    })
    const editor = wrapper.get('[data-testid="chat-composer"]')
    setEditorValue(editor.element as HTMLElement, 'a<br>b<br>', 'a\nb\n')

    await wrapper.get('[data-testid="chat-send"]').trigger('click')

    expect(onSend.mock.calls[0]?.[0]).toMatchObject({ text: 'a\nb' })
  })

  it('does not send while an IME composition Enter is in progress', async () => {
    const onUpdate = vi.fn()
    const onSend = vi.fn()
    const wrapper = mount(UiComposer, { props: { modelValue: '你好', onUpdate, onSend } })
    const editor = wrapper.get('[data-testid="chat-composer"]')

    await editor.trigger('keydown', { key: 'Enter', isComposing: true })
    expect(onSend).not.toHaveBeenCalled()

    await editor.trigger('keydown', { key: 'Enter' })
    expect(onSend).toHaveBeenCalledTimes(1)
  })

  it('pastes plain text instead of the clipboard HTML', async () => {
    const onUpdate = vi.fn()
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', onUpdate, onSend: vi.fn() },
      attachTo: document.body,
    })
    const element = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    element.innerHTML = ''
    selectEnd(element)

    element.dispatchEvent(pasteEvent('**pasted** <b>rich</b>'))

    expect(element.innerHTML).not.toContain('<strong>')
    expect(element.innerHTML).not.toContain('<b>')
    expect(element.textContent).toBe('**pasted** <b>rich</b>')
    expect(onUpdate).toHaveBeenCalledWith('**pasted** &lt;b&gt;rich&lt;/b&gt;')
  })
})

describe('composer skill token tag (071)', () => {
  it('renders skill tokens as "skill: <id>" while keeping the skill id payload', () => {
    const skill = createTokenElement({ type: 'skill', id: 'chat-requirements', label: 'chat-requirements' })
    expect(skill.textContent?.trim()).toBe('skill: chat-requirements')
    expect(skill.textContent).not.toContain('/chat-requirements')
    expect(skill.dataset.tokenType).toBe('skill')
    expect(skill.dataset.tokenId).toBe('chat-requirements')
    const host = document.createElement('div')
    host.appendChild(skill)
    host.appendChild(createTokenElement({ type: 'mention', id: 'a1', label: '小周' }))
    expect(readTokens(host)).toEqual([
      { type: 'skill', id: 'chat-requirements', label: 'chat-requirements' },
      { type: 'mention', id: 'a1', label: '小周' },
    ])
    expect(createTokenElement({ type: 'mention', id: 'a1', label: '小周' }).textContent?.trim()).toBe('@小周')
  })
})

describe('ui/Composer borderless variant', () => {
  it('keeps the default bordered composer unless borderless is passed', () => {
    const onUpdate = vi.fn()
    const onSend = vi.fn()
    const normal = mount(UiComposer, { props: { modelValue: '', onUpdate, onSend } })
    expect(normal.get('.ui-composer').classes()).toContain('composer')
    expect(normal.get('.ui-composer').classes()).not.toContain('composer--borderless')

    const borderless = mount(UiComposer, { props: { modelValue: '', onUpdate, onSend, borderless: true } })
    expect(borderless.get('.ui-composer').classes()).toContain('composer--borderless')
    // The box keeps its layout/padding for height alignment; only its border is dropped.
    expect(borderless.get('.composer-box').exists()).toBe(true)
    expect(borderless.get('[data-testid="chat-composer"]').exists()).toBe(true)
    expect(borderless.get('[data-testid="chat-send"]').exists()).toBe(true)
  })
})
