import { flushPromises, mount } from '@vue/test-utils'
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import type { BoardReadResult } from '../../src/api/types'
import type { LeaderMessage } from '../../src/lib/leaderView'
import type { CoS } from '../../src/types'
import BossConversation from '../../src/components/BossConversation.vue'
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

// Feedback 220: the "当时在看 …" capsule lives directly in the flex-column
// timeline. It must be compact, centered (align-self instead of stretch) and
// keep long labels from overflowing the message column.
describe('CoS Chat message context capsule is compact and centered (220)', () => {
  function bossConversationSource(): string {
    return readFileSync(resolve(process.cwd(), 'src/components/BossConversation.vue'), 'utf8')
  }

  function cssRule(source: string, selector: string): string {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    return source.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))?.[1] ?? ''
  }

  it('keeps .cos-chat-msg-context compact, centered and bounded inside the timeline', () => {
    const source = bossConversationSource()
    const rule = cssRule(source, '.cos-chat-msg-context')
    expect(rule).toMatch(/display:\s*inline-flex/)
    expect(rule).toMatch(/align-self:\s*center/)
    expect(rule).toMatch(/gap:\s*var\(--space-1\)/)
    expect(rule).toMatch(/padding:\s*var\(--space-0-25\) var\(--space-1-5\)/)
    expect(rule).toMatch(/font-size:\s*var\(--font-size-9-5\)/)
    expect(rule).toMatch(/line-height:\s*var\(--line-height-base\)/)
    expect(rule).toMatch(/max-width:\s*100%/)

    const label = cssRule(source, '.cos-chat-msg-context > span')
    expect(label).toMatch(/min-width:\s*0/)
    expect(label).toMatch(/overflow:\s*hidden/)
    expect(label).toMatch(/text-overflow:\s*ellipsis/)
    expect(label).toMatch(/white-space:\s*nowrap/)
  })

  it('keeps the context button a direct timeline child and leaves the new-message divider and bubble untouched', () => {
    const source = bossConversationSource()
    // The capsule is a direct child of the timeline flex column, so align-self
    // centers it without changing the message bubble / divider flow.
    const timelineStart = source.indexOf('class="timeline cos-chat-timeline"')
    expect(timelineStart).toBeGreaterThanOrEqual(0)
    const timeline = source.slice(timelineStart)
    expect(timeline).toContain('data-testid="new-messages-divider"')
    expect(timeline).toContain('<MessageBubble')
    expect(timeline).toMatch(/<button\s+v-if="entry\.message\.viewUrl && contextMessageIds\.has\(entry\.message\.id\)"[\s\S]*?class="cos-chat-msg-context"[\s\S]*?data-testid="cos-chat-message-context"/)
    expect(timeline).toContain('当时在看 {{ messageContextLabel(entry.message.viewUrl) }}')
    // The capsule is not wrapped in a nudged/stretched container.
    expect(source).toMatch(/\/>\s*<button\s+v-if="entry\.message\.viewUrl/)
  })
})

