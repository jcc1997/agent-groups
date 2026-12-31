import { nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent, Issue, ProjectDetail } from '../../src/api/types'
import DesktopLeaderPage from '../../src/components/leader/DesktopLeaderPage.vue'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import MessageContent from '../../src/components/ui/MessageContent.vue'
import MessageThread from '../../src/components/ui/MessageThread.vue'
import { resetDraftCacheForTests } from '../../src/lib/drafts'
import { issueRefsByNumber, leaderProjectId, projectIdFromUrl } from '../../src/lib/issueRefs'
import { renderMarkdown } from '../../src/lib/markdown'
import { resetOutboxCacheForTests } from '../../src/lib/outbox'
import router from '../../src/router'
import { useProjectsStore } from '../../src/stores/projects'
import type { Route } from '../../src/types'

function issue(overrides: Partial<Issue> = {}): Issue {
  return {
    id: 'issue-11',
    projectId: 'p1',
    number: 11,
    title: '断网记账',
    goal: '',
    status: 'open',
    acceptanceRound: 0,
    ...overrides,
  }
}

function parse(html: string): Document {
  return new DOMParser().parseFromString(html, 'text/html')
}

function seedProjectDetail(projectId = 'p1', issues: Issue[] = [issue()]): void {
  const store = useProjectsStore()
  const detail: ProjectDetail = {
    project: { id: projectId, name: '记账本', description: '', status: 'active' },
    issues,
  }
  store.details = { ...store.details, [projectId]: detail }
}

function response(data: unknown): Response {
  return {
    ok: true,
    status: 200,
    text: async () => JSON.stringify({ ok: true, data }),
  } as unknown as Response
}

describe('renderMarkdown issue references (#11)', () => {
  const refs = issueRefsByNumber([issue()])

  it('links #N to the project issue page with title + status tooltip', () => {
    const doc = parse(renderMarkdown('做 #11 和 #12。', { issueRefs: refs }))
    const links = Array.from(doc.querySelectorAll('a[data-testid="issue-ref"]'))
    expect(links).toHaveLength(1)
    const link = links[0]!
    expect(link.textContent).toBe('#11')
    expect(link.getAttribute('href')).toBe('/projects/p1/issues/issue-11')
    expect(link.getAttribute('data-issue-ref')).toBe('11')
    expect(link.getAttribute('data-project-id')).toBe('p1')
    expect(link.getAttribute('data-issue-id')).toBe('issue-11')
    expect(link.getAttribute('data-issue-status')).toBe('open')
    expect(link.getAttribute('title')).toBe('断网记账 · 需求讨论 / 定稿中')
  })

  it('keeps #N plain text without an issue map or for unknown numbers', () => {
    expect(renderMarkdown('做 #11', {})).toBe('<p>做 #11</p>\n')
    const noMatch = parse(renderMarkdown('做 #11 和 #99', { issueRefs: refs }))
    expect(noMatch.querySelectorAll('a[data-testid="issue-ref"]')).toHaveLength(1)
    expect(noMatch.querySelector('a[data-testid="issue-ref"]')?.textContent).toBe('#11')
    expect(noMatch.body.textContent).toContain('#99')
    expect(noMatch.body.textContent).toContain('做')
  })

  it('does not link inside inline code, code blocks, markdown links or bare URLs', () => {
    const text = [
      '正常 #11',
      '行内 `#11` 和 [链接 #11](https://example.com/#11) 以及 https://example.com/#11',
      '```',
      'const x = "#11"',
      '```',
    ].join('\n')
    const doc = parse(renderMarkdown(text, { issueRefs: refs }))
    expect(doc.querySelectorAll('a[data-testid="issue-ref"]')).toHaveLength(1)
    expect(doc.querySelector('a[data-testid="issue-ref"]')?.textContent).toBe('#11')
    expect(doc.querySelector('code')?.textContent).toBe('#11')
    expect(doc.querySelector('pre')?.querySelector('[data-testid="issue-ref"]')).toBeNull()
    expect(doc.querySelector('pre')?.textContent).toContain('#11')
    const external = Array.from(doc.querySelectorAll('a')).find((anchor) =>
      (anchor.getAttribute('href') ?? '').includes('example.com'),
    )
    expect(external?.querySelector('[data-testid="issue-ref"]')).toBeNull()
  })

  it('respects reference boundaries and allows Chinese-adjacent refs', () => {
    const doc = parse(renderMarkdown('做#11的 Frame，C#11、x/#11、#11a 都不算，见 #11。', { issueRefs: refs }))
    const links = Array.from(doc.querySelectorAll('a[data-testid="issue-ref"]'))
    expect(links.map((link) => link.textContent)).toEqual(['#11', '#11'])
    expect(doc.body.textContent).toContain('C#11')
    expect(doc.body.textContent).toContain('#11a')
  })

  it('escapes the ref title/status tooltip and href attributes', () => {
    const danger = issue({ title: 'A "quoted" <tag>', status: 'draft' })
    const doc = parse(renderMarkdown('看 #11', { issueRefs: issueRefsByNumber([danger]) }))
    const link = doc.querySelector('a[data-testid="issue-ref"]')!
    expect(link.getAttribute('title')).toBe('A "quoted" <tag> · 草稿')
    expect(link.querySelector('tag')).toBeNull()
  })
})

