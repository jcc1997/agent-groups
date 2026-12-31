import fs from 'node:fs'
import path from 'node:path'
import { nextTick } from 'vue'
import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Editor } from '@tiptap/vue-3'
import { Selection } from '@tiptap/pm/state'
import type { BoardReadResult } from '../../src/api/types'
import BoardBlockEditor from '../../src/components/docs/BoardBlockEditor.vue'
import { useEventsStore } from '../../src/stores/events'
import { useChatQuoteStore } from '../../src/stores/chatQuotes'
import { anyDirty, resetUnsavedRegistry } from '../../src/stores/unsaved'
import {
  createProjectHub,
  flushSse,
  issue,
  mountProjectPage,
  project,
  type HubCall,
} from './projectTestUtils'

const PID = 'proj-1'
const BOARD_PATH = 'prd.board.jsonl'
const AUTOSAVE_MS = 450

/** Scoped CSS source of BoardView (jsdom has no layout engine to measure). */
function boardViewStyle(): string {
  const source = fs.readFileSync(
    path.join(process.cwd(), 'src/components/docs/BoardView.vue'),
    'utf8',
  )
  return source.slice(source.indexOf('<style scoped>'))
}

function cssRule(style: string, selector: RegExp): string {
  const found = style.match(selector)
  expect(found, `CSS rule ${selector}`).toBeTruthy()
  return found![1] ?? ''
}

// jsdom has no layout engine; ProseMirror (Tiptap) asks ranges for client
// rects when it scrolls the selection into view during tests.
if (typeof Range !== 'undefined') {
  if (!Range.prototype.getClientRects) {
    Range.prototype.getClientRects = function () {
      return { length: 0, item: () => null, [Symbol.iterator]: function* () {} } as unknown as DOMRectList
    }
  }
  if (!Range.prototype.getBoundingClientRect) {
    Range.prototype.getBoundingClientRect = () =>
      ({ top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect
  }
}

function boardFixture(): BoardReadResult {
  return {
    projectId: PID,
    path: BOARD_PATH,
    href: `/projects/${PID}/docs/${BOARD_PATH}`,
    nodes: [
      { id: 'n1a0', rev: 1, type: 'markdown', text: '# 背景\n\n- 目标一' },
      { id: 'n2b4', rev: 1, type: 'markdown', text: '## 流程\n\n1. 第一步' },
      { id: 'n3c8', rev: 1, type: 'link', url: 'https://example.com/docs' },
      { id: 'n4d5', rev: 1, type: 'image', url: '/files/chart.png' },
    ],
    badLines: [],
  }
}

function boardHub(board: BoardReadResult = boardFixture()) {
  return createProjectHub({
    projects: [project({ id: PID, name: '白板项目' })],
    issues: { [PID]: [issue('iss-1', 'open', '事项', { projectId: PID, number: 1 })] },
    knowledge: { [PID]: [{ path: BOARD_PATH, content: '' }] },
    boards: { [PID]: { [BOARD_PATH]: board } },
    playbooks: { [PID]: { content: '## Track\n' } },
  })
}

function opsWrites(hub: ReturnType<typeof boardHub>): HubCall[] {
  return hub.writes().filter((call) => call.method === 'POST' && call.path === `/api/v1/projects/${PID}/board/ops`)
}

function lastOps(hub: ReturnType<typeof boardHub>): unknown[] {
  const body = opsWrites(hub).at(-1)?.body as { ops?: unknown[] } | undefined
  return body?.ops ?? []
}

function attemptedOps(hub: ReturnType<typeof boardHub>): unknown[] {
  const calls = hub.fetchMock.mock.calls.filter(([input, init]) => {
    const method = ((init as RequestInit | undefined)?.method ?? 'GET').toUpperCase()
    return method === 'POST' && String(input).includes('/board/ops')
  })
  const call = calls.at(-1)
  if (!call) return []
  const body = JSON.parse(String((call[1] as RequestInit | undefined)?.body ?? '{}')) as { ops?: unknown[] }
  return body.ops ?? []
}

function boardGets(hub: ReturnType<typeof boardHub>): number {
  return hub.calls.filter((call) => call.method === 'GET' && call.path === `/api/v1/projects/${PID}/board`).length
}

function failBoardOps(
  hub: ReturnType<typeof boardHub>,
  status: number,
  code: string,
  message: string,
): () => void {
  const original = hub.fetchMock.getMockImplementation()!
  hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
    const method = (init?.method ?? 'GET').toUpperCase()
    if (method === 'POST' && String(input).includes('/board/ops')) {
      return {
        ok: false,
        status,
        text: async () => JSON.stringify({ ok: false, error: { code, message } }),
      } as unknown as Response
    }
    return original(input, init)
  })
  return () => {
    hub.fetchMock.mockImplementation(original)
  }
}

function nodeOrder(wrapper: VueWrapper): string[] {
  return wrapper.findAll('[data-testid="board-node"]').map((node) => node.attributes('data-node-id')!)
}

async function openBoard(hub = boardHub()) {
  const mounted = await mountProjectPage(`/projects/${PID}/docs/${BOARD_PATH}`, hub)
  await flushPromises()
  return { hub, ...mounted }
}

function fireDrag(target: Element, type: string, extra: Record<string, unknown> = {}) {
  const event = new Event(type, { bubbles: true, cancelable: true })
  Object.assign(
    event,
    {
      dataTransfer: { setData: vi.fn(), effectAllowed: '', dropEffect: '' },
    },
    extra,
  )
  target.dispatchEvent(event)
}

function firePointer(
  target: EventTarget,
  type: string,
  init: { clientX: number; clientY: number; button?: number; pointerType?: string },
) {
  const event = new Event(type, { bubbles: true, cancelable: true })
  Object.assign(event, {
    clientX: init.clientX,
    clientY: init.clientY,
    button: init.button ?? 0,
    pointerType: init.pointerType ?? 'mouse',
  })
  target.dispatchEvent(event)
}

function mockRect(element: Element, top = 100, height = 100): void {
  ;(element as HTMLElement).getBoundingClientRect = () =>
    ({
      top,
      bottom: top + height,
      left: 0,
      right: 100,
      width: 100,
      height,
      x: 0,
      y: top,
      toJSON: () => ({}),
    }) as DOMRect
}

async function hoverNode(wrapper: VueWrapper, id: string) {
  await wrapper.get(`#${id}`).trigger('mouseenter')
  await nextTick()
  return wrapper.get('[data-testid="board-node-tools"]')
}

function richEditor(wrapper: VueWrapper, id: string) {
  const found = wrapper
    .findAllComponents(BoardBlockEditor)
    .find((component) => component.props('nodeId') === id)
  expect(found, `rich editor for ${id}`).toBeTruthy()
  return found!
}

function tiptap(wrapper: VueWrapper, id: string): Editor {
  const editor = richEditor(wrapper, id).vm.getEditor()
  expect(editor, `tiptap editor for ${id}`).toBeTruthy()
  return editor as Editor
}

async function startEdit(wrapper: VueWrapper, id: string) {
  await wrapper.get(`#${id}`).trigger('click')
  // Tiptap creates the editor onMounted and EditorContent attaches the
  // contenteditable on a following tick; wait until it is in the document.
  for (let attempt = 0; attempt < 10; attempt += 1) {
    await nextTick()
    await flushPromises()
    const found = wrapper.find(`#${id} [data-testid="board-node-editor"]`)
    if (found.exists() && (found.element as HTMLElement).isConnected) return found
  }
  return wrapper.get(`#${id} [data-testid="board-node-editor"]`)
}

/** Programmatically apply a markdown edit through the real Tiptap editor. */
/** jsdom does not focus contenteditable elements; dispatch the DOM focus. */
function focusEditor(wrapper: VueWrapper, id: string): void {
  const element = wrapper.get(`#${id} [data-testid="board-node-editor"]`).element as HTMLElement
  element.dispatchEvent(new FocusEvent('focus'))
}

async function editMarkdown(wrapper: VueWrapper, id: string, markdown: string): Promise<void> {
  const editor = tiptap(wrapper, id)
  focusEditor(wrapper, id)
  await nextTick()
  editor.commands.setContent(markdown, { contentType: 'markdown' })
  await nextTick()
}

async function advanceAutoSave(ms = AUTOSAVE_MS): Promise<void> {
  await vi.advanceTimersByTimeAsync(ms)
  await flushPromises()
  await nextTick()
}

/** Blur the inline editor out of its node so the pending draft flushes. */
async function blurEditor(wrapper: VueWrapper, id: string): Promise<void> {
  const editorElement = wrapper.get(`#${id} [data-testid="board-node-editor"]`).element as HTMLElement
  editorElement.dispatchEvent(new FocusEvent('blur', { bubbles: false, relatedTarget: document.body }))
  if (typeof (editorElement as HTMLElement).blur === 'function') editorElement.blur()
  await vi.advanceTimersByTimeAsync(0)
  await flushPromises()
  await nextTick()
}

async function appendViaEmptyLine(wrapper: VueWrapper, text: string) {
  const input = wrapper.get('[data-testid="board-append-input"]')
  await input.trigger('focus')
  await nextTick()
  await input.setValue(text)
  await input.trigger('keydown', { key: 'Enter' })
  await flushPromises()
  await nextTick()
}


function singleLineBoard(): BoardReadResult {
  return {
    projectId: PID,
    path: BOARD_PATH,
    href: `/projects/${PID}/docs/${BOARD_PATH}`,
    nodes: [
      { id: 'h1', rev: 1, type: 'markdown', text: '# 记账本 issue 白板' },
      { id: 'h2', rev: 1, type: 'markdown', text: '## 目标' },
      { id: 'p1', rev: 1, type: 'markdown', text: 'hello world' },
      { id: 'l1', rev: 1, type: 'markdown', text: '- 同步冲突时以哪边为准？' },
      { id: 'q1', rev: 1, type: 'markdown', text: '> 引用一句' },
      { id: 'o1', rev: 1, type: 'markdown', text: '1. 第一步' },
      { id: 'z1', rev: 1, type: 'markdown', text: '结尾段落' },
      { id: 'm1', rev: 1, type: 'mermaid', text: 'flowchart LR\n  A --> B' },
    ],
    badLines: [],
  }
}

