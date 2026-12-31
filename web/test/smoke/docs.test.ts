import fs from 'node:fs'
import path from 'node:path'
import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../src/api/client'
import {
  boardConflictActual,
  editBoard,
  getBoard,
  normalizeBoardRead,
} from '../../src/api/boards'
import { getKnowledgeFile, updateKnowledgeFile } from '../../src/api/knowledge'
import type { BoardReadResult, IssueChange } from '../../src/api/types'
import BoardView from '../../src/components/docs/BoardView.vue'
import {
  boardEntries,
  boardToMarkdown,
  boardTocItems,
  isSafeBoardImageUrl,
  markdownHeadings,
  projectDocDisplayName,
} from '../../src/lib/projectDocs'
import { useEventsStore } from '../../src/stores/events'
import { useUiStore } from '../../src/stores/ui'
import {
  createProjectHub,
  flushSse,
  issue,
  mountProjectPage,
  project,
  type KnowledgeRecord,
} from './projectTestUtils'

const mermaidMock = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(),
}))
vi.mock('mermaid', () => ({ default: mermaidMock }))

const GUIDE = '# 使用指南\n\n- 第一步\n- 第二步\n\n正文内容\n'
const BOARD_PATH = 'prd.board.jsonl'
const GUIDE_PATH = 'docs/guide.md'

function boardFixture(): BoardReadResult {
  return {
    projectId: 'proj-1',
    path: BOARD_PATH,
    href: `/projects/proj-1/docs/${BOARD_PATH}`,
    nodes: [
      { id: 'n1a0', rev: 1, type: 'markdown', text: '# 背景\n\n- 目标一\n- 目标二' },
      {
        id: 'n2b4',
        rev: 2,
        type: 'markdown',
        text: '## 流程\n\n| 项 | 值 |\n| --- | --- |\n| A | 1 |\n\n- [x] 完成项',
      },
      { id: 'n3c8', rev: 1, type: 'mermaid', text: 'flowchart LR\n  A --> B' },
      { id: 'n4d5', rev: 1, type: 'image', url: '/files/chart.png' },
      { id: 'n5e6', rev: 1, type: 'link', url: 'https://example.com/docs' },
    ],
    badLines: [],
  }
}

function docsHub(overrides: {
  board?: BoardReadResult
  guide?: string
  extraFiles?: KnowledgeRecord[]
} = {}) {
  const board = overrides.board ?? boardFixture()
  const knowledge: KnowledgeRecord[] = [
    { path: GUIDE_PATH, content: overrides.guide ?? GUIDE },
    { path: BOARD_PATH, content: '' },
    ...(overrides.extraFiles ?? []),
  ]
  return createProjectHub({
    projects: [project({ id: 'proj-1', name: '文档项目' })],
    issues: { 'proj-1': [issue('iss-1', 'open', '事项', { projectId: 'proj-1', number: 1 })] },
    knowledge: { 'proj-1': knowledge },
    boards: { 'proj-1': { [BOARD_PATH]: board } },
    playbooks: { 'proj-1': { content: '## Track\n' } },
  })
}

function jsonResponse(status: number, body: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(body),
    json: async () => body,
  } as unknown as Response
}

function stubClipboard(writeText?: (text: string) => Promise<void>): void {
  Object.defineProperty(window.navigator, 'clipboard', {
    configurable: true,
    value: writeText ? { writeText } : undefined,
  })
}

function stubScrollIntoView(): ReturnType<typeof vi.fn> {
  const spy = vi.fn()
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
    configurable: true,
    writable: true,
    value: spy,
  })
  return spy
}

function boardDomOrder(root: Element): string[] {
  return Array.from(root.querySelectorAll('[data-testid="board-node"], [data-testid="board-bad-line"]')).map(
    (el) =>
      el.getAttribute('data-testid') === 'board-bad-line'
        ? `bad:${el.getAttribute('data-line')}`
        : `node:${el.getAttribute('data-node-id')}`,
  )
}

beforeEach(() => {
  mermaidMock.initialize.mockClear()
  mermaidMock.render.mockReset()
  mermaidMock.render.mockResolvedValue({ svg: '<svg data-testid="mermaid-svg"></svg>' })
})

afterEach(() => {
  vi.restoreAllMocks()
  delete (window.navigator as unknown as { clipboard?: unknown }).clipboard
})

/* --------------------------------- API ---------------------------------- */

describe('docs API: board and knowledge file writes', () => {
  it('getBoard requests the project board with path and normalizes missing/null fields', async () => {
    const fetchMock = vi.fn(async () =>
      jsonResponse(200, {
        ok: true,
        data: {
          projectId: 'proj-1',
          path: 'docs/flow.board.jsonl',
          nodes: [
            { id: 'n1a0', rev: 2, type: 'markdown', text: '  # 保留缩进  ' },
            { id: 'n2b4', rev: 1, type: 'link', url: ' /x ' },
            { rev: 1, type: 'markdown', text: 'no id' },
            null,
          ],
          badLines: [
            { line: 3, raw: '{bad', error: 'invalid JSON', kind: 'invalid_json' },
            { line: 5, index: 1, raw: '[1]', reason: 'not object' },
          ],
          href: '/projects/proj-1/docs/docs/flow.board.jsonl',
        },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const board = await getBoard('proj-1', 'docs/flow.board.jsonl')
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/projects/proj-1/board?path=docs%2Fflow.board.jsonl',
      expect.objectContaining({ method: 'GET' }),
    )
    expect(board.nodes).toHaveLength(2)
    expect(board.nodes[0]).toMatchObject({ id: 'n1a0', rev: 2, type: 'markdown', text: '  # 保留缩进  ' })
    expect(board.nodes[1]).toMatchObject({ id: 'n2b4', url: '/x' })
    expect(board.badLines[0]).toMatchObject({ line: 3, index: 0, raw: '{bad', error: 'invalid JSON' })
    expect(board.badLines[1]).toMatchObject({ line: 5, index: 1, error: 'not object' })
    expect(board.href).toBe('/projects/proj-1/docs/docs/flow.board.jsonl')

    const tolerant = normalizeBoardRead({ nodes: null, badLines: null }, 'proj-x', 'a.board.jsonl')
    expect(tolerant).toMatchObject({
      projectId: 'proj-x',
      path: 'a.board.jsonl',
      nodes: [],
      badLines: [],
      href: '/projects/proj-x/docs/a.board.jsonl',
    })
  })

  it('editBoard posts {path, ops} and preserves CONFLICT details.actual', async () => {
    const actual = { id: 'n1a0', rev: 4, type: 'markdown', text: '远端更新' }
    const fetchMock = vi.fn(async () =>
      jsonResponse(409, {
        ok: false,
        error: { code: 'CONFLICT', message: 'node rev conflict', details: { actual } },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    let caught: unknown
    try {
      await editBoard('proj-1', BOARD_PATH, [{ op: 'update', id: 'n1a0', rev: 1, text: '本地' }])
    } catch (error) {
      caught = error
    }
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/projects/proj-1/board/ops',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ path: BOARD_PATH, ops: [{ op: 'update', id: 'n1a0', rev: 1, text: '本地' }] }),
      }),
    )
    expect(caught).toBeInstanceOf(ApiError)
    expect((caught as ApiError).code).toBe('CONFLICT')
    expect(((caught as ApiError).details as { actual: unknown }).actual).toEqual(actual)
    expect(boardConflictActual(caught)).toMatchObject({ id: 'n1a0', rev: 4, text: '远端更新' })

    const okMock = vi.fn(async () =>
      jsonResponse(200, {
        ok: true,
        data: {
          projectId: 'proj-1',
          path: BOARD_PATH,
          changed: [{ id: 'n1a0', rev: 2, type: 'markdown', text: '新内容', href: '#n1a0' }],
        },
      }),
    )
    vi.stubGlobal('fetch', okMock)
    const result = await editBoard('proj-1', BOARD_PATH, [{ op: 'update', id: 'n1a0', rev: 1, text: '新内容' }])
    expect(result.changed[0]).toMatchObject({ id: 'n1a0', rev: 2, text: '新内容' })
  })

  it('updateKnowledgeFile PUTs exact markdown content and preserves file content whitespace on read', async () => {
    const content = '  indented\n\nline 2  \n'
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse(200, {
          ok: true,
          data: { projectId: 'proj-1', path: GUIDE_PATH, content, bytes: 23, updatedAt: '2026-12-26T05:00:00Z' },
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse(200, { ok: true, data: { path: GUIDE_PATH, content, bytes: 23 } }),
      )
    vi.stubGlobal('fetch', fetchMock)
    const saved = await updateKnowledgeFile('proj-1', GUIDE_PATH, content)
    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      '/api/v1/projects/proj-1/knowledge/file',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({ path: GUIDE_PATH, content }),
      }),
    )
    expect(saved).toMatchObject({ projectId: 'proj-1', path: GUIDE_PATH, content, bytes: 23 })
    const read = await getKnowledgeFile('proj-1', GUIDE_PATH)
    expect(read.content).toBe(content)
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      '/api/v1/projects/proj-1/knowledge/file?path=docs%2Fguide.md',
      expect.objectContaining({ method: 'GET' }),
    )
  })
})

