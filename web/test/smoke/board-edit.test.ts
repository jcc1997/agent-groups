import { nextTick } from 'vue'
import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { BoardReadResult } from '../../src/api/types'
import { useEventsStore } from '../../src/stores/events'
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
): void {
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

async function startEdit(wrapper: VueWrapper, id: string) {
  await wrapper.get(`#${id}`).trigger('click')
  await nextTick()
  return wrapper.get(`#${id} [data-testid="board-node-editor"]`)
}

async function appendViaEmptyLine(
  wrapper: VueWrapper,
  text: string,
  type = 'markdown',
) {
  const input = wrapper.get('[data-testid="board-append-input"]')
  await input.trigger('focus')
  await nextTick()
  if (type !== 'markdown') {
    await wrapper.get('[data-testid="board-append-type"]').setValue(type)
  }
  await input.setValue(text)
  await input.trigger('keydown', { key: 'Enter' })
  await flushPromises()
  await nextTick()
}

afterEach(() => {
  vi.restoreAllMocks()
  delete (window.navigator as unknown as { clipboard?: unknown }).clipboard
})

describe('board in-place node editing (T4)', () => {
  it('edits markdown text, validates empty text, saves update op with rev and highlights the node', async () => {
    const { wrapper, hub } = await openBoard()
    const scrollSpy = vi.fn()
    Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
      configurable: true,
      writable: true,
      value: scrollSpy,
    })
    const editor = await startEdit(wrapper, 'n1a0')
    expect((editor.element as HTMLTextAreaElement).value).toBe('# 背景\n\n- 目标一')

    await editor.setValue('   ')
    await wrapper.get('#n1a0 [data-testid="board-node-save"]').trigger('click')
    await nextTick()
    expect(wrapper.get('#n1a0 [data-testid="board-node-error"]').text()).toBe('请填写节点内容')
    expect(opsWrites(hub)).toHaveLength(0)

    await editor.setValue('# 新背景\n\n- 新目标')
    await wrapper.get('#n1a0 [data-testid="board-node-save"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '# 新背景\n\n- 新目标' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]).toMatchObject({ rev: 2, text: '# 新背景\n\n- 新目标' })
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

  it('edits mermaid/link/image fields with the matching payload and supports Ctrl+Enter / Esc / backend failure', async () => {
    const { wrapper, hub } = await openBoard()
    const linkEditor = await startEdit(wrapper, 'n3c8')
    expect(linkEditor.element.tagName).toBe('INPUT')
    expect((linkEditor.element as HTMLInputElement).value).toBe('https://example.com/docs')
    await linkEditor.setValue('   ')
    await wrapper.get('#n3c8 [data-testid="board-node-save"]').trigger('click')
    await nextTick()
    expect(wrapper.get('#n3c8 [data-testid="board-node-error"]').text()).toBe('请填写 URL')
    expect(opsWrites(hub)).toHaveLength(0)
    await linkEditor.setValue('https://example.com/new')
    await linkEditor.trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n3c8', rev: 1, type: 'link', url: 'https://example.com/new' },
    ])

    const imageEditor = await startEdit(wrapper, 'n4d5')
    expect(imageEditor.element.tagName).toBe('INPUT')
    await imageEditor.setValue('/files/new.png')
    await imageEditor.trigger('keydown', { key: 'Escape' })
    await nextTick()
    expect(wrapper.find('#n4d5 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(opsWrites(hub)).toHaveLength(1)

    const mermaidEditor = await startEdit(wrapper, 'n1a0')
    await mermaidEditor.setValue('# draft')
    await wrapper.get('#n1a0 [data-testid="board-node-cancel"]').trigger('click')
    await nextTick()
    expect(opsWrites(hub)).toHaveLength(1)
  })

  it('edits mermaid as a monospace textarea and image as a URL input with matching payloads and revs', async () => {
    const board: BoardReadResult = {
      projectId: PID,
      path: BOARD_PATH,
      href: '',
      badLines: [],
      nodes: [
        { id: 'm1a2', rev: 5, type: 'mermaid', text: 'graph TD\n  A --> B' },
        { id: 'i3b4', rev: 7, type: 'image', url: '/img/old.png' },
      ],
    }
    const { wrapper, hub } = await openBoard(boardHub(board))
    const mermaidEditor = await startEdit(wrapper, 'm1a2')
    expect(mermaidEditor.element.tagName).toBe('TEXTAREA')
    expect(mermaidEditor.classes()).toContain('is-mono')
    expect((mermaidEditor.element as HTMLTextAreaElement).value).toBe('graph TD\n  A --> B')
    await mermaidEditor.setValue('   ')
    await wrapper.get('#m1a2 [data-testid="board-node-save"]').trigger('click')
    await nextTick()
    expect(wrapper.get('#m1a2 [data-testid="board-node-error"]').text()).toBe('请填写节点内容')
    expect(opsWrites(hub)).toHaveLength(0)
    await mermaidEditor.setValue('graph LR\n  X --> Y')
    await wrapper.get('#m1a2 [data-testid="board-node-save"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'm1a2', rev: 5, type: 'mermaid', text: 'graph LR\n  X --> Y' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]).toMatchObject({ rev: 6, text: 'graph LR\n  X --> Y' })

    const imageEditor = await startEdit(wrapper, 'i3b4')
    expect(imageEditor.element.tagName).toBe('INPUT')
    expect((imageEditor.element as HTMLInputElement).value).toBe('/img/old.png')
    await imageEditor.setValue('  ')
    await wrapper.get('#i3b4 [data-testid="board-node-save"]').trigger('click')
    await nextTick()
    expect(wrapper.get('#i3b4 [data-testid="board-node-error"]').text()).toBe('请填写 URL')
    expect(opsWrites(hub)).toHaveLength(1)
    await imageEditor.setValue(' /img/new.png ')
    await imageEditor.trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'i3b4', rev: 7, type: 'image', url: '/img/new.png' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[1]).toMatchObject({ rev: 8, url: '/img/new.png' })
  })

  it('blocks switching to another node or insert while the current draft is dirty without losing it', async () => {
    const { wrapper, hub } = await openBoard()
    const editor = await startEdit(wrapper, 'n1a0')
    await editor.setValue('未保存的草稿')
    await wrapper.get('#n2b4').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-testid="board-action-error"]').text()).toBe('请先保存或取消当前节点的编辑。')
    expect(wrapper.find('#n2b4 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect((wrapper.get('#n1a0 [data-testid="board-node-editor"]').element as HTMLTextAreaElement).value).toBe(
      '未保存的草稿',
    )
    expect(wrapper.get('[data-testid="board-append-input"]').attributes('disabled')).toBeDefined()
    expect(opsWrites(hub)).toHaveLength(0)

    await wrapper.get('#n1a0 [data-testid="board-node-cancel"]').trigger('click')
    await nextTick()
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    await wrapper.get('#n2b4').trigger('click')
    await nextTick()
    expect(wrapper.find('#n2b4 [data-testid="board-node-editor"]').exists()).toBe(true)
  })

  it('shows a backend error and keeps the draft/editor on non-conflict update failure', async () => {
    const hub = boardHub()
    failBoardOps(hub, 500, 'INTERNAL', 'disk is read-only')
    const { wrapper } = await openBoard(hub)
    const editor = await startEdit(wrapper, 'n1a0')
    await editor.setValue('保留的草稿')
    await wrapper.get('#n1a0 [data-testid="board-node-save"]').trigger('click')
    await flushPromises()
    expect(attemptedOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '保留的草稿' },
    ])
    expect(wrapper.get('#n1a0 [data-testid="board-node-error"]').text()).toBe('disk is read-only')
    expect((wrapper.get('#n1a0 [data-testid="board-node-editor"]').element as HTMLTextAreaElement).value).toBe('保留的草稿')
    expect(wrapper.find('[data-testid="board-node-tools"]').exists()).toBe(false)
  })
})

