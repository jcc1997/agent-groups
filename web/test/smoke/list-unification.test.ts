import fs from 'node:fs'
import path from 'node:path'
import { nextTick } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { agent, createProjectHub, issue, mountProjectPage, project } from './projectTestUtils'

const read = (rel: string) => fs.readFileSync(path.join(process.cwd(), rel), 'utf8')

// #103 / T101-3: project list and issue list share one list language — the
// same ListSurface / ListToolbar / ListFilterBar / StatusPill primitives — and
// the per-page archived-tag / status-pill duplicates are gone.
describe('project list ↔ issue list shared components', () => {
  it('reuses the shared UI primitives and drops the duplicate chip definitions', () => {
    const page = read('src/components/project/DesktopProjectPage.vue')
    const issueList = read('src/components/project/IssueList.vue')
    const issueFilter = read('src/components/project/IssueFilterBar.vue')
    const header = read('src/components/project/ProjectPageHeader.vue')
    const appCss = read('src/styles/app.css')

    for (const name of ['ListSurface', 'ListToolbar', 'ListFilterBar', 'StatusPill']) {
      expect(page, `DesktopProjectPage uses ${name}`).toContain(name)
    }
    expect(issueList).toContain("import ListSurface from '../ui/ListSurface.vue'")
    expect(issueList).toContain("import StatusPill from '../ui/StatusPill.vue'")
    expect(issueFilter).toContain("from '../ui/ListFilterBar.vue'")
    expect(header).toContain("import StatusPill from '../ui/StatusPill.vue'")

    // Former duplicates: 3 archived tags + 2 issue-status-pill definitions.
    expect(issueList).not.toContain('.issue-status-pill')
    expect(issueList).not.toContain('.issue-archived-badge')
    expect(issueList).not.toContain('.issue-pending-badge')
    expect(page).not.toContain('.project-archived-tag')
    expect(header).not.toContain('.project-archived-tag')
    expect(appCss).not.toContain('.issue-status-pill')

    // Shared list primitives live in one place.
    expect(appCss).toMatch(/\.ui-list-head\s*\{[^}]*position:\s*sticky/s)
    expect(appCss).toMatch(/\.ui-list-empty\s*\{/)
  })

  it('project list uses the shared toolbar / filter / surface / head and StatusPill', async () => {
    localStorage.clear()
    const hub = createProjectHub({
      projects: [
        project({ id: 'proj-a', name: '活跃项目', status: 'active' }),
        project({ id: 'proj-b', name: '已归档项目', status: 'archived' }),
      ],
    })
    const { wrapper } = await mountProjectPage('/projects', hub)
    await flushPromises()
    await nextTick()

    const toolbar = wrapper.get('.ui-list-toolbar')
    // Section title matches the issue list ("列表"); the page title already says 项目.
    expect(toolbar.text()).toContain('列表')
    expect(toolbar.text()).toContain('2 个')
    expect(wrapper.get('[data-testid="project-filter"]').classes()).toContain('ui-list-filter')
    expect(wrapper.get('.ui-list-filter__label').text()).toBe('状态')
    expect(wrapper.get('[data-testid="project-show-archived"]').element.tagName).toBe('SELECT')

    const rail = wrapper.get('[data-testid="project-rail"]')
    expect(rail.classes()).toContain('ui-list-surface')
    const head = wrapper.get('[data-testid="project-list-head"]')
    expect(head.classes()).toContain('ui-list-head')
    expect(head.findAll('span').map((node) => node.text())).toEqual(['项目'])
    // The project rail is not a capped inner-scroll list: it flows with the page
    // (the issue list keeps its 46vh cap because Playbook/文档 sit below it).
    expect(rail.classes()).not.toContain('ui-list-surface--scroll')

    // The project row keeps its own info (name + issue summary).
    const row = wrapper.get('[data-testid="project-row"][data-project-id="proj-a"]')
    expect(row.get('[data-testid="project-row-counts"]').text()).toContain('个 issue')

    // Archived row uses the shared StatusPill (badge shape), not a private tag.
    await wrapper.get('[data-testid="project-show-archived"]').setValue('all')
    await nextTick()
    const tag = wrapper
      .get('[data-testid="project-row"][data-project-id="proj-b"]')
      .get('[data-testid="project-row-archived-tag"]')
    expect(tag.classes()).toEqual(
      expect.arrayContaining(['ui-status-pill', 'ui-status-pill--archived', 'ui-status-pill--badge']),
    )
    expect(tag.text()).toBe('已归档')
    // The tag sits beside the project name, not in its own status column.
    expect(tag.element.parentElement?.classList.contains('project-row-title')).toBe(true)
    expect(tag.element.parentElement?.querySelector('.project-row-name')?.textContent).toBe('已归档项目')
    expect(wrapper.find('.project-row-item .ui-status-pill').exists()).toBe(true)
  })

  it('project rail keeps the surface borders (no override removes them)', () => {
    // jsdom does not load app.css, so guard the scoped rule that used to strip
    // the surface's own right/bottom border.
    const page = read('src/components/project/DesktopProjectPage.vue')
    const block = page.match(/\.project-list\.project-list-page\s*\{([^}]*)\}/)?.[1] ?? ''
    expect(block).toContain('display: block')
    expect(block).not.toMatch(/border(-right|-bottom)?\s*:/)
    expect(page).not.toMatch(/\.project-list\.project-list-page\s*\{[^}]*border-(right|bottom)\s*:\s*0/)
  })

  it('issue list uses the same primitives, keeps its 7 columns and maps status tones', async () => {
    localStorage.clear()
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '项目一' })],
      issues: {
        'proj-1': [
          issue('iss-a', 'discussing', 'A', { projectId: 'proj-1', number: 1, ownerAgentId: 'leader-a', priority: 'high' }),
          issue('iss-b', 'in_progress', 'B', { projectId: 'proj-1', number: 2, pendingRequest: { id: 'req-1' } }),
          issue('iss-c', 'accepted', 'C', { projectId: 'proj-1', number: 3 }),
          issue('iss-d', 'cancelled', 'D', { projectId: 'proj-1', number: 4 }),
        ],
      },
      agents: [agent({ id: 'leader-a', name: '小周' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues?status=all', hub)
    await flushPromises()
    await nextTick()

    const toolbar = wrapper.get('.ui-list-toolbar')
    expect(toolbar.text()).toContain('列表')
    expect(toolbar.text()).toContain('4 个')
    expect(wrapper.get('[data-testid="issue-filter"]').classes()).toContain('ui-list-filter')
    expect(wrapper.get('[data-testid="issue-filter-clear"]').classes()).toContain('ui-list-filter__clear')

    const list = wrapper.get('[data-testid="issue-list"]')
    expect(list.classes()).toEqual(expect.arrayContaining(['ui-list-surface', 'issue-list']))
    const head = wrapper.get('[data-testid="issue-list-head"]')
    expect(head.classes()).toContain('ui-list-head')
    expect(head.findAll('span').map((node) => node.text())).toEqual([
      '#', '标题', '状态', '负责 Leader', '任务', '优先级', '最近动静',
    ])
    expect(wrapper.findAll('[data-testid="issue-row"]')).toHaveLength(4)

    const statusPill = wrapper
      .get('[data-testid="issue-row"][data-issue-id="iss-c"]')
      .get('[data-testid="issue-row-status-label"]')
    expect(statusPill.classes()).toEqual(
      expect.arrayContaining(['ui-status-pill', 'ui-status-pill--pill', 'ui-status-pill--done']),
    )
    // Pending / archived chips reuse the same component with badge shape.
    const pending = wrapper.get('[data-testid="issue-row-pending"]')
    expect(pending.classes()).toEqual(
      expect.arrayContaining(['ui-status-pill', 'ui-status-pill--pending', 'ui-status-pill--badge']),
    )
    expect(pending.text()).toBe('等 CoS 批')
    expect(wrapper.get('[data-testid="issue-row"][data-issue-id="iss-d"] [data-testid="issue-row-status-label"]').classes())
      .toContain('ui-status-pill--bad')
    expect(wrapper.get('[data-testid="issue-row"][data-issue-id="iss-b"] [data-testid="issue-row-status-label"]').classes())
      .toContain('ui-status-pill--active')
    expect(wrapper.get('[data-testid="issue-row"][data-issue-id="iss-a"] [data-testid="issue-row-status-label"]').classes())
      .toContain('ui-status-pill--draft')
  })
})