function placeCursor(editor: Editor, where: 'start' | 'end' | number): void {
  if (where === 'start') {
    editor.commands.setTextSelection(Selection.atStart(editor.state.doc).from)
    return
  }
  if (where === 'end') {
    editor.commands.setTextSelection(Selection.atEnd(editor.state.doc).from)
    return
  }
  let start = 1
  editor.state.doc.descendants((node, pos) => {
    if (node.isText) {
      start = pos
      return false
    }
    return true
  })
  editor.commands.setTextSelection(start + where)
}

function keydownOn(element: Element, key: string, extra: Record<string, unknown> = {}): KeyboardEvent {
  const event = new KeyboardEvent('keydown', {
    key,
    bubbles: true,
    cancelable: true,
    ...extra,
  })
  element.dispatchEvent(event)
  return event
}

function editorElement(wrapper: VueWrapper, id: string): HTMLElement {
  return wrapper.get(`#${id} [data-testid="board-node-editor"]`).element as HTMLElement
}

function pendingEditorElement(wrapper: VueWrapper): HTMLElement {
  return wrapper.get('[data-testid="board-node-pending"] [data-testid="board-node-editor"]').element as HTMLElement
}

function pendingEditor(wrapper: VueWrapper): Editor {
  const found = wrapper
    .findAllComponents(BoardBlockEditor)
    .find((component) => component.props('nodeId') === 'pending-block')
  expect(found, 'pending editor').toBeTruthy()
  return found!.vm.getEditor() as Editor
}

async function blurPending(wrapper: VueWrapper): Promise<void> {
  pendingEditorElement(wrapper).dispatchEvent(
    new FocusEvent('blur', { bubbles: false, relatedTarget: document.body }),
  )
  await vi.advanceTimersByTimeAsync(0)
  await flushPromises()
  await nextTick()
}

function pasteText(editor: Editor, text: string): void {
  const event = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent
  Object.defineProperty(event, 'clipboardData', {
    value: { getData: (type: string) => (type === 'text/plain' ? text : '') },
  })
  editor.view.dom.dispatchEvent(event)
}

async function openContextMenu(wrapper: VueWrapper, id: string, x = 120, y = 80) {
  await wrapper.get(`#${id}`).trigger('contextmenu', { clientX: x, clientY: y, button: 2 })
  await nextTick()
  return wrapper.get('[data-testid="board-context-menu"]')
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  delete (window.navigator as unknown as { clipboard?: unknown }).clipboard
  resetUnsavedRegistry()
})

describe('board Notion-style WYSIWYG editing + auto-save (feedback 167-170)', () => {
  it('renders markdown nodes as rich text (no raw source) and auto-saves serialized markdown after the idle delay', async () => {
    const { wrapper, hub } = await openBoard()
    const scrollSpy = vi.fn()
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: scrollSpy,
    })
    const editorElement = await startEdit(wrapper, 'n1a0')

    // WYSIWYG: a contenteditable rich-text surface, not a raw markdown textarea.
    expect(editorElement.element.tagName).toBe('DIV')
    expect(editorElement.attributes('contenteditable') ?? 'true').not.toBe('false')
    expect(wrapper.find('#n1a0 textarea').exists()).toBe(false)
    expect(editorElement.find('h1').exists()).toBe(true)
    expect(editorElement.find('ul li').exists()).toBe(true)
    expect(editorElement.text()).toContain('背景')
    expect(editorElement.text()).toContain('目标一')
    expect(editorElement.text()).not.toContain('# 背景')
    expect(editorElement.text()).not.toContain('- 目标一')

    // No save/cancel icon buttons, no shortcut hint.
    expect(wrapper.find('[data-testid="board-node-save"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="board-node-cancel"]').exists()).toBe(false)
    expect(wrapper.find('#n1a0 .docs-board-edit-actions').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).not.toContain('保存')
    expect(wrapper.get('#n1a0').text()).not.toContain('⌘/Ctrl + Enter')

    // Typing keeps the draft locally until the ~450ms idle delay elapses.
    await editMarkdown(wrapper, 'n1a0', '# 新背景\n\n- 新目标')
    expect(anyDirty()).toBe(true)
    await vi.advanceTimersByTimeAsync(AUTOSAVE_MS - 1)
    expect(opsWrites(hub)).toHaveLength(0)
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    await nextTick()

    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '# 新背景\n\n- 新目标' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]).toMatchObject({ rev: 2, text: '# 新背景\n\n- 新目标' })
    expect(anyDirty()).toBe(false)
    // Still focused: the editor stays open (Notion-style) with the new rev.
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(true)


    // Leaving the block flushes (already clean) and renders the saved markdown.
    await blurEditor(wrapper, 'n1a0')
    await vi.advanceTimersByTimeAsync(AUTOSAVE_MS)
    await flushPromises()
    await nextTick()
    expect(opsWrites(hub)).toHaveLength(1)
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('新背景')
    // Feedback 215: leaving the block (blur) must not leave a highlight behind.
    expect(wrapper.get('#n1a0').classes()).not.toContain('is-board-highlight')
    expect(scrollSpy).toHaveBeenCalled()
    // Legacy multi-line nodes are not single-line headings, so they stay out of the TOC.
    expect(wrapper.findAll('[data-testid="board-toc-item"]')).toHaveLength(0)

    const writeText = vi.fn(async () => undefined)
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    })
    await wrapper.get('[data-testid="docs-copy-markdown"]').trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining('新背景'))
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining('- 新目标'))
  })

  it('flushes and leaves the block on Cmd/Ctrl+Enter without inserting a hard break', async () => {
    const { wrapper, hub } = await openBoard()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', '# 快捷键\n\n第二段')
    const editorElement = wrapper.get('#n1a0 [data-testid="board-node-editor"]').element as HTMLElement
    const event = new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, bubbles: true, cancelable: true })
    editorElement.dispatchEvent(event)
    expect(event.defaultPrevented).toBe(true)
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '# 快捷键\n\n第二段' },
    ])
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('第二段')
  })

  it('blurs to flush immediately without waiting for the idle timer, and keeps invalid empty markdown from posting', async () => {
    const { wrapper, hub } = await openBoard()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', '# 失焦保存')
    await vi.advanceTimersByTimeAsync(0)
    expect(opsWrites(hub)).toHaveLength(0)

    await blurEditor(wrapper, 'n1a0')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '# 失焦保存' },
    ])
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('失焦保存')

    // Empty markdown: validation error + retry, never a write.
    const writesBefore = opsWrites(hub).length
    await startEdit(wrapper, 'n1a0')
    const editor = tiptap(wrapper, 'n1a0')
    focusEditor(wrapper, 'n1a0')
    await nextTick()
    editor.commands.clearContent(true)
    await nextTick()
    await advanceAutoSave()
    expect(opsWrites(hub).length).toBe(writesBefore)
    expect(wrapper.get('#n1a0 [data-testid="board-node-error"]').text()).toBe('请填写节点内容')
    expect(wrapper.find('#n1a0 [data-testid="board-node-retry"]').exists()).toBe(true)
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(true)

    await editMarkdown(wrapper, 'n1a0', '恢复的内容')
    await advanceAutoSave()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 2, type: 'markdown', text: '恢复的内容' },
    ])
    expect(wrapper.find('#n1a0 [data-testid="board-node-error"]').exists()).toBe(false)
  })

  it('edits mermaid as a monospace textarea and link/image as URL inputs, auto-saving with the matching payload and revs', async () => {
    const board: BoardReadResult = {
      projectId: PID,
      path: BOARD_PATH,
      href: '',
      badLines: [],
      nodes: [
        { id: 'm1a2', rev: 5, type: 'mermaid', text: 'graph TD\n  A --> B' },
        { id: 'i3b4', rev: 7, type: 'image', url: '/img/old.png' },
        { id: 'l2c3', rev: 3, type: 'link', url: 'https://example.com/docs' },
      ],
    }
    const { wrapper, hub } = await openBoard(boardHub(board))

    // Mermaid stays a plain code editor, but with no save/cancel chrome.
    const mermaidEditor = await startEdit(wrapper, 'm1a2')
    expect(mermaidEditor.element.tagName).toBe('TEXTAREA')
    expect(mermaidEditor.classes()).toContain('is-mono')
    expect((mermaidEditor.element as HTMLTextAreaElement).value).toBe('graph TD\n  A --> B')
    expect(wrapper.find('[data-testid="board-node-save"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="board-node-cancel"]').exists()).toBe(false)

    await mermaidEditor.setValue('   ')
    await advanceAutoSave()
    expect(wrapper.get('#m1a2 [data-testid="board-node-error"]').text()).toBe('请填写节点内容')
    expect(opsWrites(hub)).toHaveLength(0)

    await mermaidEditor.setValue('graph LR\n  X --> Y')
    await advanceAutoSave()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'm1a2', rev: 5, type: 'mermaid', text: 'graph LR\n  X --> Y' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]).toMatchObject({ rev: 6, text: 'graph LR\n  X --> Y' })

    // Link URL input: validation then trimmed URL on the idle save.
    const linkEditor = await startEdit(wrapper, 'l2c3')
    expect(linkEditor.element.tagName).toBe('INPUT')
    expect((linkEditor.element as HTMLInputElement).value).toBe('https://example.com/docs')
    await linkEditor.setValue('   ')
    await advanceAutoSave()
    expect(wrapper.get('#l2c3 [data-testid="board-node-error"]').text()).toBe('请填写 URL')
    expect(opsWrites(hub)).toHaveLength(1)
    await linkEditor.setValue(' https://example.com/new ')
    await advanceAutoSave()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'l2c3', rev: 3, type: 'link', url: 'https://example.com/new' },
    ])

    // Image URL input: Ctrl+Enter flushes and closes immediately.
    const imageEditor = await startEdit(wrapper, 'i3b4')
    expect(imageEditor.element.tagName).toBe('INPUT')
    expect((imageEditor.element as HTMLInputElement).value).toBe('/img/old.png')
    await imageEditor.setValue(' /img/new.png ')
    await imageEditor.trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'i3b4', rev: 7, type: 'image', url: '/img/new.png' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[1]).toMatchObject({ rev: 8, url: '/img/new.png' })
    expect(wrapper.find('#i3b4 [data-testid="board-node-editor"]').exists()).toBe(false)

    // Escape flushes the pending draft instead of discarding it (no cancel).
    const escapeEditor = await startEdit(wrapper, 'i3b4')
    await escapeEditor.setValue('/img/escape.png')
    await escapeEditor.trigger('keydown', { key: 'Escape' })
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'i3b4', rev: 8, type: 'image', url: '/img/escape.png' },
    ])
    expect(wrapper.find('#i3b4 [data-testid="board-node-editor"]').exists()).toBe(false)
  })

  it('switches nodes after flushing the pending draft and blocks switching while a save fails', async () => {
    const { wrapper, hub } = await openBoard()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', '# 切换前的草稿')
    await wrapper.get('#n2b4').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '# 切换前的草稿' },
    ])
    expect(wrapper.find('#n2b4 [data-testid="board-node-editor"]').exists()).toBe(true)
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('切换前的草稿')

    // A failing save keeps the editor + draft and refuses the switch.
    const failing = boardHub()
    failBoardOps(failing, 500, 'INTERNAL', 'disk is read-only')
    const { wrapper: failingWrapper } = await openBoard(failing)
    await startEdit(failingWrapper, 'n1a0')
    await editMarkdown(failingWrapper, 'n1a0', '未保存的草稿')
    await failingWrapper.get('#n2b4').trigger('click')
    await flushPromises()
    await nextTick()
    expect(attemptedOps(failing)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '未保存的草稿' },
    ])
    expect(failingWrapper.find('#n2b4 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(tiptap(failingWrapper, 'n1a0').getMarkdown()).toBe('未保存的草稿')
    expect(failingWrapper.get('#n1a0 [data-testid="board-node-error"]').text()).toBe('disk is read-only')
    expect(failingWrapper.get('[data-testid="board-action-error"]').text()).toContain('未保存的修改')
  })

  it('shows a backend error, keeps the draft and retries on non-conflict update failure', async () => {
    const hub = boardHub()
    const restore = failBoardOps(hub, 500, 'INTERNAL', 'disk is read-only')
    const { wrapper } = await openBoard(hub)
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', '保留的草稿')
    await advanceAutoSave()
    expect(attemptedOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '保留的草稿' },
    ])
    expect(wrapper.get('#n1a0 [data-testid="board-node-error"]').text()).toBe('disk is read-only')
    expect(tiptap(wrapper, 'n1a0').getMarkdown()).toBe('保留的草稿')
    expect(wrapper.find('[data-testid="board-node-tools"]').exists()).toBe(false)

    restore()
    await wrapper.get('#n1a0 [data-testid="board-node-retry"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '保留的草稿' },
    ])
    expect(wrapper.find('#n1a0 [data-testid="board-node-error"]').exists()).toBe(false)
    // Still focused, so the editor stays open on the saved rev; leaving renders it.
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(true)
    await blurEditor(wrapper, 'n1a0')
    await vi.advanceTimersByTimeAsync(AUTOSAVE_MS)
    await flushPromises()
    await nextTick()
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('保留的草稿')
  })
})