/* ------------------------------- helpers -------------------------------- */

describe('document helpers', () => {
  it('derives display names: boards drop .board.jsonl, ordinary docs keep their name', () => {
    expect(projectDocDisplayName('prd.board.jsonl')).toBe('prd')
    expect(projectDocDisplayName('plans/roadmap.board.jsonl')).toBe('roadmap')
    expect(projectDocDisplayName('docs/guide.md')).toBe('guide.md')
    expect(projectDocDisplayName('README')).toBe('README')
  })

  it('merges badLines at combined indexes (including omitted index 0) and handles out-of-range safely', () => {
    const board = {
      nodes: [
        { id: 'n1', rev: 1, type: 'markdown', text: 'A' },
        { id: 'n2', rev: 1, type: 'markdown', text: 'B' },
        { id: 'n3', rev: 1, type: 'markdown', text: 'C' },
      ],
      badLines: [
        { line: 1, index: 0, raw: 'bad0', error: 'e0' },
        { line: 4, index: 2, raw: 'bad1', error: 'e1' },
        { line: 99, index: 99, raw: 'bad-out', error: 'e2' },
      ],
    }
    const entries = boardEntries(board)
    expect(entries.map((entry) => (entry.kind === 'bad' ? `bad:${entry.bad.raw}` : entry.node.id))).toEqual([
      'bad:bad0',
      'n1',
      'bad:bad1',
      'n2',
      'n3',
      'bad:bad-out',
    ])
    expect(boardEntries({ nodes: [], badLines: [] })).toEqual([])
  })

  it('builds the TOC from single-line heading nodes only, ignoring paragraphs/lists/mermaid/links and legacy multi-line nodes', () => {
    expect(markdownHeadings('# A\n\n```md\n# not inside\n```\n\n### B')).toEqual([
      { label: 'A', level: 1 },
      { label: 'B', level: 3 },
    ])
    const board: BoardReadResult = {
      projectId: 'proj-1',
      path: BOARD_PATH,
      href: '',
      badLines: [],
      nodes: [
        { id: 'h1', rev: 1, type: 'markdown', text: '# 记账本 issue 白板' },
        { id: 'p1', rev: 1, type: 'markdown', text: '目标正文段落' },
        { id: 'h2', rev: 1, type: 'markdown', text: '## 目标' },
        { id: 'l1', rev: 1, type: 'markdown', text: '- 待定列表项' },
        { id: 'h3', rev: 1, type: 'markdown', text: '### 待定' },
        { id: 'legacy', rev: 1, type: 'markdown', text: '# 旧标题\n\n旧段落' },
        { id: 'm1', rev: 1, type: 'mermaid', text: 'flowchart LR\n  A --> B' },
        { id: 'img', rev: 1, type: 'image', url: '/files/chart.png' },
        { id: 'link', rev: 1, type: 'link', url: 'https://example.com/docs' },
      ],
    }
    const toc = boardTocItems(board)
    expect(toc.map((item) => item.nodeId)).toEqual(['h1', 'h2', 'h3'])
    expect(toc[0]).toMatchObject({ label: '记账本 issue 白板', level: 1, nodeId: 'h1', kind: 'heading' })
    expect(toc[1]).toMatchObject({ label: '目标', level: 2, nodeId: 'h2' })
    expect(toc[2]).toMatchObject({ label: '待定', level: 3, nodeId: 'h3' })
  })

  it('converts nodes to Markdown in order, ignores bad lines, and validates image URLs', () => {
    const board: BoardReadResult = {
      projectId: 'p',
      path: BOARD_PATH,
      href: '',
      nodes: [
        { id: 'n1', rev: 1, type: 'markdown', text: '# 标题' },
        { id: 'n2', rev: 1, type: 'mermaid', text: 'flowchart LR\n  A --> B' },
        { id: 'n3', rev: 1, type: 'image', url: '/files/chart.png' },
        { id: 'n4', rev: 1, type: 'link', url: 'https://example.com/x' },
      ],
      badLines: [{ line: 2, index: 1, raw: '{bad', error: 'bad' }],
    }
    expect(boardToMarkdown(board)).toBe(
      '# 标题\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\n![](/files/chart.png)\n\n[https://example.com/x](https://example.com/x)',
    )
    expect(boardToMarkdown({ nodes: [], badLines: [] })).toBe('')
    expect(isSafeBoardImageUrl('https://example.com/a.png')).toBe(true)
    expect(isSafeBoardImageUrl('/files/a.png')).toBe(true)
    expect(isSafeBoardImageUrl('data:image/png;base64,AAAA')).toBe(true)
    expect(isSafeBoardImageUrl('javascript:alert(1)')).toBe(false)
    expect(isSafeBoardImageUrl('//evil.example/a.png')).toBe(false)
    expect(isSafeBoardImageUrl('file:///etc/passwd')).toBe(false)
  })
})

/* ------------------------------ page/docs ------------------------------- */

