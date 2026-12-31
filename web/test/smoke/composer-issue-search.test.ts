import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import UiComposer from '../../src/components/ui/Composer.vue'
import MarkdownView from '../../src/components/ui/MarkdownView.vue'
import {
  buildIssueRefSource,
  buildPersonRefSource,
  createTokenElement,
  issueRefsFromTokens,
  parseComposerTrigger,
  type IssueSearchIssue,
} from '../../src/lib/composerTokens'
import { issueRefTarget } from '../../src/lib/issueRefs'

const ISSUES: IssueSearchIssue[] = [
  { id: 'issue-11', projectId: 'p1', number: 11, title: '断网记账', status: 'in_progress' },
  { id: 'issue-2', projectId: 'p2', number: 2, title: '登录重构', status: 'accepted' },
  { id: 'issue-99', projectId: 'p2', number: 99, title: '已取消的旧需求', status: 'cancelled' },
  { id: 'issue-7', projectId: 'p1', number: 7, title: '已归档', status: 'done', archivedAt: '2026-12-01T00:00:00Z' },
]

function issueSource(query = '', projectId = 'p1') {
  return buildIssueRefSource(ISSUES, {
    projectId,
    query,
    projectName: (id) => (id === 'p1' ? '记账本' : '聊天'),
    statusLabel: (status) =>
      ({ in_progress: '进行中', accepted: '已验收', cancelled: '已取消', done: '已完成' })[status] ?? status,
  })
}

function sources() {
  return [
    buildPersonRefSource([
      { id: 'leader-1', name: '小周', role: 'leader', statusRaw: 'idle' },
    ]),
    issueSource(),
  ]
}

function setEditorValue(element: HTMLElement, html: string, _text: string): void {
  element.innerHTML = html
  Object.defineProperty(element, 'innerText', {
    configurable: true,
    get: () => element.textContent ?? '',
  })
}

describe('buildIssueRefSource (#108)', () => {
  it('lists accepted/in-progress issues, current project first, excluding archived and cancelled', () => {
    const source = issueSource()
    expect(source.trigger).toBe('#')
    expect(source.type).toBe('issue')
    expect(source.items.map((item) => item.id)).toEqual(['p1|issue-11', 'p2|issue-2'])
    expect(source.items[0]).toMatchObject({
      type: 'issue',
      label: '#11 断网记账',
      description: '记账本 · 进行中',
    })
    expect(source.items[1]).toMatchObject({ label: '#2 登录重构', description: '聊天 · 已验收' })
  })

  it('keeps a cancelled issue only when the query is its exact number', () => {
    expect(issueSource().items.map((item) => item.id)).not.toContain('p2|issue-99')
    expect(issueSource('旧需求').items.map((item) => item.id)).not.toContain('p2|issue-99')
    expect(issueSource('99').items.map((item) => item.id)).toContain('p2|issue-99')
    expect(issueSource('#99', 'p2').items.map((item) => item.id)).toContain('p2|issue-99')
  })

  it('rebuilds explicit issue refs from sent tokens, including restored drafts without the issue list', () => {
    const token = issueSource().items[0]!
    expect(issueRefsFromTokens([token], ISSUES)).toEqual([
      { number: 11, projectId: 'p1', issueId: 'issue-11', title: '断网记账', status: 'in_progress' },
    ])
    // Draft restore: only the token (composite id + label) survives, no issue index.
    expect(issueRefsFromTokens([token], [])).toEqual([
      { number: 11, projectId: 'p1', issueId: 'issue-11', title: '断网记账', status: '' },
    ])
  })
})

