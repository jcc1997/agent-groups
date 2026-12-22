import { describe, expect, it } from 'vitest'
import { escapeHtml, markdownExcerpt, renderMarkdown } from '../../src/lib/markdown'

/** Parses rendered HTML so safety assertions look at real elements/attributes. */
function parse(html: string): Document {
  return new DOMParser().parseFromString(html, 'text/html')
}

describe('renderMarkdown (chat message body)', () => {
  it('keeps single line breaks inside a paragraph', () => {
    expect(renderMarkdown('第一行\n第二行')).toBe('<p>第一行<br>第二行</p>')
  })

  it('normalizes CRLF and CR line endings', () => {
    expect(renderMarkdown('a\r\nb\rc')).toBe('<p>a<br>b<br>c</p>')
  })

  it('renders bold, italic and inline code', () => {
    expect(renderMarkdown('**粗体** *斜体* `code`')).toBe(
      '<p><strong>粗体</strong> <em>斜体</em> <code>code</code></p>',
    )
  })

  it('renders unordered and ordered lists', () => {
    expect(renderMarkdown('- 一\n- 二')).toBe('<ul><li>一</li><li>二</li></ul>')
    expect(renderMarkdown('1. 一\n2. 二')).toBe('<ol><li>一</li><li>二</li></ol>')
  })

  it('renders fenced code blocks verbatim (and escapes their content)', () => {
    expect(renderMarkdown('```js\nconst x = 1\nif (x < 2) {}\n```')).toBe(
      '<pre><code>const x = 1\nif (x &lt; 2) {}</code></pre>',
    )
    // An unclosed fence still renders the collected lines as code.
    expect(renderMarkdown('```\nopen')).toBe('<pre><code>open</code></pre>')
  })

  it('renders blockquotes and headings', () => {
    expect(renderMarkdown('> 引用一句')).toBe('<blockquote>引用一句</blockquote>')
    expect(renderMarkdown('## 标题')).toBe('<h2>标题</h2>')
  })

  it('renders http(s), mailto, anchor and root-relative links', () => {
    const html = renderMarkdown(
      '[web](https://example.com/a) [mail](mailto:a@b.c) [top](#x) [room](/rooms/1)',
    )
    expect(html).toContain('<a href="https://example.com/a" target="_blank" rel="noopener noreferrer">web</a>')
    expect(html).toContain('<a href="mailto:a@b.c" target="_blank" rel="noopener noreferrer">mail</a>')
    expect(html).toContain('<a href="#x" target="_blank" rel="noopener noreferrer">top</a>')
    expect(html).toContain('<a href="/rooms/1" target="_blank" rel="noopener noreferrer">room</a>')
  })

  it('drops dangerous link targets instead of rendering an anchor', () => {
    for (const source of [
      '[x](javascript:alert(1))',
      '[x](JavaScript:alert)',
      '[x](data:text/html;base64,PHNjcmlwdD4=)',
      '[x](vbscript:msgbox)',
      '[x](//evil.example)',
    ]) {
      const html = renderMarkdown(source)
      expect(html, source).not.toContain('<a')
      const doc = parse(html)
      expect(doc.querySelector('a'), source).toBeNull()
    }
  })

  it('escapes HTML and script payloads', () => {
    const html = renderMarkdown('<script>alert(1)</script>\n<img src=x onerror=alert(1)>')
    expect(html).toContain('&lt;script&gt;')
    expect(html).toContain('&lt;img')
    const doc = parse(html)
    expect(doc.querySelector('script')).toBeNull()
    expect(doc.querySelector('img')).toBeNull()
    expect(doc.querySelector('[onerror]')).toBeNull()
  })

  it('does not let a link target inject attributes', () => {
    const html = renderMarkdown('[x](https://example.com/"onmouseover="alert(1))')
    const doc = parse(html)
    const anchor = doc.querySelector('a')
    expect(anchor).not.toBeNull()
    expect(anchor?.getAttribute('onmouseover')).toBeNull()
    expect(anchor?.getAttribute('href')?.startsWith('https://example.com/')).toBe(true)
  })

  it('keeps script-looking text inside emphasis escaped', () => {
    const html = renderMarkdown('**<script>alert(1)</script>**')
    expect(html).toContain('<strong>')
    const doc = parse(html)
    expect(doc.querySelector('script')).toBeNull()
  })

  it('keeps markdown syntax inside inline code literal', () => {
    expect(renderMarkdown('`**not bold**`')).toBe('<p><code>**not bold**</code></p>')
  })

  it('escapes the five HTML-significant characters', () => {
    expect(escapeHtml(`<&>"'`)).toBe('&lt;&amp;&gt;&quot;&#39;')
  })

  it('flattens markdown for one-line excerpts', () => {
    expect(markdownExcerpt('## 标题\n**粗** `代码`')).toBe('标题 粗 代码')
  })
})