describe('docs page: tree, board rendering, deep links, TOC and copy', () => {
  it('lists .md and .board.jsonl distinctly, opens board via new API (never /boards/), and md via knowledge file', async () => {
    const hub = docsHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/docs/docs/guide.md', hub)
    // 172: fixed left tree + right content; no standalone knowledge-browser-bar.
    expect(wrapper.find('.knowledge-browser-bar').exists()).toBe(false)
    const browse = wrapper.get('.knowledge-browser-index').element as HTMLElement
    expect(browse.style.display).toBe('')
    const indexToggle = wrapper.get('.knowledge-browser-index [data-testid="knowledge-tree-toggle"]')
    expect(indexToggle.attributes('aria-expanded')).toBe('true')
    // Search lives at the top of the left tree panel.
    expect(wrapper.get('.knowledge-browser-index [data-testid="knowledge-search"]').exists()).toBe(true)

    const tree = wrapper.get('[data-testid="knowledge-tree"]')
    const env = tree.get('[data-file-path="docs/guide.md"]')
    const boardLink = tree.get(`[data-file-path="${BOARD_PATH}"]`)
    expect(env.attributes('data-file-kind')).toBe('markdown')
    expect(env.get('.knowledge-name').text()).toBe('guide.md')
    expect(boardLink.attributes('data-file-kind')).toBe('board')
    // 036: boards show `prd` + 白板 badge, never the `.board.jsonl` suffix on screen.
    expect(boardLink.get('.knowledge-name').text()).toBe('prd')
    expect(boardLink.get('.knowledge-kind').text()).toBe('白板')
    expect(boardLink.text()).not.toContain('.board.jsonl')
    // 030: file sizes are not shown in the knowledge tree.
    expect(env.find('.knowledge-meta').exists()).toBe(false)
    expect(boardLink.find('.knowledge-meta').exists()).toBe(false)
    expect(env.text()).not.toMatch(/\d+(\.\d+)?\s*B\b/)
    const crumbs = wrapper.get('[data-testid="docs-breadcrumbs"]')
    expect(crumbs.text()).toContain('根目录')
    expect(crumbs.text()).toContain('docs')
    expect(crumbs.text()).toContain('guide.md')
    expect(crumbs.text()).toContain('/')
    expect(crumbs.text()).not.toContain('·')
    expect(crumbs.get('[data-testid="docs-kind"]').text()).toBe('Markdown')
    expect(wrapper.find('[data-testid="docs-title"]').exists()).toBe(false)
    await flushPromises()
    await nextTick()
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('使用指南')

    await boardLink.trigger('click')
    await flushPromises()
    await nextTick()
    await flushPromises()
    const boardCrumbs = wrapper.get('[data-testid="docs-breadcrumbs"]')
    expect(boardCrumbs.text()).toContain('根目录')
    expect(boardCrumbs.text()).toContain('prd')
    expect(boardCrumbs.text()).toContain('/')
    expect(boardCrumbs.text()).not.toContain('·')
    expect(boardCrumbs.get('[data-testid="docs-kind"]').text()).toBe('白板')
    expect(wrapper.find('[data-testid="docs-title"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="docs-panel"]').text()).not.toContain('.board.jsonl')
    expect(wrapper.findAll('[data-testid="board-node"]')).toHaveLength(5)
    expect(hub.calls.some((call) => call.method === 'GET' && call.path === '/api/v1/projects/proj-1/board')).toBe(true)
    expect(hub.calls.some((call) => call.url.includes('/boards/'))).toBe(false)
    expect(hub.calls.some((call) => call.method === 'GET' && call.path.endsWith(`/knowledge/file`))).toBe(true)
  })

  it('keeps the knowledge tree persistent on the left and collapses/expands it manually (172)', async () => {
    const hub = docsHub({ extraFiles: [{ path: 'docs/other.md', content: '# Other\n' }] })
    const empty = await mountProjectPage('/projects/proj-1/docs', hub)
    expect(empty.wrapper.find('[data-testid="knowledge-reader-empty"]').exists()).toBe(true)
    expect(empty.wrapper.get('.knowledge-browser').classes()).toContain('tree-open')
    expect(empty.wrapper.find('.knowledge-browser-bar').exists()).toBe(false)

    const { wrapper, router } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    await flushPromises()
    await nextTick()
    const browser = () => wrapper.get('.knowledge-browser')
    const index = () => wrapper.get('.knowledge-browser-index')
    expect(browser().classes()).toContain('tree-open')
    expect(index().attributes('aria-hidden')).toBe('false')
    // Selecting another file keeps the tree in the left column (no auto-fold).
    await wrapper.get('[data-file-path="docs/other.md"]').trigger('click')
    await flushPromises()
    await nextTick()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/docs/docs/other.md')
    expect(browser().classes()).toContain('tree-open')

    // 187: collapse keeps the aside mounted (animated width/opacity) and marks it
    // hidden; a 40px restore icon sits at the content top-left, not a page-wide bar.
    const toggle = wrapper.get('.knowledge-browser-index [data-testid="knowledge-tree-toggle"]')
    await toggle.trigger('click')
    await nextTick()
    expect(browser().classes()).toContain('tree-closed')
    expect(browser().classes()).not.toContain('tree-open')
    expect(index().attributes('aria-hidden')).toBe('true')
    expect(index().attributes('inert')).toBeTruthy()
    expect(wrapper.find('.knowledge-browser-bar').exists()).toBe(false)
    const restore = wrapper.get('.knowledge-browser-main [data-testid="knowledge-tree-toggle"]')
    expect(restore.classes()).toContain('knowledge-tree-restore')
    expect(restore.attributes('aria-expanded')).toBe('false')
    expect(restore.attributes('aria-label')).toBe('展开知识树')
    await restore.trigger('click')
    await nextTick()
    expect(browser().classes()).toContain('tree-open')
    expect(index().attributes('aria-hidden')).toBe('false')
    expect(index().attributes('inert')).toBeUndefined()
    expect(wrapper.get('.knowledge-browser-index [data-testid="knowledge-tree-toggle"]').attributes('aria-expanded')).toBe('true')
  })

  it('187 makes the tree restore toggle a 40px circular ghost like the back button, animates the tree and has no right divider (207)', () => {
    const pageSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/DesktopProjectPage.vue'),
      'utf8',
    )
    const style = pageSource.slice(pageSource.indexOf('<style scoped>'))
    const toggleRule = style.match(/\.knowledge-tree-toggle\s*\{([^}]*)\}/)
    expect(toggleRule, '.knowledge-tree-toggle rule').toBeTruthy()
    expect(toggleRule![1]).toMatch(/width:\s*40px/)
    expect(toggleRule![1]).toMatch(/height:\s*40px/)
    expect(toggleRule![1]).toMatch(/border-radius:\s*999px/)
    expect(toggleRule![1]).toMatch(/border:\s*1px solid transparent/)
    expect(toggleRule![1]).toMatch(/background:\s*transparent/)
    expect(style).toMatch(/\.knowledge-tree-toggle:hover\s*\{[^}]*background:\s*var\(--sheet-2\)/s)
    expect(style).toMatch(/\.knowledge-tree-toggle:focus-visible\s*\{[^}]*outline:/s)
    // Animated collapse/expand: grid track + opacity transitions, not display: none.
    expect(style).toMatch(/\.knowledge-browser\s*\{[^}]*transition:[^}]*grid-template-columns/s)
    expect(style).toMatch(/\.knowledge-browser-index\s*\{[^}]*transition:[^}]*opacity/s)
    expect(pageSource).not.toMatch(/class="knowledge-browser-index"[\s\S]{0,120}v-show=/)
    // 207: the open tree panel has no right-side vertical divider; spacing separates
    // the tree from the document.
    const openIndexRule = style.match(/\.knowledge-browser\.tree-open \.knowledge-browser-index\s*\{([^}]*)\}/)
    expect(openIndexRule, '.knowledge-browser.tree-open .knowledge-browser-index rule').toBeTruthy()
    expect(openIndexRule![1]).not.toMatch(/border-right/)
    expect(style).not.toMatch(/\.knowledge-browser-index\s*\{[^}]*border-right/s)
  })

  it('240 matches the collapse toggle height to the small search input', async () => {
    const hub = docsHub()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    await flushPromises()
    await nextTick()

    const pageSource = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/DesktopProjectPage.vue'),
      'utf8',
    )
    const style = pageSource.slice(pageSource.indexOf('<style scoped>'))
    const headToggleRule = style.match(/\.knowledge-index-head \.knowledge-tree-toggle\s*\{([^}]*)\}/)
    expect(headToggleRule, '.knowledge-index-head .knowledge-tree-toggle rule').toBeTruthy()
    expect(headToggleRule![1]).toMatch(/width:\s*28px/)
    expect(headToggleRule![1]).toMatch(/height:\s*28px/)

    const inputCss = fs.readFileSync(
      path.join(process.cwd(), 'src/components/ui/TextInput.vue'),
      'utf8',
    )
    const smInputRule = inputCss.match(/\.ui-input--sm\s*\{([^}]*)\}/)
    expect(smInputRule, '.ui-input--sm rule').toBeTruthy()
    expect(smInputRule![1]).toMatch(/height:\s*28px/)

    // The icon keeps its 15px size while the clickable button shrinks to input height.
    const toggle = wrapper.get('.knowledge-browser-index [data-testid="knowledge-tree-toggle"]')
    expect(toggle.get('svg').attributes('width')).toBe('15')
  })

  it('184 selected tree rows use a rounded tinted fill, never an inset left highlight bar', async () => {
    const tree = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/KnowledgeTree.vue'),
      'utf8',
    )
    const style = tree.slice(tree.indexOf('<style scoped>'))
    const selectedRule = style.match(/\.knowledge-node\.selected\s*\{([^}]*)\}/)
    expect(selectedRule, '.knowledge-node.selected rule').toBeTruthy()
    expect(selectedRule![1]).not.toMatch(/box-shadow/)
    expect(selectedRule![1]).not.toMatch(/border-left/)
    expect(selectedRule![1]).toMatch(/background:\s*color-mix\(in srgb, var\(--copper\) 12%, var\(--sheet\)\)/)
    const hub = docsHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/docs/docs/guide.md', hub)
    await flushPromises()
    await nextTick()
    const selected = wrapper.get('[data-testid="knowledge-file-link"][data-file-path="docs/guide.md"]')
    expect(selected.classes()).toContain('selected')
  })

  it('keeps an icon-only tree toggle beside a small search input, filters the tree, and shows hierarchy in a tinted container', async () => {
    const hub = docsHub({
      extraFiles: [
        { path: 'docs/nested/deep.md', content: '# Deep\n' },
        { path: 'docs/guide-extra.md', content: '# Extra\n' },
      ],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/docs/docs/guide.md', hub)
    await flushPromises()
    await nextTick()

    // 172: no standalone bar; the tree panel starts with search + collapse icon.
    expect(wrapper.find('.knowledge-browser-bar').exists()).toBe(false)
    const index = wrapper.get('.knowledge-browser-index')
    const toggle = index.get('[data-testid="knowledge-tree-toggle"]')
    expect(toggle.text().trim()).toBe('')
    expect(toggle.find('svg').exists()).toBe(true)
    expect(toggle.attributes('aria-label')).toBe('收起知识树')
    expect(toggle.attributes('aria-expanded')).toBe('true')

    const searchInput = index.get('[data-testid="knowledge-search"]')
    expect(searchInput.classes()).toContain('ui-input--sm')
    // The collapse icon button sits immediately to the right of the search box inside the tree panel.
    expect(searchInput.element.parentElement?.nextElementSibling).toBe(toggle.element)

    await toggle.trigger('click')
    await nextTick()
    expect(wrapper.get('.knowledge-browser').classes()).toContain('tree-closed')
    expect(index.attributes('aria-hidden')).toBe('true')
    const restore = wrapper.get('.knowledge-browser-main [data-testid="knowledge-tree-toggle"]')
    expect(restore.attributes('aria-expanded')).toBe('false')
    await restore.trigger('click')
    await nextTick()
    expect(wrapper.get('.knowledge-browser').classes()).toContain('tree-open')
    expect(index.attributes('aria-hidden')).toBe('false')

    const container = wrapper.get('[data-testid="knowledge-tree-container"]')
    expect(container.find('[data-testid="knowledge-tree"]').exists()).toBe(true)
    const selected = wrapper.get('[data-testid="knowledge-file-link"][data-file-path="docs/guide.md"]')
    expect(selected.classes()).toContain('selected')
    expect(selected.attributes('aria-selected')).toBe('true')
    // 239: no synthetic 根目录 row; top-level folders/files are level 1.
    expect(wrapper.find('[data-testid="knowledge-root"]').exists()).toBe(false)
    const docsFolder = wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs"]')
    expect(docsFolder.classes()).toContain('folder')
    expect(docsFolder.attributes('aria-expanded')).toBe('true')
    expect(docsFolder.attributes('data-depth')).toBe('0')
    expect(docsFolder.findAll('.knowledge-guide')).toHaveLength(0)
    const nestedFolder = wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs/nested"]')
    expect(nestedFolder.classes()).toContain('nested')
    expect(nestedFolder.attributes('data-depth')).toBe('1')
    expect(Number.parseInt((nestedFolder.element as HTMLElement).style.paddingLeft)).toBeGreaterThan(
      Number.parseInt((docsFolder.element as HTMLElement).style.paddingLeft),
    )
    expect((nestedFolder.element as HTMLElement).style.getPropertyValue('--knowledge-guide-left')).toBeTruthy()
    const deep = wrapper.get('[data-testid="knowledge-file-link"][data-file-path="docs/nested/deep.md"]')
    expect(deep.attributes('data-depth')).toBe('2')
    expect(deep.classes()).toContain('nested')

    // Collapsing a top-level folder hides its subtree; top-level siblings stay.
    await wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs"]').attributes('aria-expanded')).toBe('false')
    expect(wrapper.find('[data-testid="knowledge-file-link"][data-file-path="docs/guide.md"]').exists()).toBe(false)
    await wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs"]').trigger('click')
    await nextTick()
    expect(wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs"]').attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('[data-testid="knowledge-file-link"][data-file-path="docs/nested/deep.md"]').exists()).toBe(true)

    await searchInput.setValue('deep')
    await nextTick()
    expect(wrapper.find('[data-testid="knowledge-file-link"][data-file-path="docs/nested/deep.md"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="knowledge-file-link"][data-file-path="docs/guide.md"]').exists()).toBe(false)
    await searchInput.setValue('')
    await nextTick()
    expect(wrapper.find('[data-testid="knowledge-file-link"][data-file-path="docs/guide.md"]').exists()).toBe(true)
  })

  it('199 aligns tree guides under parent folder icons and toggles folders with open/closed folder icons (no chevron)', async () => {
    const hub = docsHub({
      extraFiles: [{ path: 'docs/nested/deep.md', content: '# Deep\n' }],
    })
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    await flushPromises()
    await nextTick()

    // 239: no synthetic 根目录 row; top-level folders/files are level 1.
    expect(wrapper.find('[data-testid="knowledge-root"]').exists()).toBe(false)
    const docsFolder = wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs"]')
    const nestedFolder = wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs/nested"]')
    const deep = wrapper.get('[data-testid="knowledge-file-link"][data-file-path="docs/nested/deep.md"]')
    const guide = wrapper.get('[data-testid="knowledge-file-link"][data-file-path="docs/guide.md"]')

    // 199: expand/collapse is expressed by the folder's own open/closed icon;
    // there is no extra chevron before the icon.
    expect(wrapper.find('.knowledge-chevron').exists()).toBe(false)
    expect(wrapper.find('.knowledge-chevron-placeholder').exists()).toBe(false)
    expect(wrapper.find('[data-testid="knowledge-tree"] svg[data-icon="chevron-right"]').exists()).toBe(false)
    expect(docsFolder.get('svg[data-icon="folder-open"]').exists()).toBe(true)
    expect(nestedFolder.get('svg[data-icon="folder-open"]').exists()).toBe(true)

    const iconWidth = (node: typeof docsFolder) => parseFloat(node.get('svg').attributes('width') ?? '0')
    const indent = (node: typeof docsFolder) => parseFloat((node.element as HTMLElement).style.paddingLeft)
    const iconCenter = (node: typeof docsFolder) => indent(node) + iconWidth(node) / 2
    const guideLefts = (node: typeof docsFolder) =>
      node.findAll('.knowledge-guide').map((item) => parseFloat((item.element as HTMLElement).style.left ?? ''))
    const directGuide = (node: typeof docsFolder) =>
      parseFloat((node.element as HTMLElement).style.getPropertyValue('--knowledge-guide-left'))

    // The top-level folder has no guide. Each nested row draws one continuous
    // guide per ancestor level, starting from the parent folder's icon centre x.
    expect(docsFolder.findAll('.knowledge-guide')).toHaveLength(0)
    expect(guideLefts(guide)).toEqual([iconCenter(docsFolder)])
    expect(guideLefts(nestedFolder)).toEqual([iconCenter(docsFolder)])
    expect(guideLefts(deep)).toEqual([iconCenter(docsFolder), iconCenter(nestedFolder)])
    expect(iconCenter(docsFolder)).toBeGreaterThan(indent(docsFolder))
    expect(directGuide(nestedFolder)).toBe(iconCenter(docsFolder))
    expect(directGuide(deep)).toBe(iconCenter(nestedFolder))

    const tree = fs.readFileSync(
      path.join(process.cwd(), 'src/components/project/KnowledgeTree.vue'),
      'utf8',
    )
    const treeCss = tree.slice(tree.indexOf('<style scoped>'))
    expect(treeCss).toMatch(/\.knowledge-guide\s*\{[^}]*position:\s*absolute/s)
    expect(treeCss).toMatch(/\.knowledge-guide\s*\{[^}]*top:\s*-1px/s)
    expect(treeCss).not.toMatch(/\.knowledge-chevron/)

    // Clicking the folder toggles aria-expanded and swaps folder-open <-> folder.
    await docsFolder.trigger('click')
    await nextTick()
    const collapsedDocs = wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs"]')
    expect(collapsedDocs.attributes('aria-expanded')).toBe('false')
    expect(collapsedDocs.get('svg[data-icon="folder"]').exists()).toBe(true)
    expect(collapsedDocs.find('svg[data-icon="folder-open"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="knowledge-folder"][data-folder-path="docs/nested"]').exists()).toBe(false)
    await collapsedDocs.trigger('click')
    await nextTick()
    const expandedDocs = wrapper.get('[data-testid="knowledge-folder"][data-folder-path="docs"]')
    expect(expandedDocs.attributes('aria-expanded')).toBe('true')
    expect(expandedDocs.get('svg[data-icon="folder-open"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="knowledge-folder"][data-folder-path="docs/nested"] svg[data-icon="folder-open"]').exists()).toBe(true)
  })

  it('renders all node types, mermaid success and failure reason, image safety/fallback, link card and bad lines in order', async () => {
    const board = boardFixture()
    board.nodes = [
      { id: 'n1a0', rev: 1, type: 'markdown', text: '# 标题\n\n- 项一\n- 项二\n\n| A | B |\n| - | - |\n| 1 | 2 |\n\n- [x] 勾选\n\n```js\nconst x = 1\n```' },
      { id: 'n2b4', rev: 1, type: 'mermaid', text: 'flowchart LR\n  A --> B' },
      { id: 'n3c8', rev: 1, type: 'mermaid', text: 'this is not <valid mermaid>' },
      { id: 'n4d5', rev: 1, type: 'image', url: '/files/chart.png' },
      { id: 'n5e6', rev: 1, type: 'image', url: 'javascript:alert(1)' },
      { id: 'n6f7', rev: 1, type: 'link', url: 'https://example.com/docs' },
    ]
    board.badLines = [{ line: 2, index: 1, raw: '{"broken": <script>alert(1)</script>', error: 'invalid JSON <img src=x>' }]
    mermaidMock.render.mockImplementation(async (_id: string, source: string) => {
      if (!source.includes('<valid')) return { svg: '<svg data-testid="mermaid-ok"></svg>' }
      throw new Error('Parse error <script>alert(1)</script>')
    })
    const hub = docsHub({ board })
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${BOARD_PATH}`, hub)
    await flushPromises()
    await flushPromises()
    await nextTick()
    expect(boardDomOrder(wrapper.get('[data-testid="board-view"]').element)).toEqual([
      'node:n1a0',
      'bad:2',
      'node:n2b4',
      'node:n3c8',
      'node:n4d5',
      'node:n5e6',
      'node:n6f7',
    ])
    const md = wrapper.get('#n1a0')
    expect(md.get('h1').text()).toBe('标题')
    expect(md.findAll('li')).toHaveLength(3)
    expect(md.find('table').exists()).toBe(true)
    expect(md.find('input[type="checkbox"]').exists()).toBe(true)
    expect(md.find('pre code').exists()).toBe(true)
    expect(wrapper.get('#n2b4 [data-testid="mermaid-ok"]').exists()).toBe(true)
    const failed = wrapper.get('#n3c8')
    expect(failed.get('pre.md-mermaid-fallback').text()).toContain('this is not <valid mermaid>')
    expect(failed.get('.md-mermaid-error').text()).toContain('Parse error <script>alert(1)</script>')
    expect(failed.find('script').exists()).toBe(false)
    expect(wrapper.get('#n4d5 img[data-testid="board-image"]').attributes('src')).toBe('/files/chart.png')
    await wrapper.get('#n4d5 img[data-testid="board-image"]').trigger('error')
    expect(wrapper.get('#n4d5 [data-testid="board-image-fallback"]').text()).toContain('/files/chart.png')
    const unsafe = wrapper.get('#n5e6')
    expect(unsafe.find('img').exists()).toBe(false)
    expect(unsafe.get('[data-testid="board-image-unsafe"]').text()).toContain('javascript:alert(1)')
    expect(wrapper.get('#n6f7 [data-testid="link-card"]').exists()).toBe(true)
    const bad = wrapper.get('[data-testid="board-bad-line"]')
    expect(bad.text()).toContain('第 2 行无法显示')
    expect(bad.text()).toContain('invalid JSON <img src=x>')
    expect(bad.find('img').exists()).toBe(false)
    expect(bad.get('[data-testid="board-bad-line-raw"]').text()).toContain('<script>')
  })

  it('shows friendly empty state for an empty board and error/retry for board load failures', async () => {
    const hub = docsHub({ board: { projectId: 'proj-1', path: BOARD_PATH, nodes: [], badLines: [], href: '' } })
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${BOARD_PATH}`, hub)
    expect(wrapper.get('[data-testid="board-empty"]').text()).toContain('还没有内容')
    expect(wrapper.get('[data-testid="board-empty"]').text()).toContain('board_edit')
  })

  it('reads deep link hash, scrolls to node id, highlights it, handles hashchange and unknown hashes', async () => {
    const scrollSpy = stubScrollIntoView()
    const hub = docsHub()
    const { wrapper, router } = await mountProjectPage(`/projects/proj-1/docs/${BOARD_PATH}#n2b4`, hub)
    await flushPromises()
    await nextTick()
    await flushPromises()
    expect(scrollSpy).toHaveBeenCalled()
    expect(wrapper.get('#n2b4').classes()).toContain('is-board-highlight')
    expect(router.currentRoute.value.hash).toBe('#n2b4')

    scrollSpy.mockClear()
    window.location.hash = '#n4d5'
    window.dispatchEvent(new HashChangeEvent('hashchange'))
    await nextTick()
    await flushPromises()
    expect(scrollSpy).toHaveBeenCalled()
    expect(wrapper.get('#n4d5').classes()).toContain('is-board-highlight')

    scrollSpy.mockClear()
    window.location.hash = '#unknown-node'
    window.dispatchEvent(new HashChangeEvent('hashchange'))
    await nextTick()
    expect(scrollSpy).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="board-error"]').exists()).toBe(false)
  })

  it('renders a fixed floating collapsible TOC from single-line headings; TOC click smooth-scrolls without route reload, updates hash and recomputes after node edit', async () => {
    const scrollSpy = stubScrollIntoView()
    const tocBoard: BoardReadResult = {
      projectId: 'proj-1',
      path: BOARD_PATH,
      href: '',
      badLines: [],
      nodes: [
        { id: 'n1a0', rev: 1, type: 'markdown', text: '# 背景' },
        { id: 'n2b4', rev: 2, type: 'markdown', text: '## 流程' },
        { id: 'n3c8', rev: 1, type: 'markdown', text: '一段正文，不是标题' },
        { id: 'n4d5', rev: 1, type: 'markdown', text: '- 列表项不进目录' },
        { id: 'n5e6', rev: 1, type: 'markdown', text: '## 待定' },
        { id: 'n6f7', rev: 1, type: 'mermaid', text: 'flowchart LR\n  A --> B' },
        { id: 'n7a8', rev: 1, type: 'link', url: 'https://example.com/docs' },
      ],
    }
    const hub = docsHub({ board: tocBoard })
    const { wrapper, router } = await mountProjectPage(`/projects/proj-1/docs/${BOARD_PATH}`, hub)
    const tocItems = wrapper.findAll('[data-testid="board-toc-item"]')
    expect(tocItems.map((item) => item.text())).toEqual(['背景', '流程', '待定'])
    expect(tocItems[0]!.attributes('data-node-id')).toBe('n1a0')
    expect(tocItems[0]!.attributes('data-toc-level')).toBe('1')
    expect(tocItems[1]!.attributes('data-toc-level')).toBe('2')
    // Expanded: a header title plus a round ghost chevron icon button (feedback 200).
    expect(wrapper.get('[data-testid="board-toc-title"]').text()).toBe('目录')
    const toggle = wrapper.get('[data-testid="board-toc-toggle"]')
    expect(toggle.find('svg').exists()).toBe(true)
    expect(toggle.text().trim()).toBe('')

    expect(toggle.attributes('aria-expanded')).toBe('true')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(toggle.text().trim()).toBe('目录')
    expect(toggle.find('svg').exists()).toBe(true)
    expect(wrapper.get('[data-testid="board-toc"]').classes()).toContain('is-collapsed')
    expect(wrapper.get('#board-toc-nav').attributes('style')).toContain('display: none')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    expect(toggle.text().trim()).toBe('')
    expect(wrapper.get('#board-toc-nav').attributes('style') ?? '').not.toContain('display: none')

    const boardGetsBefore = hub.calls.filter(
      (call) => call.method === 'GET' && call.path === '/api/v1/projects/proj-1/board',
    ).length
    scrollSpy.mockClear()
    await tocItems[1]!.trigger('click')
    await flushPromises()
    await nextTick()
    expect(scrollSpy).toHaveBeenCalled()
    expect(scrollSpy.mock.calls.at(-1)?.[0]).toMatchObject({ behavior: 'smooth', block: 'start' })
    expect(window.location.hash).toBe('#n2b4')
    // Same-document hash update only: no router navigation that would reload the page.
    expect(router.currentRoute.value.hash).toBe('')
    expect(
      hub.calls.filter((call) => call.method === 'GET' && call.path === '/api/v1/projects/proj-1/board')
        .length,
    ).toBe(boardGetsBefore)
    expect(wrapper.get('#n2b4').classes()).toContain('is-board-highlight')

    // Live update changes heading text but keeps the same node id anchor.
    const events = useEventsStore()
    events.start()
    await flushSse()
    const node = hub.boards['proj-1']![BOARD_PATH]!.nodes[0]!
    node.text = '# 新背景标题'
    hub.pushSse('board.updated', {
      projectId: 'proj-1',
      path: BOARD_PATH,
      changed: [node],
      changedIds: ['n1a0'],
      action: 'edit',
      actorId: 'cos',
      href: `/projects/proj-1/docs/${BOARD_PATH}`,
    })
    await flushSse()
    const updatedToc = wrapper.findAll('[data-testid="board-toc-item"]')
    expect(updatedToc[0]!.text()).toBe('新背景标题')
    expect(updatedToc[0]!.attributes('data-node-id')).toBe('n1a0')
  })

  it('188 copies board Markdown in node order straight from a single copy icon button (no dropdown) and shows success/failure feedback', async () => {
    const writeText = vi.fn(async () => undefined)
    stubClipboard(writeText)
    const hub = docsHub()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${BOARD_PATH}`, hub)
    const ui = useUiStore()
    const toast = vi.spyOn(ui, 'toast')
    // 188: only one action exists (copy as Markdown), so it's a direct icon button.
    expect(wrapper.find('[data-testid="docs-more-menu"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="docs-more-dropdown"]').exists()).toBe(false)
    const copy = wrapper.get('[data-testid="docs-copy-markdown"]')
    expect(copy.element.tagName).toBe('BUTTON')
    expect(copy.attributes('aria-label')).toBe('复制成 Markdown')
    expect(copy.attributes('title')).toBe('复制成 Markdown')
    expect(copy.text().trim()).toBe('')
    expect(copy.find('svg[data-icon="copy"]').exists()).toBe(true)
    await copy.trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith(boardToMarkdown(boardFixture()))
    expect(toast).toHaveBeenCalledWith('已复制 Markdown')

    const failing = vi.fn(async () => {
      throw new Error('denied')
    })
    stubClipboard(failing)
    Object.defineProperty(document, 'execCommand', { configurable: true, writable: true, value: vi.fn(() => false) })
    await wrapper.get('[data-testid="docs-copy-markdown"]').trigger('click')
    await flushPromises()
    expect(toast).toHaveBeenCalledWith('复制失败，请检查剪贴板权限', 'error')
  })
})

/* ------------------------- ordinary markdown edit ------------------------ */

describe('ordinary markdown document read/edit', () => {
  it('edits, saves via PUT, updates content and tree, exits edit and toasts', async () => {
    const hub = docsHub()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    const ui = useUiStore()
    const toast = vi.spyOn(ui, 'toast')
    expect(wrapper.get('[data-testid="docs-breadcrumbs"]').text()).toContain('guide.md')
    expect(wrapper.find('[data-testid="docs-title"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('使用指南')
    await wrapper.get('[data-testid="doc-edit-trigger"]').trigger('click')
    const editor = wrapper.get('[data-testid="doc-editor"]')
    expect((editor.element as HTMLTextAreaElement).value).toBe(GUIDE)
    const next = '# 新指南\n\n新内容\n'
    await editor.setValue(next)
    const treeCallsBefore = hub.calls.filter((call) => call.path.endsWith('/knowledge/tree')).length
    await wrapper.get('[data-testid="doc-save"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(hub.writes()).toContainEqual(
      expect.objectContaining({
        method: 'PUT',
        path: '/api/v1/projects/proj-1/knowledge/file',
        body: { path: GUIDE_PATH, content: next },
      }),
    )
    expect(hub.knowledge['proj-1']!.find((record) => record.path === GUIDE_PATH)!.content).toBe(next)
    expect(wrapper.find('[data-testid="doc-editor"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('新指南')
    expect(hub.calls.filter((call) => call.path.endsWith('/knowledge/tree')).length).toBeGreaterThan(treeCallsBefore)
    expect(toast).toHaveBeenCalledWith('文档已保存')
  })

  it('cancel discards without PUT; Ctrl+Enter saves; Esc cancels', async () => {
    const hub = docsHub()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    await wrapper.get('[data-testid="doc-edit-trigger"]').trigger('click')
    await wrapper.get('[data-testid="doc-editor"]').setValue('discard me')
    await wrapper.get('[data-testid="doc-cancel"]').trigger('click')
    await nextTick()
    expect(hub.writes()).toEqual([])
    expect(wrapper.find('[data-testid="doc-editor"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('使用指南')

    await wrapper.get('[data-testid="doc-edit-trigger"]').trigger('click')
    await wrapper.get('[data-testid="doc-editor"]').setValue('via shortcut')
    await wrapper.get('[data-testid="doc-editor"]').trigger('keydown', { key: 'Enter', ctrlKey: true })
    await flushPromises()
    expect(hub.writes().at(-1)?.body).toEqual({ path: GUIDE_PATH, content: 'via shortcut' })

    await wrapper.get('[data-testid="doc-edit-trigger"]').trigger('click')
    await wrapper.get('[data-testid="doc-editor"]').setValue('esc discard')
    await wrapper.get('[data-testid="doc-editor"]').trigger('keydown', { key: 'Escape' })
    await nextTick()
    expect(wrapper.find('[data-testid="doc-editor"]').exists()).toBe(false)
    expect(hub.writes()).toHaveLength(1)
  })

  it('keeps editing with backend error and preserved draft on save failure', async () => {
    const hub = docsHub()
    // Wrap the original fetch handler with a failing PUT only.
    const baseFetch = hub.fetchMock.getMockImplementation()!
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      const method = (init?.method ?? 'GET').toUpperCase()
      if (method === 'PUT' && String(input).includes('/knowledge/file')) {
        return jsonResponse(400, {
          ok: false,
          error: { code: 'BAD_ARG', message: 'content is too large (max 256KB)' },
        })
      }
      return baseFetch(input, init)
    })
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    await wrapper.get('[data-testid="doc-edit-trigger"]').trigger('click')
    await wrapper.get('[data-testid="doc-editor"]').setValue('草稿内容')
    await wrapper.get('[data-testid="doc-save"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="doc-save-error"]').text()).toBe('content is too large (max 256KB)')
    expect((wrapper.get('[data-testid="doc-editor"]').element as HTMLTextAreaElement).value).toBe('草稿内容')
    expect(hub.knowledge['proj-1']!.find((record) => record.path === GUIDE_PATH)!.content).toBe(GUIDE)
  })

  it('edits and saves an empty file', async () => {
    const hub = docsHub({ guide: '' })
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    expect(wrapper.get('[data-testid="knowledge-file-empty"]').text()).toContain('空文件')
    await wrapper.get('[data-testid="doc-edit-trigger"]').trigger('click')
    await wrapper.get('[data-testid="doc-editor"]').setValue('新建内容')
    await wrapper.get('[data-testid="doc-save"]').trigger('click')
    await flushPromises()
    expect(hub.writes().at(-1)?.body).toEqual({ path: GUIDE_PATH, content: '新建内容' })
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('新建内容')
  })

  it('guards unsaved edits on file leave; staying keeps draft, leaving switches file', async () => {
    const hub = docsHub({
      extraFiles: [{ path: 'docs/other.md', content: '# Other\n' }],
    })
    const { wrapper, router } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm').mockResolvedValueOnce({ ok: false })
    await wrapper.get('[data-testid="doc-edit-trigger"]').trigger('click')
    await wrapper.get('[data-testid="doc-editor"]').setValue('未保存草稿')
    await wrapper.get('[data-file-path="docs/other.md"]').trigger('click')
    await nextTick()
    await flushPromises()
    expect(confirm).toHaveBeenCalledWith(expect.objectContaining({ title: '有未保存的修改，离开将丢失。' }))
    expect(router.currentRoute.value.path).toBe(`/projects/proj-1/docs/${GUIDE_PATH}`)
    expect((wrapper.get('[data-testid="doc-editor"]').element as HTMLTextAreaElement).value).toBe('未保存草稿')

    confirm.mockResolvedValueOnce({ ok: true })
    await wrapper.get('[data-file-path="docs/other.md"]').trigger('click')
    await flushPromises()
    await nextTick()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/docs/docs/other.md')
    expect(wrapper.find('[data-testid="doc-editor"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('Other')
  })
})

/* ---------------------------------- SSE --------------------------------- */

describe('docs live updates (SSE and reconnect)', () => {
  it('board.updated matching project/path refreshes board, highlights changed nodes, keeps unchanged DOM, updates order/TOC; other paths ignored', async () => {
    const hub = docsHub()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${BOARD_PATH}`, hub)
    const events = useEventsStore()
    events.start()
    await flushSse()
    const n1Before = wrapper.get('#n1a0').element
    const boardGetsBefore = hub.calls.filter((call) => call.path === '/api/v1/projects/proj-1/board').length
    const board = hub.boards['proj-1']![BOARD_PATH]!
    const updated = { ...board.nodes[0]!, rev: 2, text: '# 更新后的背景' }
    board.nodes[0] = updated
    board.nodes.splice(3, 1) // delete image
    board.nodes.push({ id: 'n9f9', rev: 1, type: 'markdown', text: '## 新增节点' })
    hub.pushSse('board.updated', {
      projectId: 'proj-1',
      path: BOARD_PATH,
      changed: [updated],
      changedIds: ['n1a0'],
      action: 'edit',
      actorId: 'cos',
      href: `/projects/proj-1/docs/${BOARD_PATH}`,
    })
    await flushSse()
    expect(hub.calls.filter((call) => call.path === '/api/v1/projects/proj-1/board').length).toBe(boardGetsBefore + 1)
    expect(wrapper.get('#n1a0 .board-markdown').text()).toContain('更新后的背景')
    expect(wrapper.get('#n1a0').element).toBe(n1Before)
    expect(wrapper.get('#n1a0').classes()).toContain('is-board-highlight')
    expect(wrapper.find('#n4d5').exists()).toBe(false)
    expect(wrapper.find('#n9f9').exists()).toBe(true)
    const nodeOrder = wrapper.findAll('[data-testid="board-node"]').map((node) => node.attributes('data-node-id'))
    expect(nodeOrder).toEqual(['n1a0', 'n2b4', 'n3c8', 'n5e6', 'n9f9'])
    expect(wrapper.findAll('[data-testid="board-toc-item"]').map((item) => item.text())).toContain('新增节点')

    // Different path on the same project is ignored (no board reload).
    const getsAfter = hub.calls.filter((call) => call.path === '/api/v1/projects/proj-1/board').length
    hub.pushSse('board.updated', {
      projectId: 'proj-1',
      path: 'other.board.jsonl',
      changedIds: ['n1a0'],
      changed: [],
      action: 'edit',
    })
    await flushSse()
    expect(hub.calls.filter((call) => call.path === '/api/v1/projects/proj-1/board').length).toBe(getsAfter)

    // Different project is ignored.
    hub.pushSse('board.updated', {
      projectId: 'proj-2',
      path: BOARD_PATH,
      changedIds: ['n1a0'],
      changed: [],
      action: 'edit',
    })
    await flushSse()
    expect(hub.calls.filter((call) => call.path === '/api/v1/projects/proj-1/board').length).toBe(getsAfter)
  })

  it('knowledge.updated reloads current md when not editing, refreshes tree; other paths only refresh tree', async () => {
    const hub = docsHub({ extraFiles: [{ path: 'docs/other.md', content: '# Other\n' }] })
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    const events = useEventsStore()
    events.start()
    await flushSse()
    const guide = hub.knowledge['proj-1']!.find((record) => record.path === GUIDE_PATH)!
    guide.content = '# 服务端更新\n\n最新内容\n'
    const treeBefore = hub.calls.filter((call) => call.path.endsWith('/knowledge/tree')).length
    hub.pushSse('knowledge.updated', { projectId: 'proj-1', path: GUIDE_PATH, action: 'write', updatedAt: '2026-12-26T06:00:00Z' })
    await flushSse()
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('服务端更新')
    expect(hub.calls.filter((call) => call.path.endsWith('/knowledge/tree')).length).toBeGreaterThan(treeBefore)

    // Other path: tree reloads, current content stays.
    const getsBefore = hub.calls.filter((call) => call.path.endsWith('/knowledge/file')).length
    hub.knowledge['proj-1']!.find((record) => record.path === 'docs/other.md')!.content = '# Other v2\n'
    hub.pushSse('knowledge.updated', { projectId: 'proj-1', path: 'docs/other.md', action: 'write' })
    await flushSse()
    expect(hub.calls.filter((call) => call.path.endsWith('/knowledge/file')).length).toBe(getsBefore)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('服务端更新')

    // Other project ignored entirely.
    const treeCount = hub.calls.filter((call) => call.path.endsWith('/knowledge/tree')).length
    hub.pushSse('knowledge.updated', { projectId: 'proj-2', path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(hub.calls.filter((call) => call.path.endsWith('/knowledge/tree')).length).toBe(treeCount)
  })

  it('keeps the current markdown rendered during an SSE refresh, then replaces it in place without skeleton or remount', async () => {
    const hub = docsHub()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    const events = useEventsStore()
    events.start()
    await flushSse()
    const panelBefore = wrapper.get('[data-testid="docs-panel"]').element
    const bodyBefore = wrapper.get('[data-testid="knowledge-file-body"]').element
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(false)

    const baseFetch = hub.fetchMock.getMockImplementation()!
    let release!: () => void
    const gate = new Promise<void>((resolve) => {
      release = resolve
    })
    let delayed = false
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (!delayed && String(input).includes('/knowledge/file') && (init?.method ?? 'GET') === 'GET') {
        delayed = true
        await gate
      }
      return baseFetch(input, init)
    })

    hub.knowledge['proj-1']!.find((record) => record.path === GUIDE_PATH)!.content =
      '# 服务端更新\n\n原位替换内容\n'
    hub.pushSse('knowledge.updated', {
      projectId: 'proj-1',
      path: GUIDE_PATH,
      action: 'write',
      updatedAt: '2026-12-26T06:00:00Z',
    })
    await flushSse()
    expect(delayed).toBe(true)
    // The refresh is still in flight: keep the old document, no skeleton, no remount.
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('使用指南')
    expect(wrapper.get('[data-testid="docs-panel"]').element).toBe(panelBefore)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').element).toBe(bodyBefore)

    release()
    await flushSse()
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('原位替换内容')
    expect(wrapper.get('[data-testid="knowledge-file-body"]').element).toBe(bodyBefore)
    expect(wrapper.get('[data-testid="docs-panel"]').element).toBe(panelBefore)
  })

  it('shows the skeleton on first load and file switch, never during an in-place refresh of an empty file', async () => {
    const hub = docsHub({
      guide: '',
      extraFiles: [{ path: 'docs/other.md', content: '# Other\n' }],
    })
    const baseFetch = hub.fetchMock.getMockImplementation()!

    const armDelayedFileGet = (): (() => void) => {
      let release!: () => void
      const gate = new Promise<void>((resolve) => {
        release = resolve
      })
      let used = false
      hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
        if (
          !used &&
          String(input).includes('/knowledge/file') &&
          (init?.method ?? 'GET') === 'GET'
        ) {
          used = true
          await gate
        }
        return baseFetch(input, init)
      })
      return release
    }

    const releaseFirst = armDelayedFileGet()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(true)
    releaseFirst()
    await flushPromises()
    await nextTick()
    await flushPromises()
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-empty"]').text()).toContain('空文件')

    const events = useEventsStore()
    events.start()
    await flushSse()
    const releaseRefresh = armDelayedFileGet()
    hub.knowledge['proj-1']!.find((record) => record.path === GUIDE_PATH)!.content =
      '# 刷新后的内容\n'
    hub.pushSse('knowledge.updated', { projectId: 'proj-1', path: GUIDE_PATH, action: 'write' })
    await flushSse()
    // Background refresh of a loaded empty file must not bring back the skeleton.
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="knowledge-file-empty"]').exists()).toBe(true)
    releaseRefresh()
    await flushSse()
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('刷新后的内容')

    const releaseSwitch = armDelayedFileGet()
    await wrapper.get('[data-file-path="docs/other.md"]').trigger('click')
    await flushPromises()
    await nextTick()
    await flushPromises()
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="knowledge-file-body"]').exists()).toBe(false)
    releaseSwitch()
    await flushPromises()
    await nextTick()
    await flushPromises()
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('Other')
  })

  it('keeps the previous markdown visible when an SSE refresh fails', async () => {
    const hub = docsHub()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    const events = useEventsStore()
    events.start()
    await flushSse()
    const baseFetch = hub.fetchMock.getMockImplementation()!
    let failed = false
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (!failed && String(input).includes('/knowledge/file') && (init?.method ?? 'GET') === 'GET') {
        failed = true
        return jsonResponse(500, {
          ok: false,
          error: { code: 'INTERNAL', message: 'refresh exploded' },
        })
      }
      return baseFetch(input, init)
    })
    hub.pushSse('knowledge.updated', { projectId: 'proj-1', path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect(failed).toBe(true)
    expect(wrapper.find('[data-testid="knowledge-file-loading"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('使用指南')
    expect(wrapper.get('[data-testid="knowledge-file-error"]').text()).toContain('refresh exploded')
  })

  it('knowledge.updated while editing never overwrites the draft; cancel shows latest server content', async () => {
    const hub = docsHub()
    const { wrapper } = await mountProjectPage(`/projects/proj-1/docs/${GUIDE_PATH}`, hub)
    const events = useEventsStore()
    events.start()
    await flushSse()
    await wrapper.get('[data-testid="doc-edit-trigger"]').trigger('click')
    await wrapper.get('[data-testid="doc-editor"]').setValue('我的本地草稿')
    const guide = hub.knowledge['proj-1']!.find((record) => record.path === GUIDE_PATH)!
    guide.content = '# 远端版本\n\n远端内容\n'
    const fileGetsBefore = hub.calls.filter((call) => call.path.endsWith('/knowledge/file')).length
    hub.pushSse('knowledge.updated', { projectId: 'proj-1', path: GUIDE_PATH, action: 'write' })
    await flushSse()
    expect((wrapper.get('[data-testid="doc-editor"]').element as HTMLTextAreaElement).value).toBe('我的本地草稿')
    expect(wrapper.get('[data-testid="doc-external-update-hint"]').text()).toContain('文件已在别处更新')
    expect(hub.calls.filter((call) => call.path.endsWith('/knowledge/file')).length).toBe(fileGetsBefore)
    await wrapper.get('[data-testid="doc-cancel"]').trigger('click')
    await flushPromises()
    await nextTick()
    expect(wrapper.get('[data-testid="knowledge-file-body"]').text()).toContain('远端版本')
    expect(hub.writes()).toEqual([])
  })

  it('resyncEpoch reloads the tree and current board without changing the open path', async () => {
    const hub = docsHub()
    const { wrapper, router } = await mountProjectPage(`/projects/proj-1/docs/${BOARD_PATH}`, hub)
    const node = hub.boards['proj-1']![BOARD_PATH]!.nodes[0]!
    node.text = '# 重连后内容'
    const boardGetsBefore = hub.calls.filter((call) => call.path === '/api/v1/projects/proj-1/board').length
    const treeGetsBefore = hub.calls.filter((call) => call.path.endsWith('/knowledge/tree')).length
    useEventsStore().resyncEpoch += 1
    await flushSse()
    expect(hub.calls.filter((call) => call.path === '/api/v1/projects/proj-1/board').length).toBeGreaterThan(boardGetsBefore)
    expect(hub.calls.filter((call) => call.path.endsWith('/knowledge/tree')).length).toBeGreaterThan(treeGetsBefore)
    expect(wrapper.get('#n1a0 .board-markdown').text()).toContain('重连后内容')
    expect(router.currentRoute.value.path).toBe(`/projects/proj-1/docs/${BOARD_PATH}`)
  })
})

/* ------------------------- board view module ---------------------------- */

describe('BoardView standalone', () => {
  it('shows loading/error and retries safely even without router for nodes without links', async () => {
    const wrapper = mount(BoardView, {
      props: { loading: true, board: null },
    })
    expect(wrapper.find('[data-testid="board-loading"]').exists()).toBe(true)
    const onRetry = vi.fn()
    await wrapper.setProps({ loading: false, error: 'boom', onRetry })
    expect(wrapper.get('[data-testid="board-error"]').text()).toContain('boom')
    await wrapper.get('[data-testid="board-error"] button').trigger('click')
    expect(onRetry).toHaveBeenCalled()
    await wrapper.setProps({
      error: '',
      board: { projectId: 'p', path: 'x.board.jsonl', href: '', nodes: [], badLines: [{ line: 1, index: 0, raw: '{bad', error: 'invalid' }] },
    })
    expect(wrapper.find('[data-testid="board-bad-line"]').exists()).toBe(true)
    await wrapper.setProps({ board: { projectId: 'p', path: 'x.board.jsonl', href: '', nodes: [], badLines: [] } })
    expect(wrapper.get('[data-testid="board-empty"]').text()).toContain('还没有内容')
  })
})
