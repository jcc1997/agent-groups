import { flushPromises, mount } from '@vue/test-utils'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { nextTick } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import UiComposer from '../../src/components/ui/Composer.vue'
import {
  createTokenElement,
  parseComposerTrigger,
  readTokens,
  tokenText,
} from '../../src/lib/composerTokens'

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

describe('ui/Composer adaptive single-line / multiline layout (110/111/133)', () => {
  it('uses a compact single-line layout (+ | text | send) by default while keeping the editor before the toolbar in the DOM', () => {
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', allowImages: true, onUpdate: vi.fn(), onSend: vi.fn() },
    })
    const root = wrapper.get('.ui-composer')
    expect(root.classes()).toContain('composer')
    expect(root.classes()).not.toContain('composer--multiline')

    const row = wrapper.get('.composer-input-row')
    const children = row.findAll(':scope > *')
    expect(children.map((child) => child.classes()).flat()).toEqual(
      expect.arrayContaining(['composer-editor', 'composer-toolbar']),
    )
    const editorIndex = children.findIndex((child) => child.classes().includes('composer-editor'))
    const toolbarIndex = children.findIndex((child) => child.classes().includes('composer-toolbar'))
    expect(editorIndex).toBeGreaterThanOrEqual(0)
    expect(toolbarIndex).toBeGreaterThan(editorIndex)

    const toolbar = wrapper.get('.composer-toolbar')
    expect(toolbar.find('[data-testid="chat-composer"]').exists()).toBe(false)
    const buttons = toolbar.findAll('button')
    expect(buttons.map((button) => button.attributes('data-testid'))).toEqual(['composer-attach', 'chat-send'])
    expect(buttons[0]!.classes()).toContain('composer-attach')
    expect(buttons[1]!.classes()).toContain('composer-send')

    // 133: one row with + on the left, the editor in the middle, send on the right.
    const css = readFileSync(resolve(process.cwd(), 'src/styles/composer.css'), 'utf8')
    expect(css).toMatch(/\.composer-input-row \{[^}]*display:\s*grid/)
    expect(css).toMatch(/\.composer-input-row \{[^}]*grid-template-areas:\s*"attach editor send"/)
    expect(css).toMatch(/\.composer-toolbar \{[^}]*display:\s*contents/)
    expect(css).toMatch(/\.composer-attach \{[^}]*grid-area:\s*attach/)
    expect(css).toMatch(/\.composer-editor \{[^}]*grid-area:\s*editor/)
    expect(css).toMatch(/\.composer-send \{[^}]*grid-area:\s*send/)
  })

  it('switches to the two-row layout when the text needs more than one line and back to single-line when cleared', async () => {
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', allowImages: true, onUpdate: vi.fn(), onSend: vi.fn() },
    })
    const root = () => wrapper.get('.ui-composer')
    const editor = wrapper.get('[data-testid="chat-composer"]')
    expect(root().classes()).not.toContain('composer--multiline')

    // Explicit line break: text above; + on the left / send on the right below.
    setEditorValue(editor.element as HTMLElement, '第一行<br>第二行', '第一行\n第二行')
    await editor.trigger('input')
    expect(root().classes()).toContain('composer--multiline')

    const css = readFileSync(resolve(process.cwd(), 'src/styles/composer.css'), 'utf8')
    expect(css).toMatch(/\.composer--multiline \.composer-input-row \{[^}]*display:\s*flex/)
    expect(css).toMatch(/\.composer--multiline \.composer-input-row \{[^}]*flex-direction:\s*column/)
    expect(css).toMatch(/\.composer--multiline \.composer-toolbar \{[^}]*display:\s*flex/)
    expect(css).toMatch(/\.composer--multiline \.composer-toolbar \{[^}]*justify-content:\s*space-between/)
    expect(css).toMatch(/\.composer--multiline \.composer-send \{[^}]*margin-left:\s*auto/)
    // Auto-grow to a max height, then scroll inside the editor; send stays in the toolbar.
    expect(css).toMatch(/\.composer-editor \{[^}]*max-height:\s*160px/)
    expect(css).toMatch(/\.composer-editor \{[^}]*overflow-y:\s*auto/)
    expect(css).toMatch(/\.composer-send \{[^}]*position:\s*static/)

    // Empty input returns to the compact single-line layout.
    setEditorValue(editor.element as HTMLElement, '', '')
    await editor.trigger('input')
    expect(root().classes()).not.toContain('composer--multiline')
  })

  it('measures wrapped content by editor height, re-measures on resize, and restores multi-line drafts', async () => {
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend: vi.fn() },
    })
    const root = () => wrapper.get('.ui-composer')
    const editor = wrapper.get('[data-testid="chat-composer"]')
    const editorEl = editor.element as HTMLElement
    let wrapped = false
    Object.defineProperty(editorEl, 'scrollHeight', {
      configurable: true,
      get: () => (wrapped ? 60 : 30),
    })
    setEditorValue(editorEl, '一段没有换行但会折行的长文字', '一段没有换行但会折行的长文字')
    await editor.trigger('input')
    expect(root().classes()).not.toContain('composer--multiline')

    // The same text wraps past one line once the measured editor height grows.
    wrapped = true
    await editor.trigger('input')
    expect(root().classes()).toContain('composer--multiline')

    // A resize re-measures: one line again collapses back to the compact layout.
    wrapped = false
    window.dispatchEvent(new Event('resize'))
    await nextTick()
    expect(root().classes()).not.toContain('composer--multiline')

    // A restored multi-line draft mounts in the two-row layout and collapses
    // back when the restored content fits on one line.
    const restored = mount(UiComposer, {
      props: { modelValue: '第一行<br>第二行', onUpdate: vi.fn(), onSend: vi.fn() },
    })
    await nextTick()
    expect(restored.get('.ui-composer').classes()).toContain('composer--multiline')
    await restored.setProps({ modelValue: '现在只有一行' })
    await nextTick()
    expect(restored.get('.ui-composer').classes()).not.toContain('composer--multiline')
  })

  it('returns to single-line after sending a multi-line draft', async () => {
    const onSend = vi.fn(() => null)
    const wrapper = mount(UiComposer, {
      props: { modelValue: '第一行<br>第二行', onUpdate: vi.fn(), onSend },
    })
    await nextTick()
    expect(wrapper.get('.ui-composer').classes()).toContain('composer--multiline')
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()
    expect(onSend).toHaveBeenCalledTimes(1)
    expect(wrapper.get('.ui-composer').classes()).not.toContain('composer--multiline')
  })

  it('places the thread panel composer above the collapsed CoS Chat bar so both stay usable', () => {
    const threadCss = readFileSync(resolve(process.cwd(), 'src/styles/thread.css'), 'utf8')
    const chatSfc = readFileSync(resolve(process.cwd(), 'src/components/CoSChat.vue'), 'utf8')
    expect(threadCss).toMatch(/\.thread-panel-composer \{[^}]*position:\s*relative[^}]*z-index:\s*40/)
    expect(chatSfc).toMatch(/\.cos-chat\.is-collapsed \{[^}]*z-index:\s*39/)
  })
})