// Feedback 222/223/224/238: the CoS floating chat's unread divider, bubble
// measure, grid alignment and collapsed-message fade.
describe('CoS Chat divider, bubble measure and long-message fade (222/223/224/238)', () => {
  const source = () => readFileSync(resolve(process.cwd(), 'src/components/BossConversation.vue'), 'utf8')
  const widthCss = () => readFileSync(resolve(process.cwd(), 'src/styles/message-width.css'), 'utf8')
  const tokensCss = () => readFileSync(resolve(process.cwd(), 'src/styles/tokens.css'), 'utf8')
  const appCss = () => readFileSync(resolve(process.cwd(), 'src/styles/app.css'), 'utf8')

  function ruleBody(css: string, selector: string): string {
    const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    return css.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))?.[1] ?? ''
  }

  it('styles the unread marker as left/right lines around a centered label', () => {
    const sfc = source()
    expect(sfc).toMatch(/class="new-messages-divider"[\s\S]*?><span>新消息<\/span><\/div>/)

    const row = ruleBody(sfc, '.new-messages-divider')
    expect(row).toMatch(/display:\s*flex/)
    expect(row).toMatch(/align-items:\s*center/)
    expect(row).toMatch(/justify-content:\s*center/)

    const lines =
      sfc.match(/\.new-messages-divider::before,\s*\.new-messages-divider::after\s*\{([^}]*)\}/)?.[1] ?? ''
    expect(lines).toMatch(/content:\s*''/)
    expect(lines).toMatch(/flex:\s*1/)
    expect(lines).toMatch(/height:\s*1px/)
    expect(lines).toMatch(/background:\s*var\(--copper\)/)
  })

  it('lets CoS bubbles use the full chat column while other rooms keep the 76% measure', () => {
    const css = widthCss()
    // The 76% default is declared once in tokens.css; message-width.css only overrides it for CoS.
    expect(tokensCss().match(/:root\s*\{[^}]*--message-max:\s*76%/)).not.toBeNull()
    expect(ruleBody(css, '.cos-chat-timeline')).toMatch(/--message-max:\s*100%/)
    // Shared rules still consume the capped measure for other rooms.
    expect(css).toMatch(
      /\.msg > \.ui-message__body > \.msg-text,[\s\S]*?max-width:\s*var\(--message-max\)/,
    )
  })

  it('resets the CoS timeline grid column so new messages are not pushed right/narrowed', () => {
    const sfc = source()
    expect(sfc).toMatch(
      /\.cos-chat-timeline :deep\(\.msg > \.ui-message__body\)\s*\{[^}]*grid-column:\s*1/,
    )
  })

  it('keeps the plain-room bottom mask and gives CoS Chat a surface-matched fade overlay (#001)', () => {
    const css = appCss()
    // Normal rooms keep the original clip + mask fade, untouched.
    const base = ruleBody(css, '.msg-collapse.is-collapsed')
    expect(base).toMatch(/max-height:\s*calc\(20 \* 1\.7em\)/)
    expect(base).toMatch(/overflow:\s*hidden/)
    expect(base).toMatch(/mask-image:\s*linear-gradient/)

    // CoS Chat drops the mask (feedback 224) but restores the fade (#001) via
    // an overlay painted in the bubble's own surface colour, not a mask.
    const cos = ruleBody(css, '.cos-chat-timeline .msg-collapse.is-collapsed')
    expect(cos).toMatch(/-webkit-mask-image:\s*none/)
    expect(cos).toMatch(/mask-image:\s*none/)
    expect(cos).toMatch(/--msg-collapse-fade:\s*var\(--sheet\)/)
    // CoS bubbles fade into --sheet-2, Boss bubbles into --copper-soft.
    expect(ruleBody(css, '.cos-chat-timeline .msg.cos .msg-collapse.is-collapsed')).toMatch(
      /--msg-collapse-fade:\s*var\(--sheet-2\)/,
    )
    expect(ruleBody(css, '.cos-chat-timeline .msg.boss .msg-collapse.is-collapsed')).toMatch(
      /--msg-collapse-fade:\s*var\(--copper-soft\)/,
    )
    const overlay =
      css.match(/\.cos-chat-timeline \.msg-collapse\.is-collapsed::after\s*\{([^}]*)\}/)?.[1] ?? ''
    expect(overlay).toMatch(/content:\s*''/)
    expect(overlay).toMatch(/position:\s*absolute/)
    expect(overlay).toMatch(/pointer-events:\s*none/)
    expect(overlay).toMatch(
      /background:\s*linear-gradient\(to bottom,\s*transparent,\s*var\(--msg-collapse-fade/,
    )
    // The fade is scoped to the collapsed state, so expanding removes it.
    expect(css).not.toMatch(/\.cos-chat-timeline \.msg-collapse::after/)
  })

  it('mounts the divider directly above the first unread message in the timeline', async () => {
    const cos: CoS = { id: 'sec_1', name: 'CoS', runtime: 'dsh', skills: [], status: 'idle', messages: [] }
    const messages: LeaderMessage[] = Array.from({ length: 4 }, (_, index) => ({
      id: `m-${index + 1}`,
      from: 'cos',
      name: 'CoS',
      text: `message ${index + 1}`,
      seq: index + 1,
    }))
    const wrapper = mount(BossConversation, {
      attachTo: document.body,
      props: { cos, messages, unreadFromSeq: 3, onSend: () => null },
    })
    await flushPromises()
    const timeline = wrapper.get('.cos-chat-timeline')
    const divider = timeline.get('[data-testid="new-messages-divider"]')
    expect(divider.text()).toBe('新消息')
    expect(divider.attributes('role')).toBe('separator')
    expect(divider.element.parentElement).toBe(timeline.element)
    const html = timeline.html()
    expect(html.indexOf('data-message-id="m-2"')).toBeLessThan(html.indexOf('new-messages-divider'))
    expect(html.indexOf('new-messages-divider')).toBeLessThan(html.indexOf('data-message-id="m-3"'))
    wrapper.unmount()
  })
})
