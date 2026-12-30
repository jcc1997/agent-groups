import { flushPromises, mount } from '@vue/test-utils'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { nextTick } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import UiComposer from '../../src/components/ui/Composer.vue'
import {
  createTokenElement,
  hasLegacySkillCommand,
  hasLegacySkillSlug,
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

  it('vertically centers the + button, single-line text and send button on the same row (173)', () => {
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', allowImages: true, onUpdate: vi.fn(), onSend: vi.fn() },
    })
    // Both buttons are 30px tall grid items in the single-line row; the editor
    // line box must match that height so the text centers with them.
    const row = wrapper.get('.composer-input-row')
    expect(row.classes()).not.toContain('composer--multiline')
    expect(wrapper.find('[data-testid="composer-attach"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="chat-send"]').exists()).toBe(true)

    const css = readFileSync(resolve(process.cwd(), 'src/styles/composer.css'), 'utf8')
    const rowRule = cssRule(css, '.composer-input-row')
    const editorRule = cssRule(css, '.composer-editor')
    const attachRule = cssRule(css, '.composer-attach')
    const sendRule = cssRule(css, '.composer-send')
    const multilineEditorRule = cssRule(css, '.composer--multiline .composer-editor')

    // The grid row centers every item; the toolbar buttons are 30px square and
    // the single-line editor's 30px line-height centers its text inside 30px.
    expect(rowRule).toMatch(/align-items:\s*center/)
    expect(attachRule).toMatch(/height:\s*30px/)
    expect(sendRule).toMatch(/height:\s*30px/)
    expect(editorRule).toMatch(/min-height:\s*30px/)
    expect(editorRule).toMatch(/line-height:\s*30px/)
    expect(editorRule).toMatch(/padding:\s*0\b/)
    // Multi-line text keeps normal 1.5 line-height once it wraps.
    expect(multilineEditorRule).toMatch(/line-height:\s*1\.5/)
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
    // @ mentions keep their behavior; skills now trigger from "$" (see below).
    expect(parseComposerTrigger('@小')).toMatchObject({ kind: 'mention', query: '小', raw: '@小' })
    expect(parseComposerTrigger('$skill')).toMatchObject({ kind: 'skill', query: 'skill', raw: '$skill' })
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

/* -------------------------------------------------------------------------- */
/* Feedback 138/139/140: compact single padding layer + paste caret visibility */
/* -------------------------------------------------------------------------- */

const SPACING_TOKENS = readFileSync(resolve(process.cwd(), 'src/styles/tokens.css'), 'utf8')

function cssPx(value: string): number {
  const trimmed = value.trim()
  const token = /^var\((--space-[a-z0-9-]+)\)$/.exec(trimmed)
  if (token) {
    const found = new RegExp(`${token[1]}:\\s*(\\d+(?:\\.\\d+)?)px`).exec(SPACING_TOKENS)
    return found ? Number(found[1]) : 0
  }
  const direct = /^(\d+(?:\.\d+)?)px$/.exec(trimmed)
  return direct ? Number(direct[1]) : 0
}

/** First rule block whose selector starts a line (never a nested/combined match). */
function cssRule(source: string, selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const match = new RegExp(`(?:^|\\n)\\s*${escaped}\\s*\\{([^}]*)\\}`).exec(source)
  return match?.[1] ?? ''
}

function paddingVerticalPx(block: string): [number, number] {
  const match = /(?:^|[;\s])padding:\s*([^;]+);/.exec(block)
  if (!match) return [0, 0]
  const parts = match[1]!.trim().split(/\s+/)
  if (parts.length === 1) return [cssPx(parts[0]!), cssPx(parts[0]!)]
  if (parts.length === 2) return [cssPx(parts[0]!), cssPx(parts[0]!)] // vertical | horizontal
  if (parts.length === 3) return [cssPx(parts[0]!), cssPx(parts[2]!)] // top | horizontal | bottom
  return [cssPx(parts[0]!), cssPx(parts[2]!)]
}

describe('ui/Composer single padding layer and compact single-line height (138/140)', () => {
  it('keeps padding on one container only and shrinks the empty/single-line composer height', () => {
    const css = readFileSync(resolve(process.cwd(), 'src/styles/composer.css'), 'utf8')
    const box = cssRule(css, '.composer-box')
    const editor = cssRule(css, '.composer-editor')
    const multilineBox = cssRule(css, '.composer--multiline .composer-box')

    // One padding layer: the box owns it; the editor never adds its own.
    expect(box).toMatch(/padding:\s*var\(--space-/)
    expect(editor).toMatch(/padding:\s*0\b/)
    expect(editor).not.toMatch(/padding:\s*var\(--space-/)

    // Single line: 30px row + box vertical padding + 1px border top/bottom.
    const [boxTop, boxBottom] = paddingVerticalPx(box)
    const singleLineBoxHeight = 30 + boxTop + boxBottom + 2
    expect(singleLineBoxHeight).toBeLessThanOrEqual(40)
    // The old double layer (box 6px + editor 4px + box 6px padding) is gone.
    expect(boxTop + boxBottom).toBeLessThan(12)

    // Multiline stays readable with slightly more box padding, still one layer.
    const [multiTop, multiBottom] = paddingVerticalPx(multilineBox)
    expect(multiTop + multiBottom).toBeGreaterThan(boxTop + boxBottom)
    expect(multiTop + multiBottom).toBeLessThanOrEqual(16)

    // The outer rounded container and the auto-growing scroll area are kept.
    expect(box).toMatch(/border-radius:\s*12px/)
    expect(css).toMatch(/\.composer-editor \{[^}]*max-height:\s*160px/)
    expect(css).toMatch(/\.composer-editor \{[^}]*overflow-y:\s*auto/)
  })

  it('gives CoS Chat a single outer padding layer (no box/editor/row double padding)', () => {
    const conversation = readFileSync(resolve(process.cwd(), 'src/components/BossConversation.vue'), 'utf8')
    const composer = cssRule(conversation, '.cos-chat-composer')
    const inputRow = cssRule(conversation, '.cos-chat-input-row')
    const inner = cssRule(conversation, '.cos-chat-inner')
    const box = cssRule(conversation, '.cos-chat-composer :deep(.composer-box)')

    expect(composer).toMatch(/padding:\s*var\(--space-/)
    // The box drops its own padding inside CoS Chat; the outer composer is the layer.
    expect(box).toMatch(/padding:\s*0\b/)
    expect(inputRow).not.toMatch(/(?:^|[;\s])padding:/)
    expect(inner).not.toMatch(/(?:^|[;\s])padding:/)

    const [top, bottom] = paddingVerticalPx(composer)
    const singleLineHeight = 30 + top + bottom + 1 // border-top separates the composer
    expect(singleLineHeight).toBeLessThanOrEqual(42)
  })
})

describe('ui/Composer paste/input caret visibility (139)', () => {
  function rect(top: number, bottom: number, width = 0, height = bottom - top) {
    return { top, bottom, height, width, left: 0, right: width, x: 0, y: top, toJSON: () => ({}) }
  }

  function mockEditorBox(el: HTMLElement, top: number, bottom: number): void {
    Object.defineProperty(el, 'getBoundingClientRect', {
      configurable: true,
      value: () => rect(top, bottom, 560),
    })
  }

  function mockCaretGeometry(range: Range, top: number, bottom: number): void {
    Object.defineProperty(range, 'getBoundingClientRect', {
      configurable: true,
      value: () => rect(top, bottom),
    })
    Object.defineProperty(range, 'getClientRects', {
      configurable: true,
      value: () => [],
    })
  }

  function selectedRangeIn(el: HTMLElement): Range {
    selectEnd(el)
    const selection = window.getSelection()
    expect(selection?.rangeCount).toBe(1)
    return selection!.getRangeAt(0)
  }

  it('scrolls the editor to the paste insertion point so the caret after long pasted text is visible', () => {
    const onUpdate = vi.fn()
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', onUpdate, onSend: vi.fn() },
      attachTo: document.body,
    })
    const el = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    el.innerHTML = ''
    mockEditorBox(el, 100, 260)
    el.scrollTop = 0
    const range = selectedRangeIn(el)
    mockCaretGeometry(range, 520, 538)

    const longText = '第一个 issue「断网也能记账」已经验收通过，账本断网也能记、重启后还在。'.repeat(40)
    el.dispatchEvent(pasteEvent(longText))

    expect(el.textContent).toBe(longText)
    const selection = window.getSelection()!
    expect(selection.getRangeAt(0).collapsed).toBe(true)
    // Caret sits at the end of the pasted text (bottom 538) below the visible box (bottom 260).
    expect(el.scrollTop).toBe(538 - 260)
    expect(onUpdate).toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps the caret visible on input when it is below or above the editor viewport', async () => {
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend: vi.fn() },
      attachTo: document.body,
    })
    const el = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    mockEditorBox(el, 160, 320)
    setEditorValue(el, '第一行<br>第二行', '第一行\n第二行')
    el.scrollTop = 0
    mockCaretGeometry(selectedRangeIn(el), 400, 418)
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    expect(el.scrollTop).toBe(418 - 320)

    // Caret above the viewport after scrolling down: bring it back to the top edge.
    el.scrollTop = 300
    mockCaretGeometry(selectedRangeIn(el), 120, 138)
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    expect(el.scrollTop).toBe(300 + (120 - 160))
    wrapper.unmount()
  })

  it('leaves the editor scroll alone when the caret selection is outside it', () => {
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend: vi.fn() },
      attachTo: document.body,
    })
    const el = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    mockEditorBox(el, 160, 320)
    el.scrollTop = 75
    const outside = document.createElement('p')
    outside.textContent = 'outside'
    document.body.appendChild(outside)
    const range = document.createRange()
    range.selectNodeContents(outside)
    const selection = window.getSelection()!
    selection.removeAllRanges()
    selection.addRange(range)
    mockCaretGeometry(range, 900, 920)
    el.dispatchEvent(new Event('input', { bubbles: true }))
    expect(el.scrollTop).toBe(75)
    wrapper.unmount()
  })
})

