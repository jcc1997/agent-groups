import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import { firstQuoteReference, appendQuoteHtml } from '../../src/lib/chatQuoteDraft'
import type { ChatQuote } from '../../src/lib/chatQuotes'
import {
  createViewId,
  isValidViewId,
  normalizeViewUrl,
  pageLabelForRoute,
  pageLabelForUrl,
  pageLabelWithAnchor,
} from '../../src/lib/pageContext'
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

  it('adds known section/object labels for page flip records (打开了 小周 · 模型)', () => {
    const withAgent = { ...sources, agentName: (id: string) => (id === 'xiaozhou' ? '小周' : undefined) }
    expect(pageLabelWithAnchor('/agents/xiaozhou#model', withAgent)).toBe('小周 · 模型')
    expect(pageLabelWithAnchor('/projects/p1/issues/issue-11#frame', sources)).toBe('#11 断网记账 · Frame')
    expect(pageLabelWithAnchor('/projects/p1/issues/issue-11#task-3', sources)).toBe('#11 断网记账 · 任务 #3')
    expect(pageLabelWithAnchor('/projects/p1/playbook#frame', sources)).toBe('Playbook · Frame')
    // Unknown anchors / message anchors do not add noise; base label stays.
    expect(pageLabelWithAnchor('/rooms/room-9#msg-5', sources)).toBe('小周')
    expect(pageLabelWithAnchor('/projects/p1/playbook#unknown', sources)).toBe('Playbook')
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
