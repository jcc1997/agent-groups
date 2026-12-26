import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { BoardReadResult } from '../../src/api/types'
import BoardView from '../../src/components/docs/BoardView.vue'
import {
  boardNodeQuoteText,
  encodeBoardNodeUrl,
} from '../../src/lib/chatQuotes'
import router from '../../src/router'
import { useChatQuoteStore } from '../../src/stores/chatQuotes'
import { useUiStore } from '../../src/stores/ui'

const BOARD_PATH = 'docs/白板 计划#1.board.jsonl'

function boardFixture(): BoardReadResult {
  return {
    projectId: 'proj-1',
    path: BOARD_PATH,
    href: '',
    badLines: [],
    nodes: [
      { id: 'n1a0', rev: 1, type: 'markdown', text: '# 标题\n\n- 目标一\n- 目标二' },
      { id: 'n2b4', rev: 1, type: 'link', url: 'https://example.com/docs' },
      { id: 'n3c8', rev: 1, type: 'image', url: '/files/chart.png' },
    ],
  }
}

async function mountBoard() {
  const wrapper = mount(BoardView, {
    props: { board: boardFixture(), onOps: async () => undefined },
    global: { plugins: [router] },
    attachTo: document.body,
  })
  await flushPromises()
  await nextTick()
  return wrapper
}

async function quoteFromNode(wrapper: VueWrapper, id: string): Promise<void> {
  await wrapper.get(`#${id}`).trigger('mouseenter')
  await nextTick()
  expect(wrapper.get('[data-testid="board-node-tools"]').attributes('data-node-id')).toBe(id)
  await wrapper.get('[data-testid="board-node-quote"]').trigger('click')
}

function findTextNode(root: Node, needle: string): Text {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  let current = walker.nextNode()
  while (current) {
    if (current.textContent?.includes(needle)) return current as Text
    current = walker.nextNode()
  }
  throw new Error(`text not found: ${needle}`)
}

function selectText(root: Element, needle: string): void {
  const textNode = findTextNode(root, needle)
  const start = textNode.data.indexOf(needle)
  const range = document.createRange()
  range.setStart(textNode, start)
  range.setEnd(textNode, start + needle.length)
  const selection = window.getSelection()
  if (!selection) throw new Error('no selection')
  selection.removeAllRanges()
  selection.addRange(range)
  document.dispatchEvent(new Event('selectionchange'))
}

afterEach(() => {
  window.getSelection()?.removeAllRanges()
  vi.restoreAllMocks()
})

describe('chat quote payload helpers', () => {
  it('encodes project/path/node segments including Chinese, spaces and #', () => {
    expect(encodeBoardNodeUrl('proj/1', '目录/白 板#1.board.jsonl', 'n 1#甲')).toBe(
      '/projects/proj%2F1/docs/%E7%9B%AE%E5%BD%95/%E7%99%BD%20%E6%9D%BF%231.board.jsonl#n%201%23%E7%94%B2',
    )
  })

  it('uses selected text first, then node source/url and finally the node id', () => {
    const markdown = { id: 'n1', rev: 1, type: 'markdown', text: '# 原文\n\n- 条目' }
    const mermaid = { id: 'm1', rev: 2, type: 'mermaid', text: 'flowchart LR\n  A --> B' }
    const link = { id: 'l1', rev: 1, type: 'link', url: 'https://example.com/a' }
    const image = { id: 'i1', rev: 1, type: 'image', url: '/img/a.png' }
    expect(boardNodeQuoteText(markdown)).toBe('# 原文\n\n- 条目')
    expect(boardNodeQuoteText(mermaid)).toBe('flowchart LR\n  A --> B')
    expect(boardNodeQuoteText(link)).toBe('https://example.com/a')
    expect(boardNodeQuoteText(image)).toBe('/img/a.png')
    expect(boardNodeQuoteText(markdown, '  选中的文字  ')).toBe('选中的文字')
    expect(boardNodeQuoteText({ id: 'empty', rev: 1, type: 'markdown', text: '' })).toBe('empty')
  })

  it('exposes a FIFO pending queue and consume for the issue 7 CoS Chat dock', () => {
    const store = useChatQuoteStore()
    expect(store.pending).toEqual([])
    expect(store.pendingCount).toBe(0)
    expect(store.hasPending).toBe(false)
    expect(store.consumeQuote()).toBeUndefined()

    const first = store.queueBoardQuote({
      projectId: 'proj-1',
      path: BOARD_PATH,
      node: { id: 'n1a0', rev: 1, type: 'markdown', text: '第一段' },
    })
    const second = store.queueBoardQuote({
      projectId: 'proj-1',
      path: BOARD_PATH,
      node: { id: 'n2b4', rev: 1, type: 'link', url: 'https://example.com/docs' },
      selectedText: '选中链接文字',
    })
    const duplicate = store.queueBoardQuote({
      projectId: 'proj-1',
      path: BOARD_PATH,
      node: { id: 'n1a0', rev: 1, type: 'markdown', text: '第一段' },
    })

    expect(store.pending).toHaveLength(3)
    expect(store.pendingCount).toBe(3)
    expect(store.latestQuote?.nodeId).toBe('n1a0')
    expect(first).toMatchObject({
      source: 'board',
      projectId: 'proj-1',
      path: BOARD_PATH,
      nodeId: 'n1a0',
      nodeType: 'markdown',
      text: '第一段',
      url: '/projects/proj-1/docs/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#n1a0',
      selected: false,
    })
    expect(second).toMatchObject({
      nodeId: 'n2b4',
      text: '选中链接文字',
      selected: true,
      url: '/projects/proj-1/docs/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#n2b4',
    })
    expect(duplicate.id).not.toBe(first.id)

    expect(store.consumeQuote()).toEqual(first)
    expect(store.pending).toEqual([second, duplicate])
    expect(store.consumeQuote()).toEqual(second)
    expect(store.consumeQuote()).toEqual(duplicate)
    expect(store.consumeQuote()).toBeUndefined()
    expect(store.pendingCount).toBe(0)
  })
})

