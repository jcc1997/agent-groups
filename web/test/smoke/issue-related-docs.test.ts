import { flushPromises } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import type { Issue, IssueRelatedDoc } from '../../src/api/types'
import { agent, createProjectHub, issue, mountProjectPage, project } from './projectTestUtils'

const leader = agent({ id: 'leader-1', name: '前端 Leader', runtime: 'claude' })

function detailIssue(overrides: Partial<Issue> = {}): Issue {
  return issue('iss-1', 'open', '实现 issue 关联文档', {
    projectId: 'proj-1',
    number: 3,
    goal: '目标',
    frame: '',
    priority: 'medium',
    track: '前端',
    ownerAgentId: 'leader-1',
    ownerStatus: 'active',
    ownerName: '前端 Leader',
    ...overrides,
  })
}

function relatedDoc(
  overrides: Partial<IssueRelatedDoc> & Pick<IssueRelatedDoc, 'path'>,
): IssueRelatedDoc {
  return {
    issueId: 'iss-1',
    title: '',
    addedBy: 'boss',
    addedAt: '2026-12-26T01:00:00Z',
    sortOrder: 0,
    available: true,
    missing: false,
    ...overrides,
  }
}

function makeHub(
  overrides: {
    issues?: Issue[]
    relatedDocs?: IssueRelatedDoc[]
    knowledge?: { path: string; content: string }[]
    failWrite?: {
      method?: string
      pathMatch?: string
      status?: number
      code?: string
      message: string
    }
  } = {},
) {
  return createProjectHub({
    projects: [project()],
    issues: { 'proj-1': overrides.issues ?? [detailIssue()] },
    agents: [leader],
    relatedDocs: { 'iss-1': overrides.relatedDocs ?? [] },
    knowledge: { 'proj-1': overrides.knowledge ?? [] },
    ...(overrides.failWrite ? { failWrite: overrides.failWrite } : {}),
  })
}