describe('Composer # issue search (#108)', () => {
  it('opens issue candidates (never people) for #, filters by number/keyword and inserts #number', async () => {
    const onSend = vi.fn()
    const onUpdate = vi.fn()
    const wrapper = mount(UiComposer, {
      props: { modelValue: '', tokenSources: sources(), onUpdate, onSend },
      attachTo: document.body,
    })
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    setEditorValue(editor, '#', '#')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()

    const listbox = document.body.querySelector('[data-testid="composer-candidates"]') as HTMLElement
    expect(listbox.getAttribute('aria-label')).toBe('Issue 候选')
    const options = [...listbox.querySelectorAll<HTMLElement>('[data-testid="composer-candidate"]')]
    expect(options.map((el) => el.getAttribute('data-candidate-type'))).toEqual(['issue', 'issue'])
    expect(options.map((el) => el.getAttribute('data-candidate-token'))).toEqual([
      'p1|issue-11',
      'p2|issue-2',
    ])
    expect(listbox.textContent).toContain('#11 断网记账')
    expect(listbox.textContent).toContain('记账本 · 进行中')
    expect(listbox.textContent).not.toContain('小周')

    // Keyword filter picks the match, not people.
    setEditorValue(editor, '#登录', '#登录')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    const filtered = [
      ...document.body.querySelectorAll<HTMLElement>('[data-testid="composer-candidate"]'),
    ]
    expect(filtered).toHaveLength(1)
    expect(filtered[0]!.getAttribute('data-candidate-token')).toBe('p2|issue-2')

    // Enter inserts the selected issue token; the sent text is `#number`.
    const originalDescriptor = Object.getOwnPropertyDescriptor(document, 'execCommand')
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      writable: true,
      value: vi.fn(() => {
        const walker = document.createTreeWalker(editor, NodeFilter.SHOW_TEXT)
        let last: Text | null = null
        while (walker.nextNode()) last = walker.currentNode as Text
        if (last?.data) last.data = last.data.slice(0, -1)
        const range = document.createRange()
        range.selectNodeContents(editor)
        range.collapse(false)
        window.getSelection()?.removeAllRanges()
        window.getSelection()?.addRange(range)
        return true
      }),
    })
    try {
      await wrapper.get('[data-testid="chat-composer"]').trigger('keydown', { key: 'Enter' })
      await flushPromises()
    } finally {
      if (originalDescriptor) Object.defineProperty(document, 'execCommand', originalDescriptor)
      else delete (document as unknown as { execCommand?: unknown }).execCommand
    }
    const token = editor.querySelector('[data-testid="composer-candidate-token"]') as HTMLElement
    expect(token.dataset.tokenType).toBe('issue')
    expect(token.dataset.tokenId).toBe('p2|issue-2')
    expect(token.textContent?.trim()).toBe('#2')
    expect(editor.textContent).toBe('#2 ')

    await wrapper.setProps({ modelValue: editor.innerHTML })
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()
    expect(onSend).toHaveBeenCalledTimes(1)
    expect(onSend.mock.calls[0]?.[0].text.trim()).toBe('#2')
    expect(onSend.mock.calls[0]?.[0].mentions).toEqual([])
  })

  it('shows loading and no-result states, and closes on Escape', async () => {
    const wrapper = mount(UiComposer, {
      props: {
        modelValue: '#没有这种',
        tokenSources: sources(),
        onUpdate: vi.fn(),
        onSend: vi.fn(),
      },
      attachTo: document.body,
    })
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    setEditorValue(editor, '#没有这种', '#没有这种')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    expect(
      document.body.querySelector('[data-testid="composer-candidates-empty"]')?.textContent,
    ).toContain('没有匹配的 issue')

    await wrapper.setProps({ issueCandidatesLoading: true })
    await flushPromises()
    expect(
      document.body.querySelector('[data-testid="composer-candidates-loading"]')?.textContent,
    ).toContain('搜索中')

    await wrapper.setProps({ issueCandidatesLoading: false })
    await wrapper.get('[data-testid="chat-composer"]').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(document.body.querySelector('[data-testid="composer-candidates"]')).toBeNull()
  })

  it('@ opens person references (not issues) and # opens issues (not people)', async () => {
    const wrapper = mount(UiComposer, {
      props: { modelValue: '@', tokenSources: sources(), onUpdate: vi.fn(), onSend: vi.fn() },
      attachTo: document.body,
    })
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    setEditorValue(editor, '@', '@')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    const options = [
      ...document.body.querySelectorAll<HTMLElement>('[data-testid="composer-candidate"]'),
    ]
    expect(options).toHaveLength(1)
    expect(options[0]!.getAttribute('data-candidate-type')).toBe('person-ref')
    expect(options[0]!.getAttribute('data-candidate-token')).toBe('leader-1')
  })

  it('keeps a typed # silent when the composer has no # source (regular rooms)', async () => {
    const peopleOnly = [
      buildPersonRefSource([{ id: 'leader-1', name: '小周', role: 'leader', statusRaw: 'idle' }]),
    ]
    const wrapper = mount(UiComposer, {
      props: { modelValue: '#123', tokenSources: peopleOnly, onUpdate: vi.fn(), onSend: vi.fn() },
      attachTo: document.body,
    })
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    setEditorValue(editor, '#123', '#123')
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await flushPromises()
    expect(document.body.querySelector('[data-testid="composer-candidates"]')).toBeNull()
    // Even a loading flag must not open an empty issue panel without a # source.
    await wrapper.setProps({ issueCandidatesLoading: true })
    await flushPromises()
    expect(document.body.querySelector('[data-testid="composer-candidates-loading"]')).toBeNull()
  })
})

describe('cross-project #issue links (#108)', () => {
  it('renders an explicit issue ref over the current project context and ignores plain #text', () => {
    const explicit = issueRefTarget({
      id: 'issue-b',
      projectId: 'p2',
      number: 11,
      title: '跨项目 issue',
      status: 'in_progress',
    })
    const wrapper = mount(MarkdownView, {
      props: {
        source: '看 #11，另外 #代码 不是 issue',
        issueProjectId: 'p1',
        issueRefs: explicit ? [explicit] : [],
      },
    })
    const links = wrapper.findAll('[data-testid="issue-ref"]')
    expect(links).toHaveLength(1)
    expect(links[0]!.text()).toBe('#11')
    expect(links[0]!.attributes('href')).toBe('/projects/p2/issues/issue-b')
    expect(wrapper.text()).toContain('#代码')
  })

  it('keeps unknown/unauthorized #numbers as plain text', () => {
    const wrapper = mount(MarkdownView, {
      props: { source: '看 #404', issueProjectId: 'p1' },
    })
    expect(wrapper.find('[data-testid="issue-ref"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('#404')
  })

  it('createTokenElement renders issue tokens as #number', () => {
    const element = createTokenElement({ type: 'issue', id: 'p1|issue-11', label: '#11 断网记账' })
    expect(element.textContent?.trim()).toBe('#11')
    expect(element.dataset.tokenType).toBe('issue')
    expect(parseComposerTrigger('#11')).toMatchObject({ kind: 'issue-ref', query: '11' })
  })
})