describe('BoardView quote-to-chat entry', () => {
  it('quotes the whole node text for markdown and url for link/image, accumulating repeats and toasting', async () => {
    const wrapper = await mountBoard()
    const ui = useUiStore()
    const toast = vi.spyOn(ui, 'toast')
    const store = useChatQuoteStore()

    await wrapper.get('#n1a0').trigger('mouseenter')
    await nextTick()
    expect(wrapper.find('[data-testid="board-node-tools"][data-node-id="n1a0"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="board-node-quote"]').exists()).toBe(true)
    await quoteFromNode(wrapper, 'n1a0')
    await quoteFromNode(wrapper, 'n2b4')
    await quoteFromNode(wrapper, 'n3c8')
    await quoteFromNode(wrapper, 'n1a0')

    expect(store.pending).toHaveLength(4)
    expect(store.pending[0]).toMatchObject({
      projectId: 'proj-1',
      path: BOARD_PATH,
      nodeId: 'n1a0',
      nodeType: 'markdown',
      text: '# 标题\n\n- 目标一\n- 目标二',
      url: '/projects/proj-1/docs/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#n1a0',
      selected: false,
    })
    expect(store.pending[1]).toMatchObject({
      nodeId: 'n2b4',
      nodeType: 'link',
      text: 'https://example.com/docs',
      url: '/projects/proj-1/docs/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#n2b4',
    })
    expect(store.pending[2]).toMatchObject({
      nodeId: 'n3c8',
      nodeType: 'image',
      text: '/files/chart.png',
    })
    expect(store.pending[3].text).toBe(store.pending[0]!.text)
    expect(toast).toHaveBeenCalledWith('已引用到聊天')
    expect(toast).toHaveBeenCalledTimes(4)
  })

  it('quotes selected text with priority over the node source, shows a selection action, and keeps the selection', async () => {
    const wrapper = await mountBoard()
    const store = useChatQuoteStore()
    const node = wrapper.get('#n1a0').element

    selectText(node, '目标一')
    await nextTick()
    const selectionButton = wrapper.get('[data-testid="board-selection-quote"]')
    expect(selectionButton.text()).toBe('引用到聊天')

    // The shared node toolbar quote button also prefers the active selection.
    await quoteFromNode(wrapper, 'n1a0')
    expect(store.pending[0]).toMatchObject({
      nodeId: 'n1a0',
      text: '目标一',
      selected: true,
      url: '/projects/proj-1/docs/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#n1a0',
    })

    // The floating selection action quotes exactly the selected text.
    await selectionButton.trigger('click')
    expect(store.pending[1]).toMatchObject({ nodeId: 'n1a0', text: '目标一', selected: true })
    expect(window.getSelection()?.toString()).toBe('目标一')

    // A selection inside node A does not leak into a quote from node B.
    await quoteFromNode(wrapper, 'n2b4')
    expect(store.pending[2]).toMatchObject({
      nodeId: 'n2b4',
      text: 'https://example.com/docs',
      selected: false,
    })
  })
})
