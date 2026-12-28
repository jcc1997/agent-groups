import { nextTick } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  PLAYBOOK_SECTIONS,
  parsePlaybookSections,
  parsePlaybookTracks,
  parseTrackLine,
  playbookSectionSlug,
  playbookTrackHref,
  serializePlaybookSections,
  splitPlaybookPreamble,
} from '../../src/lib/playbook'
import { useEventsStore } from '../../src/stores/events'
import { useUiStore } from '../../src/stores/ui'
import {
  createProjectHub,
  flushSse,
  mountProjectPage,
  project,
} from './projectTestUtils'

const PLAYBOOK_CONTENT = `# 项目 Playbook

## 轨道 / Track

- 名称：负责什么
- 前端：负责界面实现
- Backend: owns the API
- 前端：重复项应被忽略
- 产品：负责什么

## 中文 / Frame

Frame 目标说明

### 子节

- [x] 已完成
- [ ] 待办

| 列 | 说明 |
| --- | --- |
| A | B |

## brief 中文说明

Brief 内容

## Handback

交付说明

## Rollup

汇总说明

## Proposal

提议说明
`

const CANONICAL_PLAYBOOK = `# 项目 Playbook

## Track

- 名称：负责什么
- 前端：负责界面实现
- Backend: owns the API
- 前端：重复项应被忽略
- 产品：负责什么

## Frame

Frame 目标说明

### 子节

- [x] 已完成
- [ ] 待办

| 列 | 说明 |
| --- | --- |
| A | B |

## Brief

Brief 内容

## Handback

交付说明

## Rollup

汇总说明

## Proposal

提议说明
`

const originalScrollIntoView = HTMLElement.prototype.scrollIntoView
let scrolledIds: string[] = []

beforeEach(() => {
  scrolledIds = []
  Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', {
    configurable: true,
    writable: true,
    value: function scrollIntoViewStub(this: HTMLElement) {
      if (this.id) scrolledIds.push(this.id)
    },
  })
})

afterEach(() => {
  if (originalScrollIntoView) {
    HTMLElement.prototype.scrollIntoView = originalScrollIntoView
  } else {
    delete (HTMLElement.prototype as { scrollIntoView?: unknown }).scrollIntoView
  }
})

