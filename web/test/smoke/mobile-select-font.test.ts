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

// T139-1 (issue #139): on phones (<16px form controls) iOS Safari auto-zooms
// the page on focus and Android Chrome's native select dialog renders bigger
// than the tiny 12.5px control. Every select surface gets a 16px floor at
// <=720px through one token; desktop (>720) keeps the dense sizes.
describe('mobile select / form-control font floor (T139-1)', () => {
  it('defines one --control-font-size token (16px) and documents it', () => {
    const tokens = read('src/styles/tokens.css')
    expect(tokens).toMatch(/--control-font-size:\s*16px;/)
    const docs = read('../docs/ui/tokens.md')
    expect(docs).toContain('| `--control-font-size` | `16px` |')
  })

  it('raises the global inputs, selects and native option rows to the phone floor at <=720', () => {
    const appCss = read('src/styles/app.css')
    const block = phoneBlocks(appCss).find((b) =>
      /\.input, \.select, \.textarea, \.select option \{[^}]*font-size: var\(--control-font-size\);/s.test(b),
    )
    expect(block, 'app.css phone control font-size block').toBeTruthy()
    // The 16px line box still fits inside the 44px control height (#136).
    expect(block!).toMatch(/\.input, \.select \{ line-height: var\(--line-height-1-2\); \}/)
  })

  it('raises the settings underline controls and their option rows at <=720', () => {
    const settingsCss = read('src/styles/settings.css')
    const block = phoneBlocks(settingsCss).find((b) =>
      /\.settings-shell \.input,\s*\.settings-shell \.select,\s*\.settings-shell \.textarea,\s*\.settings-shell \.select option \{[^}]*font-size: var\(--control-font-size\);/s.test(
        b,
      ),
    )
    expect(block, 'settings.css phone control font-size block').toBeTruthy()
  })

  it('raises the shared Select trigger + option rows at <=720', () => {
    const select = read('src/components/ui/Select.vue')
    expect(
      phoneBlocks(select).some((b) =>
        /\.ui-select-trigger,\s*\.ui-select-option \{ font-size: var\(--control-font-size\); \}/.test(b),
      ),
    ).toBe(true)
  })

  it('raises the list filter select and the CoS project select (+ option rows) at <=720', () => {
    const filter = read('src/components/ui/ListFilterBar.vue')
    expect(
      phoneBlocks(filter).some((b) => /\.ui-list-filter__select \{ font-size: var\(--control-font-size\); \}/.test(b)),
    ).toBe(true)

    const cosChat = read('src/components/CoSChat.vue')
    const cosBlock = phoneBlocks(cosChat).find((b) => b.includes('--control-font-size'))
    expect(cosBlock, 'CoSChat phone select font-size block').toBeTruthy()
    expect(cosBlock!).toMatch(/\.cos-chat-project-select \{ font-size: var\(--control-font-size\); \}/)
    expect(cosBlock!).toMatch(/\.cos-chat-project-select option \{ font-size: var\(--control-font-size\); \}/)
  })

  it('covers every native <select> through the shared .select class', () => {
    // The global .select rule is the one every native select inherits: the
    // shared SelectInput adds it, and the remaining raw selects use it too
    // (the CoS project select is the one bespoke class, covered by its own rule).
    const selectInput = read('src/components/ui/SelectInput.vue')
    expect(selectInput).toMatch(/<select[^>]*class="select\b/)
    for (const file of ['src/components/settings/CoSSection.vue', 'src/components/settings/CoSCreateDialog.vue']) {
      const src = read(file)
      for (const m of src.matchAll(/<select\b[^>]*class="([^"]*)"/g)) {
        expect(m[1]!.split(/\s+/), `${file} raw <select> class`).toContain('select')
      }
    }
    const cosChat = read('src/components/CoSChat.vue')
    expect(cosChat).toMatch(/<select\b[^>]*class="cos-chat-project-select"/)
  })

  it('keeps desktop (>720) control type on the original dense sizes', () => {
    const appCss = read('src/styles/app.css')
    expect(appCss).toMatch(/^\.input, \.select, \.textarea \{[^}]*font-size: var\(--font-size-12-5\);/m)
    const settingsCss = read('src/styles/settings.css')
    expect(settingsCss).toMatch(/\.settings-shell \.input,\s*\.settings-shell \.select,\s*\.settings-shell \.textarea \{[^}]*font-size: var\(--font-size-12-5\);/s)
    const select = read('src/components/ui/Select.vue')
    expect(select).toMatch(/\.ui-select-trigger \{[^}]*font-size: var\(--font-size-12-5\);/s)
    expect(select).toMatch(/\.ui-select-option \{[^}]*font-size: var\(--font-size-12-5\);/s)
    const cosChat = read('src/components/CoSChat.vue')
    expect(cosChat).toMatch(/\.cos-chat-project-select \{[^}]*font-size: var\(--font-size-sm\);/s)
    const filter = read('src/components/ui/ListFilterBar.vue')
    expect(filter).toMatch(/\.ui-list-filter__select \{[^}]*font-size: var\(--font-size-sm\);/s)
  })
})