describe('board single-block model: Enter, Backspace and paste (feedback 179-183)', () => {
  it('Enter at the end opens a fresh single-line block after the current one (heading -> paragraph, list -> same list)', async () => {
    const { wrapper, hub } = await openBoard(boardHub(singleLineBoard()))
    await startEdit(wrapper, 'h2')
    const heading = tiptap(wrapper, 'h2')
    placeCursor(heading, 'end')
    const event = keydownOn(editorElement(wrapper, 'h2'), 'Enter', { shiftKey: true })
    expect(event.defaultPrevented).toBe(true)
    await flushPromises()
    await nextTick()
    await nextTick()

    // Shift+Enter never inserts a hard line break inside the node.
    expect(wrapper.find('[data-testid="board-node-pending"]').exists()).toBe(true)
    const pending = pendingEditor(wrapper)
    expect(pending.state.doc.firstChild?.type.name).toBe('paragraph')
    expect(pending.getMarkdown().trim()).toBe('')

    pending.commands.insertContent('新段落')
    await nextTick()
    await blurPending(wrapper)
    expect(lastOps(hub)).toEqual([
      { op: 'insert', after: 'h2', type: 'markdown', text: '新段落' },
    ])
    const board = hub.boards[PID]![BOARD_PATH]!
    const inserted = board.nodes.find((node) => node.text === '新段落')!
    expect(inserted).toBeTruthy()
    expect(board.nodes[board.nodes.findIndex((node) => node.id === 'h2') + 1]!.id).toBe(inserted.id)
    expect(wrapper.find('[data-testid="board-node-pending"]').exists()).toBe(false)
    expect(wrapper.get(`#${inserted.id}`).text()).toContain('新段落')
    expect(wrapper.findAll('[data-testid="board-node"]')).toHaveLength(singleLineBoard().nodes.length + 1)

    // A bulleted list item continues as a bulleted list item.
    await startEdit(wrapper, 'l1')
    const bullet = tiptap(wrapper, 'l1')
    placeCursor(bullet, 'end')
    keydownOn(editorElement(wrapper, 'l1'), 'Enter')
    await flushPromises()
    await nextTick()
    await nextTick()
    const pendingBullet = pendingEditor(wrapper)
    expect(pendingBullet.state.doc.firstChild?.type.name).toBe('bulletList')
    pendingBullet.commands.insertContent('第二条')
    await nextTick()
    await blurPending(wrapper)
    expect(lastOps(hub)).toEqual([
      { op: 'insert', after: 'l1', type: 'markdown', text: '- 第二条' },
    ])
    const afterBullet = hub.boards[PID]![BOARD_PATH]!.nodes.find((node) => node.text === '- 第二条')
    expect(afterBullet).toBeTruthy()
  })

  it('Enter in the middle splits the block: saves the first half on the current node and inserts the rest after it', async () => {
    const { wrapper, hub } = await openBoard(boardHub(singleLineBoard()))
    await startEdit(wrapper, 'p1')
    const editor = tiptap(wrapper, 'p1')
    placeCursor(editor, 5)
    const event = keydownOn(editorElement(wrapper, 'p1'), 'Enter')
    expect(event.defaultPrevented).toBe(true)
    await flushPromises()
    await nextTick()
    await nextTick()
    await flushPromises()

    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'p1', rev: 1, type: 'markdown', text: 'hello' },
      { op: 'insert', after: 'p1', type: 'markdown', text: 'world' },
    ])
    const board = hub.boards[PID]![BOARD_PATH]!
    expect(board.nodes.find((node) => node.id === 'p1')!.text).toBe('hello')
    const inserted = board.nodes.find((node) => node.text === 'world')!
    expect(inserted).toBeTruthy()
    expect(board.nodes[board.nodes.findIndex((node) => node.id === 'p1') + 1]!.id).toBe(inserted.id)
    expect(board.nodes.filter((node) => node.type === 'markdown').every((node) => !node.text?.includes('\n'))).toBe(true)
    // Editing continues in the new block with the second half.
    const nextEditor = wrapper.find(`#${inserted.id} [data-testid="board-node-editor"]`)
    expect(nextEditor.exists()).toBe(true)
    expect(nextEditor.text()).toContain('world')
  })

  it('Backspace at the block start downgrades headings/lists/quotes to a paragraph, then merges with the previous block or deletes an empty paragraph', async () => {
    const { wrapper, hub } = await openBoard(boardHub(singleLineBoard()))
    await startEdit(wrapper, 'h2')
    const heading = tiptap(wrapper, 'h2')
    placeCursor(heading, 'start')
    let event = keydownOn(editorElement(wrapper, 'h2'), 'Backspace')
    expect(event.defaultPrevented).toBe(true)
    await nextTick()
    expect(heading.getMarkdown().trim()).toBe('目标')
    expect(opsWrites(hub)).toHaveLength(0)

    placeCursor(heading, 'start')
    keydownOn(editorElement(wrapper, 'h2'), 'Backspace')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'h1', rev: 1, type: 'markdown', text: '# 记账本 issue 白板目标' },
      { op: 'delete', id: 'h2', rev: 1 },
    ])
    const merged = hub.boards[PID]![BOARD_PATH]!
    expect(merged.nodes.find((node) => node.id === 'h1')!.text).toBe('# 记账本 issue 白板目标')
    expect(merged.nodes.find((node) => node.id === 'h2')).toBeUndefined()
    expect(wrapper.find('#h2').exists()).toBe(false)

    // List items and quotes downgrade to a paragraph without writing anything.
    await startEdit(wrapper, 'l1')
    const list = tiptap(wrapper, 'l1')
    placeCursor(list, 'start')
    keydownOn(editorElement(wrapper, 'l1'), 'Backspace')
    await nextTick()
    expect(list.getMarkdown().trim()).toBe('同步冲突时以哪边为准？')
    expect(opsWrites(hub)).toHaveLength(1)

    await startEdit(wrapper, 'q1')
    // Switching blocks flushed the downgraded list paragraph as a normal update.
    const writesBeforeQuote = opsWrites(hub).length
    const quote = tiptap(wrapper, 'q1')
    placeCursor(quote, 'start')
    keydownOn(editorElement(wrapper, 'q1'), 'Backspace')
    await nextTick()
    expect(quote.getMarkdown().trim()).toBe('引用一句')
    expect(opsWrites(hub)).toHaveLength(writesBeforeQuote)

    // Clearing a paragraph and pressing Backspace at the start merges the
    // empty block into the previous block (update previous + delete current).
    const emptyMounted = await openBoard(boardHub(singleLineBoard()))
    const emptyWrapper = emptyMounted.wrapper
    const emptyHub = emptyMounted.hub
    await startEdit(emptyWrapper, 'p1')
    const emptyEditor = tiptap(emptyWrapper, 'p1')
    emptyEditor.commands.clearContent(true)
    await nextTick()
    placeCursor(emptyEditor, 'start')
    keydownOn(editorElement(emptyWrapper, 'p1'), 'Backspace')
    await flushPromises()
    await nextTick()
    expect(lastOps(emptyHub)).toEqual([
      { op: 'update', id: 'h2', rev: 1, type: 'markdown', text: '## 目标' },
      { op: 'delete', id: 'p1', rev: 1 },
    ])
    const afterEmpty = emptyHub.boards[PID]![BOARD_PATH]!
    expect(afterEmpty.nodes.find((node) => node.id === 'p1')).toBeUndefined()
    expect(emptyWrapper.find('#p1').exists()).toBe(false)
  })

  it('pasting multiple lines splits into one update plus one insert per line and never one multi-line node', async () => {
    const { wrapper, hub } = await openBoard(boardHub(singleLineBoard()))
    await startEdit(wrapper, 'p1')
    const editor = tiptap(wrapper, 'p1')
    pasteText(editor, '# 标题\n段落一\n- 列表')
    await flushPromises()
    await nextTick()
    await nextTick()

    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'p1', rev: 1, type: 'markdown', text: '# 标题' },
      { op: 'insert', before: 'l1', type: 'markdown', text: '段落一' },
      { op: 'insert', before: 'l1', type: 'markdown', text: '- 列表' },
    ])
    const board = hub.boards[PID]![BOARD_PATH]!
    const p1Index = board.nodes.findIndex((node) => node.id === 'p1')
    expect(board.nodes[p1Index + 1]!.text).toBe('段落一')
    expect(board.nodes[p1Index + 2]!.text).toBe('- 列表')
    expect(board.nodes[p1Index + 3]!.id).toBe('l1')
    expect(board.nodes.filter((node) => node.type === 'markdown').every((node) => !node.text?.includes('\n'))).toBe(true)
    expect(wrapper.find('#p1 [data-testid="board-node-editor"]').exists()).toBe(false)

    // Pasting at the last markdown node still keeps line order.
    const endMounted = await openBoard(boardHub(singleLineBoard()))
    await startEdit(endMounted.wrapper, 'z1')
    pasteText(tiptap(endMounted.wrapper, 'z1'), '一\n二\n三')
    await flushPromises()
    await nextTick()
    await nextTick()
    const endBoard = endMounted.hub.boards[PID]![BOARD_PATH]!
    const texts = endBoard.nodes.map((node) => node.text)
    const start = texts.indexOf('一')
    expect(texts.slice(start, start + 3)).toEqual(['一', '二', '三'])
    expect(endBoard.nodes.filter((node) => node.type === 'markdown').every((node) => !node.text?.includes('\n'))).toBe(true)
  })

  it('only single-line heading nodes are collected into the board TOC, which floats fixed with a round ghost toggle and a collapsed pill (feedback 200)', async () => {
    const { wrapper } = await openBoard(boardHub(singleLineBoard()))
    const items = wrapper.findAll('[data-testid="board-toc-item"]')
    expect(items.map((item) => item.text())).toEqual(['记账本 issue 白板', '目标'])
    expect(items.map((item) => item.attributes('data-node-id'))).toEqual(['h1', 'h2'])
    expect(items.map((item) => item.attributes('data-toc-level'))).toEqual(['1', '2'])
    const aside = wrapper.get('[data-testid="board-toc"]')
    // Expanded: header row with the 目录 title + a plain round ghost chevron button.
    expect(aside.find('.board-toc-head').exists()).toBe(true)
    expect(aside.get('[data-testid="board-toc-title"]').text()).toBe('目录')
    const toggle = wrapper.get('[data-testid="board-toc-toggle"]')
    expect(toggle.classes()).toContain('board-toc-toggle')
    expect(toggle.find('svg').exists()).toBe(true)
    expect(toggle.text().trim()).toBe('')
    expect(toggle.attributes('aria-label')).toBe('收起目录')
    expect(toggle.attributes('title')).toBe('收起目录')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(aside.classes()).not.toContain('is-collapsed')
    await toggle.trigger('click')
    // Collapsed: a clear pill reading 目录 + chevron, never a lone square arrow.
    expect(aside.classes()).toContain('is-collapsed')
    expect(toggle.attributes('aria-label')).toBe('展开目录')
    expect(toggle.attributes('title')).toBe('展开目录')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(toggle.text().trim()).toBe('目录')
    expect(toggle.find('svg').exists()).toBe(true)
    expect(aside.find('[data-testid="board-toc-title"]').exists()).toBe(false)
    await toggle.trigger('click')
    expect(aside.classes()).not.toContain('is-collapsed')
    expect(toggle.text().trim()).toBe('')
    expect(toggle.attributes('aria-expanded')).toBe('true')
  })
})