describe('ui/Composer accessible name and textbox semantics (UI-18)', () => {
  it('names the editor by default and keeps multiline textbox semantics', () => {
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', onUpdate: vi.fn(), onSend: vi.fn() },
    })
    const editor = wrapper.get('[data-testid="chat-composer"]')
    expect(editor.attributes('role')).toBe('textbox')
    expect(editor.attributes('contenteditable')).toBe('true')
    expect(editor.attributes('aria-multiline')).toBe('true')
    expect(editor.attributes('aria-label')).toBe('输入消息')
  })

  it('uses a caller-provided inputLabel for the conversation context', () => {
    const wrapper = mount(UiComposer, {
      props: {
        modelValue: '',
        inputLabel: '给 CoS 发消息',
        placeholder: '对 CoS 说点什么…',
        onUpdate: vi.fn(),
        onSend: vi.fn(),
      },
    })
    expect(wrapper.get('[data-testid="chat-composer"]').attributes('aria-label')).toBe('给 CoS 发消息')
  })

  it('keeps keyboard send working on the labelled editor', async () => {
    const onSend = vi.fn()
    const wrapper = mount(UiComposer, {
      props: { modelValue: '你好', inputLabel: '回复线程', onUpdate: vi.fn(), onSend },
    })
    await wrapper.get('[data-testid="chat-composer"]').trigger('keydown', { key: 'Enter' })
    expect(onSend).toHaveBeenCalledTimes(1)
  })
})

