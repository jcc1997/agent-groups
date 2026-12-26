import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { firstQuoteReference, appendQuoteHtml } from '../../src/lib/chatQuoteDraft'
import type { ChatQuote } from '../../src/lib/chatQuotes'
import {
  COS_CHAT_BOTTOM_RESERVE,
  COS_CHAT_MIN_HEIGHT,
  COS_CHAT_MIN_WIDTH,
  COS_CHAT_WINDOW_STORAGE_KEY,
  clampChatWindowRect,
  defaultChatWindowRect,
  readChatWindowRect,
  writeChatWindowRect,
} from '../../src/lib/cosChatWindow'
import {
  createViewId,
  isValidViewId,
  normalizeViewUrl,
  pageLabelForRoute,
  pageLabelForUrl,
} from '../../src/lib/pageContext'
import { COS_CHAT_DOCK_WIDTH } from '../../src/stores/cosChatLayout'
import { useViewContextStore } from '../../src/stores/viewContext'

beforeEach(() => {
  setActivePinia(createPinia())
})

describe('view context identity', () => {
  it('generates valid, unique per-instance viewIds only in memory', () => {
    const first = useViewContextStore()
    setActivePinia(createPinia())
    const second = useViewContextStore()
    expect(first.viewId).not.toBe(second.viewId)
    expect(isValidViewId(first.viewId)).toBe(true)
    expect(isValidViewId(second.viewId)).toBe(true)
    expect(first.viewId.length).toBeLessThanOrEqual(128)

    const ids = new Set(Array.from({ length: 50 }, () => createViewId()))
    expect(ids.size).toBe(50)
    for (const id of ids) expect(isValidViewId(id)).toBe(true)
    expect(isValidViewId('bad/id')).toBe(false)
    expect(isValidViewId('')).toBe(false)
    expect(isValidViewId('a'.repeat(129))).toBe(false)
    expect(localStorage.length).toBe(0)
    expect(sessionStorage.length).toBe(0)
  })

  it('stores path/fullPath, exposes viewUrl with query/hash and ignores /api urls', () => {
    const store = useViewContextStore()
    store.setView({
      path: '/projects/p1/issues/issue-11',
      fullPath: '/projects/p1/issues/issue-11?filter=high#task-1',
      label: '#11 断网记账',
    })
    expect(store.viewPath).toBe('/projects/p1/issues/issue-11')
    expect(store.viewFullPath).toBe('/projects/p1/issues/issue-11?filter=high#task-1')
    expect(store.viewUrl).toBe('/projects/p1/issues/issue-11?filter=high#task-1')
    expect(store.pageLabel).toBe('#11 断网记账')
    expect(normalizeViewUrl('/api/v1/cos')).toBe('/')
    expect(normalizeViewUrl('/agents/cos-1?tab=config')).toBe('/agents/cos-1?tab=config')
  })
})

describe('page label resolution', () => {
  const sources = {
    issueTitle: (projectId: string, issueId: string) =>
      projectId === 'p1' && issueId === 'issue-11' ? '断网记账' : undefined,
    projectName: (projectId: string) => (projectId === 'p1' ? '记账本' : undefined),
    roomTitle: (roomId: string) => (roomId === 'room-9' ? '小周' : undefined),
  }

  it('labels issue routes from route params + loaded store title, falling back to #number', () => {
    expect(
      pageLabelForRoute(
        { name: 'project-issue', path: '/projects/p1/issues/issue-11', params: { id: 'p1', issueId: 'issue-11' } },
        sources,
      ),
    ).toBe('#11 断网记账')
    expect(
      pageLabelForRoute(
        { name: 'project-issue', path: '/projects/p2/issues/issue-22', params: { id: 'p2', issueId: 'issue-22' } },
        sources,
      ),
    ).toBe('#22')
  })

  it('labels playbook, docs, room, project and unknown paths', () => {
    expect(
      pageLabelForRoute({ name: 'project-playbook', path: '/projects/p1/playbook', params: { id: 'p1' } }, sources),
    ).toBe('Playbook')
    expect(
      pageLabelForRoute({ name: 'project-knowledge', path: '/projects/p1/docs/prd.md', params: { id: 'p1' } }, sources),
    ).toBe('文档')
    expect(pageLabelForRoute({ name: 'leader', path: '/rooms/room-9', params: { room: 'room-9' } }, sources)).toBe('小周')
    expect(pageLabelForRoute({ name: 'leader', path: '/rooms/other', params: { room: 'other' } }, sources)).toBe('房间')
    expect(pageLabelForRoute({ name: 'leaders', path: '/rooms' }, sources)).toBe('房间')
    expect(pageLabelForRoute({ name: 'projects', path: '/projects' }, sources)).toBe('项目')
    expect(
      pageLabelForRoute(
        { name: 'unknown-route', path: '/some/where/%E9%A1%B5%E9%9D%A2-seg', params: {} },
        sources,
      ),
    ).toBe('页面-seg')
    expect(pageLabelForRoute(null, sources)).toBe('页面')
  })

  it('resolves labels from stored message viewUrls (issue with query/hash, docs, room)', () => {
    expect(pageLabelForUrl('/projects/p1/issues/issue-11?filter=high#task-1', sources)).toBe('#11 断网记账')
    expect(pageLabelForUrl('/projects/p1/docs/prd.board.jsonl#n1', sources)).toBe('文档')
    expect(pageLabelForUrl('/rooms/room-9?thread=x', sources)).toBe('小周')
  })
})