describe('playbook helpers', () => {
  it('keeps the fixed six-section TOC order and maps English names inside heading variants', () => {
    expect(PLAYBOOK_SECTIONS.map((section) => [section.slug, section.label])).toEqual([
      ['track', 'Track'],
      ['frame', 'Frame'],
      ['brief', 'Brief'],
      ['handback', 'Handback'],
      ['rollup', 'Rollup'],
      ['proposal', 'Proposal'],
    ])
    expect(playbookSectionSlug('Track')).toBe('track')
    expect(playbookSectionSlug('轨道 / Track')).toBe('track')
    expect(playbookSectionSlug('track 中文说明')).toBe('track')
    expect(playbookSectionSlug('中文 / Frame')).toBe('frame')
    expect(playbookSectionSlug('FRAME')).toBe('frame')
    expect(playbookSectionSlug('brief 中文说明')).toBe('brief')
    expect(playbookSectionSlug('Handback 交付')).toBe('handback')
    expect(playbookSectionSlug('Rollup')).toBe('rollup')
    expect(playbookSectionSlug('Proposal')).toBe('proposal')
    expect(playbookSectionSlug('Tracker')).toBe('')
    expect(playbookSectionSlug('其它标题')).toBe('')
  })

  it('parses Track lines with CN/EN colons and ignores placeholders or malformed lines', () => {
    expect(parseTrackLine('- 后端：负责 API')).toEqual({ name: '后端', responsibility: '负责 API' })
    expect(parseTrackLine('* Backend: owns the API')).toEqual({
      name: 'Backend',
      responsibility: 'owns the API',
    })
    expect(parseTrackLine('- 前端 ：负责界面')).toEqual({ name: '前端', responsibility: '负责界面' })
    expect(parseTrackLine('- 名称：负责什么')).toBeNull()
    expect(parseTrackLine('- 产品：负责什么说明')).toBeNull()
    expect(parseTrackLine('- 没有冒号')).toBeNull()
    expect(parseTrackLine('')).toBeNull()
  })

  it('extracts unique Track links from the Track section and encodes the issue-list URL', () => {
    const tracks = parsePlaybookTracks(PLAYBOOK_CONTENT, 'proj-1')
    expect(tracks.map((item) => [item.name, item.responsibility])).toEqual([
      ['前端', '负责界面实现'],
      ['Backend', 'owns the API'],
    ])
    expect(tracks[0]!.href).toBe(`/projects/proj-1/issues?track=${encodeURIComponent('前端')}`)
    expect(tracks[1]!.href).toBe(`/projects/proj-1/issues?track=${encodeURIComponent('Backend')}`)
    expect(playbookTrackHref('proj 1', '前端 开发')).toBe(
      `/projects/proj%201/issues?track=${encodeURIComponent('前端 开发')}`,
    )

    // Lines outside Track and duplicates are ignored; heading variants are accepted.
    const alternate = `## 轨道 / Track\n\n- 一：负责一\n- 一：重复\n\n## Frame\n\n- 二：不应解析`
    expect(parsePlaybookTracks(alternate, 'p').map((item) => item.name)).toEqual(['一'])
    expect(parsePlaybookTracks(`## Tracker\n\n- 一：负责一`, 'p')).toEqual([])
  })

  it('splits stored Markdown into six term sections and serializes the canonical form back', () => {
    const parsed = parsePlaybookSections(PLAYBOOK_CONTENT)
    expect(parsed.preamble).toBe('# 项目 Playbook')
    expect(parsed.sections).toEqual({
      track:
        '- 名称：负责什么\n- 前端：负责界面实现\n- Backend: owns the API\n- 前端：重复项应被忽略\n- 产品：负责什么',
      frame:
        'Frame 目标说明\n\n### 子节\n\n- [x] 已完成\n- [ ] 待办\n\n| 列 | 说明 |\n| --- | --- |\n| A | B |',
      brief: 'Brief 内容',
      handback: '交付说明',
      rollup: '汇总说明',
      proposal: '提议说明',
    })

    expect(serializePlaybookSections(parsed.sections, parsed.preamble)).toBe(CANONICAL_PLAYBOOK)
    expect(parsePlaybookSections(CANONICAL_PLAYBOOK)).toEqual(parsed)

    // Canonical order is fixed and empty sections are omitted.
    const blank = parsePlaybookSections('').sections
    const reordered = serializePlaybookSections(
      { ...blank, track: '  ', proposal: '提议', brief: '简报' },
      '',
    )
    expect(reordered).toBe('## Brief\n\n简报\n\n## Proposal\n\n提议\n')
    expect(serializePlaybookSections(parsePlaybookSections('').sections, '')).toBe('')
  })

  it('keeps a preamble title/extra content and ignores term-like headings inside code fences', () => {
    const raw = '# 自定义标题\n\n简介文字\n\n## Brief\n\n简报\n\n## Track\n\n- 一：负责一\n'
    const parsed = parsePlaybookSections(raw)
    expect(parsed.preamble).toBe('# 自定义标题\n\n简介文字')
    expect(parsed.sections.track).toBe('- 一：负责一')
    expect(parsed.sections.brief).toBe('简报')
    expect(serializePlaybookSections(parsed.sections, parsed.preamble)).toBe(
      '# 自定义标题\n\n简介文字\n\n## Track\n\n- 一：负责一\n\n## Brief\n\n简报\n',
    )
    expect(splitPlaybookPreamble(parsed.preamble)).toEqual({ title: '自定义标题', extra: '简介文字' })
    expect(splitPlaybookPreamble('# 记账本 Playbook')).toEqual({ title: '记账本 Playbook', extra: '' })
    expect(splitPlaybookPreamble('普通说明')).toEqual({ title: '', extra: '普通说明' })

    const fenced = '## Frame\n\n```md\n## Proposal\n不算章节\n```\n\n真实内容\n\n## Rollup\n\n汇总\n'
    const fencedParsed = parsePlaybookSections(fenced)
    expect(fencedParsed.sections.frame).toContain('## Proposal\n不算章节')
    expect(fencedParsed.sections.proposal).toBe('')
    expect(fencedParsed.sections.rollup).toBe('汇总')

    // Repeated headings merge their content instead of dropping either block.
    const repeated = parsePlaybookSections('## Frame\n\n第一段\n\n## Frame\n\n第二段\n')
    expect(repeated.sections.frame).toBe('第一段\n\n第二段')
  })
})