describe('board insert operations (T4)', () => {
  it('inserts before the first node from the toolbar and at the end via the always-present empty line', async () => {
    const { wrapper, hub } = await openBoard()
    expect(wrapper.find('[data-testid="board-insert-end"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="board-insert-after"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="board-append-input"]').exists()).toBe(true)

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

    await appendViaEmptyLine(wrapper, ' https://example.com/end ', 'link')
    expect(lastOps(hub)).toEqual([
      { op: 'insert', type: 'link', url: 'https://example.com/end' },
    ])
    const order = nodeOrder(wrapper)
    expect(order.at(-1)).toBe(hub.boards[PID]![BOARD_PATH]!.nodes.at(-1)!.id)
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

  it('clicking a block enters seamless inline editing with icon save/cancel buttons and keeps the draft with an error on failure', async () => {
    const hub = boardHub()
    failBoardOps(hub, 400, 'BAD_ARG', 'ops rejected')
    const { wrapper } = await openBoard(hub)
    // No edit icon; clicking the block content starts editing.
    expect(wrapper.find('[data-testid="board-node-edit"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="board-node-editor"]').exists()).toBe(false)
    await wrapper.get('#n1a0').trigger('click')
    await nextTick()
    const editor = wrapper.get('#n1a0 [data-testid="board-node-editor"]')
    expect(editor.classes()).toContain('docs-board-inline-editor')
    expect(editor.classes()).not.toContain('ui-control')
    const save = wrapper.get('#n1a0 [data-testid="board-node-save"]')
    const cancel = wrapper.get('#n1a0 [data-testid="board-node-cancel"]')
    expect(save.text().trim()).toBe('')
    expect(cancel.text().trim()).toBe('')
    expect(save.find('svg').exists()).toBe(true)
    expect(cancel.find('svg').exists()).toBe(true)

    await editor.setValue('草稿节点')
    await save.trigger('click')
    await flushPromises()
    expect(attemptedOps(hub)).toEqual([{ op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '草稿节点' }])
    expect(wrapper.get('#n1a0 [data-testid="board-node-error"]').text()).toBe('ops rejected')
    expect((wrapper.get('#n1a0 [data-testid="board-node-editor"]').element as HTMLTextAreaElement).value).toBe('草稿节点')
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
    const editor = await startEdit(wrapper, 'n1a0')
    await editor.setValue('Boss 的本地草稿')
    // CoS changed the same node behind our back (rev 2).
    hub.boards[PID]![BOARD_PATH]!.nodes[0] = {
      id: 'n1a0',
      rev: 2,
      type: 'markdown',
      text: 'CoS 的最新内容',
    }
    await wrapper.get('#n1a0 [data-testid="board-node-save"]').trigger('click')
    await flushPromises()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: 'Boss 的本地草稿' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]!.text).toBe('CoS 的最新内容')
    const conflict = wrapper.get('#n1a0 [data-testid="board-conflict"]')
    expect(conflict.text()).toContain('CoS 刚改过这里')
    expect(conflict.text()).toContain('rev 2')
    expect(conflict.get('[data-testid="board-conflict-actual"]').text()).toBe('CoS 的最新内容')
    expect((wrapper.get('#n1a0 [data-testid="board-node-editor"]').element as HTMLTextAreaElement).value).toBe(
      'Boss 的本地草稿',
    )

    await conflict.get('[data-testid="board-conflict-retry"]').trigger('click')
    await flushPromises()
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
    const editor = await startEdit(wrapper, 'n1a0')
    await editor.setValue('将被放弃的草稿')
    hub.boards[PID]![BOARD_PATH]!.nodes[0] = { id: 'n1a0', rev: 2, type: 'markdown', text: '服务端最新' }
    await wrapper.get('#n1a0 [data-testid="board-node-save"]').trigger('click')
    await flushPromises()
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
    const editor = await startEdit(wrapper, 'n1a0')
    await editor.setValue('我的本地草稿')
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
    expect((wrapper.get('#n1a0 [data-testid="board-node-editor"]').element as HTMLTextAreaElement).value).toBe(
      '我的本地草稿',
    )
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

  it('uses the original rev when saving after a remote hint, entering conflict without overwriting', async () => {
    const { wrapper, hub } = await openBoard()
    const events = useEventsStore()
    events.start()
    await flushSse()
    const editor = await startEdit(wrapper, 'n1a0')
    await editor.setValue('本地草稿')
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
    await wrapper.get('#n1a0 [data-testid="board-node-save"]').trigger('click')
    await flushPromises()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: '本地草稿' },
    ])
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]!.text).toBe('CoS 远端版本')
    expect(wrapper.get('#n1a0 [data-testid="board-conflict"]').text()).toContain('CoS 刚改过这里')
    expect(wrapper.get('#n1a0 [data-testid="board-conflict-actual"]').text()).toBe('CoS 远端版本')
    expect((wrapper.get('#n1a0 [data-testid="board-node-editor"]').element as HTMLTextAreaElement).value).toBe(
      '本地草稿',
    )
    await wrapper.get('#n1a0 [data-testid="board-conflict-retry"]').trigger('click')
    await flushPromises()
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
    const editor = await startEdit(wrapper, 'n1a0')
    await editor.setValue('A 草稿')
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
    expect((wrapper.get('#n1a0 [data-testid="board-node-editor"]').element as HTMLTextAreaElement).value).toBe('A 草稿')
    expect(wrapper.find('#n1a0 [data-testid="board-node-remote-hint"]').exists()).toBe(false)
    expect(wrapper.get('#n2b4').text()).toContain('CoS 更新 B')
    expect(wrapper.get('#n2b4').classes()).toContain('is-board-highlight')

    await wrapper.get('#n1a0 [data-testid="board-node-save"]').trigger('click')
    await flushPromises()
    expect(lastOps(hub)).toEqual([
      { op: 'update', id: 'n1a0', rev: 1, type: 'markdown', text: 'A 草稿' },
    ])
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(hub.boards[PID]![BOARD_PATH]!.nodes[0]).toMatchObject({ rev: 2, text: 'A 草稿' })
  })

  it('own-save SSE echo does not duplicate nodes, reopen the editor, or trigger an extra reload', async () => {
    const { wrapper, hub } = await openBoard()
    const events = useEventsStore()
    events.start()
    await flushSse()
    const editor = await startEdit(wrapper, 'n1a0')
    await editor.setValue('保存的新内容')
    await wrapper.get('#n1a0 [data-testid="board-node-save"]').trigger('click')
    await flushPromises()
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
    expect(wrapper.find('#n1a0 [data-testid="board-node-editor"]').exists()).toBe(false)
    expect(wrapper.find('#n1a0 [data-testid="board-conflict"]').exists()).toBe(false)
    expect(wrapper.findAll('#n1a0')).toHaveLength(1)
  })
})