describe('floating window geometry helpers', () => {
  it('defaults to the right edge, 380 wide, leaving space for the bottom composer', () => {
    const rect = defaultChatWindowRect({ width: 1440, height: 900 })
    expect(rect.width).toBe(COS_CHAT_DOCK_WIDTH)
    expect(rect.x + rect.width).toBe(1440)
    expect(rect.y).toBeGreaterThan(0)
    expect(rect.y + rect.height).toBeLessThanOrEqual(900 - COS_CHAT_BOTTOM_RESERVE)
    expect(rect.x).toBeGreaterThanOrEqual(0)
  })

  it('clamps oversized/off-screen rects and respects min size inside the viewport', () => {
    const viewport = { width: 1024, height: 768 }
    const offscreen = clampChatWindowRect({ x: 1200, y: -80, width: 380, height: 500 }, viewport)
    expect(offscreen.x + offscreen.width).toBeLessThanOrEqual(1024)
    expect(offscreen.y).toBeGreaterThanOrEqual(0)
    const huge = clampChatWindowRect({ x: -100, y: -100, width: 2000, height: 2000 }, viewport)
    expect(huge).toEqual({ x: 0, y: 0, width: 1024, height: 768 })
    const tiny = clampChatWindowRect({ x: 10, y: 10, width: 50, height: 50 }, viewport)
    expect(tiny.width).toBe(COS_CHAT_MIN_WIDTH)
    expect(tiny.height).toBe(COS_CHAT_MIN_HEIGHT)
    const smallViewport = clampChatWindowRect({ x: 0, y: 0, width: 900, height: 900 }, { width: 280, height: 260 })
    expect(smallViewport).toEqual({ x: 0, y: 0, width: 280, height: 260 })
  })

  it('persists to localStorage under an explicit key and tolerates corrupt/unavailable storage', () => {
    const viewport = { width: 1200, height: 800 }
    const rect = { x: 100, y: 80, width: 420, height: 500 }
    expect(writeChatWindowRect(rect, viewport as unknown as Storage)).toBe(false)
    expect(writeChatWindowRect(rect)).toBe(true)
    expect(localStorage.getItem(COS_CHAT_WINDOW_STORAGE_KEY)).toContain('"width":420')
    expect(readChatWindowRect(viewport)).toEqual(rect)

    localStorage.setItem(COS_CHAT_WINDOW_STORAGE_KEY, '{bad json')
    expect(readChatWindowRect(viewport)).toEqual(defaultChatWindowRect(viewport))

    localStorage.setItem(COS_CHAT_WINDOW_STORAGE_KEY, JSON.stringify({ x: 9999, y: 9999, width: 420, height: 500 }))
    const clamped = readChatWindowRect(viewport)
    expect(clamped.x + clamped.width).toBeLessThanOrEqual(1200)
    expect(clamped.y + clamped.height).toBeLessThanOrEqual(800)

    const unavailable = {
      getItem: vi.fn(() => {
        throw new Error('blocked')
      }),
      setItem: vi.fn(() => {
        throw new Error('blocked')
      }),
    } as unknown as Storage
    expect(() => writeChatWindowRect(rect, unavailable)).not.toThrow()
    expect(writeChatWindowRect(rect, unavailable)).toBe(false)
    expect(readChatWindowRect(viewport, unavailable)).toEqual(defaultChatWindowRect(viewport))
  })
})

describe('quote draft helpers', () => {
  function quote(id: string, text: string): ChatQuote {
    return {
      id,
      source: 'board',
      projectId: 'p1',
      path: 'prd.board.jsonl',
      nodeId: `node-${id}`,
      nodeType: 'markdown',
      text,
      url: `/projects/p1/docs/prd.board.jsonl#node-${id}`,
      selected: true,
      createdAt: 1,
    }
  }

  it('appends quoted text + canonical node link in FIFO order and maps the first reference card', () => {
    let html = ''
    html = appendQuoteHtml(html, quote('q1', '第一段 <重要>'))
    html = appendQuoteHtml(html, quote('q2', '第二段'))
    expect(html.indexOf('第一段 &lt;重要&gt;')).toBeGreaterThanOrEqual(0)
    expect(html.indexOf('第一段 &lt;重要&gt;')).toBeLessThan(html.indexOf('第二段'))
    expect(html).toContain('/projects/p1/docs/prd.board.jsonl#node-q1')
    expect(html).toContain('/projects/p1/docs/prd.board.jsonl#node-q2')
    const reference = firstQuoteReference([quote('q1', '第一段'), quote('q2', '第二段')])
    expect(reference).toMatchObject({
      kind: 'knowledge',
      root: 'project',
      projectId: 'p1',
      path: 'prd.board.jsonl',
      nodeId: 'node-q1',
    })
    expect(reference?.label).toContain('第一段')
  })
})
