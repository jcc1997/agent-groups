import fs from 'node:fs'
import path from 'node:path'
import { flushPromises } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { deriveProjectHeader, projectHeaderSurface } from '../../src/lib/projectHeader'
import { routeMeta } from '../../src/lib/routeTable'
import { createProjectHub, issue, mountProjectPage, project } from './projectTestUtils'

const read = (p: string) => fs.readFileSync(path.join(process.cwd(), p), 'utf8')

describe('project header model (138)', () => {
  const overviewRoute = { name: 'project' as const, projectId: 'proj-1' }
  const issueRoute = { name: 'project-issue' as const, projectId: 'proj-1', issueId: 'iss-1' }
  const playbookRoute = { name: 'project-playbook' as const, projectId: 'proj-1' }
  const knowledgeRoute = { name: 'project-knowledge' as const, projectId: 'proj-1', fileId: 'docs/guide.md' }
  const settingsRoute = { name: 'project-settings' as const, projectId: 'proj-1' }

  it('derives one title per surface from the route table (issue leaf carries #N and its own test id)', () => {
    expect(projectHeaderSurface({ name: 'projects' })).toBe('root')
    expect(projectHeaderSurface(overviewRoute)).toBe('overview')
    expect(projectHeaderSurface(issueRoute)).toBe('issue')

    const root = deriveProjectHeader({ name: 'projects' })
    expect(root.title).toEqual({ text: '项目', testId: 'projects-title' })
    expect(root.back).toBeUndefined()
    expect(root.actions.settingsMenu).toBe(false)

    const overview = deriveProjectHeader(overviewRoute, { projectName: '记账本', projectDescription: '断网也能记账' })
    expect(overview.title).toEqual({ text: '记账本', testId: 'project-title' })
    expect(overview.subtitle).toBe('断网也能记账')
    expect(overview.actions.settingsMenu).toBe(true)

    const detail = deriveProjectHeader(issueRoute, {
      projectName: '记账本',
      issueNumber: 3,
      issueTitle: '实现 issue 详情页',
    })
    // 138: the issue title lives in the page header — one h1, no second title.
    expect(detail.title).toEqual({
      text: '记账本 - #3 实现 issue 详情页',
      testId: 'project-locator',
      prefix: '记账本 - ',
      leaf: '#3 实现 issue 详情页',
      leafTestId: 'issue-title',
    })
    expect(detail.subtitle).toBe('')

    expect(deriveProjectHeader(playbookRoute, { projectName: '记账本' }).title.text).toBe('记账本 - Playbook')
    expect(deriveProjectHeader(knowledgeRoute, { projectName: '记账本' }).title.text).toBe('记账本 - 文档')
    expect(deriveProjectHeader(settingsRoute, { projectName: '记账本' }).title.text).toBe('记账本 - 项目设置')
  })

  it('takes the back label (noun) and aria (verb) from routeTable — no page-level hard-coding', () => {
    // caption = destination noun, aria/title = 返回 + destination.
    const overview = deriveProjectHeader(overviewRoute, { projectName: '记账本' })
    expect(overview.back).toEqual({
      label: '项目列表',
      ariaLabel: '返回项目列表',
      to: '/projects',
      testId: 'project-back-to-list',
    })
    for (const route of [issueRoute, playbookRoute, knowledgeRoute, settingsRoute]) {
      const header = deriveProjectHeader(route, { projectName: '记账本' })
      expect(header.back).toEqual({
        label: '项目',
        ariaLabel: '返回项目',
        to: '/projects/proj-1/issues',
        testId: 'project-back',
      })
      // Back target is the deterministic parent, identical to routeMeta().backPath.
      expect(header.back!.to).toBe(routeMeta(route).backPath)
    }

    // The page template no longer hard-codes the captions.
    const page = read('src/components/project/DesktopProjectPage.vue')
    expect(page).not.toContain("'返回项目'")
    expect(page).not.toContain("'项目列表'")
    expect(page).not.toContain('ProjectPageHeader')
  })

  it('keeps the header boxes constant: subtitle slot + archive badge + loading never change the model shape', () => {
    // Loading only skips placeholder copy (same slot, same keys).
    const loading = deriveProjectHeader(overviewRoute, { loading: true })
    expect(loading.subtitle).toBe('')
    expect(loading.loading).toBe(true)
    const loaded = deriveProjectHeader(overviewRoute, { projectName: '记账本', projectDescription: '说明' })
    expect(loaded.subtitle).toBe('说明')
    expect(loaded.subtitleTitle).toBe('说明')
    // No description → still a subtitle line (placeholder), never an undefined slot.
    expect(deriveProjectHeader(overviewRoute, { projectName: '记账本' }).subtitle).toBe('还没有说明')
    // Only the overview carries a subtitle; every other surface renders the empty slot.
    expect(deriveProjectHeader(issueRoute, { projectName: '记账本' }).subtitle).toBe('')
    expect(deriveProjectHeader(overviewRoute, { projectArchived: true }).archived).toBe(true)
    expect(deriveProjectHeader({ name: 'projects' }, { projectArchived: true }).archived).toBe(false)
  })
})

