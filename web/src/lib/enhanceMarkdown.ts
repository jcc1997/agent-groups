/**
 * Progressive enhancement for rendered Markdown (shared by `MarkdownView`).
 *
 * - Every `<pre>` code block gets a copy button that copies the `<code>` text
 *   (Clipboard API, `execCommand('copy')` fallback, silent on failure). Blocks
 *   rendered with a `data-lang` also get a non-interactive language label next
 *   to the button inside a shared `.md-code-tools` toolbar.
 * - `pre.md-mermaid` blocks are rendered to SVG with lazily imported mermaid
 *   (kept out of the main bundle) and passed through the SVG whitelist in
 *   `sanitizeSvg.ts` before insertion. On any failure — load error, syntax
 *   error, sanitizer rejection, missing browser APIs — the original code block
 *   stays visible and is marked `.md-mermaid-fallback`; other blocks and the
 *   page are unaffected.
 *
 * All steps are idempotent: calling `enhanceMarkdown(root)` again on already
 * enhanced DOM skips the work.
 */
import type { Mermaid } from 'mermaid'
import { sanitizeSvg } from './sanitizeSvg'

const COPY_LABEL = '复制'
const COPIED_LABEL = '已复制'
const COPIED_RESET_MS = 1500

interface ClipboardLike {
  writeText?: (text: string) => Promise<void>
}

async function writeClipboard(text: string): Promise<boolean> {
  const clipboard = (globalThis.navigator as Navigator & { clipboard?: ClipboardLike } | undefined)?.clipboard
  try {
    if (clipboard?.writeText) {
      await clipboard.writeText(text)
      return true
    }
  } catch {
    // Fall through to the legacy DOM copy path.
  }
  try {
    if (typeof document.execCommand !== 'function') return false
    const area = document.createElement('textarea')
    area.value = text
    area.setAttribute('readonly', '')
    area.style.position = 'fixed'
    area.style.top = '-1000px'
    area.style.opacity = '0'
    document.body.appendChild(area)
    area.select()
    const ok = document.execCommand('copy')
    area.remove()
    return ok
  } catch {
    return false
  }
}

function resetCopyButton(button: HTMLButtonElement): void {
  button.textContent = COPY_LABEL
  delete button.dataset.copied
}

async function copyCode(button: HTMLButtonElement, text: string): Promise<void> {
  const ok = await writeClipboard(text)
  if (!ok) return
  button.textContent = COPIED_LABEL
  button.dataset.copied = 'true'
  const win = button.ownerDocument?.defaultView
  win?.setTimeout(() => {
    if (button.isConnected) resetCopyButton(button)
  }, COPIED_RESET_MS)
}

function addCopyButtons(root: HTMLElement): void {
  const blocks = root.querySelectorAll<HTMLElement>('pre')
  blocks.forEach((pre) => {
    if (pre.dataset.mdCopyReady === 'true') return
    if (pre.querySelector(':scope > .md-code-tools')) {
      pre.dataset.mdCopyReady = 'true'
      return
    }
    pre.dataset.mdCopyReady = 'true'
    pre.classList.add('md-code-block')
    const tools = document.createElement('span')
    tools.className = 'md-code-tools'
    const lang = (pre.dataset.lang ?? '').trim()
    if (lang) {
      // Plain span: not focusable and does not capture clicks (CSS
      // pointer-events: none), so the copy button stays the only control.
      const label = document.createElement('span')
      label.className = 'md-code-lang'
      label.textContent = lang
      tools.appendChild(label)
    }
    const button = document.createElement('button')
    button.type = 'button'
    button.className = 'md-copy-btn'
    button.textContent = COPY_LABEL
    button.setAttribute('aria-label', '复制代码')
    button.addEventListener('click', (event) => {
      event.preventDefault()
      event.stopPropagation()
      const code = pre.querySelector('code')?.textContent ?? pre.textContent ?? ''
      void copyCode(button, code)
    })
    tools.appendChild(button)
    pre.appendChild(tools)
  })
}

let mermaidPromise: Promise<Mermaid | null> | null = null
let mermaidId = 0

function loadMermaid(): Promise<Mermaid | null> {
  if (!mermaidPromise) {
    mermaidPromise = import('mermaid')
      .then((mod) => {
        const mermaid = mod.default
        mermaid.initialize({ startOnLoad: false, securityLevel: 'strict' })
        return mermaid
      })
      .catch(() => {
        // Allow a later enhance pass to retry if the chunk could not load.
        mermaidPromise = null
        return null
      })
  }
  return mermaidPromise
}

function markMermaidFallback(block: HTMLElement, reason = ''): void {
  block.dataset.mermaidState = 'failed'
  block.classList.add('md-mermaid-fallback')
  const message = reason.trim() || 'Mermaid 库不可用（加载失败）'
  let note = block.querySelector<HTMLElement>('.md-mermaid-error')
  if (!note) {
    note = block.ownerDocument.createElement('div')
    note.className = 'md-mermaid-error'
    note.setAttribute('role', 'alert')
    block.appendChild(note)
  }
  // textContent only: errors/source are never interpreted as HTML.
  note.textContent = `Mermaid 渲染失败：${message}`
}

function cleanupMermaidError(id: string): void {
  for (const nodeId of [id, `d${id}`]) {
    try {
      document.getElementById(nodeId)?.remove()
    } catch {
      // Best-effort cleanup only.
    }
  }
}

async function renderMermaidBlocks(root: HTMLElement): Promise<void> {
  const blocks = Array.from(root.querySelectorAll<HTMLElement>('pre.md-mermaid')).filter(
    (block) => !block.dataset.mermaidState,
  )
  if (!blocks.length) return
  const mermaid = await loadMermaid()
  if (!mermaid) {
    blocks.forEach((block) => markMermaidFallback(block, 'Mermaid 库不可用（加载失败）'))
    return
  }
  for (const block of blocks) {
    if (!root.contains(block)) continue
    block.dataset.mermaidState = 'rendering'
    const source = block.querySelector('code')?.textContent ?? ''
    const id = `md-mermaid-${++mermaidId}`
    try {
      const { svg } = await mermaid.render(id, source)
      if (!root.contains(block)) continue
      const doc = block.ownerDocument ?? document
      const safeSvg = sanitizeSvg(svg, doc)
      if (!safeSvg) throw new Error('Mermaid 输出未通过安全过滤')
      const diagram = doc.createElement('div')
      diagram.className = 'md-mermaid-diagram'
      diagram.dataset.mermaidState = 'done'
      diagram.appendChild(safeSvg)
      block.replaceWith(diagram)
    } catch (error) {
      cleanupMermaidError(id)
      const message = error instanceof Error ? error.message : String(error ?? '')
      markMermaidFallback(block, message)
    }
  }
}

/**
 * Enhance rendered Markdown inside `root`: copy buttons on code blocks and SVG
 * rendering for mermaid fences. Resolves once attempted; never rejects.
 */
export async function enhanceMarkdown(root: HTMLElement | null | undefined): Promise<void> {
  if (!root) return
  addCopyButtons(root)
  try {
    await renderMermaidBlocks(root)
  } catch {
    // Enhancement is best-effort: never break the page for a diagram.
  }
}