describe('board insert operations (T4)', () => {
  it('inserts before the first node from the toolbar and appends markdown from the always-present empty line (no type dropdown)', async () => {
    const { wrapper, hub } = await openBoard()
    expect(wrapper.find('[data-testid="board-insert-end"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="board-insert-after"]').exists()).toBe(false)
    const appendInput = wrapper.get('[data-testid="board-append-input"]')
    expect(appendInput.exists()).toBe(true)
    expect(wrapper.find('[data-testid="board-append-type"]').exists()).toBe(false)

    // Focusing or typing in the append line never reveals a markdown dropdown.
    await appendInput.trigger('focus')
    await appendInput.setValue('草稿')
    await nextTick()
    expect(wrapper.find('[data-testid="board-append-type"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="board-append"] select').exists()).toBe(false)
    await appendInput.setValue('')

    await hoverNode(wrapper, 'n1a0')
    await wrapper.get('[data-testid="board-insert-before"]').trigger('click')
    await nextTick()
    const form = wrapper.get('[data-testid="board-insert-form"]')
    await form.get('[data-testid="board-insert-type"]').setValue('markdown')
    await form.get('[data-testid="board-insert-text"]').setValue('# 最前')
    await form.get('[data-testid="board-insert-save"]').trigger('submit')
    await flushPromises()
    expect(lastOps(hub)).toEqual([
      { op: 'insert', before: 'n1a0', type: 'markdown', text: '# 最前' },
    ])
    expect(wrapper.findAll('[data-testid="board-toc-item"]')[0]!.text()).toBe('最前')

    // Empty input never creates a node.
    const beforeEmpty = opsWrites(hub).length
    const emptyInput = wrapper.get('[data-testid="board-append-input"]')
    await emptyInput.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(opsWrites(hub).length).toBe(beforeEmpty)

    // Appending defaults to markdown: Enter inserts the raw markdown text as one node.
    await appendViaEmptyLine(wrapper, ' https://example.com/end ')
    expect(lastOps(hub)).toEqual([
      { op: 'insert', type: 'markdown', text: ' https://example.com/end ' },
    ])
    const order = nodeOrder(wrapper)
    expect(order.at(-1)).toBe(hub.boards[PID]![BOARD_PATH]!.nodes.at(-1)!.id)
    expect(wrapper.get('[data-testid="board-append-input"]').attributes('disabled')).toBeUndefined()
    expect((wrapper.get('[data-testid="board-append-input"]').element as HTMLTextAreaElement).value).toBe('')
  })

  it('creates the first node on an empty board and validates empty text/url without posting', async () => {
    const empty: BoardReadResult = { projectId: PID, path: BOARD_PATH, href: '', nodes: [], badLines: [] }
    const { wrapper, hub } = await openBoard(boardHub(empty))
    expect(wrapper.get('[data-testid="board-empty"]').text()).toContain('还没有内容')
    await wrapper.get('[data-testid="board-insert-empty"]').trigger('click')
    await nextTick()
    let form = wrapper.get('[data-testid="board-insert-form"]')
    await form.get('[data-testid="board-insert-save"]').trigger('submit')
    await nextTick()
    expect(form.get('[data-testid="board-insert-error"]').text()).toBe('请填写节点内容')
    expect(opsWrites(hub)).toHaveLength(0)
    await form.get('[data-testid="board-insert-type"]').setValue('image')
    await nextTick()
    form = wrapper.get('[data-testid="board-insert-form"]')
    await form.get('[data-testid="board-insert-save"]').trigger('submit')
    await nextTick()
    expect(form.get('[data-testid="board-insert-error"]').text()).toBe('请填写 URL')
    expect(opsWrites(hub)).toHaveLength(0)
    await form.get('[data-testid="board-insert-url"]').setValue('/files/new.png')
    await form.get('[data-testid="board-insert-save"]').trigger('submit')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([{ op: 'insert', type: 'image', url: '/files/new.png' }])
    expect(wrapper.find('[data-testid="board-empty"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="board-node"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="board-node"]').attributes('data-node-type')).toBe('image')
  })

  it('renders one left toolbar with a handler column and a stacked insert-above (+) / link column, vertically centered in the gutter, revealed on hover/focus (feedback 201)', async () => {
    const { wrapper, hub } = await openBoard()
    // No persistent per-node toolbar or edit icon exists.
    expect(wrapper.findAll('[data-testid="board-node-tools"]')).toHaveLength(0)
    expect(wrapper.find('[data-testid="board-node-edit"]').exists()).toBe(false)

    const node = wrapper.get('#n2b4')
    Object.defineProperty(node.element, 'offsetLeft', { configurable: true, value: 120 })
    Object.defineProperty(node.element, 'offsetTop', { configurable: true, value: 40 })
    Object.defineProperty(node.element, 'offsetHeight', { configurable: true, value: 48 })
    await node.trigger('mouseenter')
    await nextTick()

    expect(wrapper.findAll('[data-testid="board-node-tools"]')).toHaveLength(1)
    const tools = wrapper.get('[data-testid="board-node-tools"]')
    expect(tools.attributes('data-node-id')).toBe('n2b4')
    expect(tools.attributes('role')).toBe('toolbar')
    // The row starts after a 60px gutter (feedback 213), so the toolbar never
    // overflows left; its height matches the row so it vertically centers.
    expect((tools.element as HTMLElement).style.top).toBe('40px')
    expect((tools.element as HTMLElement).style.left).toBe('60px')
    expect((tools.element as HTMLElement).style.height).toBe('48px')

    // Only the left group exists, with exactly three buttons in order.
    expect(tools.findAll('.docs-board-tool-group')).toHaveLength(1)
    expect(tools.find('[data-testid="board-node-side-actions"]').exists()).toBe(false)
    const handlers = tools.get('[data-testid="board-node-handlers"]')
    const buttons = handlers.findAll('button')
    expect(buttons.map((button) => button.attributes('data-testid'))).toEqual([
      'board-node-handler',
      'board-insert-before',
      'board-node-quote',
    ])
    for (const button of buttons) {
      expect(button.text().trim()).toBe('')
      expect(button.attributes('aria-label')).toBeTruthy()
      expect(button.attributes('title')).toBeTruthy()
      expect(button.find('svg').exists()).toBe(true)
    }
    // Only the handler is draggable; the row itself is never draggable.
    const handler = handlers.get('[data-testid="board-node-handler"]')
    expect(handler.attributes('draggable')).toBe('true')
    expect(handler.attributes('data-board-drag-handle')).toBeDefined()
    expect(node.attributes('draggable')).toBeUndefined()
    expect(handlers.get('[data-testid="board-insert-before"]').attributes('data-before')).toBe('n2b4')
    expect(handlers.get('[data-testid="board-node-quote"]').attributes('title')).toBe('引用到聊天')
    // Feedback 201: handler is the first column; (+) and link stack in the
    // second column (plus on top, link below), vertically centered in the row.
    const style = boardViewStyle()
    const groupRule = cssRule(style, /\.docs-board-tool-group--left\s*\{([^}]*)\}/)
    expect(groupRule).toMatch(/display:\s*grid/)
    expect(groupRule).toMatch(/grid-template-columns:\s*24px 24px/)
    expect(groupRule).toMatch(/grid-template-rows:\s*24px 24px/)
    expect(groupRule).toMatch(/align-content:\s*center/)
    expect(groupRule).toMatch(/width:\s*var\(--board-tools-gutter\)/)
    expect(cssRule(style, /\.docs-board-tool-group\s*\{([^}]*)\}/)).toMatch(/pointer-events:\s*auto/)
    const handlerRule = cssRule(
      style,
      /\[data-testid='board-node-handler'\]\s*\{([^}]*)\}/,
    )
    expect(handlerRule).toMatch(/grid-column:\s*1/)
    expect(handlerRule).toMatch(/grid-row:\s*1 \/ span 2/)
    const plusRule = cssRule(
      style,
      /\[data-testid='board-insert-before'\]\s*\{([^}]*)\}/,
    )
    expect(plusRule).toMatch(/grid-column:\s*2/)
    expect(plusRule).toMatch(/grid-row:\s*1/)
    const quoteRule = cssRule(
      style,
      /\[data-testid='board-node-quote'\]\s*\{([^}]*)\}/,
    )
    expect(quoteRule).toMatch(/grid-column:\s*2/)
    expect(quoteRule).toMatch(/grid-row:\s*2/)
    for (const testId of [
      'board-node-move-up',
      'board-node-move-down',
      'board-node-move-top',
      'board-node-move-bottom',
      'board-insert-after',
      'board-node-delete',
      'board-node-edit',
    ]) {
      expect(tools.find(`[data-testid="${testId}"]`).exists(), testId).toBe(false)
    }

    // Hovering another block moves the same single group (never one DOM copy per block).
    await node.trigger('mouseleave')
    await nextTick()
    expect(wrapper.findAll('[data-testid="board-node-tools"]')).toHaveLength(0)
    await wrapper.get('#n1a0').trigger('mouseenter')
    await nextTick()
    expect(wrapper.findAll('[data-testid="board-node-tools"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="board-node-tools"]').attributes('data-node-id')).toBe('n1a0')
    expect(wrapper.get('[data-testid="board-insert-before"]').attributes('data-before')).toBe('n1a0')

    // Focus also reveals the group; leaving focus hides it.
    await wrapper.get('#n1a0').trigger('mouseleave')
    await wrapper.get('#n4d5').trigger('focusin')
    await nextTick()
    expect(wrapper.get('[data-testid="board-node-tools"]').attributes('data-node-id')).toBe('n4d5')
    await wrapper.get('#n4d5').trigger('focusout')
    await nextTick()
    expect(wrapper.findAll('[data-testid="board-node-tools"]')).toHaveLength(0)

    // The plus button opens the insert form before the hovered node.
    await wrapper.get('#n2b4').trigger('mouseenter')
    await nextTick()
    await wrapper.get('[data-testid="board-insert-before"]').trigger('click')
    await nextTick()
    const form = wrapper.get('[data-testid="board-insert-form"]')
    await form.get('[data-testid="board-insert-text"]').setValue('插在流程前')
    await form.get('[data-testid="board-insert-save"]').trigger('submit')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'insert', before: 'n2b4', type: 'markdown', text: '插在流程前' },
    ])
    expect(nodeOrder(wrapper)).toHaveLength(5)
    expect(nodeOrder(wrapper)[1]).not.toBe('n2b4')
    expect(nodeOrder(wrapper)[2]).toBe('n2b4')

    // Every editable block keeps its anchor/data hooks and has no forced min-height.
    for (const id of ['n1a0', 'n2b4', 'n3c8', 'n4d5']) {
      const element = wrapper.get(`#${id}`).element as HTMLElement
      expect(element.style.minHeight).toBe('')
      expect(element.id).toBe(id)
      expect(element.getAttribute('data-testid')).toBe('board-node')
      expect(element.getAttribute('data-node-id')).toBe(id)
      expect(element.getAttribute('tabindex')).toBe('-1')
    }
    expect(wrapper.find('[data-testid="board-append-input"]').exists()).toBe(true)
  })
})

