import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import BoardContent from '../../src/components/room/BoardContent.vue'
import { normalizeMessage } from '../../src/api/rooms'
import type { Board, Issue, Project } from '../../src/api/types'
import { messageViews } from '../../src/lib/leaderView'
import {
  knowledgeReferencePath,
  parseReference,
  parseReferenceLink,
  referenceData,
} from '../../src/lib/referenceCards'
import { toViewMessage } from '../../src/lib/meetingView'
import router, { viewRouteFromRouter } from '../../src/router'
import { useProjectsStore } from '../../src/stores/projects'

const BOARD_REF = { type: 'board', issueId: 'iss-1', pageId: 'main', blockId: 'b_1', label: '决议' }
const KNOWLEDGE_REF = { type: 'knowledge', root: 'project', projectId: 'proj-1', path: 'docs/guide.md' }
const FILE_REF = { type: 'file', id: 'img-1' }

function project(id = 'proj-1'): Project {
  return { id, name: 'Project', status: 'active' }
}

function issue(id = 'iss-1', projectId = 'proj-1'): Issue {
  return {
    id,
    projectId,
    title: 'Issue',
    goal: '',
    acceptance: '',
    constraints: '',
    status: 'open',
    acceptanceRound: 0,
  }
}

function seedIssue(): void {
  const projects = useProjectsStore()
  projects.projects = [project()]
  projects.details['proj-1'] = { project: project(), issues: [issue()] }
}

function imageResponse(blob = new Blob(['png'], { type: 'image/png' })): Response {
  return {
    ok: true,
    status: 200,
    text: async () => '',
    blob: async () => blob,
  } as unknown as Response
}

describe('reference card parsing', () => {
  it('parses the three canonical v1 shapes', () => {
    expect(parseReference(BOARD_REF)).toMatchObject({ kind: 'board', issueId: 'iss-1', pageId: 'main', blockId: 'b_1', label: '决议' })
    expect(parseReference(KNOWLEDGE_REF)).toMatchObject({ kind: 'knowledge', root: 'project', projectId: 'proj-1', path: 'docs/guide.md' })
    expect(parseReference(FILE_REF)).toMatchObject({ kind: 'file', id: 'img-1' })
  })

  it('accepts JSON-encoded payloads from older rows', () => {
    expect(parseReference(JSON.stringify(BOARD_REF))).toMatchObject({ kind: 'board', issueId: 'iss-1' })
  })

  it('ignores unknown types and malformed payloads', () => {
    expect(parseReference({ type: 'hologram', id: 'x' })).toBeUndefined()
    expect(parseReference({ type: 'board' })).toBeUndefined()
    expect(parseReference({ type: 'knowledge', root: 'project' })).toBeUndefined()
    expect(parseReference({ type: 'file' })).toBeUndefined()
    expect(parseReference('not json')).toBeUndefined()
    expect(parseReference(null)).toBeUndefined()
  })

  it('recognizes internal links pasted into the composer', () => {
    expect(parseReferenceLink('https://other.example/api/v1/images/img')).toBeUndefined()
    expect(parseReferenceLink('//projects/project/board/iss')).toBeUndefined()
    expect(parseReferenceLink('http://localhost/projects/proj-1/issues/iss-1?view=board&page=main&block=b_1')).toMatchObject({
      kind: 'board',
      issueId: 'iss-1',
      pageId: 'main',
      blockId: 'b_1',
    })
    expect(parseReferenceLink('/projects/proj-1/board/iss-1')).toMatchObject({ kind: 'board', issueId: 'iss-1', pageId: 'main' })
    expect(parseReferenceLink('/projects/proj-1/docs/docs/guide.md')).toMatchObject({
      kind: 'knowledge',
      root: 'project',
      projectId: 'proj-1',
      path: 'docs/guide.md',
    })
    expect(parseReferenceLink('/projects/proj-1/knowledge/docs%2Fguide.md')).toMatchObject({
      kind: 'knowledge',
      root: 'project',
      projectId: 'proj-1',
      path: 'docs/guide.md',
    })
    expect(parseReferenceLink('/api/v1/images/img-1')).toMatchObject({ kind: 'file', id: 'img-1' })
    expect(parseReferenceLink('/projects/proj-1/issues/iss-1')).toBeUndefined()
    expect(parseReferenceLink('just some text')).toBeUndefined()
  })

  it('keeps .board.jsonl paths and encoded node anchors from docs links', () => {
    const ref = parseReferenceLink(
      '/projects/proj-1/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#node%201%23x',
    )
    expect(ref).toMatchObject({
      kind: 'knowledge',
      root: 'project',
      projectId: 'proj-1',
      path: '白板 计划#1.board.jsonl',
      nodeId: 'node 1#x',
    })
    expect(knowledgeReferencePath(ref!)).toBe(
      '/projects/proj-1/docs/%E7%99%BD%E6%9D%BF%20%E8%AE%A1%E5%88%92%231.board.jsonl#node%201%23x',
    )
    expect(referenceData(ref!)).toMatchObject({
      type: 'knowledge',
      root: 'project',
      projectId: 'proj-1',
      path: '白板 计划#1.board.jsonl',
      nodeId: 'node 1#x',
    })
    expect(parseReferenceLink('/projects/proj-1/docs/prd.board.jsonl#n1a0')).toMatchObject({
      kind: 'knowledge',
      root: 'project',
      projectId: 'proj-1',
      path: 'prd.board.jsonl',
      nodeId: 'n1a0',
    })
  })
})

