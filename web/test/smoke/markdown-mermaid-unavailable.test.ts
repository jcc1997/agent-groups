import { describe, expect, it, vi } from 'vitest'
import { enhanceMarkdown } from '../../src/lib/enhanceMarkdown'
import { renderMarkdown } from '../../src/lib/markdown'

// Simulates the mermaid chunk being unavailable (e.g. offline / load error).
vi.mock('mermaid', () => {
  throw new Error('mermaid chunk failed to load')
})

describe('enhanceMarkdown mermaid load failure', () => {
  it('keeps the mermaid code block when the library cannot load', async () => {
    const root = document.createElement('div')
    root.innerHTML = renderMarkdown('```mermaid\nflowchart LR\n  A --> B\n```')
    await expect(enhanceMarkdown(root)).resolves.toBeUndefined()

    const pre = root.querySelector('pre.md-mermaid')
    expect(pre).not.toBeNull()
    expect(pre!.classList.contains('md-mermaid-fallback')).toBe(true)
    expect(pre!.querySelector('code.language-mermaid')?.textContent).toContain('flowchart LR')
    expect(root.querySelector('.md-mermaid-diagram')).toBeNull()
    expect(root.querySelector('.md-copy-btn')).not.toBeNull()
    expect(pre!.querySelector('.md-code-lang')?.textContent).toBe('mermaid')

    // A repeat call must not throw or clear the fallback code.
    await expect(enhanceMarkdown(root)).resolves.toBeUndefined()
    expect(root.querySelector('pre.md-mermaid')).not.toBeNull()
  })
})
