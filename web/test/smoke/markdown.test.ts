import { afterEach, describe, expect, it, vi } from 'vitest'
import { enhanceMarkdown } from '../../src/lib/enhanceMarkdown'
import { escapeHtml, markdownExcerpt, renderMarkdown } from '../../src/lib/markdown'

const mermaidMock = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(),
}))

vi.mock('mermaid', () => ({ default: mermaidMock }))

/** Parses rendered HTML so safety assertions look at real elements/attributes. */
function parse(html: string): Document {
  return new DOMParser().parseFromString(html, 'text/html')
}

function tick(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0))
}

function setClipboard(writeText?: (text: string) => Promise<void>): void {
  Object.defineProperty(window.navigator, 'clipboard', {
    configurable: true,
    value: writeText ? { writeText } : undefined,
  })
}

afterEach(() => {
  delete (window.navigator as unknown as { clipboard?: unknown }).clipboard
  delete (document as unknown as { execCommand?: unknown }).execCommand
})

describe('renderMarkdown (chat message body)', () => {
  it('keeps single line breaks inside a paragraph', () => {
    expect(renderMarkdown('第一行\n第二行')).toBe('<p>第一行<br>\n第二行</p>\n')
  })

  it('normalizes CRLF and CR line endings', () => {
    expect(renderMarkdown('a\r\nb\rc')).toBe('<p>a<br>\nb<br>\nc</p>\n')
  })

  it('renders bold, italic and inline code', () => {
    expect(renderMarkdown('**粗体** *斜体* `code`')).toBe(
      '<p><strong>粗体</strong> <em>斜体</em> <code>code</code></p>\n',
    )
  })

  it('renders unordered and ordered lists', () => {
    expect(renderMarkdown('- 一\n- 二')).toBe('<ul>\n<li>一</li>\n<li>二</li>\n</ul>\n')
    expect(renderMarkdown('1. 一\n2. 二')).toBe('<ol>\n<li>一</li>\n<li>二</li>\n</ol>\n')
  })

  it('indents nested lists and keeps ordered numbering inside them', () => {
    const doc = parse(renderMarkdown('- a\n  - b\n    1. c\n    2. d\n- e'))
    const outer = doc.querySelector('ul')
    expect(outer).not.toBeNull()
    expect(outer!.children).toHaveLength(2)
    const nested = outer!.querySelector('li > ul')
    expect(nested).not.toBeNull()
    const ordered = nested!.querySelector('li > ol')
    expect(ordered).not.toBeNull()
    expect(Array.from(ordered!.querySelectorAll(':scope > li')).map((item) => item.textContent)).toEqual([
      'c',
      'd',
    ])
  })

  it('renders task lists as read-only checkboxes', () => {
    const doc = parse(renderMarkdown('- [x] done\n- [ ] todo'))
    const boxes = Array.from(doc.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))
    expect(boxes).toHaveLength(2)
    for (const box of boxes) {
      expect(box.disabled).toBe(true)
      expect(box.hasAttribute('disabled')).toBe(true)
    }
    expect(boxes[0]!.hasAttribute('checked')).toBe(true)
    expect(boxes[1]!.hasAttribute('checked')).toBe(false)
    expect(doc.body.textContent).toContain('done')
    expect(doc.body.textContent).toContain('todo')
    expect(doc.body.textContent).not.toContain('[x]')
  })

  it('renders fenced code blocks verbatim with a normalized language name', () => {
    expect(renderMarkdown('```js\nconst x = 1\nif (x < 2) {}\n```')).toBe(
      '<pre data-lang="javascript"><code class="language-javascript">const x = 1\nif (x &lt; 2) {}\n</code></pre>\n',
    )
    const plain = parse(renderMarkdown('```\nplain code\n```'))
    const code = plain.querySelector('pre code')
    expect(code?.textContent).toBe('plain code\n')
    expect(code?.getAttribute('class')).toBeNull()
    expect(plain.querySelector('pre')?.hasAttribute('data-lang')).toBe(false)
  })

  it('normalizes common fence language aliases', () => {
    const cases: Array<[string, string]> = [
      ['ts', 'typescript'],
      ['TS', 'typescript'],
      ['js', 'javascript'],
      ['py', 'python'],
      ['sh', 'bash'],
      ['yml', 'yaml'],
      ['md', 'markdown'],
      ['go', 'go'],
      ['bash', 'bash'],
    ]
    for (const [raw, canonical] of cases) {
      const doc = parse(renderMarkdown(`\`\`\`${raw}\ncode\n\`\`\``))
      const pre = doc.querySelector('pre')
      expect(pre?.getAttribute('data-lang'), raw).toBe(canonical)
      expect(pre?.querySelector('code')?.getAttribute('class'), raw).toBe(`language-${canonical}`)
    }
  })

  it('drops an unsafe fence language token instead of rendering it', () => {
    const doc = parse(renderMarkdown('```<script>alert(1)</script>\ncode\n```'))
    const pre = doc.querySelector('pre')
    expect(pre?.hasAttribute('data-lang')).toBe(false)
    expect(pre?.querySelector('code')?.getAttribute('class')).toBeNull()
    expect(pre?.querySelector('script')).toBeNull()
  })

  it('renders an unclosed fence as a code block', () => {
    expect(renderMarkdown('```\nopen')).toBe('<pre><code>open</code></pre>\n')
  })

  it('renders blockquotes and headings', () => {
    expect(renderMarkdown('> 引用一句')).toBe('<blockquote>\n<p>引用一句</p>\n</blockquote>\n')
    expect(renderMarkdown('## 标题')).toBe('<h2>标题</h2>\n')
  })

  it('merges consecutive blockquote lines into one blockquote', () => {
    const doc = parse(renderMarkdown('> 第一行\n> 第二行'))
    const quotes = doc.querySelectorAll('blockquote')
    expect(quotes).toHaveLength(1)
    expect(quotes[0]!.textContent).toContain('第一行')
    expect(quotes[0]!.textContent).toContain('第二行')
  })

  it('renders strikethrough as <del>', () => {
    expect(renderMarkdown('~~删掉~~')).toBe('<p><del>删掉</del></p>\n')
  })

  it('linkifies bare URLs with safe target/rel attributes', () => {
    const html = renderMarkdown('看 https://example.com/a 以及 http://example.org/b')
    const doc = parse(html)
    const anchors = Array.from(doc.querySelectorAll('a'))
    expect(anchors.map((anchor) => anchor.getAttribute('href'))).toEqual([
      'https://example.com/a',
      'http://example.org/b',
    ])
    for (const anchor of anchors) {
      expect(anchor.getAttribute('target')).toBe('_blank')
      expect(anchor.getAttribute('rel')).toBe('noopener noreferrer')
    }
  })

  it('leaves dangerous bare URLs as text', () => {
    const doc = parse(renderMarkdown('javascript:alert(1) data:text/html,hi'))
    expect(doc.querySelector('a')).toBeNull()
  })

  it('renders GFM pipe tables with header, body and alignment', () => {
    const html = renderMarkdown(
      [
        '| 指标 | 状态 | 备注 |',
        '| --- | :---: | ---: |',
        '| 通过 | **232** | `0 失败` |',
        '| 跳过 | 0 | 无 |',
      ].join('\n'),
    )
    expect(html).toContain('<div class="md-table"><table>')
    const doc = parse(html)
    const wrapper = doc.querySelector('div.md-table')
    expect(wrapper?.querySelector('table')).not.toBeNull()
    expect(wrapper?.querySelectorAll('thead th')).toHaveLength(3)
    expect(wrapper?.querySelector('th')?.textContent).toBe('指标')
    expect(wrapper?.querySelector('th.md-align-center')?.textContent).toBe('状态')
    expect(wrapper?.querySelector('th.md-align-right')?.textContent).toBe('备注')
    expect(wrapper?.querySelectorAll('tbody tr')).toHaveLength(2)
    const firstRow = wrapper!.querySelector('tbody tr')!
    expect(firstRow.querySelector('td:nth-child(2)')?.className).toBe('md-align-center')
    expect(firstRow.querySelector('td:nth-child(2)')?.innerHTML).toBe('<strong>232</strong>')
    expect(firstRow.querySelector('td:nth-child(3)')?.className).toBe('md-align-right')
    expect(firstRow.querySelector('td:nth-child(3)')?.innerHTML).toBe('<code>0 失败</code>')
  })

  it('pads short table rows to the header width and stops at a non-row line', () => {
    const html = renderMarkdown('| a | b |\n| - | - |\n| 1 |\n\nafter')
    expect(html).toContain('<td>1</td>\n<td></td>')
    expect(html).toContain('<p>after</p>')
  })

  it('keeps escaped pipes inside a table cell', () => {
    const doc = parse(renderMarkdown('| a | b |\n| - | - |\n| x \\| y | z |'))
    const cells = Array.from(doc.querySelectorAll('tbody td')).map((cell) => cell.textContent)
    expect(cells).toEqual(['x | y', 'z'])
  })

  it('keeps a pipe inside a table cell inline code span', () => {
    const doc = parse(renderMarkdown('| a | b |\n| - | - |\n| `x | y` | z |'))
    const cells = Array.from(doc.querySelectorAll('tbody td'))
    expect(cells).toHaveLength(2)
    expect(cells[0]!.innerHTML).toBe('<code>x | y</code>')
    expect(cells[1]!.textContent).toBe('z')
  })

  it('escapes HTML inside table cells', () => {
    const html = renderMarkdown('| <script>alert(1)</script> |\n| --- |')
    expect(html).toContain('&lt;script&gt;')
    expect(parse(html).querySelector('script')).toBeNull()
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
      '[x](ftp://example.com/a)',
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
    expect(renderMarkdown('`**not bold**`')).toBe('<p><code>**not bold**</code></p>\n')
  })

  it('marks mermaid fences with a stable class and keeps them as code initially', () => {
    const html = renderMarkdown('```mermaid\nflowchart LR\n  A --> B\n```')
    expect(html).toContain('<pre class="md-code md-mermaid" data-lang="mermaid">')
    expect(html).toContain('<code class="language-mermaid">flowchart LR\n  A --&gt; B\n</code>')
    const doc = parse(html)
    const pre = doc.querySelector('pre.md-mermaid')
    expect(pre).not.toBeNull()
    expect(pre?.getAttribute('data-lang')).toBe('mermaid')
    expect(pre?.querySelector('code.language-mermaid')?.textContent).toContain('flowchart LR')
    expect(doc.querySelector('svg')).toBeNull()
  })

  it('escapes the five HTML-significant characters', () => {
    expect(escapeHtml(`<&>"'`)).toBe('&lt;&amp;&gt;&quot;&#39;')
  })

  it('flattens markdown for one-line excerpts', () => {
    expect(markdownExcerpt('## 标题\n**粗** `代码`')).toBe('标题 粗 代码')
  })

  it('marks non-navigable mention targets inert while keeping their @ text', () => {
    const html = renderMarkdown('找 @阿牛 和 @小周', {
      mentions: [
        { name: '阿牛', agentId: 'niuma-1', navigable: false },
        { name: '小周', agentId: 'leader-1', navigable: true },
      ],
    })
    const doc = parse(html)
    const chips = [...doc.querySelectorAll<HTMLButtonElement>('[data-testid="mention-chip"]')]
    expect(chips.map((chip) => chip.textContent)).toEqual(['@阿牛', '@小周'])
    expect(chips[0]?.getAttribute('data-agent-id')).toBe('niuma-1')
    expect(chips[0]?.getAttribute('data-navigable')).toBe('false')
    expect(chips[0]?.getAttribute('aria-disabled')).toBe('true')
    expect(chips[1]?.getAttribute('data-agent-id')).toBe('leader-1')
    expect(chips[1]?.getAttribute('data-navigable')).toBe('true')
    expect(chips[1]?.getAttribute('aria-disabled')).toBeNull()
  })
})