describe('issue reference project context helpers', () => {
  it('extracts a project id only from Hub-internal project URLs', () => {
    expect(projectIdFromUrl('/projects/p1/issues/issue-11?filter=high#task-1')).toBe('p1')
    expect(projectIdFromUrl('/projects/p%201/playbook')).toBe('p 1')
    expect(projectIdFromUrl('/projects')).toBe('')
    expect(projectIdFromUrl('/rooms/room-1')).toBe('')
    expect(projectIdFromUrl('')).toBe('')
    expect(projectIdFromUrl('https://evil.example/projects/p1/issues/x')).toBe('')
    expect(projectIdFromUrl('//evil.example/projects/p1')).toBe('')
  })

  it('derives a room project context from the leader bound default project only', () => {
    expect(leaderProjectId({ effectiveConfig: { defaultProjectId: 'p1' } } as Agent)).toBe('p1')
    expect(leaderProjectId({ workspaceBinding: { projectId: 'p2', path: '/w' } } as Agent)).toBe('p2')
    expect(
      leaderProjectId({
        effectiveConfig: { defaultProjectId: 'p1' },
        workspaceBinding: { projectId: 'p2', path: '/w' },
      } as Agent),
    ).toBe('p1')
    expect(leaderProjectId({} as Agent)).toBe('')
    expect(leaderProjectId(null)).toBe('')
  })
})