describe('playbook page', () => {
  it('renders six term blocks, deep-links #frame, hides the duplicate preamble title and links Track to issues', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      playbooks: {
        'proj-1': { content: PLAYBOOK_CONTENT, updatedAt: '2026-12-26T00:00:00Z' },
      },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/playbook#frame', hub)

    // Route dispatch + locator (项目名 - Playbook) and the single back to project home.
    expect(wrapper.get('[data-testid="project-page"]').attributes('data-route')).toBe('project-playbook')
    expect(wrapper.find('[data-testid="page-stub"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="playbook-page"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="project-locator"]').text()).toBe('项目一 - Playbook')
    expect(wrapper.findAll('[data-testid="project-back"], [data-testid="project-back-to-list"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="project-back"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="project-back-to-list"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="project-tabs"]').exists()).toBe(false)

    // TOC: fixed order, all six items always present.
    expect(
      wrapper.findAll('[data-testid="playbook-toc"] button').map((button) => button.text()),
    ).toEqual(['Track', 'Frame', 'Brief', 'Handback', 'Rollup', 'Proposal'])

    // Six term blocks in fixed order; canonical labels replace heading variants.
    const body = wrapper.get('[data-testid="playbook-body"]')
    expect(
      wrapper.findAll('[data-testid^="playbook-section-"] h2').map((heading) => heading.text()),
    ).toEqual(['Track', 'Frame', 'Brief', 'Handback', 'Rollup', 'Proposal'])
    expect(wrapper.get('#track').text()).toBe('Track')
    expect(wrapper.get('#frame').text()).toBe('Frame')
    expect(wrapper.get('#brief').text()).toBe('Brief')
    expect(wrapper.get('#handback').text()).toBe('Handback')
    expect(wrapper.get('#rollup').text()).toBe('Rollup')
    expect(wrapper.get('#proposal').text()).toBe('Proposal')
    expect(wrapper.get('#handback').attributes('data-playbook-section')).toBe('handback')

    // The `# 项目 Playbook` preamble title is kept in data but not shown twice.
    expect(body.find('h1').exists()).toBe(false)
    expect(body.text()).not.toContain('项目 Playbook')

    // Markdown is rendered through the shared renderer inside each section (table + checkboxes).
    const frame = wrapper.get('[data-testid="playbook-section-frame"]')
    expect(frame.text()).toContain('Frame 目标说明')
    expect(frame.find('table').exists()).toBe(true)
    expect(frame.findAll('input[type="checkbox"]')).toHaveLength(2)

    // Deep link #frame scrolls to the section and marks the TOC entry active.
    expect(scrolledIds.at(-1)).toBe('frame')
    const frameToc = wrapper.get('[data-testid="playbook-toc-frame"]')
    expect(frameToc.classes()).toContain('active')
    expect(frameToc.attributes('aria-current')).toBe('location')
    expect(wrapper.get('[data-testid="playbook-toc-track"]').classes()).not.toContain('active')

    // TOC click scrolls to the section and switches the highlight.
    await wrapper.get('[data-testid="playbook-toc-brief"]').trigger('click')
    await nextTick()
    expect(scrolledIds.at(-1)).toBe('brief')
    expect(wrapper.get('[data-testid="playbook-toc-brief"]').classes()).toContain('active')
    expect(frameToc.classes()).not.toContain('active')

    // Track list: placeholder and any line containing 负责什么 are ignored, duplicates removed.
    // The description stays plain text; each row ends with an explicit link to its issues.
    const links = wrapper.findAll('[data-testid="playbook-track-link"]')
    expect(links.map((link) => link.text())).toEqual(['看该 Track 的 issue', '看该 Track 的 issue'])
    expect(links[0]!.attributes('data-track-name')).toBe('前端')
    expect(links[1]!.attributes('data-track-name')).toBe('Backend')
    expect(links[0]!.attributes('href')).toBe(`/projects/proj-1/issues?track=${encodeURIComponent('前端')}`)
    expect(links[1]!.attributes('href')).toBe(`/projects/proj-1/issues?track=${encodeURIComponent('Backend')}`)
    expect(links[0]!.attributes('title')).toContain('查看该 Track 的 issue')
    expect(links[0]!.attributes('aria-label')).toContain('查看该 Track 的 issue')
    const trackSection = wrapper.get('[data-testid="playbook-section-track"]')
    expect(trackSection.text()).toContain('前端：负责界面实现')
    expect(trackSection.text()).toContain('Backend：owns the API')
    expect(trackSection.findAll('.playbook-track-text').map((node) => node.text())).toEqual([
      '前端：负责界面实现',
      'Backend：owns the API',
    ])
    expect(body.text()).toContain('名称：负责什么')
    expect(body.text()).not.toContain('重复项应被忽略')

    // Clicking a Track link navigates to the issue list with the encoded track query.
    await links[0]!.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues')
    expect(router.currentRoute.value.query).toEqual({ track: '前端' })
  })

  it('shows all six blocks, marks empty ones, and ignores unknown hashes', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      playbooks: {
        'proj-1': { content: '## Track\n\n- 前端：负责界面\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/playbook#not-a-section', hub)
    expect(wrapper.find('[data-testid="playbook-toc"] button.active').exists()).toBe(false)
    expect(scrolledIds).toEqual([])
    expect(wrapper.findAll('[data-testid="playbook-toc"] button')).toHaveLength(6)
    expect(wrapper.findAll('[data-testid="playbook-section-empty"]')).toHaveLength(5)
    expect(wrapper.get('[data-testid="playbook-section-rollup"]').text()).toContain('这一节还没有内容')

    await wrapper.get('[data-testid="playbook-toc-rollup"]').trigger('click')
    await nextTick()
    expect(scrolledIds.at(-1)).toBe('rollup')
    expect(wrapper.get('[data-testid="playbook-toc-rollup"]').classes()).toContain('active')

    await wrapper.get('[data-testid="playbook-toc-track"]').trigger('click')
    await nextTick()
    expect(scrolledIds.at(-1)).toBe('track')
    expect(wrapper.get('[data-testid="playbook-toc-track"]').classes()).toContain('active')
  })

  it('shows extra preamble content without the title and preserves the preamble on save', async () => {
    const content = '# 记账本 Playbook\n\n这是给全组看的说明。\n\n## Track\n\n- 前端：负责界面\n'
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      playbooks: { 'proj-1': { content, updatedAt: '2026-12-26T00:00:00Z' } },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/playbook', hub)
    const body = wrapper.get('[data-testid="playbook-body"]')
    expect(body.text()).toContain('这是给全组看的说明。')
    expect(body.text()).not.toContain('记账本 Playbook')

    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('新的目标')
    await wrapper.get('[data-testid="playbook-save"]').trigger('click')
    await flushPromises()
    expect(hub.writes()).toEqual([
      expect.objectContaining({
        method: 'PUT',
        path: '/api/v1/projects/proj-1/playbook',
        body: { content: '# 记账本 Playbook\n\n这是给全组看的说明。\n\n## Track\n\n- 前端：负责界面\n\n## Frame\n\n新的目标\n' },
      }),
    ])
  })

  it('edits the six blocks separately and saves canonical Markdown via PUT, exits edit and toasts', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      playbooks: {
        'proj-1': { content: '# 项目 Playbook\n\n## Track\n\n- 前端：负责界面\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/playbook', hub)
    const ui = useUiStore()

    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    expect(wrapper.findAll('.playbook-editor')).toHaveLength(6)
    expect(wrapper.findAll('.playbook-editor').map((editor) => editor.attributes('data-testid'))).toEqual(
      PLAYBOOK_SECTIONS.map((section) => `playbook-editor-${section.slug}`),
    )
    expect(wrapper.findAll('.playbook-editor').map((editor) => editor.attributes('aria-label'))).toEqual([
      'Track Markdown',
      'Frame Markdown',
      'Brief Markdown',
      'Handback Markdown',
      'Rollup Markdown',
      'Proposal Markdown',
    ])
    expect((wrapper.get('[data-testid="playbook-editor-track"]').element as HTMLTextAreaElement).value).toBe(
      '- 前端：负责界面',
    )
    expect((wrapper.get('[data-testid="playbook-editor-frame"]').element as HTMLTextAreaElement).value).toBe('')

    await wrapper.get('[data-testid="playbook-editor-track"]').setValue('- 后端：负责接口')
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('新目标内容')
    await wrapper.get('[data-testid="playbook-save"]').trigger('click')
    await flushPromises()

    const savedContent = '# 项目 Playbook\n\n## Track\n\n- 后端：负责接口\n\n## Frame\n\n新目标内容\n'
    expect(hub.writes()).toEqual([
      expect.objectContaining({
        method: 'PUT',
        path: '/api/v1/projects/proj-1/playbook',
        body: { content: savedContent },
      }),
    ])
    expect(wrapper.find('[data-testid="playbook-editor-track"]').exists()).toBe(false)
    const body = wrapper.get('[data-testid="playbook-body"]')
    expect(body.text()).toContain('新目标内容')
    expect(wrapper.find('#frame').exists()).toBe(true)
    expect(wrapper.get('[data-testid="playbook-updated-at"]').text()).toContain('更新于')
    expect(hub.playbooks['proj-1']?.content).toBe(savedContent)
    expect(ui.toasts.some((toast) => toast.message === 'Playbook 已保存')).toBe(true)
  })

  it('stays in edit mode with the error and draft when save fails', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      playbooks: {
        'proj-1': { content: '## Frame\n\n原内容\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
      failWrite: { method: 'PUT', message: '保存失败了' },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/playbook', hub)

    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('失败草稿')
    await wrapper.get('[data-testid="playbook-save"]').trigger('click')
    await flushPromises()

    expect(hub.writes()).toHaveLength(1)
    expect(wrapper.get('[data-testid="playbook-editor-frame"]').element).toBeTruthy()
    expect((wrapper.get('[data-testid="playbook-editor-frame"]').element as HTMLTextAreaElement).value).toBe(
      '失败草稿',
    )
    expect(wrapper.get('[data-testid="playbook-save-error"]').text()).toBe('保存失败了')
    expect(wrapper.find('[data-testid="playbook-body"]').exists()).toBe(false)
    expect(useUiStore().toasts.some((toast) => toast.message === 'Playbook 已保存')).toBe(false)
  })

  it('rejects saving when all six blocks are empty', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      playbooks: {
        'proj-1': { content: '## Frame\n\n原内容\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/playbook', hub)
    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('   ')
    await wrapper.get('[data-testid="playbook-save"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="playbook-save-error"]').text()).toBe('Playbook 内容不能为空。')
    expect(hub.writes()).toEqual([])
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(true)
  })

  it('disables duplicate saves while PUT is in flight', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      playbooks: {
        'proj-1': { content: '## Frame\n\n原内容\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
    })
    let release!: () => void
    const pending = new Promise<void>((resolve) => {
      release = resolve
    })
    const base = hub.fetchMock.getMockImplementation()!
    let putAttempts = 0
    hub.fetchMock.mockImplementation(async (input: RequestInfo | URL, init?: RequestInit) => {
      if ((init?.method ?? 'GET') === 'PUT' && String(input).includes('/playbook')) {
        putAttempts += 1
        await pending
      }
      return base(input, init)
    })

    const { wrapper } = await mountProjectPage('/projects/proj-1/playbook', hub)
    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('保存中的内容')
    void wrapper.get('[data-testid="playbook-save"]').trigger('click')
    await nextTick()
    await nextTick()

    const saveButton = wrapper.get('[data-testid="playbook-save"]')
    expect(saveButton.text()).toContain('保存中')
    expect(saveButton.attributes('disabled')).toBeDefined()
    expect(wrapper.get('[data-testid="playbook-editor-frame"]').attributes('disabled')).toBeDefined()

    // Second attempt while saving neither sends a duplicate PUT nor exits.
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, cancelable: true }))
    void saveButton.trigger('click')
    await nextTick()
    expect(putAttempts).toBe(1)
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(true)

    release()
    await flushPromises()
    expect(putAttempts).toBe(1)
    expect(hub.writes()).toHaveLength(1)
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="playbook-body"]').text()).toContain('保存中的内容')
  })

  it('cancel discards changes with confirmation and never sends PUT; Esc and Ctrl/Cmd+Enter work', async () => {
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-1', name: '项目一' }),
        project({ id: 'proj-2', name: '项目二' }),
      ],
      playbooks: {
        'proj-1': { content: '## Frame\n\n原内容\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/playbook', hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm')

    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('本地改动')

    // Deny leaving edit: stays in the editor with the draft.
    confirm.mockResolvedValueOnce({ ok: false })
    await wrapper.get('[data-testid="playbook-cancel"]').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledWith(expect.objectContaining({ title: '有未保存的修改，离开将丢失。' }))
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(true)
    expect((wrapper.get('[data-testid="playbook-editor-frame"]').element as HTMLTextAreaElement).value).toBe(
      '本地改动',
    )

    // Confirm cancel: discard, no PUT, original content returns.
    confirm.mockResolvedValueOnce({ ok: true })
    await wrapper.get('[data-testid="playbook-cancel"]').trigger('click')
    await flushPromises()
    expect(hub.writes()).toEqual([])
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="playbook-body"]').text()).toContain('原内容')

    // Esc with dirty confirms; Ctrl+Enter saves.
    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('Esc 丢弃')
    confirm.mockResolvedValueOnce({ ok: true })
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    await flushPromises()
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="playbook-body"]').text()).toContain('原内容')

    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('键盘保存')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', metaKey: true, cancelable: true }))
    await flushPromises()
    expect(hub.writes()).toEqual([
      expect.objectContaining({
        method: 'PUT',
        path: '/api/v1/projects/proj-1/playbook',
        body: { content: '## Frame\n\n键盘保存\n' },
      }),
    ])
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="playbook-body"]').text()).toContain('键盘保存')

    // A confirmed cancel did not consume the route-leave confirmation for a
    // later dirty draft: leaving the project still asks. The Playbook back
    // goes to project home; the project-list back stays on project home.
    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('离开前的草稿')
    confirm.mockResolvedValueOnce({ ok: true })
    await wrapper.get('[data-testid="project-back"]').trigger('click')
    await flushPromises()
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues')
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects')
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-2"]').trigger('click')
    await flushPromises()
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(4)
    expect(router.currentRoute.value.path).toBe('/projects/proj-2/issues')
  })

  it('confirms before switching project while the playbook draft is dirty', async () => {
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-1', name: '项目一' }),
        project({ id: 'proj-2', name: '项目二' }),
      ],
      playbooks: {
        'proj-1': { content: '## Frame\n\n项目一 Playbook\n' },
        'proj-2': { content: '## Frame\n\n项目二 Playbook\n' },
      },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/playbook', hub)
    const ui = useUiStore()
    const confirm = vi.spyOn(ui, 'confirm')

    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('未保存草稿')

    // Deny route leave: URL, editor and draft stay.
    confirm.mockResolvedValueOnce({ ok: false })
    await wrapper.get('[data-testid="project-back"]').trigger('click')
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/playbook')
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(true)
    expect((wrapper.get('[data-testid="playbook-editor-frame"]').element as HTMLTextAreaElement).value).toBe(
      '未保存草稿',
    )

    // Confirm route leave: returns to project home, then switching projects
    // needs no extra prompt, no PUT.
    confirm.mockResolvedValueOnce({ ok: true })
    await wrapper.get('[data-testid="project-back"]').trigger('click')
    await flushPromises()
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(router.currentRoute.value.path).toBe('/projects/proj-1/issues')
    await wrapper.get('[data-testid="project-back-to-list"]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/projects')
    await wrapper.get('[data-testid="project-row"][data-project-id="proj-2"]').trigger('click')
    await flushPromises()
    await flushPromises()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(router.currentRoute.value.path).toBe('/projects/proj-2/issues')
    expect(wrapper.get('[data-testid="project-title"]').text()).toBe('项目二')
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(false)
    expect(hub.writes()).toEqual([])
  })

  it('does not overwrite a dirty draft on SSE playbook.updated; cancel reveals the latest content', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      playbooks: {
        'proj-1': { content: '## Frame\n\n初始内容\n', updatedAt: '2026-12-26T00:00:00Z' },
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/playbook', hub)
    const events = useEventsStore()
    events.start()
    await flushSse()

    await wrapper.get('[data-testid="playbook-edit"]').trigger('click')
    await nextTick()
    await wrapper.get('[data-testid="playbook-editor-frame"]').setValue('本地草稿')

    hub.pushSse('playbook.updated', {
      projectId: 'proj-1',
      content: '## Frame\n\nSSE 最新内容\n',
      updatedAt: '2026-12-26T02:00:00Z',
    })
    await flushSse()
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(true)
    expect((wrapper.get('[data-testid="playbook-editor-frame"]').element as HTMLTextAreaElement).value).toBe(
      '本地草稿',
    )

    // Cancel after confirming: the editor reveals the latest server content.
    vi.spyOn(useUiStore(), 'confirm').mockResolvedValueOnce({ ok: true })
    await wrapper.get('[data-testid="playbook-cancel"]').trigger('click')
    await flushSse()
    expect(wrapper.find('[data-testid="playbook-editor-frame"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="playbook-body"]').text()).toContain('SSE 最新内容')
    expect(wrapper.find('#frame').exists()).toBe(true)

    // Later SSE updates refresh the read-only body live.
    hub.pushSse('playbook.updated', {
      projectId: 'proj-1',
      content: '## Frame\n\n再次更新\n',
      updatedAt: '2026-12-26T03:00:00Z',
    })
    await flushSse()
    expect(wrapper.get('[data-testid="playbook-body"]').text()).toContain('再次更新')
    events.stop()
  })
})