describe('project header geometry contract (138)', () => {
  it('pins the header rails in CSS: fixed height, fixed back column, fixed subtitle slot', () => {
    const css = read('src/components/project/ProjectHeader.vue')
    const head = css.match(/\.project-page-head\s*\{([^}]*)\}/)
    expect(head?.[1]).toMatch(/height:\s*var\(--project-header-h\)/)
    // height, not min-height: content may not stretch the box.
    expect(head?.[1]).not.toMatch(/min-height/)
    expect(head?.[1]).not.toMatch(/padding-top/)
    const backCol = css.match(/\.project-page-head-back\s*\{([^}]*)\}/)
    expect(backCol?.[1]).toMatch(/width:\s*var\(--project-header-back-w\)/)
    const sub = css.match(/\.project-desc\s*\{([^}]*)\}/)
    expect(sub?.[1]).toMatch(/height:\s*var\(--project-header-sub-h\)/)
    expect(sub?.[1]).toMatch(/white-space:\s*nowrap/)
    expect(sub?.[1]).toMatch(/text-overflow:\s*ellipsis/)
    const actions = css.match(/\.project-locator-actions\s*\{([^}]*)\}/)
    expect(actions?.[1]).toMatch(/min-width:\s*40px/)
    // The token ladder lives in tokens.css (desktop 72, <=720 60).
    const tokens = read('src/styles/tokens.css')
    expect(tokens).toMatch(/--project-header-h:\s*72px;/)
    expect(tokens).toMatch(/@media \(max-width: 720px\)\s*\{\s*:root\s*\{[^}]*--project-header-h:\s*60px;/s)
  })

  it('keeps the same header DOM node across project route switches (persistent container)', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '记账本', description: '断网也能记账' })],
      issues: { 'proj-1': [issue('iss-1', 'open', '同步不重复', { projectId: 'proj-1', number: 2 })] },
      playbooks: { 'proj-1': { content: '## Track\n\n- 同步与存储：负责同步\n', updatedAt: '2026-12-26T00:00:00Z' } },
      knowledge: { 'proj-1': [{ path: 'docs/guide.md', content: '# 指南' }] },
    })
    const { wrapper, router } = await mountProjectPage('/projects/proj-1/issues', hub)
    await flushPromises()
    const headerEl = wrapper.get('[data-testid="project-locator-head"]').element
    const backColEl = wrapper.get('.project-page-head-back').element
    const descEl = wrapper.get('.project-desc').element

    for (const target of [
      '/projects/proj-1/issues/iss-1',
      '/projects/proj-1/playbook',
      '/projects/proj-1/docs',
      '/projects/proj-1/settings',
      '/projects/proj-1/issues',
      '/projects',
    ]) {
      await router.push(target)
      await flushPromises()
      // Same element object: the header is not rebuilt on route switches.
      expect(wrapper.get('[data-testid="project-locator-head"]').element).toBe(headerEl)
      expect(wrapper.get('.project-page-head-back').element).toBe(backColEl)
      // The subtitle slot is always present, so its height never toggles.
      expect(wrapper.get('.project-desc').element).toBe(descEl)
    }
    wrapper.unmount()
  })

  it('renders exactly one page-level heading in the project area (no double title)', async () => {
    const hub = createProjectHub({
      projects: [project({ id: 'proj-1', name: '记账本', description: '断网也能记账' })],
      issues: { 'proj-1': [issue('iss-1', 'open', '同步不重复', { projectId: 'proj-1', number: 2 })] },
      playbooks: { 'proj-1': { content: '## Track\n\n- 同步与存储：负责同步\n' } },
      knowledge: { 'proj-1': [{ path: 'docs/guide.md', content: '# 指南' }] },
    })
    for (const target of [
      '/projects',
      '/projects/proj-1/issues',
      '/projects/proj-1/issues/iss-1',
      '/projects/proj-1/playbook',
    ]) {
      const { wrapper } = await mountProjectPage(target, hub)
      await flushPromises()
      const headers = wrapper.findAll('[data-testid="project-locator-head"] h1')
      expect(headers).toHaveLength(1)
      // The issue detail no longer repeats the title in a content heading.
      expect(wrapper.find('.issue-detail-title').exists()).toBe(false)
      expect(wrapper.find('.issue-title-row').exists()).toBe(false)
      expect(wrapper.find('.playbook-title').exists()).toBe(false)
      // …but the issue title is still addressable with its old test id.
      if (target.includes('/issues/iss-1')) {
        expect(wrapper.get('[data-testid="issue-title"]').text()).toBe('#2 同步不重复')
      }
      wrapper.unmount()
    }
  })
})