// #212 follow-up: the create button sits on the 列表 toolbar row, like 新建 issue.
describe('project list create button placement', () => {
  it('sits on the toolbar row and survives an empty filter result', async () => {
    localStorage.clear()
    const hub = createProjectHub({
      projects: [project({ id: 'proj-b', name: '只有归档', status: 'archived' })],
    })
    const { wrapper } = await mountProjectPage('/projects', hub)
    await flushPromises()
    await nextTick()

    // Default filter hides archived projects, so the rail shows its empty state.
    expect(wrapper.find('[data-testid="project-rail"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="project-rail-empty"]').exists()).toBe(true)
    const toolbar = wrapper.get('.ui-list-toolbar')
    const create = toolbar.get('[data-testid="projects-create"]')
    expect(create.text()).toContain('新建项目')
    // Only one create button on the page while the list exists.
    expect(wrapper.findAll('[data-testid="projects-create"]')).toHaveLength(1)
    expect(wrapper.find('[data-testid="project-locator-head"] [data-testid="projects-create"]').exists()).toBe(false)
  })

  it('with no projects, the empty state carries the only create button', async () => {
    localStorage.clear()
    const hub = createProjectHub({ projects: [] })
    const { wrapper } = await mountProjectPage('/projects', hub)
    await flushPromises()
    await nextTick()

    expect(wrapper.find('.ui-list-toolbar').exists()).toBe(false)
    expect(wrapper.find('[data-testid="projects-create"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-testid="projects-create-empty"]')).toHaveLength(1)
  })
})