describe('composer $ skill trigger (054)', () => {
  it('parses $ at the start or after whitespace and ignores ordinary dollar signs', () => {
    expect(parseComposerTrigger('$')).toMatchObject({ kind: 'skill', query: '', raw: '$' })
    expect(parseComposerTrigger('$gri')).toMatchObject({ kind: 'skill', query: 'gri', raw: '$gri' })
    expect(parseComposerTrigger('请用 $grill-requirements')).toMatchObject({
      kind: 'skill',
      query: 'grill-requirements',
      raw: '$grill-requirements',
    })
    // Ordinary "$" must not open the skill picker.
    expect(parseComposerTrigger('$5')).toBeNull()
    expect(parseComposerTrigger('$USD')).toBeNull()
    expect(parseComposerTrigger('a$b')).toBeNull()
    expect(parseComposerTrigger('价格 5$')).toBeNull()
    expect(parseComposerTrigger('https://example.com/$foo')).toBeNull()
    // "/" is reserved for commands: it no longer opens skill candidates.
    expect(parseComposerTrigger('/')).toBeNull()
    expect(parseComposerTrigger('/skill')).toBeNull()
    expect(parseComposerTrigger('/skill grill')).toBeNull()
    expect(parseComposerTrigger('/compact')).toBeNull()
    // Mentions and person references stay intact.
    expect(parseComposerTrigger('@小')).toMatchObject({ kind: 'mention', query: '小', raw: '@小' })
    expect(parseComposerTrigger('#小')).toMatchObject({ kind: 'person-ref', query: '小', raw: '#小' })
  })

  it('flags the legacy /skill syntax for a migration hint, but not /compact', () => {
    expect(hasLegacySkillCommand('/skill')).toBe(true)
    expect(hasLegacySkillCommand('用 /skill grill')).toBe(true)
    expect(hasLegacySkillCommand('/compact')).toBe(false)
    expect(hasLegacySkillSlug('/grill-requirements', ['grill-requirements'])).toBe(true)
    expect(hasLegacySkillSlug('/compact', ['grill-requirements', 'compact'])).toBe(false)
    expect(hasLegacySkillSlug('/unknown-skill', ['grill-requirements'])).toBe(false)
  })

  it('keeps the skill token serialization as "skill: <label>"', () => {
    const token = { type: 'skill', id: 'grill-requirements', label: 'grill-requirements' }
    expect(tokenText(token)).toBe('skill: grill-requirements')
    const element = createTokenElement(token)
    expect(element.textContent?.trim()).toBe('skill: grill-requirements')
    expect(element.dataset.tokenType).toBe('skill')
    expect(element.dataset.tokenId).toBe('grill-requirements')
  })

  it('opens skill candidates from $ (not /) and nudges the old /skill syntax', async () => {
    const wrapper = mount(UiComposer, {
      props: {
        modelValue: '',
        skillOptions: [{ id: 'grill-requirements', name: 'Grill', description: '需求澄清', enabled: true }],
        onUpdate: vi.fn(),
        onSend: vi.fn(),
      },
      attachTo: document.body,
    })
    const editor = wrapper.get('[data-testid="chat-composer"]')
    const editorEl = editor.element as HTMLElement
    const typeText = async (text: string) => {
      editorEl.innerHTML = text
      Object.defineProperty(editorEl, 'innerText', { configurable: true, get: () => editorEl.textContent ?? '' })
      selectEnd(editorEl)
      await editor.trigger('input')
      await flushPromises()
    }

    // "/" no longer opens skill candidates, and the legacy syntax shows a hint.
    await typeText('/skill')
    expect(document.body.querySelector('[data-testid="composer-candidates"]')).toBeNull()
    const hint = wrapper.get('[data-testid="composer-skill-hint"]')
    expect(hint.text()).toContain('skill 触发已改为 $')
    expect(hint.text()).toContain('$grill-requirements')

    // "$" opens the skill candidates popover (and clears the hint).
    await typeText('$')
    expect(wrapper.find('[data-testid="composer-skill-hint"]').exists()).toBe(false)
    const listbox = document.body.querySelector('[data-testid="composer-candidates"]') as HTMLElement | null
    expect(listbox).toBeTruthy()
    expect(listbox!.getAttribute('aria-label')).toBe('Skill 候选')
    const options = [...listbox!.querySelectorAll<HTMLElement>('[data-testid="composer-candidate"]')]
    expect(options).toHaveLength(1)
    expect(options[0]!.textContent).toContain('grill-requirements')

    // An ordinary dollar amount never opens the skill picker.
    await typeText('$5')
    expect(document.body.querySelector('[data-testid="composer-candidates"]')).toBeNull()

    wrapper.unmount()
  })
})