describe('board node context menu (feedback 167)', () => {
  it('opens on right click with format choices and actions; closes on Escape and outside click', async () => {
    const { wrapper } = await openBoard()
    const menu = await openContextMenu(wrapper, 'n1a0', 120, 80)
    expect(menu.attributes('role')).toBe('menu')
    expect(menu.text()).toContain('节点 n1a0')
    expect(menu.get('[data-testid="board-context-format-markdown"]').attributes('disabled')).toBeDefined()
    for (const type of ['mermaid', 'link', 'image']) {
      const item = menu.get(`[data-testid="board-context-format-${type}"]`)
      expect(item.attributes('disabled')).toBeUndefined()
      expect(item.attributes('aria-checked')).toBe('false')
    }
    expect(menu.find('[data-testid="board-context-insert-before"]').exists()).toBe(true)
    expect(menu.find('[data-testid="board-context-quote"]').exists()).toBe(true)
    expect(menu.find('[data-testid="board-context-copy-link"]').exists()).toBe(true)
    expect(menu.find('[data-testid="board-context-delete"]').exists()).toBe(true)
    // opens right where the pointer right-clicked (clamped to the viewport)
    expect((menu.element as HTMLElement).style.left).toBe('120px')

    // Escape closes and returns focus to the node.
    await menu.trigger('keydown', { key: 'Escape' })
    await nextTick()
    expect(wrapper.find('[data-testid="board-context-menu"]').exists()).toBe(false)

    // Clicking outside closes it.
    await openContextMenu(wrapper, 'n2b4')
    document.body.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    await nextTick()
    expect(wrapper.find('[data-testid="board-context-menu"]').exists()).toBe(false)

    // Right-clicking a second node replaces the menu target.
    await openContextMenu(wrapper, 'n1a0')
    await openContextMenu(wrapper, 'n2b4')
    expect(wrapper.findAll('[data-testid="board-context-menu"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="board-context-menu"]').text()).toContain('节点 n2b4')
  })

  it('converts formats through board_edit update ops with the node rev and reports conversion conflicts', async () => {
    const { wrapper, hub } = await openBoard()
    await openContextMenu(wrapper, 'n1a0')
    await wrapper.get('[data-testid="board-context-format-mermaid"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'mermaid', text: '# 背景\n\n- 目标一' },
    ])
    expect(wrapper.get('#n1a0').attributes('data-node-type')).toBe('mermaid')
    expect(wrapper.find('[data-testid="board-context-menu"]').exists()).toBe(false)

    // Stale rev -> conflict message + reload keeps the server's newer node.
    hub.boards[PID]![BOARD_PATH]!.nodes[1] = {
      id: 'n2b4',
      rev: 2,
      type: 'markdown',
      text: 'CoS 刚写入的版本',
    }
    await openContextMenu(wrapper, 'n2b4')
    await wrapper.get('[data-testid="board-context-format-mermaid"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(attemptedOps(hub)).toEqual([
      { op: 'update', id: 'n2b4', rev: 1, type: 'mermaid', text: '## 流程\n\n1. 第一步' },
    ])
    expect(wrapper.get('[data-testid="board-action-error"]').text()).toContain('CoS 刚改过这里')
    expect(wrapper.get('#n2b4').attributes('data-node-type')).toBe('markdown')
    expect(wrapper.get('#n2b4').text()).toContain('CoS 刚写入的版本')
  })

  it('converts markdown to link directly for URL text, otherwise opens the inline URL editor that auto-saves the new type', async () => {
    const board: BoardReadResult = {
      projectId: PID,
      path: BOARD_PATH,
      href: '',
      badLines: [],
      nodes: [
        { id: 'n1a0', rev: 1, type: 'markdown', text: 'https://example.com/a' },
        { id: 'n2b4', rev: 1, type: 'markdown', text: '## 标题\n正文' },
        { id: 'n3c8', rev: 1, type: 'link', url: 'https://example.com/docs' },
      ],
    }
    const { wrapper, hub } = await openBoard(boardHub(board))

    await openContextMenu(wrapper, 'n1a0')
    await wrapper.get('[data-testid="board-context-format-link"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'link', url: 'https://example.com/a' },
    ])
    expect(wrapper.get('#n1a0').attributes('data-node-type')).toBe('link')

    // Non-URL text -> inline URL editor; the first URL auto-saves with the new type.
    await openContextMenu(wrapper, 'n2b4')
    await wrapper.get('[data-testid="board-context-format-image"]').trigger('click')
    await nextTick()
    const urlEditor = wrapper.get('#n2b4 [data-testid="board-node-editor"]')
    expect(urlEditor.element.tagName).toBe('INPUT')
    expect(opsWrites(hub)).toHaveLength(1)
    await urlEditor.setValue('/img/new.png')
    await advanceAutoSave()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n2b4', rev: 1, type: 'image', url: '/img/new.png' },
    ])
    expect(wrapper.get('#n2b4').attributes('data-node-type')).toBe('image')
    expect(wrapper.find('#n2b4 [data-testid="board-node-editor"]').exists()).toBe(false)

    // link -> markdown carries the URL as the text.
    await openContextMenu(wrapper, 'n3c8')
    await wrapper.get('[data-testid="board-context-format-markdown"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n3c8', rev: 1, type: 'markdown', text: 'https://example.com/docs' },
    ])
    expect(wrapper.get('#n3c8').attributes('data-node-type')).toBe('markdown')
  })

  it('inserts above, quotes, copies the node link and deletes from the context menu', async () => {
    const { wrapper, hub } = await openBoard()

    await openContextMenu(wrapper, 'n2b4')
    await wrapper.get('[data-testid="board-context-insert-before"]').trigger('click')
    await nextTick()
    const form = wrapper.get('[data-testid="board-insert-form"]')
    await form.get('[data-testid="board-insert-text"]').setValue('右键插入')
    await form.get('[data-testid="board-insert-save"]').trigger('submit')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'insert', before: 'n2b4', type: 'markdown', text: '右键插入' },
    ])

    const quotes = useChatQuoteStore()
    quotes.clearQuotes()
    await openContextMenu(wrapper, 'n2b4')
    await wrapper.get('[data-testid="board-context-quote"]').trigger('click')
    await nextTick()
    expect(quotes.pending).toHaveLength(1)
    expect(quotes.pending[0]!.nodeId).toBe('n2b4')

    const writeText = vi.fn(async () => undefined)
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    })
    await openContextMenu(wrapper, 'n2b4')
    await wrapper.get('[data-testid="board-context-copy-link"]').trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining('#n2b4'))

    await openContextMenu(wrapper, 'n4d5')
    await wrapper.get('[data-testid="board-context-delete"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([{ op: 'delete', id: 'n4d5', rev: 1 }])
    expect(wrapper.find('#n4d5').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="board-node"]')).toHaveLength(4)
  })

  it('keeps the node when a context-menu delete conflicts with a newer CoS revision', async () => {
    const { wrapper, hub } = await openBoard()
    hub.boards[PID]![BOARD_PATH]!.nodes[3] = {
      id: 'n4d5',
      rev: 3,
      type: 'image',
      url: '/files/newer.png',
    }
    await openContextMenu(wrapper, 'n4d5')
    await wrapper.get('[data-testid="board-context-delete"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(attemptedOps(hub)).toEqual([{ op: 'delete', id: 'n4d5', rev: 1 }])
    expect(wrapper.get('[data-testid="board-action-error"]').text()).toContain('CoS 刚改过这里')
    expect(wrapper.find('#n4d5').exists()).toBe(true)
    expect(wrapper.get('#n4d5').attributes('data-node-type')).toBe('image')
  })
})