describe('message reference mapping', () => {
  it('maps data.ref into the leader and meeting view models', () => {
    const api = normalizeMessage({
      id: 'm1',
      seq: 1,
      author: 'leader-1',
      kind: 'text',
      content: [],
      data: { ref: BOARD_REF },
    })
    expect(api.reference).toMatchObject({ kind: 'board', issueId: 'iss-1' })

    const { top } = messageViews([api], { leaderId: 'leader-1', leaderName: 'Leader' })
    expect(top[0]?.reference).toMatchObject({ kind: 'board', issueId: 'iss-1' })

    const meetingView = toViewMessage(api)
    expect(meetingView.reference).toMatchObject({ kind: 'board', issueId: 'iss-1' })
  })

  it('leaves old messages without data.ref untouched', () => {
    const api = normalizeMessage({ id: 'm1', seq: 1, author: 'leader-1', kind: 'text', content: ['hello'] })
    expect(api.reference).toBeUndefined()
    const { top } = messageViews([api], { leaderId: 'leader-1', leaderName: 'Leader' })
    expect(top[0]?.reference).toBeUndefined()
    expect(top[0]?.text).toBe('hello')
  })

  it('drops an unknown ref type but keeps the message text', () => {
    const api = normalizeMessage({
      id: 'm1',
      seq: 1,
      author: 'leader-1',
      kind: 'text',
      content: ['still here'],
      data: { ref: { type: 'hologram', id: 'x' } },
    })
    expect(api.reference).toBeUndefined()
    expect(api.content).toEqual(['still here'])
    expect('text' in api).toBe(false)
  })
})