describe('enhanceMarkdown', () => {
  function rootWith(source: string): HTMLElement {
    const root = document.createElement('div')
    root.innerHTML = renderMarkdown(source)
    return root
  }

  it('adds a copy button to code blocks that copies the code text', async () => {
    const root = rootWith('```js\nconst x = 1\n```')
    const writeText = vi.fn().mockResolvedValue(undefined)
    setClipboard(writeText)
    await enhanceMarkdown(root)

    const button = root.querySelector<HTMLButtonElement>('pre button.md-copy-btn')
    expect(button).not.toBeNull()
    expect(button!.type).toBe('button')
    expect(button!.getAttribute('aria-label')).toBeTruthy()
    const codeText = root.querySelector('code')!.textContent
    expect(codeText).toContain('const x = 1')

    button!.click()
    await tick()
    expect(writeText).toHaveBeenCalledTimes(1)
    expect(writeText).toHaveBeenCalledWith(codeText)
    expect(button!.textContent).toBe('已复制')
  })

  it('adds a non-interactive language label beside the copy button', async () => {
    const root = rootWith('```ts\nconst x = 1\n```')
    await enhanceMarkdown(root)
    const pre = root.querySelector('pre')!
    const tools = pre.querySelector('.md-code-tools')
    expect(tools).not.toBeNull()
    const label = tools!.querySelector('.md-code-lang')
    expect(label?.tagName).toBe('SPAN')
    expect(label?.textContent).toBe('typescript')
    expect(label?.hasAttribute('tabindex')).toBe(false)
    expect(label?.hasAttribute('role')).toBe(false)
    const button = tools!.querySelector('button.md-copy-btn')
    expect(button).not.toBeNull()
    expect(button!.getAttribute('aria-label')).toBe('复制代码')
    expect(Array.from(tools!.children)).toEqual([label, button])
  })

  it('shows only the copy button when a fence has no language', async () => {
    const root = rootWith('```\nplain\n```')
    await enhanceMarkdown(root)
    expect(root.querySelector('.md-code-lang')).toBeNull()
    expect(root.querySelectorAll('.md-code-tools')).toHaveLength(1)
    expect(root.querySelectorAll('button.md-copy-btn')).toHaveLength(1)
  })

  it('does not duplicate the language label or toolbar when called repeatedly', async () => {
    const root = rootWith('```ts\nfirst\n```\n\n```go\nsecond\n```')
    await enhanceMarkdown(root)
    await enhanceMarkdown(root)
    expect(root.querySelectorAll('.md-code-tools')).toHaveLength(2)
    expect(root.querySelectorAll('.md-code-lang')).toHaveLength(2)
    expect(root.querySelectorAll('button.md-copy-btn')).toHaveLength(2)
    expect(Array.from(root.querySelectorAll('.md-code-lang')).map((label) => label.textContent)).toEqual([
      'typescript',
      'go',
    ])
  })

  it('does not add duplicate copy buttons when called repeatedly', async () => {
    const root = rootWith('```\nfirst\n```\n\n```\nsecond\n```')
    await enhanceMarkdown(root)
    await enhanceMarkdown(root)
    expect(root.querySelectorAll('pre')).toHaveLength(2)
    expect(root.querySelectorAll('pre .md-copy-btn')).toHaveLength(2)
  })

  it('falls back to execCommand when the clipboard is unavailable and stays silent on failure', async () => {
    const root = rootWith('```\ncopy me\n```')
    setClipboard(undefined)
    const execCommand = vi.fn().mockReturnValue(true)
    Object.defineProperty(document, 'execCommand', { configurable: true, value: execCommand })
    await enhanceMarkdown(root)
    root.querySelector<HTMLButtonElement>('button.md-copy-btn')!.click()
    await tick()
    expect(execCommand).toHaveBeenCalledWith('copy')

    // Rejection from the Clipboard API with no execCommand must not throw.
    const failing = rootWith('```\ncopy me too\n```')
    setClipboard(vi.fn().mockRejectedValue(new Error('denied')))
    delete (document as unknown as { execCommand?: unknown }).execCommand
    await enhanceMarkdown(failing)
    failing.querySelector<HTMLButtonElement>('button.md-copy-btn')!.click()
    await tick()
    expect(failing.querySelector('button.md-copy-btn')?.textContent).toBe('复制')
  })

  it('replaces a mermaid block with its rendered SVG', async () => {
    mermaidMock.render.mockResolvedValueOnce({ svg: '<svg data-testid="diagram"></svg>' })
    const root = rootWith('```mermaid\nflowchart LR\n  A --> B\n```')
    await enhanceMarkdown(root)
    expect(mermaidMock.initialize).toHaveBeenCalledWith(
      expect.objectContaining({ startOnLoad: false, securityLevel: 'strict' }),
    )
    expect(mermaidMock.render).toHaveBeenCalledWith(
      expect.any(String),
      expect.stringContaining('flowchart LR'),
    )
    expect(root.querySelector('pre.md-mermaid')).toBeNull()
    const diagram = root.querySelector('.md-mermaid-diagram')
    expect(diagram).not.toBeNull()
    expect(diagram?.querySelector('svg')).not.toBeNull()
    // The fallback label only belongs to the pre-render code block.
    expect(root.querySelector('.md-code-lang')).toBeNull()
  })

  it('keeps mermaid source when rendering fails without affecting other blocks', async () => {
    mermaidMock.render.mockRejectedValueOnce(new Error('Parse error'))
    const root = rootWith('```mermaid\ninvalid diagram\n```\n\n```js\nconst x = 1\n```')
    await expect(enhanceMarkdown(root)).resolves.toBeUndefined()
    const mermaid = root.querySelector('pre.md-mermaid')
    expect(mermaid).not.toBeNull()
    expect(mermaid!.classList.contains('md-mermaid-fallback')).toBe(true)
    expect(mermaid!.querySelector('code.language-mermaid')?.textContent).toContain('invalid diagram')
    expect(mermaid!.querySelector('.md-code-lang')?.textContent).toBe('mermaid')
    expect(root.querySelector('.md-mermaid-diagram')).toBeNull()
    expect(root.querySelectorAll('.md-copy-btn')).toHaveLength(2)

    await expect(enhanceMarkdown(root)).resolves.toBeUndefined()
    expect(mermaidMock.render).toHaveBeenCalledTimes(1)
  })
})