describe('board move and reorder (T4)', () => {
  it('starts drags only from the handler, drops before/after by pointer position, skips self/no-op drops and restores order on failure', async () => {
    const { wrapper, hub } = await openBoard()
    const n1 = wrapper.get('#n1a0').element
    const n2 = wrapper.get('#n2b4').element
    mockRect(n1, 100, 100)
    mockRect(n2, 200, 100)

    // Dragging the row itself is not allowed (only the handler starts a drag).
    fireDrag(n2, 'dragstart')
    await nextTick()
    fireDrag(n1, 'dragover', { clientY: 110 })
    await nextTick()
    expect(wrapper.get('#n1a0').attributes('data-drop-position')).toBeUndefined()
    fireDrag(n1, 'drop', { clientY: 110 })
    await nextTick()
    expect(opsWrites(hub)).toHaveLength(0)

    await wrapper.get('#n2b4').trigger('mouseenter')
    await nextTick()
    const dragStartFromHandler = async () => {
      const handler = wrapper.get('[data-testid="board-node-handler"]')
      expect(handler.attributes('draggable')).toBe('true')
      fireDrag(handler.element, 'dragstart')
      await nextTick()
    }

    // Self drop: no write.
    await dragStartFromHandler()
    fireDrag(n2, 'dragover', { clientY: 220 })
    await nextTick()
    fireDrag(n2, 'drop', { clientY: 220 })
    await nextTick()
    expect(opsWrites(hub)).toHaveLength(0)

    // Drag n2 onto the top half of n1 => before n1.
    await wrapper.get('#n2b4').trigger('mouseenter')
    await nextTick()
    await dragStartFromHandler()
    fireDrag(n1, 'dragover', { clientY: 110 })
    await nextTick()
    expect(wrapper.get('#n1a0').attributes('data-drop-position')).toBe('before')
    fireDrag(n1, 'drop', { clientY: 110 })
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([{ op: 'move', id: 'n2b4', before: 'n1a0' }])
    expect(nodeOrder(wrapper)).toEqual(['n2b4', 'n1a0', 'n3c8', 'n4d5'])

    // No-op: n2 is already immediately before n1; dropping it before n1 does nothing.
    const n2After = wrapper.get('#n2b4').element
    const n1After = wrapper.get('#n1a0').element
    mockRect(n2After, 100, 100)
    mockRect(n1After, 200, 100)
    await wrapper.get('#n2b4').trigger('mouseenter')
    await nextTick()
    await dragStartFromHandler()
    fireDrag(n1After, 'dragover', { clientY: 210 })
    await nextTick()
    fireDrag(n1After, 'drop', { clientY: 210 })
    await nextTick()
    expect(opsWrites(hub)).toHaveLength(1)

    // Drag failure keeps the original order and reports the error.
    const failing = boardHub()
    failBoardOps(failing, 500, 'INTERNAL', 'move failed')
    const failingMounted = await openBoard(failing)
    const failingWrapper = failingMounted.wrapper
    const failN1 = failingWrapper.get('#n1a0').element
    const failN2 = failingWrapper.get('#n2b4').element
    mockRect(failN1, 100, 100)
    mockRect(failN2, 200, 100)
    await failingWrapper.get('#n2b4').trigger('mouseenter')
    await nextTick()
    const failHandler = failingWrapper.get('[data-testid="board-node-handler"]')
    fireDrag(failHandler.element, 'dragstart')
    await nextTick()
    fireDrag(failN1, 'dragover', { clientY: 110 })
    await nextTick()
    fireDrag(failN1, 'drop', { clientY: 110 })
    await flushPromises()
    expect(attemptedOps(failing)).toEqual([{ op: 'move', id: 'n2b4', before: 'n1a0' }])
    expect(failingWrapper.get('[data-testid="board-action-error"]').text()).toBe('move failed')
    expect(nodeOrder(failingWrapper)).toEqual(['n1a0', 'n2b4', 'n3c8', 'n4d5'])
  })

  it('drags with real pointer events from the handler: lifted block, drop line, one move op, and cancel/no-op paths (feedback 217)', async () => {
    const { wrapper, hub } = await openBoard()
    const n1 = wrapper.get('#n1a0').element
    const n2 = wrapper.get('#n2b4').element
    const n3 = wrapper.get('#n3c8').element
    const n4 = wrapper.get('#n4d5').element
    mockRect(n1, 100, 100) // 100..200
    mockRect(n2, 200, 100) // 200..300
    mockRect(n3, 300, 100) // 300..400
    mockRect(n4, 400, 100) // 400..500

    const startDragFromN2 = async () => {
      await wrapper.get('#n2b4').trigger('mouseenter')
      await nextTick()
      const handler = wrapper.get('[data-testid="board-node-handler"]').element
      firePointer(handler, 'pointerdown', { clientX: 50, clientY: 250 })
      firePointer(window, 'pointermove', { clientX: 50, clientY: 110 })
      await nextTick()
    }

    // Press + move above n1's midpoint => lift n2 and show the drop line before n1.
    await startDragFromN2()
    expect(wrapper.get('#n2b4').classes()).toContain('is-dragging')
    expect(wrapper.get('.docs-board-drag-ghost').attributes('style') ?? '').not.toContain('display: none')
    expect(wrapper.get('#n1a0').attributes('data-drop-position')).toBe('before')
    firePointer(window, 'pointerup', { clientX: 50, clientY: 110 })
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([{ op: 'move', id: 'n2b4', before: 'n1a0' }])
    expect(nodeOrder(wrapper)).toEqual(['n2b4', 'n1a0', 'n3c8', 'n4d5'])
    expect(wrapper.get('#n2b4').classes()).not.toContain('is-dragging')
    expect(wrapper.get('.docs-board-drag-ghost').attributes('style')).toContain('display: none')

    // Escape cancels an in-flight pointer drag without writing a move op.
    const writesBeforeCancel = opsWrites(hub).length
    await startDragFromN2()
    expect(wrapper.get('#n2b4').classes()).toContain('is-dragging')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
    await nextTick()
    expect(wrapper.get('#n2b4').classes()).not.toContain('is-dragging')
    firePointer(window, 'pointerup', { clientX: 50, clientY: 110 })
    await flushPromises()
    expect(opsWrites(hub)).toHaveLength(writesBeforeCancel)
    expect(nodeOrder(wrapper)).toEqual(['n2b4', 'n1a0', 'n3c8', 'n4d5'])
  })
})

describe('board update conflicts (T4)', () => {
  it('update conflict shows actual latest rev/content with draft preserved; retry uses actual.rev and succeeds', async () => {
    const { wrapper, hub } = await openBoard()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', 'Boss 的本地草稿')
    // CoS changed the same node behind our back (rev 2).
    hub.boards[PID]![BOARD_PATH]!.nodes[0] = {
      id: 'n1a0',
      rev: 2,
      type: 'markdown',
      text: 'CoS 的最新内容',
    }
    await advanceAutoSave()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: 'Boss 的本地草稿' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]!.text).toBe('CoS 的最新内容')
    const conflict = wrapper.get('#n1a0 [data-testid="board-conflict"]')
    expect(conflict.text()).toContain('CoS 刚改过这里')
    expect(conflict.text()).toContain('rev 2')
    expect(conflict.get('[data-testid="board-conflict-actual"]').text()).toBe('CoS 的最新内容')
    expect(tiptap(wrapper, 'n1a0').getMarkdown()).toBe('Boss 的本地草稿')

    await conflict.get('[data-testid="board-conflict-retry"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 2, type: 'markdown', text: 'Boss 的本地草稿' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]).toMatchObject({ rev: 3, text: 'Boss 的本地草稿' })
    expect(wrapper.find('#n1a0 [data-testid="board-conflict"]').exists()).toBe(false)
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('Boss 的本地草稿')
  })

  it('abandoning a conflicted update shows the latest server content without overwriting', async () => {
    const { wrapper, hub } = await openBoard()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', '将被放弃的草稿')
    hub.boards[PID]![BOARD_PATH]!.nodes[0] = { id: 'n1a0', rev: 2, type: 'markdown', text: '服务端最新' }
    await advanceAutoSave()
    await wrapper.get('#n1a0 [data-testid="board-conflict-cancel"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(wrapper.find('#n1a0 [data-testid="board-conflict"]').exists()).toBe(false)
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('服务端最新')
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]!.text).toBe('服务端最新')
  })
})