describe('MessageBubble / MessageContent issue links', () => {
  beforeEach(async () => {
    await router.replace('/rooms')
  })

  it('renders #11 as a link with title and status when the project context is explicit', async () => {
    seedProjectDetail()
    const wrapper = mount(MessageBubble, {
      props: {
        messageId: 'm1',
        name: '小周',
        text: 'Frame 写好了，见 #11。',
        issueProjectId: 'p1',
      },
    })
    await flushPromises()
    const link = wrapper.get('[data-testid="issue-ref"]')
    expect(link.text()).toBe('#11')
    expect(link.attributes('href')).toBe('/projects/p1/issues/issue-11')
    expect(link.attributes('title')).toContain('断网记账')
    expect(link.attributes('title')).toContain('需求讨论 / 定稿中')
  })

  it('keeps #11 as plain text when no project context is supplied', async () => {
    seedProjectDetail()
    const wrapper = mount(MessageBubble, {
      props: { messageId: 'm1', name: '小周', text: '见 #11' },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="issue-ref"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="message-text"]').text()).toContain('#11')
  })

  it('keeps code blocks and URLs untouched inside a message body', async () => {
    seedProjectDetail()
    const text = ['正文 #11', '`#11`', '```', '#11', '```'].join('\n')
    const wrapper = mount(MessageContent, { props: { text, issueProjectId: 'p1' } })
    await flushPromises()
    expect(wrapper.findAll('[data-testid="issue-ref"]')).toHaveLength(1)
    expect(wrapper.get('pre').find('[data-testid="issue-ref"]').exists()).toBe(false)
    expect(wrapper.get('pre').text()).toContain('#11')
  })

  it('fetches GET /api/v1/issues?projectId= when the project issues are not loaded yet', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'http://localhost')
      if (url.pathname === '/api/v1/issues' && url.searchParams.get('projectId') === 'p2') {
        return response({
          issues: [
            {
              id: 'issue-22',
              projectId: 'p2',
              number: 22,
              title: '联网同步',
              goal: '',
              status: 'accepted',
              acceptanceRound: 1,
            },
          ],
        })
      }
      return response({})
    })
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mount(MessageBubble, {
      props: { name: 'CoS', text: '看 #22', issueProjectId: 'p2' },
    })
    await flushPromises()
    await nextTick()
    const link = wrapper.get('[data-testid="issue-ref"]')
    expect(link.text()).toBe('#22')
    expect(link.attributes('href')).toBe('/projects/p2/issues/issue-22')
    expect(link.attributes('title')).toBe('联网同步 · 已完成')
    const called = fetchMock.mock.calls.some(([input]) => {
      const url = new URL(String(input), 'http://localhost')
      return url.pathname === '/api/v1/issues' && url.searchParams.get('projectId') === 'p2'
    })
    expect(called).toBe(true)
  })

  it('navigates in-app on click and does not bubble to outer handlers', async () => {
    seedProjectDetail()
    const outer = vi.fn()
    const onReply = vi.fn()
    const onOpenThread = vi.fn()
    const wrapper = mount(MessageBubble, {
      attachTo: document.body,
      props: {
        messageId: 'm1',
        name: '小周',
        text: '见 #11',
        issueProjectId: 'p1',
        threadEnabled: true,
        onReply,
        onOpenThread,
      },
      global: { plugins: [router] },
    })
    document.body.addEventListener('click', outer)
    try {
      await wrapper.get('[data-testid="issue-ref"]').trigger('click')
      await flushPromises()
      expect(router.currentRoute.value.path).toBe('/projects/p1/issues/issue-11')
      expect(outer).not.toHaveBeenCalled()
      expect(onReply).not.toHaveBeenCalled()
      expect(onOpenThread).not.toHaveBeenCalled()
    } finally {
      document.body.removeEventListener('click', outer)
    }
  })
})

