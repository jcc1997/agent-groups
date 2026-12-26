import { flushPromises } from '@vue/test-utils'
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import type { BoardReadResult } from '../../src/api/types'
import { createProjectHub, mountProjectPage, project } from './projectTestUtils'

function board(projectId: string, text: string): BoardReadResult {
  return {
    projectId,
    path: 'prd.board.jsonl',
    href: `/projects/${projectId}/docs/prd.board.jsonl`,
    nodes: [{ id: 'n1a0', rev: 1, type: 'markdown', text }],
    badLines: [],
  }
}

function layoutHub() {
  return createProjectHub({
    projects: [
      project({ id: 'proj-1', name: '项目一' }),
      project({ id: 'proj-2', name: '项目二' }),
    ],
    knowledge: {
      'proj-1': [
        { path: 'docs/guide.md', content: '# 指南' },
        { path: 'prd.board.jsonl', content: '' },
      ],
      'proj-2': [
        { path: 'docs/other.md', content: '# 另一项目' },
        { path: 'prd.board.jsonl', content: '' },
      ],
    },
    boards: {
      'proj-1': { 'prd.board.jsonl': board('proj-1', '# 项目一白板') },
      'proj-2': { 'prd.board.jsonl': board('proj-2', '# 项目二白板') },
    },
    playbooks: {
      'proj-1': { content: '## Track\n' },
      'proj-2': { content: '## Track\n' },
    },
  })
}

// Feedback 128: the document page no longer reserves a right-side dock or
// collapses anything for CoS Chat — the chat is a centred floating window on
// every page, so the project page keeps its full width and exposes no dock
// class/attributes/inline CSS variables.
describe('CoS Chat has no document-page dock layout (128)', () => {
  it('keeps the docs page full width with no dock class, attributes, inset or CSS variables', async () => {
    const { wrapper } = await mountProjectPage('/projects/proj-1/docs/prd.board.jsonl', layoutHub())
    const root = () => wrapper.get('.desktop-project-page')

    expect(root().attributes('data-testid')).toBe('knowledge-page')
    expect(root().attributes('data-route')).toBe('project-knowledge')
    expect(root().classes()).not.toContain('is-cos-chat-docked')
    expect(root().attributes('data-cos-chat-docked')).toBeUndefined()
    expect(root().attributes('data-cos-chat-inset')).toBeUndefined()
    expect(root().element.getAttribute('style') ?? '').not.toContain('--cos-chat-dock')
    // No middle project-list column on project pages (031).
    expect(wrapper.find('[data-testid="project-rail"]').exists()).toBe(false)
  })

  it('stays undocked across docs/project switches and unmount', async () => {
    const { wrapper, onNavigate } = await mountProjectPage(
      '/projects/proj-1/docs/prd.board.jsonl',
      layoutHub(),
    )
    const root = () => wrapper.get('.desktop-project-page')
    expect(root().classes()).not.toContain('is-cos-chat-docked')

    await onNavigate('/projects/proj-1/issues')
    await flushPromises()
    expect(root().classes()).not.toContain('is-cos-chat-docked')
    expect(root().attributes('data-cos-chat-docked')).toBeUndefined()
    expect(wrapper.find('[data-testid="project-rail"]').exists()).toBe(false)

    await onNavigate('/projects/proj-1/docs/docs/guide.md')
    await flushPromises()
    expect(root().classes()).not.toContain('is-cos-chat-docked')
    expect(root().attributes('data-cos-chat-docked')).toBeUndefined()
    expect(root().element.getAttribute('style') ?? '').not.toContain('--cos-chat-dock')

    await onNavigate('/projects/proj-2/docs/prd.board.jsonl')
    await flushPromises()
    expect(wrapper.get('.desktop-project-page').attributes('data-project-id')).toBe('proj-2')
    expect(wrapper.get('.desktop-project-page').classes()).not.toContain('is-cos-chat-docked')
    expect(wrapper.get('.desktop-project-page').attributes('data-cos-chat-inset')).toBeUndefined()

    wrapper.unmount()
  })

  it('removes the cosChatLayout store and every dock hook from the project page', () => {
    expect(existsSync(resolve(process.cwd(), 'src/stores/cosChatLayout.ts'))).toBe(false)
    const page = readFileSync(
      resolve(process.cwd(), 'src/components/project/DesktopProjectPage.vue'),
      'utf8',
    )
    expect(page).not.toContain('cosChatLayout')
    expect(page).not.toContain('is-cos-chat-docked')
    expect(page).not.toContain('data-cos-chat-docked')
    expect(page).not.toContain('data-cos-chat-inset')
    expect(page).not.toContain('--cos-chat-dock')
    const chat = readFileSync(resolve(process.cwd(), 'src/components/CoSChat.vue'), 'utf8')
    expect(chat).not.toContain('cosChatLayout')
    expect(chat).not.toContain('syncDock')
    expect(chat).not.toContain('isDocsRoute')
    expect(chat).not.toContain('is-docked')
    expect(chat).not.toContain('data-cos-chat-docked')
  })
})
