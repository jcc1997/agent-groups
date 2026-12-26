import { flushPromises } from '@vue/test-utils'
import { nextTick } from 'vue'
import { describe, expect, it } from 'vitest'
import type { BoardReadResult } from '../../src/api/types'
import {
  COS_CHAT_DOCK_WIDTH,
  useCosChatLayoutStore,
} from '../../src/stores/cosChatLayout'
import {
  createProjectHub,
  mountProjectPage,
  project,
} from './projectTestUtils'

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

describe('CoS Chat document dock layout state', () => {
  it('defaults to undocked; docks only while the docs route is active, collapsing the rail and exposing inset CSS variables', async () => {
    const store = useCosChatLayoutStore()
    expect(store.docked).toBe(false)
    expect(store.documentActive).toBe(false)
    expect(store.docDocked).toBe(false)
    expect(store.railCollapsed).toBe(false)
    expect(store.docInset).toBe(0)
    expect(store.dockWidth).toBe(COS_CHAT_DOCK_WIDTH)
    expect(COS_CHAT_DOCK_WIDTH).toBe(380)

    const { wrapper } = await mountProjectPage('/projects/proj-1/docs/prd.board.jsonl', layoutHub())
    const root = () => wrapper.get('.desktop-project-page')
    const split = () => wrapper.get('.project-page')

    expect(store.documentActive).toBe(true)
    expect(store.docDocked).toBe(false)
    expect(store.railCollapsed).toBe(false)
    expect(store.docInset).toBe(0)
    expect(root().classes()).not.toContain('is-cos-chat-docked')
    expect(root().attributes('data-cos-chat-docked')).toBe('false')
    expect(root().attributes('data-cos-chat-inset')).toBe('0')
    expect(root().element.style.getPropertyValue('--cos-chat-dock-width')).toBe('380px')
    expect(root().element.style.getPropertyValue('--cos-chat-dock-inset')).toBe('0px')
    expect(split().classes()).not.toContain('collapsed')
    expect(split().classes()).not.toContain('has-cos-chat-dock')

    store.setCosChatDocked(true)
    await nextTick()

    expect(store.docked).toBe(true)
    expect(store.docDocked).toBe(true)
    expect(store.railCollapsed).toBe(true)
    expect(store.docInset).toBe(380)
    expect(root().classes()).toContain('is-cos-chat-docked')
    expect(root().attributes('data-cos-chat-docked')).toBe('true')
    expect(root().attributes('data-cos-chat-inset')).toBe('380')
    expect(root().element.style.getPropertyValue('--cos-chat-dock-width')).toBe('380px')
    expect(root().element.style.getPropertyValue('--cos-chat-dock-inset')).toBe('380px')
    expect(split().classes()).toContain('collapsed')
    expect(split().classes()).toContain('has-cos-chat-dock')

    store.setCosChatDockWidth(420)
    await nextTick()
    expect(store.docInset).toBe(420)
    expect(root().element.style.getPropertyValue('--cos-chat-dock-width')).toBe('420px')
    expect(root().element.style.getPropertyValue('--cos-chat-dock-inset')).toBe('420px')

    store.setCosChatDocked(false)
    await nextTick()
    expect(store.docDocked).toBe(false)
    expect(store.railCollapsed).toBe(false)
    expect(store.docInset).toBe(0)
    expect(root().classes()).not.toContain('is-cos-chat-docked')
    expect(root().attributes('data-cos-chat-docked')).toBe('false')
    expect(root().attributes('data-cos-chat-inset')).toBe('0')
    expect(root().element.style.getPropertyValue('--cos-chat-dock-inset')).toBe('0px')
    expect(split().classes()).not.toContain('collapsed')
    expect(split().classes()).not.toContain('has-cos-chat-dock')
  })

  it('restores the rail when leaving docs and restores the docked layout across docs/project switches', async () => {
    const store = useCosChatLayoutStore()
    store.setCosChatDocked(true)
    const { wrapper, onNavigate } = await mountProjectPage(
      '/projects/proj-1/docs/prd.board.jsonl',
      layoutHub(),
    )
    const split = () => wrapper.get('.project-page')
    expect(store.documentActive).toBe(true)
    expect(store.docDocked).toBe(true)
    expect(split().classes()).toContain('collapsed')

    await onNavigate('/projects/proj-1/issues')
    await flushPromises()
    expect(store.documentActive).toBe(false)
    expect(store.docDocked).toBe(false)
    expect(store.railCollapsed).toBe(false)
    expect(store.docInset).toBe(0)
    expect(split().classes()).not.toContain('collapsed')
    expect(wrapper.get('.desktop-project-page').attributes('data-cos-chat-docked')).toBe('false')

    await onNavigate('/projects/proj-1/docs/docs/guide.md')
    await flushPromises()
    expect(store.documentActive).toBe(true)
    expect(store.docDocked).toBe(true)
    expect(store.docInset).toBe(380)
    expect(split().classes()).toContain('collapsed')

    await onNavigate('/projects/proj-1/docs/prd.board.jsonl')
    await flushPromises()
    expect(store.docDocked).toBe(true)
    expect(split().classes()).toContain('collapsed')

    await onNavigate('/projects/proj-2/docs/prd.board.jsonl')
    await flushPromises()
    expect(wrapper.get('.desktop-project-page').attributes('data-project-id')).toBe('proj-2')
    expect(store.documentActive).toBe(true)
    expect(store.docDocked).toBe(true)
    expect(store.docInset).toBe(380)
    expect(split().classes()).toContain('collapsed')
    expect(wrapper.get('.desktop-project-page').attributes('data-cos-chat-docked')).toBe('true')
  })

  it('cleans document-active state on unmount and can mount again while the dock preference stays set', async () => {
    const store = useCosChatLayoutStore()
    store.setCosChatDocked(true)
    const hub = layoutHub()

    const first = await mountProjectPage('/projects/proj-1/docs/prd.board.jsonl', hub)
    expect(store.documentActive).toBe(true)
    expect(store.docDocked).toBe(true)
    expect(first.wrapper.get('.project-page').classes()).toContain('collapsed')

    first.wrapper.unmount()
    expect(store.documentActive).toBe(false)
    expect(store.docked).toBe(true)
    expect(store.docDocked).toBe(false)
    expect(store.railCollapsed).toBe(false)
    expect(store.docInset).toBe(0)

    const second = await mountProjectPage('/projects/proj-1/docs/prd.board.jsonl', hub)
    expect(store.documentActive).toBe(true)
    expect(store.docDocked).toBe(true)
    expect(second.wrapper.get('.project-page').classes()).toContain('collapsed')
    expect(second.wrapper.get('.desktop-project-page').attributes('data-cos-chat-docked')).toBe('true')

    second.wrapper.unmount()
    expect(store.documentActive).toBe(false)
    expect(store.docDocked).toBe(false)
  })
})