describe('board editing + SSE collaboration (T4)', () => {
  it('keeps the draft when SSE updates the same node and shows the remote warning; adopting latest drops the draft', async () => {
    const { wrapper, hub } = await openBoard()
    const events = useEventsStore()
    events.start()
    await flushSse()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', '我的本地草稿')
    const remote = { ...hub.boards[PID]![BOARD_PATH]!.nodes[0]!, rev: 2, text: 'CoS 刚写入的内容' }
    hub.boards[PID]![BOARD_PATH]!.nodes[0] = remote
    hub.pushSse('board.updated', {
      projectId: PID,
      path: BOARD_PATH,
      changed: [remote],
      changedIds: ['n1a0'],
      action: 'edit',
      actorId: 'cos',
    })
    await flushSse()
    await nextTick()
    expect(tiptap(wrapper, 'n1a0').getMarkdown()).toBe('我的本地草稿')
    const hint = wrapper.get('#n1a0 [data-testid="board-node-remote-hint"]')
    expect(hint.text()).toContain('CoS 刚改过这里')
    expect(hint.text()).toContain('rev 2')
    expect(hint.get('[data-testid="board-node-remote-actual"]').text()).toBe('CoS 刚写入的内容')

    await hint.get('[data-testid="board-node-adopt"]').trigger('click')
    await nextTick()
    expect(wrapper.find('#n1a0 [data-testid="board-node-remote-hint"]').exists()).toBe(false)
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('CoS 刚写入的内容')
  })

  it('uses the original rev when auto-saving after a remote hint, entering conflict without overwriting', async () => {
    const { wrapper, hub } = await openBoard()
    const events = useEventsStore()
    events.start()
    await flushSse()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', '本地草稿')
    const remote = { ...hub.boards[PID]![BOARD_PATH]!.nodes[0]!, rev: 2, text: 'CoS 远端版本' }
    hub.boards[PID]![BOARD_PATH]!.nodes[0] = remote
    hub.pushSse('board.updated', {
      projectId: PID,
      path: BOARD_PATH,
      changed: [remote],
      changedIds: ['n1a0'],
      action: 'edit',
      actorId: 'cos',
    })
    await flushSse()
    await nextTick()
    expect(wrapper.find('#n1a0 [data-testid="board-node-remote-hint"]').exists()).toBe(true)
    await advanceAutoSave()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '本地草稿' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]!.text).toBe('CoS 远端版本')
    expect(wrapper.get('#n1a0 [data-testid="board-conflict"]').text()).toContain('CoS 刚改过这里')
    expect(wrapper.get('#n1a0 [data-testid="board-conflict-actual"]').text()).toBe('CoS 远端版本')
    expect(tiptap(wrapper, 'n1a0').getMarkdown()).toBe('本地草稿')
    await wrapper.get('#n1a0 [data-testid="board-conflict-retry"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 2, type: 'markdown', text: '本地草稿' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]).toMatchObject({ rev: 3, text: '本地草稿' })
  })

  it('keeps editing draft A when SSE changes node B, and saving A still succeeds with its own rev', async () => {
    const { wrapper, hub } = await openBoard()
    const events = useEventsStore()
    events.start()
    await flushSse()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', 'A 草稿')
    const remoteB = { ...hub.boards[PID]![BOARD_PATH]!.nodes[1]!, rev: 2, text: '## 流程\n\nCoS 更新 B' }
    hub.boards[PID]![BOARD_PATH]!.nodes[1] = remoteB
    hub.pushSse('board.updated', {
      projectId: PID,
      path: BOARD_PATH,
      changed: [remoteB],
      changedIds: ['n2b4'],
      action: 'edit',
      actorId: 'cos',
    })
    await flushSse()
    await nextTick()
    expect(tiptap(wrapper, 'n1a0').getMarkdown()).toBe('A 草稿')
    expect(wrapper.find('#n1a0 [data-testid="board-node-remote-hint"]').exists()).toBe(false)
    expect(wrapper.get('#n2b4').text()).toContain('CoS 更新 B')
    expect(wrapper.get('#n2b4').classes()).toContain('is-board-highlight')

    await advanceAutoSave()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: 'A 草稿' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]).toMatchObject({ rev: 2, text: 'A 草稿' })
    await blurEditor(wrapper, 'n1a0')
    await vi.advanceTimersByTimeAsync(AUTOSAVE_MS)
    await flushPromises()
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
  })

  it('own-save SSE echo does not duplicate nodes, reopen the editor, or trigger an extra reload', async () => {
    const { wrapper, hub } = await openBoard()
    const events = useEventsStore()
    events.start()
    await flushSse()
    await startEdit(wrapper, 'n1a0')
    await editMarkdown(wrapper, 'n1a0', '保存的新内容')
    await advanceAutoSave()
    await nextTick()
    const saved = hub.boards[PID]![BOARD_PATH]!.nodes[0]!
    expect(saved).toMatchObject({ rev: 2, text: '保存的新内容' })
    const getsAfterSave = boardGets(hub)
    hub.pushSse('board.updated', {
      projectId: PID,
      path: BOARD_PATH,
      changed: [saved],
      changedIds: ['n1a0'],
      action: 'edit',
      actorId: 'boss',
    })
    await flushSse()
    await nextTick()
    expect(boardGets(hub)).toBe(getsAfterSave)
    expect(wrapper.findAll('[data-testid="board-node"]')).toHaveLength(4)
    expect(wrapper.find('#n1a0 [data-testid="board-conflict"]').exists()).toBe(false)
    expect(wrapper.findAll('#n1a0')).toHaveLength(1)
    console.log('DEBUG7 editor', wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists(), 'active', document.activeElement?.tagName, document.activeElement?.getAttribute('data-testid'), 'node html', wrapper.get('#n1a0').html().slice(0, 200))
    await blurEditor(wrapper, 'n1a0')
    await vi.advanceTimersByTimeAsync(AUTOSAVE_MS)
    await flushPromises()
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.get('#n1a0').text()).toContain('保存的新内容')
  })
})