describe('MessageBubble reference rendering', () => {
  it('renders one card per type with type, title and target summary', () => {
    for (const [raw, kind, text] of [
      [BOARD_REF, 'board', '决议'],
      [KNOWLEDGE_REF, 'knowledge', 'guide.md'],
      [FILE_REF, 'file', 'img-1'],
    ] as const) {
      const wrapper = mount(MessageBubble, {
        props: { name: 'Leader', text: '', reference: parseReference(raw) },
      })
      const card = wrapper.get('[data-testid="reference-card"]')
      expect(card.attributes('data-reference-type')).toBe(kind)
      expect(wrapper.get('[data-testid="reference-card-title"]').text()).toBe(text)
      expect(wrapper.get('[data-testid="reference-card-summary"]').text().length).toBeGreaterThan(0)
    }
  })

  it('keeps the plain text when there is no card (old or unknown reference)', () => {
    const wrapper = mount(MessageBubble, { props: { name: 'Leader', text: 'plain **body**' } })
    expect(wrapper.find('[data-testid="reference-card"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="message-text"]').text()).toContain('plain body')
  })

  it('offers a quote action only when the host can insert into a composer', async () => {
    const onRefQuote = vi.fn()
    const wrapper = mount(MessageBubble, {
      props: { name: 'Leader', text: '', reference: parseReference(BOARD_REF), onRefQuote },
    })
    await wrapper.get('[data-testid="reference-quote"]').trigger('click')
    expect(onRefQuote).toHaveBeenCalledWith(expect.objectContaining({ kind: 'board', issueId: 'iss-1' }))

    const readonly = mount(MessageBubble, {
      props: { name: 'Leader', text: '', reference: parseReference(BOARD_REF) },
    })
    expect(readonly.find('[data-testid="reference-quote"]').exists()).toBe(false)
  })

  it('opens a board reference on the issue whiteboard route', async () => {
    seedIssue()
    await router.push('/rooms')
    const wrapper = mount(MessageBubble, {
      props: { name: 'Leader', text: '', reference: parseReference(BOARD_REF) },
      global: { plugins: [router] },
    })
    await wrapper.get('[data-testid="reference-card-open"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues/iss-1')
    expect(router.currentRoute.value.query).toMatchObject({ view: 'board', page: 'main', block: 'b_1' })
  })

  it('opens a project knowledge reference in the file reader', async () => {
    await router.push('/rooms')
    const wrapper = mount(MessageBubble, {
      props: { name: 'Leader', text: '', reference: parseReference(KNOWLEDGE_REF) },
      global: { plugins: [router] },
    })
    await wrapper.get('[data-testid="reference-card-open"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/docs/docs/guide.md')
    expect(viewRouteFromRouter(router.currentRoute.value)).toEqual({
      name: 'project-knowledge',
      projectId: 'proj-1',
      fileId: 'docs/guide.md',
    })
  })

  it('opens a board knowledge reference at the new docs route with its node hash', async () => {
    await router.push('/rooms')
    const reference = parseReferenceLink('/projects/proj-1/docs/prd.board.jsonl#n1a0')!
    const wrapper = mount(MessageBubble, {
      props: { name: 'Leader', text: '', reference },
      global: { plugins: [router] },
    })
    await wrapper.get('[data-testid="reference-card-open"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/docs/prd.board.jsonl')
    expect(router.currentRoute.value.hash).toBe('#n1a0')
    expect(viewRouteFromRouter(router.currentRoute.value)).toMatchObject({
      name: 'project-knowledge',
      projectId: 'proj-1',
      fileId: 'prd.board.jsonl',
    })
  })

  it('opens a file reference through the authenticated image download', async () => {
    const fetchMock = vi.fn().mockResolvedValue(imageResponse())
    vi.stubGlobal('fetch', fetchMock)
    Object.defineProperty(URL, 'createObjectURL', {
      configurable: true,
      writable: true,
      value: vi.fn(() => 'blob:ref-1'),
    })
    const popup = { opener: {}, location: { href: '' }, close: vi.fn() }
    vi.stubGlobal('open', vi.fn(() => popup))

    const wrapper = mount(MessageBubble, {
      props: { name: 'Leader', text: '', reference: parseReference(FILE_REF) },
    })
    await wrapper.get('[data-testid="reference-card-open"]').trigger('click')
    await flushPromises()

    expect(fetchMock).toHaveBeenCalledWith('/api/v1/images/img-1', expect.anything())
    expect(popup.location.href).toBe('blob:ref-1')
    expect(popup.opener).toBeNull()

    delete (URL as unknown as Record<string, unknown>).createObjectURL
  })
})

describe('board deep links from reference cards', () => {
  it('opens the referenced page and flashes the referenced block', async () => {
    const board: Board = {
      issueId: 'iss-1',
      readOnly: true,
      warnings: [],
      pages: [
        { pageId: 'main', title: '主页', path: '', blocks: [{ id: 'b_1', text: 'one', index: 0 }] },
        { pageId: 'details', title: '细节', path: '', blocks: [{ id: 'd_1', text: 'two', index: 0 }] },
      ],
    }
    const wrapper = mount(BoardContent, {
      props: { board, pageId: 'details', focusBlockId: 'd_1' },
    })
    await flushPromises()

    const block = wrapper.get('#board-block-d_1')
    expect(block.classes()).toContain('is-ref-target')
    expect(wrapper.find('#board-block-b_1').exists()).toBe(false)
  })
})
