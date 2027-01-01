import fs from 'node:fs'
import path from 'node:path'
import { describe, expect, it } from 'vitest'

const read = (rel: string) => fs.readFileSync(path.join(process.cwd(), rel), 'utf8')

/** All `@media (max-width: 720px)` blocks in a stylesheet. */
function phoneBlocks(css: string): string[] {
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
    out.push(css.slice(match.index, i))
  }
  return out
}

// T136-1 (issue #136): on phones (<=720) buttons and selects share ONE height
// (44px touch baseline). The single source is `--control-height`.
describe('mobile control heights (T136-1)', () => {
  it('defines one --control-height token (44px) and documents it', () => {
    const tokens = read('src/styles/tokens.css')
    expect(tokens).toMatch(/--control-height:\s*44px;/)
    const docs = read('../docs/ui/tokens.md')
    expect(docs).toContain('| `--control-height` | `44px` |')
  })

  it('unifies global buttons, selects, inputs/textarea, dialog close and switches at <=720', () => {
    const appCss = read('src/styles/app.css')
    const block = phoneBlocks(appCss).find((b) => b.includes('--control-height') && b.includes('.input, .select, .textarea'))
    expect(block, 'app.css phone control block').toBeTruthy()
    // Buttons and selects/inputs share the same token height.
    expect(block!).toMatch(/\.icon-btn \{ width: var\(--control-height\); height: var\(--control-height\); \}/)
    expect(block!).toMatch(/\.btn \{ min-height: var\(--control-height\); \}/)
    expect(block!).toMatch(/\.btn-sm \{ min-height: var\(--control-height\);/)
    expect(block!).toMatch(/\.input, \.select, \.textarea \{ min-height: var\(--control-height\); \}/)
    expect(block!).toMatch(/\.compact-room-back \{ min-height: var\(--control-height\); \}/)
    expect(block!).toMatch(/\.create-close \{[^}]*width: var\(--control-height\); height: var\(--control-height\);/s)
    // Toggle switch keeps its 20px track but gets a 44px hit area.
    expect(block!).toMatch(/\.ui-switch::before \{[^}]*inset:\s*-12px -4px;/s)
  })

  it('makes settings inputs / selects / buttons / icon buttons the same height', () => {
    const settingsCss = read('src/styles/settings.css')
    const block = phoneBlocks(settingsCss).find((b) => b.includes('.settings-shell .input'))
    expect(block, 'settings phone control block').toBeTruthy()
    expect(block!).toMatch(/\.settings-shell \.input,\s*\.settings-shell \.select \{ min-height: var\(--control-height\); \}/)
    expect(block!).toMatch(/\.settings-shell \.btn,\s*\.settings-shell \.btn-sm \{ min-height: var\(--control-height\); \}/)
    expect(block!).toMatch(/\.settings-shell \.icon-btn \{ width: var\(--control-height\); height: var\(--control-height\); \}/)
  })

  it('brings the shared Select trigger, CoS project select and Dashboard range control to the same height', () => {
    const select = read('src/components/ui/Select.vue')
    expect(phoneBlocks(select).some((b) => /\.ui-select-trigger \{ height: var\(--control-height\); \}/.test(b))).toBe(true)

    const cosChat = read('src/components/CoSChat.vue')
    expect(
      phoneBlocks(cosChat).some((b) => /\.cos-chat-project-select \{ min-height: var\(--control-height\); \}/.test(b)),
    ).toBe(true)

    const dash = read('src/components/dashboard/DashboardPage.vue')
    const dashBlock = phoneBlocks(dash).find((b) => b.includes('.dash-range__btn') && b.includes('min-height'))
    expect(dashBlock, 'dashboard range phone block').toBeTruthy()
    expect(dashBlock!).toMatch(/min-height:\s*var\(--control-height\);/)
  })

  it('sizes the remaining phone action buttons (more / copy / project menu / brand) and documents chip exceptions', () => {
    const issueDetail = read('src/components/project/IssueDetail.vue')
    const detailBlock = phoneBlocks(issueDetail).find((b) => b.includes('.issue-more-trigger'))
    expect(detailBlock, 'issue detail phone block').toBeTruthy()
    expect(detailBlock!).toMatch(/\.issue-more-trigger \{ width: var\(--control-height\); height: var\(--control-height\); \}/)
    // Inline tag chips are explicit exceptions (documented in the PR).
    expect(detailBlock!).toMatch(/\.issue-tag-select \{ height: 22px; \}/)
    expect(detailBlock!).toMatch(/\.issue-tag-button \{ height: 30px; \}/)

    const docs = read('src/components/docs/DocsPanel.vue')
    expect(phoneBlocks(docs).some((b) => /\.docs-copy-button \{ width: var\(--control-height\); height: var\(--control-height\); \}/.test(b))).toBe(true)

    const project = read('src/components/project/DesktopProjectPage.vue')
    expect(
      phoneBlocks(project).some((b) => /\.project-menu-button \{ width: var\(--control-height\); height: var\(--control-height\); \}/.test(b)),
    ).toBe(true)

    const topbar = read('src/components/AppTopbar.vue')
    expect(phoneBlocks(topbar).some((b) => /\.brand-home \{ min-height: var\(--control-height\); \}/.test(b))).toBe(true)

    // Issue-list filter rail: selects and the clear button share the same height.
    const filter = read('src/components/ui/ListFilterBar.vue')
    const filterBlock = phoneBlocks(filter).find((b) => b.includes('--control-height'))
    expect(filterBlock, 'list filter phone block').toBeTruthy()
    expect(filterBlock!).toMatch(/\.ui-list-filter__select \{[^}]*height: var\(--control-height\);/s)
    expect(filterBlock!).toMatch(/\.ui-list-filter__clear \{[^}]*height: var\(--control-height\);/s)
  })

  it('keeps desktop (>720) control sizes untouched', () => {
    const select = read('src/components/ui/Select.vue')
    expect(select).toMatch(/\.ui-select-trigger \{[^}]*height:\s*30px;/s)
    const settingsCss = read('src/styles/settings.css')
    expect(settingsCss).toMatch(/\.settings-shell \.input,\s*\.settings-shell \.select,\s*\.settings-shell \.textarea \{[^}]*min-height:\s*36px;/s)
    expect(settingsCss).toMatch(/\.settings-shell \.icon-btn \{[^}]*width:\s*32px;\s*height:\s*32px;/s)
    const appCss = read('src/styles/app.css')
    expect(appCss).toMatch(/^\.icon-btn \{ width: 30px; height: 30px;/m)
    expect(appCss).toMatch(/^\.btn-sm \{ padding: var\(--space-1-25\) var\(--space-2\); font-size: var\(--font-size-sm\); \}/m)
  })
})
