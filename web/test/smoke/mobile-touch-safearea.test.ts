import fs from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'

const read = (rel: string) => fs.readFileSync(path.join(process.cwd(), rel), 'utf8')

/** The `@media (max-width: 720px)` block that contains `needle`. */
function phoneBlocks(css: string, needle: string): string[] {
  const out: string[] = []
  const re = /@media \(max-width: 720px\) \{/g
  let match: RegExpExecArray | null
  while ((match = re.exec(css))) {
    let depth = 1
    let i = match.index + match[0].length
    while (i < css.length && depth > 0) {
      if (css[i] === '{') depth += 1
      else if (css[i] === '}') depth -= 1
      i += 1
    }
    const block = css.slice(match.index, i)
    if (block.includes(needle)) out.push(block)
  }
  return out
}

// T125-3d (issue #125 A-06/M11 + M7/A-08): PWA safe areas (top + bottom) and
// >= 44px phone touch targets.
describe('mobile safe area (T125-3d A-06/M11)', () => {
  it('defines a --safe-top token and pads the phone topbar with it', () => {
    const tokens = read('src/styles/tokens.css')
    expect(tokens).toMatch(/--safe-top:\s*env\(safe-area-inset-top, 0px\);/)
    expect(tokens).toMatch(/--safe-bottom:\s*env\(safe-area-inset-bottom, 0px\);/)

    const appCss = read('src/styles/app.css')
    const topbar = phoneBlocks(appCss, '.topbar {').find((b) => b.includes('var(--safe-top'))
    expect(topbar, 'phone topbar safe-top block').toBeTruthy()
    expect(topbar!).toMatch(/height:\s*calc\(48px \+ var\(--safe-top, 0px\)\)/)
    expect(topbar!).toMatch(/flex:\s*0 0 calc\(48px \+ var\(--safe-top, 0px\)\)/)
    expect(topbar!).toMatch(/padding:\s*var\(--safe-top, 0px\) var\(--space-3\) 0/)

    // Fixed-height phone room page and the CoS bottom sheet clear the top inset.
    const leaderPage = phoneBlocks(appCss, '.leader-page {').find((b) => b.includes('100dvh'))
    expect(leaderPage, 'phone leader-page block').toBeTruthy()
    expect(leaderPage!).toContain('var(--safe-top, 0px)')
    expect(leaderPage!).toContain('var(--safe-bottom, 0px)')

    const cosChat = read('src/components/CoSChat.vue')
    const cosBlock = phoneBlocks(cosChat, '.cos-chat {')[0] ?? ''
    expect(cosBlock).toContain('top: calc(48px + var(--safe-top, 0px))')
    expect(cosBlock).toContain('calc(100dvh - 48px - var(--safe-top, 0px))')
    expect(cosBlock).toContain('var(--safe-top, 0px)')
    expect(cosBlock).toContain('padding-bottom: var(--safe-bottom, 0px)')
  })

  it('documents the token and asks mobile browsers to resize content for the keyboard', () => {
    const docs = read('../docs/ui/tokens.md')
    expect(docs).toContain('| `--safe-top` | `env(safe-area-inset-top, 0px)` |')
    const index = read('index.html')
    expect(index).toContain('viewport-fit=cover')
    expect(index).toContain('interactive-widget=resizes-content')
  })
})

describe('phone touch targets (T125-3d M7/A-08)', () => {
  it('gives buttons, icon buttons and inputs a >= 44px hit area at <=720', () => {
    const appCss = read('src/styles/app.css')
    const block = phoneBlocks(appCss, '.icon-btn {').find((b) => b.includes('--control-height'))
    expect(block, 'phone touch-target block').toBeTruthy()
    expect(read('src/styles/tokens.css')).toMatch(/--control-height:\s*44px;/)
    expect(block!).toMatch(/\.icon-btn \{ width: var\(--control-height\); height: var\(--control-height\); \}/)
    expect(block!).toMatch(/\.btn \{ min-height: var\(--control-height\); \}/)
    expect(block!).toMatch(/\.btn-sm \{ min-height: var\(--control-height\);/)
    expect(block!).toMatch(/\.input, \.select, \.textarea \{ min-height: var\(--control-height\); \}/)
    // Inline "展开全文" grows its hit area with transparent padding only.
    expect(block!).toMatch(/\.msg-expand-btn \{\s*position:\s*relative;\s*padding:\s*14px 10px;\s*margin:\s*-8px -10px -14px;\s*\}/)
    expect(block!).toMatch(/\.md-image-lightbox-close \{\s*width:\s*44px;\s*height:\s*44px;/)
  })

  it('enlarges thread, composer, lightbox and room-search controls on phones', () => {
    const thread = read('src/styles/thread.css')
    const threadBlock = phoneBlocks(thread, '.msg-reply-button::after')[0] ?? ''
    expect(threadBlock, 'thread phone block').toBeTruthy()
    // The reply pill keeps its visual size and expands its hit area instead.
    expect(threadBlock).toMatch(/\.msg-reply-button::after \{[^}]*inset:\s*-13px -6px;/s)
    expect(threadBlock).toMatch(/\.thread-panel-back \{\s*min-height:\s*44px;/)
    expect(threadBlock).toMatch(/\.thread-panel-close \{\s*width:\s*44px;\s*height:\s*44px;\s*\}/)

    const composer = read('src/styles/composer.css')
    const composerBlock = phoneBlocks(composer, '.composer-attach')[0] ?? ''
    expect(composerBlock).toMatch(/\.composer-attach,\s*\.composer-send \{\s*width:\s*44px;\s*height:\s*44px;\s*\}/)

    const images = read('src/components/ui/MessageImages.vue')
    const imagesBlock = phoneBlocks(images, '.msg-image-viewer-close')[0] ?? ''
    expect(imagesBlock).toMatch(/\.msg-image-viewer-close,\s*\.msg-image-viewer-step \{\s*width:\s*44px;\s*height:\s*44px;\s*\}/)

    const index = read('src/components/leader/DesktopLeaderIndex.vue')
    const indexBlock = phoneBlocks(index, '.index-search-expand')[0] ?? ''
    expect(indexBlock).toMatch(/\.index-search \{\s*min-height:\s*44px;\s*\}/)
    expect(indexBlock).toMatch(/\.index-search-expand \{\s*width:\s*44px;\s*height:\s*44px;\s*\}/)
    expect(indexBlock).toMatch(/\.index-search-clear \{\s*min-width:\s*44px;\s*min-height:\s*44px;\s*\}/)
  })

  it('keeps the desktop (>720) sizes untouched', () => {
    const appCss = read('src/styles/app.css')
    expect(appCss).toMatch(/^\.icon-btn \{ width: 30px; height: 30px;/m)
    expect(appCss).toMatch(/^\.btn-sm \{ padding: var\(--space-1-25\) var\(--space-2\); font-size: var\(--font-size-sm\); \}/m)
    const composer = read('src/styles/composer.css')
    expect(composer).toMatch(/\.composer-attach \{[^}]*width:\s*30px;\s*height:\s*30px;/s)
    const thread = read('src/styles/thread.css')
    expect(thread).toMatch(/\.thread-panel-close \{[^}]*width:\s*26px;\s*height:\s*26px;/s)
  })
})