describe('#73 issue detail related docs section', () => {
  it('renders linked docs as clickable knowledge-doc links with added by/time', async () => {
    const hub = makeHub({
      relatedDocs: [
        relatedDoc({ path: 'prd/overview.md', title: '概述' }),
        relatedDoc({ path: 'design/api.md', title: 'API 设计', addedBy: 'leader-1' }),
      ],
    })
    const { wrapper, onNavigate } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    const rows = wrapper.findAll('[data-testid="issue-related-doc-row"]')
    expect(rows).toHaveLength(2)
    expect(rows.map((row) => row.attributes('data-path'))).toEqual(['prd/overview.md', 'design/api.md'])

    const link = rows[0]!.get('[data-testid="issue-related-doc-link"]')
    expect(link.text()).toBe('概述')
    expect(link.attributes('href')).toBe('/projects/proj-1/docs/prd/overview.md')
    expect(rows[0]!.get('[data-testid="issue-related-doc-added-by"]').text()).toBe('boss')
    expect(rows[0]!.get('[data-testid="issue-related-doc-added-at"]').attributes('datetime')).toBe(
      '2026-12-26T01:00:00Z',
    )
    expect(rows[1]!.get('[data-testid="issue-related-doc-link"]').attributes('href')).toBe(
      '/projects/proj-1/docs/design/api.md',
    )

    await link.trigger('click')
    expect(onNavigate).toHaveBeenCalledWith('/projects/proj-1/docs/prd/overview.md')
  })

  it('shows an empty state with an add entry when nothing is linked', async () => {
    const hub = makeHub()
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    expect(wrapper.get('[data-testid="issue-related-docs-empty"]').text()).toContain('还没有关联文档')
    expect(wrapper.find('[data-testid="issue-related-doc-add"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="issue-related-doc-add-empty"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="issue-related-doc-list"]').exists()).toBe(false)
  })

  it('adds a document chosen from the project knowledge tree via POST /issues/{id}/docs', async () => {
    const hub = makeHub({
      knowledge: [
        { path: 'prd/overview.md', content: '# 概述' },
        { path: 'design/api.md', content: '# API' },
      ],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    await wrapper.get('[data-testid="issue-related-doc-add"]').trigger('click')
    await flushPromises()

    const picker = wrapper.get('[data-testid="issue-related-doc-picker"]')
    const options = picker.findAll('[data-testid="issue-related-doc-option"]')
    expect(options.map((option) => option.attributes('data-path'))).toEqual([
      'prd/overview.md',
      'design/api.md',
    ])

    await options[1]!.trigger('click')
    await flushPromises()

    const posts = hub
      .writes()
      .filter((call) => call.method === 'POST' && call.path === '/api/v1/issues/iss-1/docs')
    expect(posts).toHaveLength(1)
    expect(posts[0]!.body).toEqual({ path: 'design/api.md' })
    expect(wrapper.find('[data-testid="issue-related-doc-picker"]').exists()).toBe(false)
    expect(
      wrapper.findAll('[data-testid="issue-related-doc-row"]').map((row) => row.attributes('data-path')),
    ).toEqual(['design/api.md'])
  })

  it('marks documents already linked as 已关联 (disabled) in the picker', async () => {
    const hub = makeHub({
      relatedDocs: [relatedDoc({ path: 'prd/overview.md', title: '概述' })],
      knowledge: [
        { path: 'prd/overview.md', content: '# 概述' },
        { path: 'design/api.md', content: '# API' },
      ],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    await wrapper.get('[data-testid="issue-related-doc-add"]').trigger('click')
    await flushPromises()

    const linked = wrapper.get('[data-testid="issue-related-doc-option"][data-path="prd/overview.md"]')
    expect(linked.attributes('disabled')).toBeDefined()
    expect(linked.find('[data-testid="issue-related-doc-option-linked"]').exists()).toBe(true)
    const other = wrapper.get('[data-testid="issue-related-doc-option"][data-path="design/api.md"]')
    expect(other.attributes('disabled')).toBeUndefined()
  })

  it('removes a linked document via DELETE /issues/{id}/docs?path=', async () => {
    const hub = makeHub({
      relatedDocs: [relatedDoc({ path: 'prd/overview.md', title: '概述' })],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    await wrapper.get('[data-testid="issue-related-doc-remove"]').trigger('click')
    await flushPromises()

    const deletes = hub.writes().filter((call) => call.method === 'DELETE')
    expect(deletes).toHaveLength(1)
    expect(deletes[0]!.url).toBe('/api/v1/issues/iss-1/docs?path=prd%2Foverview.md')
    expect(wrapper.findAll('[data-testid="issue-related-doc-row"]')).toHaveLength(0)
    expect(wrapper.find('[data-testid="issue-related-docs-empty"]').exists()).toBe(true)
  })

  it('marks missing/unavailable documents as 已失效 and non-clickable', async () => {
    const hub = makeHub({
      relatedDocs: [
        relatedDoc({ path: 'gone/deleted.md', title: '', available: false, missing: true }),
      ],
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    const row = wrapper.get('[data-testid="issue-related-doc-row"]')
    expect(row.attributes('data-broken')).toBe('true')
    expect(row.get('[data-testid="issue-related-doc-missing"]').text()).toBe('已失效')
    expect(row.find('[data-testid="issue-related-doc-link"]').exists()).toBe(false)
    expect(row.text()).toContain('gone/deleted.md')
  })

  it('hides add/remove controls after a 403 forbidden write (read-only viewer)', async () => {
    const hub = makeHub({
      relatedDocs: [relatedDoc({ path: 'prd/overview.md', title: '概述' })],
      knowledge: [
        { path: 'prd/overview.md', content: '# 概述' },
        { path: 'design/api.md', content: '# API' },
      ],
      failWrite: {
        method: 'POST',
        pathMatch: '/issues/iss-1/docs',
        status: 403,
        code: 'FORBIDDEN',
        message: 'only the cos or the responsible leader can add issue related docs',
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    expect(wrapper.find('[data-testid="issue-related-doc-add"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="issue-related-doc-remove"]').exists()).toBe(true)

    await wrapper.get('[data-testid="issue-related-doc-add"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="issue-related-doc-option"][data-path="design/api.md"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="issue-related-doc-picker"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-related-doc-add"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="issue-related-doc-remove"]').exists()).toBe(false)
    // The list itself stays visible for read-only viewers.
    expect(wrapper.findAll('[data-testid="issue-related-doc-row"]')).toHaveLength(1)
  })

  it('surfaces a non-403 add error inside the picker', async () => {
    const hub = makeHub({
      knowledge: [{ path: 'design/api.md', content: '# API' }],
      failWrite: {
        method: 'POST',
        pathMatch: '/issues/iss-1/docs',
        status: 400,
        code: 'BAD_ARG',
        message: 'knowledge document not found in project: design/api.md',
      },
    })
    const { wrapper } = await mountProjectPage('/projects/proj-1/issues/iss-1', hub)

    await wrapper.get('[data-testid="issue-related-doc-add"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="issue-related-doc-option"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="issue-related-doc-picker"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="issue-related-doc-picker-error"]').text()).toContain(
      'knowledge document not found',
    )
    // A plain BAD_ARG must not flip the section to read-only.
    expect(wrapper.find('[data-testid="issue-related-doc-add"]').exists()).toBe(true)
  })
})
