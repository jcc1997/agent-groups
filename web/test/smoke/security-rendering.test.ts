import fs from 'node:fs'
import path from 'node:path'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Composer from '../../src/components/ui/Composer.vue'
import MarkdownView from '../../src/components/ui/MarkdownView.vue'
import { createTokenElement } from '../../src/lib/composerTokens'
import { enhanceMarkdown } from '../../src/lib/enhanceMarkdown'
import { renderMarkdown } from '../../src/lib/markdown'
import type { ComposerPayload } from '../../src/types'

const mermaidMock = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(),
}))

vi.mock('mermaid', () => ({ default: mermaidMock }))

const webRoot = process.cwd()

beforeEach(() => {
  delete (window as unknown as { __sec4xss?: number }).__sec4xss
})

describe('SEC-4 Composer draft sanitization', () => {
  it('rebuilds restored draft HTML without executable nodes while keeping text, tokens and quote blocks', async () => {
    const token = createTokenElement({ type: 'mention', id: 'leader-1', label: '小周' })
    const malicious =
      `hello ${token.outerHTML}` +
      '<img src=x onerror="window.__sec4xss=1">' +
      '<script>window.__sec4xss=2</script>' +
      '<a href="javascript:alert(1)">bad link</a>' +
      '<div class="cos-chat-quote-block" data-quote-id="q1" data-node-id="n1" onclick="window.__sec4xss=3">' +
      '<span class="cos-chat-quote-text">引用原文</span><br>' +
      '<a href="/projects/p1/docs/prd.md#n1" data-quote-link="true">/projects/p1/docs/prd.md#n1</a>' +
      '</div>'

    const wrapper = mount(Composer, {
      props: { modelValue: malicious, onUpdate: vi.fn(), onSend: vi.fn(), allowImages: true },
      attachTo: document.body,
    })
    await flushPromises()

    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    expect(editor.querySelector('script')).toBeNull()
    expect(editor.querySelector('img')).toBeNull()
    expect(editor.querySelector('iframe')).toBeNull()
    expect(editor.querySelector('[onerror]')).toBeNull()
    expect(editor.querySelector('[onclick]')).toBeNull()
    expect(editor.querySelector('a[href^="javascript:"]')).toBeNull()
    expect(editor.innerHTML).not.toContain('javascript:')
    expect((window as unknown as { __sec4xss?: number }).__sec4xss).toBeUndefined()

    // Safe draft content survives: plain text, composer token, quote block/link.
    expect(editor.textContent).toContain('hello')
    const restoredToken = editor.querySelector<HTMLElement>('[data-testid="composer-candidate-token"]')
    expect(restoredToken).not.toBeNull()
    expect(restoredToken?.textContent?.trim()).toBe('@小周')
    expect(restoredToken?.dataset.tokenId).toBe('leader-1')
    const quote = editor.querySelector<HTMLElement>('.cos-chat-quote-block')
    expect(quote).not.toBeNull()
    expect(quote?.textContent).toContain('引用原文')
    expect(quote?.querySelector('a')?.getAttribute('href')).toBe('/projects/p1/docs/prd.md#n1')
    expect(quote?.querySelector('a')?.textContent).toBe('/projects/p1/docs/prd.md#n1')
    wrapper.unmount()
  })

  it('sanitizes a later modelValue update (draft switch / restore) too', async () => {
    const wrapper = mount(Composer, {
      props: { modelValue: 'clean', onUpdate: vi.fn(), onSend: vi.fn() },
      attachTo: document.body,
    })
    await wrapper.setProps({
      modelValue:
        '<iframe src="https://evil.example/"></iframe>' +
        '<p>更新后的文本</p>' +
        '<img src=x onerror="window.__sec4xss=4">',
    })
    await flushPromises()

    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    expect(editor.querySelector('iframe')).toBeNull()
    expect(editor.querySelector('img')).toBeNull()
    expect(editor.querySelector('[onerror]')).toBeNull()
    expect(editor.textContent).toContain('更新后的文本')
    expect((window as unknown as { __sec4xss?: number }).__sec4xss).toBeUndefined()
    wrapper.unmount()
  })

  it('renders reply/quote and reference labels as text (never HTML)', async () => {
    const wrapper = mount(Composer, {
      props: {
        modelValue: '',
        onUpdate: vi.fn(),
        onSend: vi.fn(),
        replyTo: {
          name: '<img src=x onerror="window.__sec4xss=5">',
          excerpt: '<script>window.__sec4xss=6</script>',
          onCancel: vi.fn(),
          label: '引用',
        },
        initialReference: {
          kind: 'knowledge',
          root: 'project',
          projectId: 'p1',
          path: 'a.md',
          label: '<img src=x onerror="window.__sec4xss=7">',
        },
      },
      attachTo: document.body,
    })
    await flushPromises()

    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.find('script').exists()).toBe(false)
    expect(wrapper.get('.composer-reply-quote').text()).toContain('<script>window.__sec4xss=6</script>')
    expect(wrapper.get('[data-testid="composer-reference-label"]').text()).toContain(
      '<img src=x onerror="window.__sec4xss=7">',
    )
    expect((window as unknown as { __sec4xss?: number }).__sec4xss).toBeUndefined()
    wrapper.unmount()
  })

  it('still sends plain text and reference payloads after restoring a malicious draft', async () => {
    const token = createTokenElement({ type: 'skill', id: 'review', label: 'review' })
    const onSend = vi.fn(async () => null)
    const wrapper = mount(Composer, {
      props: {
        modelValue: `run ${token.outerHTML}<img src=x onerror="window.__sec4xss=8">`,
        onUpdate: vi.fn(),
        onSend,
      },
      attachTo: document.body,
    })
    await flushPromises()
    const editor = wrapper.get('[data-testid="chat-composer"]').element as HTMLElement
    Object.defineProperty(editor, 'innerText', { configurable: true, get: () => 'run skill: review' })
    await wrapper.get('[data-testid="chat-composer"]').trigger('input')
    await wrapper.get('[data-testid="chat-send"]').trigger('click')
    await flushPromises()

    expect(onSend).toHaveBeenCalledTimes(1)
    const payload = onSend.mock.calls[0]![0] as ComposerPayload
    expect(payload.text).toBe('run skill: review')
    expect(payload.tokens).toEqual([{ type: 'skill', id: 'review', label: 'review' }])
    expect(payload.html).not.toContain('<img')
    expect(payload.html).not.toContain('onerror')
    wrapper.unmount()
  })
})

