import { nextTick } from 'vue'
import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Editor } from '@tiptap/vue-3'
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
    expect(wrapper.get('#n1a0').classes()).toContain('is-board-highlight')
    expect(scrollSpy).toHaveBeenCalled()
    expect(wrapper.findAll('[data-testid="board-toc-item"]')[0]!.text()).toBe('新背景')

    const writeText = vi.fn(async () => undefined)
    Object.defineProperty(window.navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    })
    await wrapper.get('[data-testid="docs-more-menu"]').trigger('click')
    await nextTick()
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

  it('renders one shared split toolbar: 4 move handlers on the left and 2 vertical actions on the right, revealed on hover/focus', async () => {
    const { wrapper, hub } = await openBoard()
    // No persistent per-node toolbar or edit icon exists.
    expect(wrapper.findAll('[data-testid="board-node-tools"]')).toHaveLength(0)
    expect(wrapper.find('[data-testid="board-node-edit"]').exists()).toBe(false)

    const node = wrapper.get('#n2b4')
    Object.defineProperty(node.element, 'offsetLeft', { configurable: true, value: 120 })
    Object.defineProperty(node.element, 'offsetTop', { configurable: true, value: 40 })
    await node.trigger('mouseenter')
    await nextTick()

    expect(wrapper.findAll('[data-testid="board-node-tools"]')).toHaveLength(1)
    const tools = wrapper.get('[data-testid="board-node-tools"]')
    expect(tools.attributes('data-node-id')).toBe('n2b4')
    expect(tools.attributes('role')).toBe('toolbar')
    expect((tools.element as HTMLElement).style.top).toBe('40px')
    expect((tools.element as HTMLElement).style.left).toBe('120px')

    const handlers = tools.get('[data-testid="board-node-handlers"]')
    expect(handlers.findAll('button')).toHaveLength(4)
    for (const testId of ['board-node-move-up', 'board-node-move-down', 'board-node-move-top', 'board-node-move-bottom']) {
      const button = handlers.get(`[data-testid="${testId}"]`)
      expect(button.text().trim()).toBe('')
      expect(button.attributes('aria-label')).toBeTruthy()
      expect(button.attributes('title')).toBeTruthy()
      expect(button.find('svg').exists()).toBe(true)
    }
    expect(handlers.find('[data-testid="board-node-edit"]').exists()).toBe(false)
    expect(tools.find('[data-testid="board-insert-after"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="board-node-delete"]').exists()).toBe(false)

    const side = tools.get('[data-testid="board-node-side-actions"]')
    expect(side.findAll('button')).toHaveLength(2)
    expect(side.get('[data-testid="board-insert-before"]').attributes('data-before')).toBe('n2b4')
    expect(side.find('[data-testid="board-node-quote"]').exists()).toBe(true)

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

    // The insert-before button opens the insert form before the hovered node.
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

    // Every editable block reserves at least the handler height; the bottom empty line always exists.
    for (const id of ['n1a0', 'n2b4', 'n3c8', 'n4d5']) {
      expect((wrapper.get(`#${id}`).element as HTMLElement).style.minHeight).toBe('56px')
    }
    expect(wrapper.find('[data-testid="board-append-input"]').exists()).toBe(true)
  })

  it('moves blocks up/down/to top/to bottom from the left handlers and disables boundary moves', async () => {
    const { wrapper, hub } = await openBoard()
    await hoverNode(wrapper, 'n2b4')
    const up = wrapper.get('[data-testid="board-node-move-up"]')
    const down = wrapper.get('[data-testid="board-node-move-down"]')
    expect(up.attributes('disabled')).toBeUndefined()
    expect(down.attributes('disabled')).toBeUndefined()

    await down.trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([{ op: 'move', id: 'n2b4', after: 'n3c8' }])

    await hoverNode(wrapper, 'n3c8')
    await wrapper.get('[data-testid="board-node-move-top"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([{ op: 'move', id: 'n3c8', before: 'n1a0' }])

    // n3c8 is now first: up/top are disabled, moving to the end sends a bare move op.
    await hoverNode(wrapper, 'n3c8')
    expect(wrapper.get('[data-testid="board-node-move-up"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="board-node-move-top"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="board-node-move-bottom"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([{ op: 'move', id: 'n3c8' }])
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
  it('drags nodes before/after by pointer position, skips self and no-op drops, and restores order on failure', async () => {
    const { wrapper, hub } = await openBoard()
    const n1 = wrapper.get('#n1a0').element
    const n2 = wrapper.get('#n2b4').element
    mockRect(n1, 100, 100)
    mockRect(n2, 200, 100)

    // Self drop: no write.
    fireDrag(n2, 'dragstart')
    await nextTick()
    fireDrag(n2, 'dragover', { clientY: 220 })
    await nextTick()
    fireDrag(n2, 'drop', { clientY: 220 })
    await nextTick()
    expect(opsWrites(hub)).toHaveLength(0)

    // Drag n2 onto the top half of n1 => before n1.
    fireDrag(n2, 'dragstart')
    await nextTick()
    fireDrag(n1, 'dragover', { clientY: 110 })
    await nextTick()
    expect(wrapper.get('#n1a0').attributes('data-drop-position')).toBe('before')
    fireDrag(n1, 'drop', { clientY: 110 })
    await flushPromises()
    expect(lastOps(hub)).toEqual([{ op: 'move', id: 'n2b4', before: 'n1a0' }])
    expect(nodeOrder(wrapper)).toEqual(['n2b4', 'n1a0', 'n3c8', 'n4d5'])

    // No-op: n2 is already immediately before n1; dropping it before n1 does nothing.
    const n2After = wrapper.get('#n2b4').element
    const n1After = wrapper.get('#n1a0').element
    mockRect(n2After, 100, 100)
    mockRect(n1After, 200, 100)
    fireDrag(n2After, 'dragstart')
    await nextTick()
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
    fireDrag(failN2, 'dragstart')
    await nextTick()
    fireDrag(failN1, 'dragover', { clientY: 110 })
    await nextTick()
    fireDrag(failN1, 'drop', { clientY: 110 })
    await flushPromises()
    expect(attemptedOps(failing)).toEqual([{ op: 'move', id: 'n2b4', before: 'n1a0' }])
    expect(failingWrapper.get('[data-testid="board-action-error"]').text()).toBe('move failed')
    expect(nodeOrder(failingWrapper)).toEqual(['n1a0', 'n2b4', 'n3c8', 'n4d5'])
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