describe('message surfaces wiring the project context', () => {
  beforeEach(async () => {
    resetDraftCacheForTests()
    resetOutboxCacheForTests()
    await router.replace('/rooms')
  })

  it('renders #11 links in thread replies when the thread carries a project context', async () => {
    seedProjectDetail()
    const wrapper = mount(MessageThread, {
      props: {
        replies: [{ id: 'r1', name: '小周', text: '见 #11' }],
        issueProjectId: 'p1',
      },
    })
    await flushPromises()
    const link = wrapper.get('[data-testid="issue-ref"]')
    expect(link.attributes('href')).toBe('/projects/p1/issues/issue-11')
    expect(link.attributes('title')).toBe('断网记账 · 需求讨论 / 定稿中')
  })

  it('links #11 in leader room messages via the leader bound default project', async () => {
    seedProjectDetail('p1', [issue()])
    const fetchMock = vi.fn(async (input: string, init?: RequestInit) => {
      const url = String(input)
      if (url.includes('/messages')) {
        if (init?.method === 'POST') return response({ message: { id: 'sent', seq: 2, content: [] } })
        return response({
          messages: [
            {
              id: 'm1',
              seq: 1,
              author: 'leader-1',
              authorKind: 'leader',
              kind: 'text',
              content: ['Frame 写好了，见 #11'],
              data: {},
            },
          ],
          latestSeq: 1,
        })
      }
      if (/\/rooms\/[^/?]+(\?|$)/.test(url)) {
        return response({
          room: {
            id: 'room-la',
            kind: 'leader',
            status: 'open',
            latestSeq: 1,
            members: ['boss', 'cos', 'leader-1'],
          },
        })
      }
      if (url.includes('/rooms')) {
        return response({
          rooms: [
            {
              id: 'room-la',
              kind: 'leader',
              agentId: 'leader-1',
              status: 'open',
              latestSeq: 1,
              members: ['boss', 'cos', 'leader-1'],
            },
          ],
        })
      }
      if (url.includes('/agents')) {
        return response({
          agents: [
            {
              id: 'leader-1',
              name: '小周',
              role: 'leader',
              runtime: 'dsh',
              status: 'idle',
              directRoomId: 'room-la',
              effectiveConfig: { defaultProjectId: 'p1' },
            },
          ],
        })
      }
      if (url.includes('/sites')) return response({ sites: [] })
      if (url.includes('/skills')) return response({ skills: [] })
      if (url.includes('/nodes')) return response({ nodes: [] })
      if (url.includes('/cos')) {
        return response({
          agent: { id: 'cos', name: 'CoS', role: 'cos', runtime: 'dsh', status: 'idle' },
          roomId: 'room-cos',
          currentRoomId: 'room-cos',
        })
      }
      if (url.includes('/meta')) return response({ runtimes: [] })
      return response({})
    })
    vi.stubGlobal('fetch', fetchMock)
    const route: Route = { name: 'leader', leaderId: 'leader-1', room: 'direct' }
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: { route, onNavigate: vi.fn() },
    })
    await vi.waitFor(() => expect(wrapper.find('[data-testid="message-item"]').exists()).toBe(true))
    const link = wrapper.get('[data-testid="issue-ref"]')
    expect(link.text()).toBe('#11')
    expect(link.attributes('href')).toBe('/projects/p1/issues/issue-11')
    expect(link.attributes('title')).toBe('断网记账 · 需求讨论 / 定稿中')
    wrapper.unmount()
  })

  it('keeps #11 plain text in a leader room when the leader has no bound project', async () => {
    seedProjectDetail('p1', [issue()])
    const fetchMock = vi.fn(async (input: string) => {
      const url = String(input)
      if (url.includes('/messages')) {
        return response({
          messages: [
            {
              id: 'm1',
              seq: 1,
              author: 'leader-1',
              authorKind: 'leader',
              kind: 'text',
              content: ['见 #11'],
              data: {},
            },
          ],
          latestSeq: 1,
        })
      }
      if (/\/rooms\/[^/?]+(\?|$)/.test(url)) {
        return response({
          room: { id: 'room-la', kind: 'leader', status: 'open', latestSeq: 1, members: ['leader-1'] },
        })
      }
      if (url.includes('/rooms')) {
        return response({
          rooms: [{ id: 'room-la', kind: 'leader', agentId: 'leader-1', status: 'open', latestSeq: 1, members: ['leader-1'] }],
        })
      }
      if (url.includes('/agents')) {
        return response({
          agents: [
            { id: 'leader-1', name: '小周', role: 'leader', runtime: 'dsh', status: 'idle', directRoomId: 'room-la' },
          ],
        })
      }
      if (url.includes('/sites')) return response({ sites: [] })
      if (url.includes('/skills')) return response({ skills: [] })
      if (url.includes('/nodes')) return response({ nodes: [] })
      if (url.includes('/cos')) {
        return response({
          agent: { id: 'cos', name: 'CoS', role: 'cos', runtime: 'dsh', status: 'idle' },
          roomId: 'room-cos',
          currentRoomId: 'room-cos',
        })
      }
      if (url.includes('/meta')) return response({ runtimes: [] })
      return response({})
    })
    vi.stubGlobal('fetch', fetchMock)
    const route: Route = { name: 'leader', leaderId: 'leader-1', room: 'direct' }
    const wrapper = mount(DesktopLeaderPage, {
      attachTo: document.body,
      props: { route, onNavigate: vi.fn() },
    })
    await vi.waitFor(() => expect(wrapper.find('[data-testid="message-item"]').exists()).toBe(true))
    expect(wrapper.find('[data-testid="issue-ref"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="message-text"]').text()).toContain('#11')
    wrapper.unmount()
  })
})