describe('board polish: toolbar hover, TOC, edit parity, compact rows, width and mermaid (feedback 200-206)', () => {
  it('keeps the toolbar open while the pointer moves from a block into the toolbar and hides only after leaving both (feedback 206)', async () => {
    const { wrapper } = await openBoard()
    const node = wrapper.get('#n2b4')
    await node.trigger('mouseenter')
    await nextTick()
    const visible = () => wrapper.find('[data-testid="board-node-tools"]').exists()
    const layout = wrapper.get('.docs-board-layout')
    const handler = wrapper.get('[data-testid="board-node-handler"]')

    // Moving straight into the toolbar (relatedTarget inside tools) keeps it open.
    await node.trigger('mouseleave', { relatedTarget: handler.element })
    await vi.advanceTimersByTimeAsync(400)
    await nextTick()
    expect(visible()).toBe(true)
    expect(wrapper.get('[data-testid="board-node-tools"]').attributes('data-node-id')).toBe('n2b4')

    // Crossing the gutter gap reports the layout as relatedTarget: hiding is
    // delayed, and entering the toolbar cancels it before the pointer arrives.
    await node.trigger('mouseleave', { relatedTarget: layout.element })
    await vi.advanceTimersByTimeAsync(40)
    await nextTick()
    expect(visible()).toBe(true)
    await wrapper.get('[data-testid="board-node-tools"]').trigger('mouseenter')
    await vi.advanceTimersByTimeAsync(400)
    await nextTick()
    expect(visible()).toBe(true)

    // Leaving the toolbar into the block keeps it; leaving both hides it after the delay.
    await wrapper.get('[data-testid="board-node-tools"]').trigger('mouseleave', { relatedTarget: node.element })
    await vi.advanceTimersByTimeAsync(400)
    await nextTick()
    expect(visible()).toBe(true)
    await wrapper.get('[data-testid="board-node-tools"]').trigger('mouseleave', { relatedTarget: layout.element })
    await vi.advanceTimersByTimeAsync(40)
    await nextTick()
    expect(visible()).toBe(true)
    await vi.advanceTimersByTimeAsync(400)
    await nextTick()
    expect(visible()).toBe(false)

    // The toolbar buttons stay clickable after the hover path reached them.
    await node.trigger('mouseenter')
    await nextTick()
    await wrapper.get('[data-testid="board-insert-before"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(wrapper.find('[data-testid="board-insert-form"]').exists()).toBe(true)
    await wrapper.get('[data-testid="board-insert-cancel"]').trigger('click')
    await nextTick()

    // Keyboard focus still reveals the toolbar.
    await wrapper.get('#n4d5').trigger('focusin')
    await nextTick()
    expect(visible()).toBe(true)
    expect(wrapper.get('[data-testid="board-node-tools"]').attributes('data-node-id')).toBe('n4d5')
  })

  it('keeps read and edit layout identical and focuses the editor without scroll-into-view (feedback 202)', async () => {
    const { wrapper } = await openBoard()
    const style = boardViewStyle()
    const editingRule = cssRule(style, /\.docs-board-node\.is-editing\s*\{([^}]*)\}/)
    for (const prop of [/padding/, /margin/, /border/, /min-height/, /font-size/, /line-height/, /\bheight\s*:/]) {
      expect(editingRule).not.toMatch(prop)
    }
    expect(editingRule).toMatch(/background:/)
    const inlineEditRule = cssRule(style, /\.docs-board-inline-edit\s*\{([^}]*)\}/)
    expect(inlineEditRule).not.toMatch(/padding|margin|border|min-height/)
    const richEditorRule = cssRule(
      style,
      /\.docs-board-rich-editor :deep\(\.docs-board-prosemirror\)\s*\{([^}]*)\}/,
    )
    expect(richEditorRule).not.toMatch(/padding|margin|border/)
    expect(richEditorRule).not.toMatch(/min-height:\s*[1-9]/)
    // The WYSIWYG editor shares the read render's exact typography.
    expect(style).toMatch(
      /\.board-markdown :deep\(h1\),\s*\.docs-board-rich-editor :deep\(\.docs-board-prosemirror h1\)\s*\{[^}]*font-size:\s*var\(--font-size-4xl\)[^}]*line-height:\s*var\(--line-height-1-55\)/s,
    )
    expect(style).toMatch(
      /\.board-markdown :deep\(h2\),\s*\.docs-board-rich-editor :deep\(\.docs-board-prosemirror h2\)\s*\{[^}]*font-size:\s*var\(--font-size-3xl\)[^}]*line-height:\s*var\(--line-height-1-55\)/s,
    )
    expect(style).toMatch(
      /\.board-markdown :deep\(p\),\s*\.docs-board-rich-editor :deep\(\.docs-board-prosemirror p\)\s*\{[^}]*font-size:\s*var\(--font-size-xl\)[^}]*line-height:\s*var\(--line-height-1-55\)/s,
    )

    // Entering edit only toggles the state class; the block keeps no inline box styles.
    const before = wrapper.get('#n1a0').element as HTMLElement
    expect(before.style.minHeight).toBe('')
    expect(before.style.height).toBe('')
    await startEdit(wrapper, 'n1a0')
    const editing = wrapper.get('#n1a0').element as HTMLElement
    expect(editing.classList.contains('is-editing')).toBe(true)
    expect(editing.style.minHeight).toBe('')
    expect(editing.style.height).toBe('')
    expect(editing.style.padding).toBe('')
    expect(editing.style.border).toBe('')

    // Autofocus places the caret at the block end without a scrollIntoView transaction.
    const editor = tiptap(wrapper, 'n1a0')
    expect(editor.state.selection.from).toBeGreaterThan(1)
    // No trailing empty paragraph is injected into the edit view (layout parity).
    const lastChild = editor.state.doc.lastChild
    expect(lastChild && lastChild.type.name === 'paragraph' && lastChild.content.size === 0).toBe(false)
    const scrolled: boolean[] = []
    editor.on('transaction', ({ transaction }) => scrolled.push(transaction.scrolledIntoView))
    richEditor(wrapper, 'n1a0').vm.focusEnd()
    expect(scrolled).not.toContain(true)
    expect(editor.state.selection.from).toBeGreaterThan(1)
  })

  it('drops the 56px row min-height and uses compact vertical padding (feedback 203)', async () => {
    const style = boardViewStyle()
    const nodeRule = cssRule(style, /\.docs-board-node\s*\{([^}]*)\}/)
    expect(nodeRule).not.toMatch(/min-height/)
    expect(nodeRule).toMatch(/padding:\s*var\(--space-0-5\) 0/)
    expect(style).not.toMatch(/--board-tools-size/)
    const { wrapper } = await openBoard()
    for (const node of wrapper.findAll('[data-testid="board-node"]')) {
      const element = node.element as HTMLElement
      expect(element.style.minHeight).toBe('')
      expect(element.getAttribute('data-testid')).toBe('board-node')
      expect(element.getAttribute('data-node-id')).toBeTruthy()
      expect(element.id).toBe(element.getAttribute('data-node-id'))
    }
  })

  it('scales mermaid SVGs to the full content width (feedback 204)', () => {
    const style = boardViewStyle()
    const svgRule = cssRule(
      style,
      /\.docs-board-node \.board-mermaid :deep\(\.md-mermaid-diagram svg\)\s*\{([^}]*)\}/,
    )
    expect(svgRule).toMatch(/width:\s*100%\s*!important/)
    expect(svgRule).toMatch(/max-width:\s*none\s*!important/)
    expect(svgRule).toMatch(/height:\s*auto/)
  })

  it('lets the board content grow full width without reserving a TOC column (feedback 205)', () => {
    const style = boardViewStyle()
    expect(style).not.toMatch(/docs-board-layout--with-toc\s+\.docs-board-main/)
    expect(style).not.toMatch(/padding-right:\s*calc\(var\(--board-toc-width\)/)
    const mainRule = cssRule(style, /\.docs-board-main\s*\{([^}]*)\}/)
    expect(mainRule).toMatch(/padding-right:\s*var\(--space-5\)/)
  })

  it('styles the TOC as a card with a round ghost toggle and a collapsed 目录 pill (feedback 200)', async () => {
    const style = boardViewStyle()
    const tocRule = cssRule(style, /\.board-toc\s*\{([^}]*)\}/)
    expect(tocRule).toMatch(/border-radius:\s*var\(--radius-2xl\)/)
    expect(tocRule).toMatch(/padding:\s*var\(--space-2\) var\(--space-2\) var\(--space-2-5\)/)
    expect(tocRule).toMatch(/box-shadow:/)
    const toggleRule = cssRule(style, /\.board-toc-toggle\s*\{([^}]*)\}/)
    expect(toggleRule).toMatch(/width:\s*36px/)
    expect(toggleRule).toMatch(/height:\s*36px/)
    expect(toggleRule).toMatch(/border-radius:\s*var\(--radius-pill\)/)
    expect(toggleRule).toMatch(/border:\s*1px solid transparent/)
    expect(toggleRule).toMatch(/background:\s*transparent/)
    expect(style).toMatch(/\.board-toc-toggle:hover\s*\{[^}]*background:\s*var\(--sheet-2\)/s)
    expect(style).toMatch(/\.board-toc-toggle:focus-visible\s*\{[^}]*outline:/s)
    const collapsedToggle = cssRule(
      style,
      /\.board-toc\.is-collapsed \.board-toc-toggle\s*\{([^}]*)\}/,
    )
    expect(collapsedToggle).toMatch(/width:\s*auto/)
    expect(collapsedToggle).toMatch(/border-color:\s*var\(--hair\)/)
    const headerRule = cssRule(style, /\.board-toc-head\s*\{([^}]*)\}/)
    expect(headerRule).toMatch(/border-bottom:\s*1px solid var\(--hair\)/)
    const currentRule = cssRule(style, /\.board-toc-item\.is-current\s*\{([^}]*)\}/)
    expect(currentRule).not.toMatch(/border-left/)
    expect(currentRule).toMatch(/background:/)

    const { wrapper } = await openBoard(boardHub(singleLineBoard()))
    expect(wrapper.get('[data-testid="board-toc-title"]').text()).toBe('目录')
    const toggle = wrapper.get('[data-testid="board-toc-toggle"]')
    expect(toggle.text().trim()).toBe('')
    await toggle.trigger('click')
    expect(toggle.text().trim()).toBe('目录')
    expect(toggle.find('svg').exists()).toBe(true)
    expect(toggle.attributes('title')).toBe('展开目录')
  })
})

describe('whiteboard visual pack (feedback 212-216: #27/#28/#29/#30)', () => {
  it('#27 renders the insert form with design-system controls and keeps type switching', async () => {
    const empty: BoardReadResult = { projectId: PID, path: BOARD_PATH, href: '', nodes: [], badLines: [] }
    const { wrapper } = await openBoard(boardHub(empty))
    await wrapper.get('[data-testid="board-insert-empty"]').trigger('click')
    await nextTick()
    const form = wrapper.get('[data-testid="board-insert-form"]')
    expect(form.find('.docs-board-insert-fields').exists()).toBe(true)
    expect(form.find('.ui-field').exists()).toBe(true)
    const typeSelect = form.get('[data-testid="board-insert-type"]')
    expect(typeSelect.element.tagName).toBe('SELECT')
    expect(typeSelect.classes()).toContain('ui-control')
    expect(form.get('[data-testid="board-insert-text"]').element.tagName).toBe('TEXTAREA')
    const save = form.get('[data-testid="board-insert-save"]')
    expect(save.classes()).toContain('ui-btn')
    expect(save.classes()).toContain('btn-solid')
    expect(save.attributes('type')).toBe('submit')
    expect(form.get('[data-testid="board-insert-cancel"]').classes()).toContain('ui-btn')
    // Link/image types swap the content field for a URL input.
    await typeSelect.setValue('link')
    await nextTick()
    expect(form.find('[data-testid="board-insert-url"]').exists()).toBe(true)
    expect(form.find('[data-testid="board-insert-text"]').exists()).toBe(false)
    // The form collapses to a single column on narrow screens (390px).
    const formSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/docs/BoardInsertForm.vue'),
      'utf8',
    )
    expect(formSource).toMatch(/@media\s*\(max-width:\s*640px\)/)
    expect(formSource).toMatch(/grid-template-columns:\s*minmax\(0,\s*1fr\)/)
  })

  it('#28 compacts the TOC items and the left tool gutter', () => {
    const style = boardViewStyle()
    expect(style).toMatch(/--board-tools-gutter:\s*60px/)
    expect(style).toMatch(/--board-toc-width:\s*172px/)
    const navRule = cssRule(style, /\.board-toc-nav\s*\{([^}]*)\}/)
    expect(navRule).toMatch(/gap:\s*0/)
    expect(navRule).toMatch(/padding-top:\s*var\(--space-1\)/)
    const itemRule = cssRule(style, /\.board-toc-item\s*\{([^}]*)\}/)
    expect(itemRule).toMatch(/padding:\s*var\(--space-1\) var\(--space-2\)/)
  })

  it('#29 aligns append/inline-field typography with the reading body and keeps five block types in parity', () => {
    const style = boardViewStyle()
    const appendRule = cssRule(style, /\.docs-board-append-input\s*\{([^}]*)\}/)
    expect(appendRule).toMatch(/font-size:\s*var\(--font-size-xl\)/)
    expect(appendRule).toMatch(/line-height:\s*var\(--line-height-1-55\)/)
    const editorRule = cssRule(style, /\.docs-board-inline-editor\s*\{([^}]*)\}/)
    expect(editorRule).toMatch(/font-size:\s*var\(--font-size-xl\)/)
    expect(editorRule).toMatch(/line-height:\s*var\(--line-height-1-55\)/)
    // heading / paragraph / list / quote / code share one rule for read + edit.
    for (const selector of ['h1', 'p', 'ul', 'li', 'blockquote', 'pre', 'code']) {
      const readSel = new RegExp(`\\.board-markdown :deep\\(${selector}\\)`)
      const editSel = new RegExp(`\\.docs-board-rich-editor :deep\\(\\.docs-board-prosemirror ${selector}\\)`)
      expect(style, selector).toMatch(readSel)
      expect(style, selector).toMatch(editSel)
    }
    expect(style).toMatch(/\.board-markdown :deep\(pre\),\s*\.docs-board-rich-editor :deep\(\.docs-board-prosemirror pre\)\s*\{[^}]*font-size:\s*var\(--font-size-md\)/s)
  })

  it('#30 keeps highlight for explicit TOC jumps while blur does not leave one behind', async () => {
    const scrollSpy = vi.fn()
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: scrollSpy,
    })
    const { wrapper } = await openBoard(boardHub(singleLineBoard()))
    const items = wrapper.findAll('[data-testid="board-toc-item"]')
    expect(items.map((item) => item.text())).toEqual(['记账本 issue 白板', '目标'])
    await items[1]!.trigger('click')
    await flushPromises()
    await nextTick()
    expect(scrollSpy).toHaveBeenCalled()
    expect(wrapper.get('#h2').classes()).toContain('is-board-highlight')
    window.history.replaceState(null, '', window.location.pathname)
  })
})
