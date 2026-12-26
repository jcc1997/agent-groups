import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import MessageBubble from '../../src/components/ui/MessageBubble.vue'
import { renderInlineMarkdown } from '../../src/lib/markdown'

function parse(html: string): Document {
  return new DOMParser().parseFromString(html, 'text/html')
}

describe('renderInlineMarkdown (message card titles)', () => {
  it('renders bold, italic, inline code and whitelisted links without block wrappers', () => {
    const html = renderInlineMarkdown(
      '修复 **卡片标题** 的 `code` *斜体* [文档](https://example.com/docs) [邮件](mailto:a@b.c) [锚点](#top) [房间](/rooms/1)',
    )
    expect(html).toContain('<strong>卡片标题</strong>')
    expect(html).toContain('<code>code</code>')
    expect(html).toContain('<em>斜体</em>')
    expect(html).toContain(
      '<a href="https://example.com/docs" target="_blank" rel="noopener noreferrer">文档</a>',
    )
    expect(html).toContain('href="mailto:a@b.c"')
    expect(html).toContain('href="#top"')
    expect(html).toContain('href="/rooms/1"')
    expect(html).not.toMatch(/<(p|h[1-6]|ul|ol|li|blockquote|pre|table|hr)\b/)
  })

  it('keeps block Markdown literal so a card title never breaks into blocks', () => {
    const source = '# 标题\n- 列表项\n1. 有序项\n> 引用\n| a | b |\n| --- | --- |\n```js\nconst x = 1\n```'
    const html = renderInlineMarkdown(source)
    expect(html).not.toMatch(/<(p|h[1-6]|ul|ol|li|blockquote|pre|table|hr)\b/)
    const doc = parse(html)
    expect(doc.body.textContent).toContain('# 标题')
    expect(doc.body.textContent).toContain('- 列表项')
    expect(doc.body.textContent).toContain('1. 有序项')
    expect(doc.body.textContent).toContain('> 引用')
    expect(doc.body.textContent).toContain('| a | b |')
    // Triple-backtick fences stay inline code; no <pre> block is created.
    expect(doc.body.querySelector('pre')).toBeNull()
    expect(doc.body.querySelector('code')?.textContent).toContain('const x = 1')
  })

  it('keeps legacy plain-text titles unchanged', () => {
    expect(renderInlineMarkdown('验收：登录页修复')).toBe('验收：登录页修复')
    expect(renderInlineMarkdown('')).toBe('')
    expect(renderInlineMarkdown(null)).toBe('')
    expect(renderInlineMarkdown(undefined)).toBe('')
  })

  it('escapes HTML/script payloads before applying emphasis', () => {
    const html = renderInlineMarkdown(
      '**<script>alert(1)</script>** <img src=x onerror="alert(2)"> <b onclick="alert(3)">x</b>',
    )
    expect(html).toContain('&lt;script&gt;')
    expect(html).toContain('&lt;img')
    const doc = parse(html)
    expect(doc.querySelector('script')).toBeNull()
    expect(doc.querySelector('img')).toBeNull()
    expect(doc.querySelector('b')).toBeNull()
    expect(doc.querySelector('[onerror]')).toBeNull()
    expect(doc.querySelector('[onclick]')).toBeNull()
    expect(doc.querySelector('strong')?.textContent).toContain('<script>alert(1)</script>')
  })

  it('drops dangerous link targets instead of rendering anchors', () => {
    for (const source of [
      '[x](javascript:alert(1))',
      '[x](JavaScript:alert)',
      '[x](data:text/html;base64,PHNjcmlwdD4=)',
      '[x](vbscript:msgbox)',
      '[x](//evil.example)',
    ]) {
      const html = renderInlineMarkdown(source)
      expect(html, source).not.toContain('<a')
      expect(parse(html).querySelector('a'), source).toBeNull()
    }
  })

  it('does not let a link target inject attributes', () => {
    const doc = parse(renderInlineMarkdown('[x](https://example.com/"onmouseover="alert(1))'))
    const anchor = doc.querySelector('a')
    expect(anchor).not.toBeNull()
    expect(anchor?.getAttribute('onmouseover')).toBeNull()
    expect(anchor?.getAttribute('href')?.startsWith('https://example.com/')).toBe(true)
  })

  it('keeps Markdown syntax inside inline code literal', () => {
    const html = renderInlineMarkdown('`**not bold** [x](https://example.com)`')
    const doc = parse(html)
    expect(doc.querySelector('strong')).toBeNull()
    expect(doc.querySelector('a')).toBeNull()
    expect(doc.querySelector('code')?.textContent).toBe('**not bold** [x](https://example.com)')
  })
})

describe('message content card interaction', () => {
  it('keeps request body clicks inert while hover reply and thread summary work', async () => {
    const onReply = vi.fn()
    const onOpenThread = vi.fn()
    const wrapper = mount(MessageBubble, {
      props: {
        messageId: 'msg_req',
        name: 'Leader',
        text: '',
        content: [
          {
            type: 'request',
            kind: 'handback',
            url: '/projects/p1/issues/issue-1',
            body: '**加粗** `code` [锚点](#docs)',
          },
        ],
        requests: [
          { status: 'pending', pendingWith: { id: 'leader-1', name: 'Leader', role: 'leader' } },
        ],
        replies: [{ id: 'reply_1', name: 'Leader', text: '回复' }],
        threadEnabled: true,
        onReply,
        onOpenThread,
      },
    })
    const article = wrapper.get('article.msg')

    await wrapper.get('[data-testid="request-body"]').trigger('click')
    expect(onReply).not.toHaveBeenCalled()
    expect(onOpenThread).not.toHaveBeenCalled()
    expect(article.classes()).not.toContain('thread-open')

    const link = wrapper.find('[data-testid="request-body"] a')
    if (link.exists()) {
      await link.trigger('click')
      expect(onReply).not.toHaveBeenCalled()
      expect(onOpenThread).not.toHaveBeenCalled()
    }

    // The summary row and hover reply affordance are the thread entry points.
    await wrapper.get('[data-testid="message-reply"]').trigger('click')
    expect(onReply).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="thread-summary"]').trigger('click')
    expect(onOpenThread).toHaveBeenCalledTimes(1)
  })
})