describe('SEC-4 Markdown rendering', () => {
  it('escapes raw HTML and drops javascript links in MarkdownView', async () => {
    const wrapper = mount(MarkdownView, {
      props: {
        source:
          '**安全** <img src=x onerror="window.__sec4xss=9">\n\n[bad](javascript:alert(1))',
      },
    })
    await flushPromises()
    expect(wrapper.find('strong').text()).toBe('安全')
    expect(wrapper.find('script').exists()).toBe(false)
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.find('[onerror]').exists()).toBe(false)
    expect(wrapper.find('a[href^="javascript:"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('<img src=x onerror="window.__sec4xss=9">')
    expect((window as unknown as { __sec4xss?: number }).__sec4xss).toBeUndefined()
  })
})

describe('SEC-4 mermaid SVG sanitization', () => {
  function rootWithMermaid(): HTMLElement {
    const root = document.createElement('div')
    root.innerHTML = renderMarkdown('```mermaid\nflowchart LR\n  A --> B\n```')
    return root
  }

  it('strips scripts, event handlers, foreignObject, external images and javascript URLs', async () => {
    const maliciousSvg = [
      '<svg xmlns="http://www.w3.org/2000/svg" data-testid="diagram" onload="window.__sec4xss=10" viewBox="0 0 100 40">',
      '<script>window.__sec4xss=11</script>',
      '<style>@import url(https://evil.example/x.css)</style>',
      '<a href="javascript:alert(1)"><text>bad link</text></a>',
      '<foreignObject><iframe src="https://evil.example/"></iframe></foreignObject>',
      '<image href="https://evil.example/x.png"></image>',
      '<g class="node" onclick="window.__sec4xss=12">',
      '<rect x="0" y="0" width="100" height="40" fill="url(javascript:alert(2))" stroke="var(--nb)"/>',
      '<path d="M0 0L10 10" onmouseover="window.__sec4xss=13"/>',
      '<text x="50" y="20" text-anchor="middle" style="fill:var(--nt)"><tspan>Safe label</tspan></text>',
      '</g></svg>',
    ].join('')
    mermaidMock.render.mockResolvedValueOnce({ svg: maliciousSvg })

    const root = rootWithMermaid()
    await enhanceMarkdown(root)

    const diagram = root.querySelector<HTMLElement>('.md-mermaid-diagram')
    expect(diagram).not.toBeNull()
    const svg = diagram?.querySelector('svg')
    expect(svg).not.toBeNull()
    expect(svg?.getAttribute('data-testid')).toBe('diagram')
    expect(svg?.getAttribute('viewBox')).toBe('0 0 100 40')
    expect(diagram?.querySelector('g.node')).not.toBeNull()
    expect(diagram?.querySelector('rect')).not.toBeNull()
    expect(diagram?.querySelector('path')).not.toBeNull()
    expect(diagram?.querySelector('text')?.textContent).toContain('Safe label')
    expect(diagram?.querySelector('rect')?.getAttribute('stroke')).toBe('var(--nb)')
    expect(diagram?.querySelector('text')?.getAttribute('style')).toBe('fill:var(--nt)')

    for (const selector of ['script', 'style', 'a', 'foreignObject', 'iframe', 'image']) {
      expect(diagram?.querySelector(selector), selector).toBeNull()
    }
    for (const attr of ['onload', 'onclick', 'onmouseover', 'onerror']) {
      expect(diagram?.querySelector(`[${attr}]`), attr).toBeNull()
    }
    expect(diagram?.innerHTML).not.toContain('javascript:')
    expect(diagram?.innerHTML).not.toContain('evil.example')
    expect((window as unknown as { __sec4xss?: number }).__sec4xss).toBeUndefined()
  })

  it('keeps normal mermaid SVG structure, markers and styles', async () => {
    const safeSvg = [
      '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 40" width="100%" role="img" style="max-width:120px">',
      '<defs><marker id="arrow" markerWidth="6" markerHeight="6" refX="5" refY="3" orient="auto">',
      '<path d="M0,0 L6,3 L0,6 Z"/></marker></defs>',
      '<g class="nodes"><rect x="0" y="0" width="60" height="40" fill="var(--mb)" stroke="var(--nb)"/>',
      '<text x="30" y="24" text-anchor="middle"><tspan>节点</tspan></text></g>',
      '<path d="M60 20 L110 20" marker-end="url(#arrow)"/>',
      '</svg>',
    ].join('')
    mermaidMock.render.mockResolvedValueOnce({ svg: safeSvg })

    const root = rootWithMermaid()
    await enhanceMarkdown(root)

    const svg = root.querySelector('.md-mermaid-diagram svg')
    expect(svg).not.toBeNull()
    expect(root.querySelector('pre.md-mermaid')).toBeNull()
    expect(root.querySelector('.md-mermaid-diagram marker#arrow')).not.toBeNull()
    expect(root.querySelector('.md-mermaid-diagram path[marker-end]')?.getAttribute('marker-end')).toBe('url(#arrow)')
    expect(root.querySelector('.md-mermaid-diagram text')?.textContent).toBe('节点')
  })
})

describe('SEC-4 CSP compatibility of static shells', () => {
  it('keeps index.html and offline.html free of inline scripts/handlers for script-src self', () => {
    const index = fs.readFileSync(path.join(webRoot, 'index.html'), 'utf8')
    const offline = fs.readFileSync(path.join(webRoot, 'public/offline.html'), 'utf8')
    const inlineScript = /<script(?![^>]*\bsrc=)[^>]*>/i
    const inlineHandler = /\son[a-z]+\s*=/i

    expect(index).not.toMatch(inlineScript)
    expect(offline).not.toMatch(inlineScript)
    expect(index).not.toMatch(inlineHandler)
    expect(offline).not.toMatch(inlineHandler)
    expect(index).toContain('src="/theme-boot.js"')
    expect(offline).toContain('src="/offline.js"')
    expect(fs.existsSync(path.join(webRoot, 'public/theme-boot.js'))).toBe(true)
    expect(fs.existsSync(path.join(webRoot, 'public/offline.js'))).toBe(true)
  })

  it('precaches the offline script with the offline page', () => {
    const sw = fs.readFileSync(path.join(webRoot, 'public/sw.js'), 'utf8')
    expect(sw).toContain("'/offline.js'")
  })
})