describe('composer # person reference trigger (072)', () => {
  it('parses # at the start or after whitespace and ignores URL anchors / mid-word #', () => {
    expect(parseComposerTrigger('#小')).toMatchObject({ kind: 'person-ref', query: '小', raw: '#小' })
    expect(parseComposerTrigger('发给 #小周')).toMatchObject({
      kind: 'person-ref',
      query: '小周',
      raw: '#小周',
    })
    expect(parseComposerTrigger('发给#小周')).toBeNull()
    expect(parseComposerTrigger('https://example.com/page#section')).toBeNull()
    // @ mentions and / skills keep their existing behavior.
    expect(parseComposerTrigger('@小')).toMatchObject({ kind: 'mention', query: '小', raw: '@小' })
    expect(parseComposerTrigger('/skill')).toMatchObject({ kind: 'skill' })
  })

  it('serializes person references as #label (never @label) and keeps type off mention', () => {
    const token = { type: 'person-ref', id: 'leader-1', label: '小周' }
    expect(tokenText(token)).toBe('#小周')
    const element = createTokenElement(token)
    expect(element.textContent?.trim()).toBe('#小周')
    expect(element.textContent).not.toContain('@')
    expect(element.dataset.tokenType).toBe('person-ref')
    const host = document.createElement('div')
    host.appendChild(element)
    expect(readTokens(host)).toEqual([token])
  })

  it('# candidates come from # sources only, filter by name, insert #小周 and send without mentions', async () => {
    let wrapper: ReturnType<typeof mount>
    const onUpdate = vi.fn((value: string) => {
      void wrapper.setProps({ modelValue: value })
    })
    const onSend = vi.fn()
    const onDraftChange = vi.fn()
    const sources = [
      {
        type: 'mention',
        label: '成员',
        items: [{ type: 'mention', id: 'leader-1', label: '小周', description: 'Leader' }],
      },
      {
        type: 'person-ref',
        trigger: '#',
        label: '成员',
        items: [
          { type: 'person-ref', id: 'leader-1', label: '小周', description: 'Leader' },
          { type: 'person-ref', id: 'niuma-1', label: '阿牛', description: 'niuma · 通用' },
        ],
      },
    ]
    wrapper = mount(UiComposer, {
      props: { modelValue: '', tokenSources: sources, onUpdate, onSend, onDraftChange },
      attachTo: document.body,
    })
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.innerHTML = '#小'
    Object.defineProperty(editor, 'innerText', {
      configurable: true,
      get: () => editor.textContent ?? '',
    })
    selectEnd(editor)
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()

    const listbox = document.body.querySelector('[data-testid="composer-candidates"]') as HTMLElement | null
    expect(listbox).toBeTruthy()
    expect(listbox!.getAttribute('aria-label')).toBe('引用成员候选')
    const options = [...listbox!.querySelectorAll<HTMLElement>('[data-testid="composer-candidate"]')]
    expect(options).toHaveLength(1)
    expect(options[0]!.textContent).toContain('小周')
    expect(options[0]!.getAttribute('data-candidate-type')).toBe('person-ref')
    expect(options[0]!.getAttribute('data-candidate-token')).toBe('leader-1')

    // jsdom does not implement execCommand('delete'): emulate deleting the typed
    // "#小" before the caret like a real contenteditable does.
    const originalDescriptor = Object.getOwnPropertyDescriptor(document, 'execCommand')
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      writable: true,
      value: vi.fn(() => {
        const walker = document.createTreeWalker(editor, NodeFilter.SHOW_TEXT)
        let last: Text | null = null
        while (walker.nextNode()) last = walker.currentNode as Text
        if (last?.data) last.data = last.data.slice(0, -1)
        selectEnd(editor)
        return true
      }),
    })
    try {
      options[0]!.click()
      await flushPromises()
    } finally {
      if (originalDescriptor) Object.defineProperty(document, 'execCommand', originalDescriptor)
      else delete (document as unknown as { execCommand?: unknown }).execCommand
    }

    const token = editor.querySelector('[data-testid="composer-candidate-token"]') as HTMLElement | null
    expect(token).toBeTruthy()
    expect(token!.textContent?.trim()).toBe('#小周')
    expect(token!.dataset.tokenType).toBe('person-ref')
    expect(token!.dataset.tokenId).toBe('leader-1')
    expect(editor.textContent).toBe('#小周 ')
    expect(editor.textContent).not.toContain('@')

    // The saved draft keeps the # token html and records no mention id.
    const drafts = onDraftChange.mock.calls.map(([draft]) => draft)
    const withToken = drafts.find((draft) => String(draft.html).includes('data-token-type="person-ref"'))
    expect(withToken).toBeTruthy()
    expect(withToken!.mentions).toBeUndefined()
    expect(withToken!.html).toContain('data-token-id="leader-1"')

    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()
    expect(onSend).toHaveBeenCalledTimes(1)
    expect(onSend.mock.calls[0]?.[0]).toMatchObject({
      mentions: [],
      tokens: [{ type: 'person-ref', id: 'leader-1', label: '小周' }],
    })
    expect(onSend.mock.calls[0]?.[0].text.trim()).toBe('#小周')

    // A restored draft (tokens live in the html) still parses and sends non-mention.
    const onSendRestored = vi.fn()
    const restored = mount(UiComposer, {
      props: { modelValue: withToken!.html, tokenSources: sources, onUpdate: vi.fn(), onSend: onSendRestored },
    })
    const restoredEditor = restored.get('[data-testid="chat-composer"]').element as HTMLElement
    expect(readTokens(restoredEditor)).toEqual([
      { type: 'person-ref', id: 'leader-1', label: '小周' },
    ])
    await restored.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()
    expect(onSendRestored.mock.calls[0]?.[0]).toMatchObject({ mentions: [] })
    expect(onSendRestored.mock.calls[0]?.[0].text.trim()).toBe('#小周')
  })

  it('keeps @ mentions on @ sources and never opens # sources for @', async () => {
    const onSend = vi.fn()
    const sources = [
      {
        type: 'mention',
        label: '成员',
        items: [{ type: 'mention', id: 'leader-1', label: '小周', description: 'Leader' }],
      },
      {
        type: 'person-ref',
        trigger: '#',
        label: '成员',
        items: [{ type: 'person-ref', id: 'leader-1', label: '小周', description: 'Leader' }],
      },
    ]
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', tokenSources: sources, onUpdate: vi.fn(), onSend },
      attachTo: document.body,
    })
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    editor.innerHTML = '@'
    Object.defineProperty(editor, 'innerText', {
      configurable: true,
      get: () => editor.textContent ?? '',
    })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    const listbox = document.body.querySelector('[data-testid="composer-candidates"]') as HTMLElement | null
    expect(listbox).toBeTruthy()
    expect(listbox!.getAttribute('aria-label')).toBe('提及候选')
    const options = [...listbox!.querySelectorAll<HTMLElement>('[data-testid="composer-candidate"]')]
    expect(options).toHaveLength(1)
    expect(options[0]!.getAttribute('data-candidate-type')).toBe('mention')
  })
})
