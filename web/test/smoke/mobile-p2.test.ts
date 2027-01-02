import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const read = (p: string) => readFileSync(resolve(process.cwd(), p), 'utf8')

/** True when `rule` appears after a `@media (max-width: 720px)` opener. */
function in720(css: string, rule: RegExp): boolean {
  return new RegExp(`@media \\(max-width: 720px\\) \\{[\\s\\S]*?${rule.source}`).test(css)
}

describe('mobile batch 3 P2 residuals (issue #125)', () => {
  it('M9: <=720 stacks the settings data rows (label above value) and wraps paths', () => {
    const css = read('src/styles/settings.css')
    expect(in720(css, /\.settings-shell \.def-row \{ grid-template-columns: minmax\(0, 1fr\); gap: var\(--space-1\); \}/)).toBe(true)
    expect(in720(css, /\.settings-shell \.def-row \.def-v \{ justify-content: flex-start; \}/)).toBe(true)
    expect(in720(css, /\.settings-shell \.def-v \.set-mono,[\s\S]*?overflow-wrap: anywhere;/)).toBe(true)
  })

  it('M10: <=720 moves both lightbox close buttons below the 48px topbar', () => {
    const belowTopbar = String.raw`top: calc\(48px \+ var\(--safe-top, 0px\) \+ 8px\); right: 12px;`
    expect(in720(read('src/styles/app.css'), new RegExp(`\\.md-image-lightbox-close \\{ ${belowTopbar} \\}`))).toBe(true)
    expect(in720(read('src/components/ui/MessageImages.vue'), new RegExp(`\\.msg-image-viewer-close \\{ ${belowTopbar} \\}`))).toBe(true)
    // Desktop placement untouched.
    expect(read('src/styles/app.css')).toMatch(/\.md-image-lightbox-close \{[^}]*top: 14px;/)
  })

  it('M13: <=720 floors the sub-11px meta sizes at 11px', () => {
    const tokens = read('src/styles/tokens.css')
    expect(tokens).toMatch(
      /@media \(max-width: 720px\) \{\s*:root \{\s*--font-size-2xs: 11px;\s*--font-size-xs: 11px;[\s\S]*?--room-meta-size: 11px;[\s\S]*?--list-meta-size: 11px;\s*\}\s*\}/,
    )
    // Desktop scale is unchanged.
    expect(tokens).toMatch(/--font-size-2xs: 9px;/)
    expect(tokens).toMatch(/--font-size-xs: 10px;/)
    // Literal small sizes get the generated <=720 floor block.
    const app = read('src/styles/app.css')
    expect(app).toContain('/* #125 M13: mobile meta font-size floor (<=720) */')
    expect(in720(app, /\.conn,[\s\S]*?font-size: 11px;/)).toBe(true)
  })

  it('M14: <=720 turns the node join token row into a stacked, wrapping layout', () => {
    const css = read('src/styles/settings.css')
    expect(in720(css, /\.settings-shell \.node-join-label \{ flex-wrap: wrap; gap: var\(--space-1\); \}/)).toBe(true)
    expect(in720(css, /\.settings-shell \.node-join-field \.token-box \{ flex-direction: column; align-items: stretch; \}/)).toBe(true)
    expect(
      in720(css, /\.settings-shell \.node-join-field \.node-join-code \{[\s\S]*?white-space: normal;[\s\S]*?overflow-wrap: anywhere;/),
    ).toBe(true)
  })

  it('M15: <=720 keeps the collapsed-tree restore button inline so the docs header gets the full width', () => {
    const sfc = read('src/components/project/DesktopProjectPage.vue')
    expect(sfc).toMatch(/\.knowledge-browser\.tree-closed \.knowledge-browser-main \{ padding-left: 0; \}/)
    expect(sfc).toMatch(/\.knowledge-browser\.tree-closed \.knowledge-tree-restore \{\s*position: static;/)
  })

  it('A-15: <=720 stacks the onboarding fact rows so the data-dir path gets its own line', () => {
    const sfc = read('src/components/Onboarding.vue')
    expect(sfc).toMatch(
      /@media \(max-width: 720px\) \{\s*\.ob-fact-row \{ grid-template-columns: minmax\(0, 1fr\); gap: 0; \}\s*\.ob-fact-row dd \{ text-align: left; \}/,
    )
  })
})
