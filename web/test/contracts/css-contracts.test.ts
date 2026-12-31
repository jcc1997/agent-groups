import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// Static CSS contracts (issue #72 T1b Wave 0 + Wave 1).
// jsdom has no stylesheet cascade, so these checks read the real CSS / SFC
// style blocks. Moved verbatim from three pure-CSS smoke files:
//   - test/smoke/css-tokens.test.ts       (Static review UI-04)
//   - test/smoke/reduced-motion.test.ts   (Static review UI-20)
//   - test/smoke/theme-contrast.test.ts   (Static review UI-01 / UI-03)
// Assertions, regexes and messages are unchanged.

const webRoot = process.cwd()
const srcRoot = resolve(webRoot, 'src')

function read(rel: string): string {
  return readFileSync(resolve(webRoot, rel), 'utf8')
}

/* -------------------------------------------------------------------------- */
/* css-tokens (UI-04)                                                         */
/* -------------------------------------------------------------------------- */

// Static review UI-04: undefined CSS custom properties.
// jsdom does not resolve var() fallbacks, so these checks read the real source
// files: every var(--name) reference in web/src must resolve to a definition
// (`--name:`) in the same source tree, and the reported surfaces must use the
// real theme tokens / mobile safe-area fallback.

function sourceFiles(dir: string): string[] {
  const out: string[] = []
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry)
    if (statSync(full).isDirectory()) out.push(...sourceFiles(full))
    else if (/\.(?:css|vue|ts|js)$/.test(entry)) out.push(full)
  }
  return out
}

function stripComments(text: string): string {
  return text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/<!--[\s\S]*?-->/g, '')
}

// Custom properties assigned from JS or template bindings instead of a static
// `--name:` declaration. Keep this list in sync with runtime setters:
// - --layout-sidebar is overridden inline by DesktopShell (`:style` binding);
//   its base value is still declared in styles/tokens.css.
// - --knowledge-guide-left is only assigned inline by KnowledgeTree and is not
//   read from CSS.
const RUNTIME_SET_VARS = new Set(['--layout-sidebar', '--knowledge-guide-left', '--room-sidebar-width'])

interface VarRef {
  name: string
  where: string
}

const refs: VarRef[] = []
const defs = new Set<string>()
for (const file of sourceFiles(srcRoot)) {
  const rel = relative(srcRoot, file)
  const lines = stripComments(readFileSync(file, 'utf8')).split('\n')
  lines.forEach((line, index) => {
    for (const match of line.matchAll(/var\(\s*(--[\w-]+)/g)) {
      refs.push({ name: match[1]!, where: `${rel}:${index + 1}` })
    }
    // Only real declarations: the negative lookbehind skips BEM modifiers
    // such as `.ui-row--setting:first-child`.
    for (const match of line.matchAll(/(?<![-\w.])--([\w-]+)\s*:/g)) {
      defs.add(`--${match[1]}`)
    }
  })
}

const notDefined = [...new Set(refs.filter((ref) => !defs.has(ref.name) && !RUNTIME_SET_VARS.has(ref.name)).map((ref) => ref.name))]

function rules(source: string, selector: string): string[] {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return [...source.matchAll(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`, 'g'))].map((match) => match[1] ?? '')
}

function tokenBlock(source: string, selector: RegExp): Record<string, string> {
  const body = source.match(selector)?.[1] ?? ''
  const tokens: Record<string, string> = {}
  for (const entry of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    tokens[entry[1]!] = entry[2]!.trim()
  }
  return tokens
}

/* -------------------------------------------------------------------------- */
/* reduced-motion (UI-20)                                                     */
/* -------------------------------------------------------------------------- */

// Static review UI-20: toast and button spinner animations must honour
// `prefers-reduced-motion: reduce`. jsdom has no stylesheet cascade, so these
// checks read the real SFC style blocks.

function reducedMotionBlock(source: string): string {
  const start = source.indexOf('@media (prefers-reduced-motion: reduce)')
  expect(start, 'prefers-reduced-motion media query').toBeGreaterThanOrEqual(0)
  const open = source.indexOf('{', start)
  let depth = 0
  for (let i = open; i < source.length; i++) {
    if (source[i] === '{') depth++
    else if (source[i] === '}') {
      depth--
      if (depth === 0) return source.slice(start, i + 1)
    }
  }
  return source.slice(start)
}

/* -------------------------------------------------------------------------- */
/* theme-contrast (UI-01 / UI-03)                                             */
/* -------------------------------------------------------------------------- */

// Static review UI-01 / UI-03: dark-theme contrast.
// jsdom has no stylesheet cascade, so these checks read the real CSS sources:
// the settings page must not shadow global color tokens, hardcoded whites on
// copper fills must use the theme token, and the token pairs must stay
// readable (WCAG AA >= 4.5:1) in both light and dark themes.

const appCss = read('src/styles/app.css')
// Token values are defined once in tokens.css (single source); app.css only consumes them.
const tokensCss = read('src/styles/tokens.css')

// Renamed from the smoke file's local `tokenBlock` (the css-tokens helper above
// takes an explicit source argument).
function tokensBlock(selector: RegExp): Record<string, string> {
  const match = tokensCss.match(selector)
  const body = match?.[1] ?? ''
  const tokens: Record<string, string> = {}
  for (const entry of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    tokens[entry[1]!] = entry[2]!.trim()
  }
  return tokens
}

const lightTokens = tokensBlock(/:root\s*\{([\s\S]*?)\}/)
const darkTokens = tokensBlock(/html\[data-theme="dark"\]\s*\{([\s\S]*?)\}/)

function hexToRgb(hex: string): [number, number, number] {
  let value = hex.replace('#', '')
  if (value.length === 3) value = value.split('').map((c) => c + c).join('')
  return [
    parseInt(value.slice(0, 2), 16),
    parseInt(value.slice(2, 4), 16),
    parseInt(value.slice(4, 6), 16),
  ]
}

function luminance(hex: string): number {
  const channel = (value: number) => {
    const c = value / 255
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  }
  const [r, g, b] = hexToRgb(hex)
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi! + 0.05) / (lo! + 0.05)
}

const themes: Array<[string, Record<string, string>]> = [
  ['light', lightTokens],
  ['dark', darkTokens],
]

function rule(source: string, selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const match = source.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))
  expect(match, selector).not.toBeNull()
  return match?.[1] ?? ''
}

/* -------------------------------------------------------------------------- */
/* CSS custom properties (UI-04)                                              */
/* -------------------------------------------------------------------------- */

describe('CSS custom properties (UI-04)', () => {
  it('every var() reference resolves to a defined custom property', () => {
    // If this fails, either fix the typo/reuse an existing token, add the
    // token to the theme/token stylesheet, or list a genuinely JS-only
    // property in RUNTIME_SET_VARS above.
    expect(notDefined).toEqual([])
  })

  it('request and decision cards use existing surface tokens', () => {
    const request = read('src/components/room/RequestCard.vue')
    expect(rules(request, '.request-card').join('\n')).toMatch(/background:\s*var\(--sheet\)/)
    expect(rules(request, '.request-reject-input').join('\n')).toMatch(/background:\s*var\(--paper\)/)

    const decision = read('src/components/room/DecisionCard.vue')
    expect(rules(decision, '.approval-decision-card').join('\n')).toMatch(/background:\s*var\(--sheet\)/)

    // The undefined pre-token names must stay gone.
    expect(request + decision).not.toMatch(/--sheet-[01]\b/)
  })

  it('mobile safe-area surfaces define --safe-bottom and use a 0px fallback', () => {
    const tokens = read('src/styles/tokens.css')
    expect(tokens).toMatch(/--safe-bottom:\s*env\(safe-area-inset-bottom,\s*0px\)\s*;/)

    const expected: Array<[string, string, string]> = [
      ['src/styles/thread.css', '.thread-panel-composer', 'var(--safe-bottom, 0px)'],
      ['src/styles/app.css', '.create-dialog', 'var(--safe-bottom, 0px)'],
      ['src/components/persona/PersonaTemplatePicker.vue', '.persona-save-dialog', 'var(--safe-bottom, 0px)'],
      ['src/components/settings/PersonaTemplateEditorDialog.vue', '.pt-editor-dialog', 'var(--safe-bottom, 0px)'],
      ['src/components/skills/SkillEditorDialog.vue', '.doc-footer', 'var(--safe-bottom, 0px)'],
    ]
    for (const [file, selector, pattern] of expected) {
      expect(rules(read(file), selector).join('\n'), `${file} ${selector}`).toContain(pattern)
    }

    const bare: string[] = []
    for (const file of sourceFiles(srcRoot)) {
      const text = stripComments(readFileSync(file, 'utf8'))
      for (const match of text.matchAll(/var\(\s*--safe-bottom[^)]*\)/g)) {
        if (!/^var\(--safe-bottom,\s*0px\)$/.test(match[0])) {
          bare.push(`${relative(srcRoot, file)}: ${match[0]}`)
        }
      }
    }
    expect(bare).toEqual([])
  })

  it('undefined fallback-only tokens are replaced and --cover-fg tracks both themes', () => {
    const all = sourceFiles(srcRoot).map((file) => stripComments(readFileSync(file, 'utf8'))).join('\n')
    expect(all).not.toMatch(/var\(--(?:accent|amber-soft|knowledge-line-left)\b/)

    const app = read('src/styles/tokens.css')
    const light = tokenBlock(app, /:root\s*\{([\s\S]*?)\}/)
    const dark = tokenBlock(app, /html\[data-theme="dark"\]\s*\{([\s\S]*?)\}/)
    for (const [theme, tokens] of [['light', light], ['dark', dark]] as const) {
      expect(tokens['--cover-fg'], `${theme} --cover-fg`).toBeDefined()
      expect(contrast(tokens['--cover-fg']!, tokens['--ink']!), `${theme} cover-fg/ink`).toBeGreaterThanOrEqual(4.5)
    }
    expect(dark['--cover-fg']).not.toBe(light['--cover-fg'])
  })
})

/* -------------------------------------------------------------------------- */
/* reduced motion (UI-20)                                                     */
/* -------------------------------------------------------------------------- */

describe('reduced motion (UI-20)', () => {
  it('disables the toast entrance animation under prefers-reduced-motion', () => {
    const source = read('src/components/ui/ToastHost.vue')
    expect(source).toMatch(/\.toast\s*\{[^}]*animation:\s*ag-toast-in/)
    const block = reducedMotionBlock(source)
    expect(block).toMatch(/\.toast\s*\{[^}]*animation:\s*none/)
  })

  it('disables the button spinner rotation under prefers-reduced-motion while keeping the spinner visible', () => {
    const source = read('src/components/ui/Button.vue')
    expect(source).toMatch(/\.btn-spinner\s*\{[^}]*animation:\s*btn-spin/)
    const block = reducedMotionBlock(source)
    expect(block).toMatch(/\.btn-spinner\s*\{[^}]*animation:\s*none/)
    expect(block).not.toMatch(/display:\s*none/)
  })
})

/* -------------------------------------------------------------------------- */
/* theme contrast (UI-01 / UI-03)                                             */
/* -------------------------------------------------------------------------- */

describe('theme contrast (UI-01 / UI-03)', () => {
  it('UI-01: the settings page does not shadow global theme color tokens', () => {
    const css = read('src/styles/settings.css')
    const local = css.match(/\.settings-page\s*\{([^}]*)\}/)?.[1] ?? ''
    expect(local).not.toBe('')
    // Only local radii; colors must come from the global light/dark tokens.
    expect(local).not.toMatch(/--(?:paper|sheet|sheet-2|sheet-3|ink|ink-2|muted|hair|hair-strong|copper|copper-ink|copper-soft|green|amber|red|red-soft)\s*:/)
    expect(local).not.toMatch(/#[0-9a-fA-F]{3,6}\b/)
    // Every color token referenced by the settings stylesheet resolves in the
    // dark theme too (layout scales live in tokens.css and are not themed).
    const colorTokens = new Set(
      Object.entries(lightTokens)
        .filter(([, value]) => /^#[0-9a-f]{3,6}$/i.test(value))
        .map(([name]) => name),
    )
    for (const name of css.matchAll(/var\((--[\w-]+)/g)) {
      const token = name[1]!
      if (!colorTokens.has(token)) continue
      expect(darkTokens[token], `dark ${token}`).toBeDefined()
    }
  })

  it('UI-01: settings text tokens stay readable on settings surfaces in both themes', () => {
    for (const [theme, tokens] of themes) {
      // Active section number / kicker / text action on sheet and sheet-2.
      expect(contrast(tokens['--copper-ink']!, tokens['--sheet']!), `${theme} copper-ink/sheet`).toBeGreaterThanOrEqual(4.5)
      expect(contrast(tokens['--copper-ink']!, tokens['--sheet-2']!), `${theme} copper-ink/sheet-2`).toBeGreaterThanOrEqual(4.5)
      // Pressed button: ink text on sheet-3 track.
      expect(contrast(tokens['--ink']!, tokens['--sheet-3']!), `${theme} ink/sheet-3`).toBeGreaterThanOrEqual(4.5)
    }
  })

  it('UI-03: copper primary buttons use --on-copper instead of hardcoded white', () => {
    const request = read('src/components/room/RequestCard.vue')
    const approve = rule(request, '.request-approve')
    expect(approve).toMatch(/color:\s*var\(--on-copper\)/)
    expect(approve).not.toMatch(/#fff\b|#ffffff\b|\bwhite\b/i)

    const board = read('src/components/docs/BoardView.vue')
    const primary = rule(board, '.docs-board-btn--primary')
    expect(primary).toMatch(/color:\s*var\(--on-copper\)/)
    expect(primary).not.toMatch(/#fff\b|#ffffff\b|\bwhite\b/i)
    const hover = rule(board, '.docs-board-btn--primary:hover:not(:disabled)')
    expect(hover).toMatch(/color:\s*var\(--on-copper\)/)
    expect(hover).not.toMatch(/#fff\b|#ffffff\b|\bwhite\b/i)
  })

  it('UI-03: attachment error overlay follows the theme instead of a white wash', () => {
    const css = read('src/styles/composer.css')
    const overlay = rule(css, '.composer-attachment .composer-attachment-error')
    expect(overlay).toMatch(/background:\s*var\(--red-soft\)/)
    expect(overlay).not.toMatch(/rgba\(\s*255\s*,\s*255\s*,\s*255/)
  })

  it('UI-10: code block language label uses theme tokens beside the copy button', () => {
    const tools = rule(appCss, '.md-code-tools')
    expect(tools).toMatch(/position:\s*absolute/)
    expect(tools).toMatch(/display:\s*flex/)
    const lang = rule(appCss, '.md-code-lang')
    expect(lang).toMatch(/color:\s*var\(--muted\)/)
    expect(lang).not.toMatch(/(?:^|;)\s*color\s*:\s*(?:#[0-9a-f]{3,6}|white)\b/i)
    expect(lang).toMatch(/pointer-events:\s*none/)
    for (const [theme, tokens] of themes) {
      expect(contrast(tokens['--muted']!, tokens['--sheet-2']!), `${theme} muted/sheet-2`).toBeGreaterThanOrEqual(4.5)
      expect(contrast(tokens['--muted']!, tokens['--sheet']!), `${theme} muted/sheet`).toBeGreaterThanOrEqual(4.5)
    }
  })

  it('UI-03: --on-copper and error pairs meet AA contrast in both themes', () => {
    for (const [theme, tokens] of themes) {
      expect(tokens['--on-copper'], `${theme} --on-copper`).toBeDefined()
      expect(contrast(tokens['--on-copper']!, tokens['--copper']!), `${theme} on-copper/copper`).toBeGreaterThanOrEqual(4.5)
      expect(contrast(tokens['--on-copper']!, tokens['--copper-ink']!), `${theme} on-copper/copper-ink`).toBeGreaterThanOrEqual(4.5)
      expect(contrast(tokens['--red']!, tokens['--red-soft']!), `${theme} red/red-soft`).toBeGreaterThanOrEqual(4.5)
    }
    // Copper flips from dark in light mode to light in dark mode, so its
    // foreground must flip too rather than staying white.
    expect(darkTokens['--on-copper']).not.toBe(lightTokens['--on-copper'])
  })
})

/* -------------------------------------------------------------------------- */
/* issue #72 T1a Wave2: settings-sections source CSS contracts                */
/* -------------------------------------------------------------------------- */

// Moved verbatim from test/smoke/settings-sections.test.ts (pure CSS regex
// assertions that read src/styles/settings.css). Assertions, regexes and
// messages are unchanged.

describe('issue #72 T1a Wave2: settings-sections source CSS contracts', () => {
  it('233: settings page shares the page measure so title and directory align left', () => {
    const css = read('src/styles/settings.css')
    // A narrower max-width cap re-centred the 1000px shell, pushing the page
    // title and directory off the far-left line used by Projects/Rooms.
    expect(css).not.toContain('.settings-shell.settings-page { max-width: 1000px; }')
    expect(css).toMatch(/\.settings-shell\.settings-page\s*\{\s*max-width:\s*var\(--layout-content-max\);/)
    // The directory column starts on the page's left line (no extra left inset).
    const indexRule = css.slice(css.indexOf('.settings-shell .ui-split__index {'), css.indexOf('.settings-shell .settings-content {'))
    expect(indexRule).not.toMatch(/(?:margin-left|padding-left):/)
  })

  it('154/161: settings shell uses compact section heads and a narrow label column', () => {
    // The values are defined once in tokens.css; settings.css must consume them via var().
    const tokens = read('src/styles/tokens.css')
    const css = read('src/styles/settings.css')
    expect(tokens).toMatch(/--settings-head-num:\s*18px;/)
    expect(tokens).toMatch(/--settings-head-gap:\s*6px;/)
    expect(css).toMatch(/var\(--settings-head-num\)/)
    expect(css).toMatch(/var\(--settings-head-gap\)/)
    expect(tokens).toMatch(/--settings-label-col:\s*\d+px;/)
    const labelCol = Number(tokens.match(/--settings-label-col:\s*(\d+)px;/)?.[1])
    expect(labelCol).toBeGreaterThanOrEqual(72)
    expect(labelCol).toBeLessThanOrEqual(88)
  })

  it('155: settings inputs are underline-only and turn copper on focus', () => {
    const css = read('src/styles/settings.css')
    const rule = css.slice(css.indexOf('/* --- controls: input / select / textarea ---'), css.indexOf('/* --- inline text actions'))
    expect(rule).toContain('border: 0;')
    expect(rule).toContain('border-bottom: 1px solid var(--hair-strong);')
    expect(rule).toContain('border-radius: 0;')
    expect(rule).toContain('background-color: transparent;')
    expect(rule).toMatch(/\.settings-shell \.input:focus,[\s\S]*border-bottom-color: var\(--copper\);/)
    expect(rule).toMatch(/:disabled[\s\S]*border-bottom-color: var\(--hair-strong\);/)
    expect(rule).toMatch(/:disabled[\s\S]*opacity/);
    expect(rule).toMatch(/is-error[\s\S]*border-bottom-color: var\(--red\);/)
    expect(rule).not.toContain('border: 1px solid var(--hair-strong);')
  })

  it('157: restore-default persona is a small text action', () => {
    const css = read('src/styles/settings.css')
    const rule = css.slice(css.indexOf('.settings-shell .settings-text-btn {'), css.indexOf('/* --- buttons + icon buttons'))
    expect(rule).toContain('font-size: 11px;')
    expect(rule).toContain('line-height: 1.5;')
    expect(rule).toContain('padding: 0;')
  })
})

/* -------------------------------------------------------------------------- */
/* issue #72 T1a Wave2: docs source CSS contracts                             */
/* -------------------------------------------------------------------------- */

// Moved verbatim from test/smoke/docs.test.ts (pure CSS regex assertions that
// read SFC <style> blocks). Assertions, regexes and messages are unchanged.

describe('issue #72 T1a Wave2: docs source CSS contracts', () => {
  it('187 makes the tree restore toggle a 40px circular ghost like the back button, animates the tree and has no right divider (207)', () => {
    const pageSource = read('src/components/project/DesktopProjectPage.vue')
    const style = pageSource.slice(pageSource.indexOf('<style scoped>'))
    const toggleRule = style.match(/\.knowledge-tree-toggle\s*\{([^}]*)\}/)
    expect(toggleRule, '.knowledge-tree-toggle rule').toBeTruthy()
    expect(toggleRule![1]).toMatch(/width:\s*40px/)
    expect(toggleRule![1]).toMatch(/height:\s*40px/)
    expect(toggleRule![1]).toMatch(/border-radius:\s*999px/)
    expect(toggleRule![1]).toMatch(/border:\s*1px solid transparent/)
    expect(toggleRule![1]).toMatch(/background:\s*transparent/)
    expect(style).toMatch(/\.knowledge-tree-toggle:hover\s*\{[^}]*background:\s*var\(--sheet-2\)/s)
    expect(style).toMatch(/\.knowledge-tree-toggle:focus-visible\s*\{[^}]*outline:/s)
    // Animated collapse/expand: grid track + opacity transitions, not display: none.
    expect(style).toMatch(/\.knowledge-browser\s*\{[^}]*transition:[^}]*grid-template-columns/s)
    expect(style).toMatch(/\.knowledge-browser-index\s*\{[^}]*transition:[^}]*opacity/s)
    expect(pageSource).not.toMatch(/class="knowledge-browser-index"[\s\S]{0,120}v-show=/)
    // 207: the open tree panel has no right-side vertical divider; spacing separates
    // the tree from the document.
    const openIndexRule = style.match(/\.knowledge-browser\.tree-open \.knowledge-browser-index\s*\{([^}]*)\}/)
    expect(openIndexRule, '.knowledge-browser.tree-open .knowledge-browser-index rule').toBeTruthy()
    expect(openIndexRule![1]).not.toMatch(/border-right/)
    expect(style).not.toMatch(/\.knowledge-browser-index\s*\{[^}]*border-right/s)
  })

  it('240 matches the collapse toggle height to the small search input', () => {
    const pageSource = read('src/components/project/DesktopProjectPage.vue')
    const style = pageSource.slice(pageSource.indexOf('<style scoped>'))
    const headToggleRule = style.match(/\.knowledge-index-head \.knowledge-tree-toggle\s*\{([^}]*)\}/)
    expect(headToggleRule, '.knowledge-index-head .knowledge-tree-toggle rule').toBeTruthy()
    expect(headToggleRule![1]).toMatch(/width:\s*28px/)
    expect(headToggleRule![1]).toMatch(/height:\s*28px/)

    const inputCss = read('src/components/ui/TextInput.vue')
    const smInputRule = inputCss.match(/\.ui-input--sm\s*\{([^}]*)\}/)
    expect(smInputRule, '.ui-input--sm rule').toBeTruthy()
    expect(smInputRule![1]).toMatch(/height:\s*28px/)
  })

  it('184 selected tree rows use a rounded tinted fill, never an inset left highlight bar', () => {
    const tree = read('src/components/project/KnowledgeTree.vue')
    const style = tree.slice(tree.indexOf('<style scoped>'))
    const selectedRule = style.match(/\.knowledge-node\.selected\s*\{([^}]*)\}/)
    expect(selectedRule, '.knowledge-node.selected rule').toBeTruthy()
    expect(selectedRule![1]).not.toMatch(/box-shadow/)
    expect(selectedRule![1]).not.toMatch(/border-left/)
    expect(selectedRule![1]).toMatch(/background:\s*color-mix\(in srgb, var\(--copper\) 12%, var\(--sheet\)\)/)
  })

  it('199 knowledge tree hierarchy guides are positioned absolutely and drop the legacy chevron', () => {
    const tree = read('src/components/project/KnowledgeTree.vue')
    const treeCss = tree.slice(tree.indexOf('<style scoped>'))
    expect(treeCss).toMatch(/\.knowledge-guide\s*\{[^}]*position:\s*absolute/s)
    expect(treeCss).toMatch(/\.knowledge-guide\s*\{[^}]*top:\s*-1px/s)
    expect(treeCss).not.toMatch(/\.knowledge-chevron/)
  })
})

/* -------------------------------------------------------------------------- */
/* issue #115 T1a Wave2: issue-list source CSS contracts                      */
/* -------------------------------------------------------------------------- */

// Moved verbatim from test/smoke/issue-list.test.ts (pure CSS regex assertions
// that read IssueList.vue / DesktopProjectPage.vue / ListSurface.vue /
// app.css). Assertions, regexes and messages are unchanged.

describe('issue #115 T1a Wave2: issue-list source CSS contracts', () => {
  const issueListSource = () =>
    read('src/components/project/IssueList.vue')
  const desktopProjectSource = () =>
    read('src/components/project/DesktopProjectPage.vue')
  const listSurfaceSource = () =>
    read('src/components/ui/ListSurface.vue')
  const appCssSource = () =>
    read('src/styles/app.css')
  const gridColumns = (source: string): string[] => {
    const match = source.match(/grid-template-columns:\s*([^;]+);/)
    if (!match) throw new Error('grid-template-columns missing')
    return match[1]!.replace(/,\s+/g, ',').split(/\s+/)
  }

  it('114 gives project-issue-list a stable min-height even with few issues', () => {
    const source = desktopProjectSource()
    const block = source.match(/\.project-issue-list-section\s*\{([^}]*)\}/)
    expect(block, '.project-issue-list-section rule').toBeTruthy()
    const minHeight = Number(block![1]!.match(/min-height:\s*(\d+)px/)?.[1] ?? 0)
    expect(minHeight).toBeGreaterThanOrEqual(240)
  })

  it('115 keeps columns left-to-right in header order and gives spare width only to the title', () => {
    const columns = gridColumns(issueListSource())
    expect(columns).toHaveLength(7)
    // Title is the only flexible column; every deterministic column is fixed.
    expect(columns[1]).toBe('minmax(0,1fr)')
    expect(columns.filter((column) => column.includes('fr'))).toEqual(['minmax(0,1fr)'])
    expect(columns).toEqual(['40px', 'minmax(0,1fr)', '128px', '112px', '48px', '44px', '132px'])

    const source = issueListSource()
    expect(source).toMatch(/\.issue-list-head,\s*\.issue-row\s*\{[^}]*grid-template-columns:/s)
    expect(source).toMatch(/\.issue-list-head,\s*\.issue-row\s*\{[^}]*min-width:\s*760px/s)
    // The shared ListSurface owns the horizontal scroll model.
    expect(listSurfaceSource()).toMatch(/\.ui-list-surface--scroll\s*\{[^}]*overflow:\s*auto/s)
    expect(source).toMatch(/\.issue-row-title\s*\{[^}]*min-width:\s*0/s)
  })

  it('147 gives issue-list its own bounded scroll container with a sticky header', () => {
    const source = issueListSource()
    // Surface + sticky-head primitives are now shared (ListSurface + .ui-list-head).
    const surface = listSurfaceSource()
    const surfaceRule = surface.match(/\.ui-list-surface\s*\{([^}]*)\}/)
    expect(surfaceRule, '.ui-list-surface rule').toBeTruthy()
    expect(surfaceRule![1]!).toMatch(/border:\s*1px solid var\(--hair\)/)
    expect(surfaceRule![1]!).toMatch(/border-radius:/)
    expect(surfaceRule![1]!).toMatch(/background:/)
    const scrollRule = surface.match(/\.ui-list-surface--scroll\s*\{([^}]*)\}/)
    expect(scrollRule, '.ui-list-surface--scroll rule').toBeTruthy()
    expect(scrollRule![1]!).toMatch(/max-height:\s*(min\([^)]*\)|\d+px)/)
    expect(scrollRule![1]!).toMatch(/overflow:\s*auto/)
    expect(source).toMatch(/<ListSurface[^>]*test-id="issue-list"/s)
    expect(source).toMatch(/class="ui-list-head issue-list-head"/)
    const headRule = appCssSource().match(/\.ui-list-head\s*\{([^}]*)\}/)
    expect(headRule, '.ui-list-head rule').toBeTruthy()
    expect(headRule![1]).toMatch(/position:\s*sticky/)
    expect(headRule![1]).toMatch(/top:\s*0/)
    expect(headRule![1]).toMatch(/background:/)
  })
})

/* -------------------------------------------------------------------------- */
/* issue #115 T1a Wave2: project-shell source CSS contracts                   */
/* -------------------------------------------------------------------------- */

// Moved verbatim from test/smoke/project-shell.test.ts (pure CSS / source
// regex assertions that read ProjectPageHeader.vue / DesktopProjectPage.vue /
// ProjectPlaybookPanel.vue / IssueDetail.vue and the UI skill docs).
// Assertions, regexes and messages are unchanged.

describe('issue #115 T1a Wave2: project-shell source CSS contracts', () => {
  it('172 header source: shared header dimensions, ghost back column and 40px gear', () => {
    // The header is one shared component with the same dimensions on every page.
    const headerSource = read('src/components/project/ProjectPageHeader.vue')
    const css = headerSource.slice(headerSource.indexOf('<style scoped>'))
    // 208: the far-right actions (gear) centre vertically against the whole
    // header; back and title copy stay top-aligned inside the main column.
    expect(css).toMatch(/\.project-page-head\s*\{[^}]*align-items:\s*center/s)
    expect(css).toMatch(/\.project-page-head-main\s*\{[^}]*align-items:\s*flex-start/s)
    expect(css).toMatch(/\.project-locator-actions\s*\{[^}]*align-items:\s*center/s)
    expect(css).not.toMatch(/align-items:\s*flex-end/)
    // 208: rounded ghost back column: arrow on top, caption below; no border/background until hover.
    const backRule = css.match(/\.project-back-button\s*\{([^}]*)\}/)
    expect(backRule, '.project-back-button rule').toBeTruthy()
    expect(backRule![1]).toMatch(/flex-direction:\s*column/)
    expect(backRule![1]).toMatch(/align-items:\s*center/)
    expect(Number(backRule![1]!.match(/min-height:\s*([\d.]+)px/)?.[1] ?? 0)).toBeGreaterThanOrEqual(40)
    expect(backRule![1]).toMatch(/border-radius:\s*10px/)
    expect(backRule![1]).toMatch(/border:\s*1px solid transparent/)
    expect(backRule![1]).toMatch(/background:\s*transparent/)
    expect(css).toMatch(/\.project-back-button:hover\s*\{[^}]*background:/s)
    expect(css).toMatch(/\.project-back-button:focus-visible\s*\{[^}]*outline:/s)
    const captionRule = css.match(/\.project-back-caption\s*\{([^}]*)\}/)
    expect(captionRule, '.project-back-caption rule').toBeTruthy()
    expect(Number(captionRule![1]!.match(/font-size:\s*([\d.]+)px/)?.[1] ?? 0)).toBeLessThanOrEqual(12)
    // 208: the caption is centred under the arrow inside the vertical back column.
    expect(captionRule![1]).toMatch(/text-align:\s*center/)
    expect(captionRule![1]).not.toMatch(/align-self:\s*flex-end/)
    // 185: the project settings gear shares the same 40px circular ghost look.
    const menuRule = read('src/components/project/DesktopProjectPage.vue').match(/\.project-menu-button\s*\{([^}]*)\}/)
    expect(menuRule, '.project-menu-button rule').toBeTruthy()
    expect(menuRule![1]).toMatch(/width:\s*40px/)
    expect(menuRule![1]).toMatch(/height:\s*40px/)
    expect(menuRule![1]).toMatch(/border-radius:\s*999px/)
    expect(menuRule![1]).toMatch(/border:\s*1px solid transparent/)
    expect(menuRule![1]).toMatch(/background:\s*transparent/)
    const pageSource = read('src/components/project/DesktopProjectPage.vue')
    expect(pageSource).toContain("import ProjectPageHeader from './ProjectPageHeader.vue'")
    expect(pageSource).toMatch(/<ListToolbar title="列表"[\s\S]*?<Button[\s\S]*?projects-create[\s\S]*?<\/ListToolbar>/)
  })

  it('193 header source: top-aligned main column keeps a fixed min-height', () => {
    // Fixed min-height on the main column reserves the description line so the
    // content below also keeps its place across routes.
    const headerSource = read('src/components/project/ProjectPageHeader.vue')
    const css = headerSource.slice(headerSource.indexOf('<style scoped>'))
    expect(css).toMatch(/\.project-page-head\s*\{[^}]*align-items:\s*center/s)
    expect(css).toMatch(/\.project-page-head-main\s*\{[^}]*align-items:\s*flex-start/s)
    expect(css).toMatch(/\.project-page-head-main\s*\{[^}]*min-height:/s)
    expect(css).toMatch(/\.project-locator-actions\s*\{[^}]*align-items:\s*center/s)
  })

  it('208 header source: actions centred, main flex-start and a reserved min-height', () => {
    const headerSource = read('src/components/project/ProjectPageHeader.vue')
    const css = headerSource.slice(headerSource.indexOf('<style scoped>'))
    const headRule = css.match(/\.project-page-head\s*\{([^}]*)\}/)
    expect(headRule?.[1]).toMatch(/align-items:\s*center/)
    const mainRule = css.match(/\.project-page-head-main\s*\{([^}]*)\}/)
    expect(mainRule?.[1]).toMatch(/align-items:\s*flex-start/)
    expect(Number(mainRule?.[1]!.match(/min-height:\s*([\d.]+)px/)?.[1] ?? 0)).toBeGreaterThanOrEqual(60)
    const actionsRule = css.match(/\.project-locator-actions\s*\{([^}]*)\}/)
    expect(actionsRule?.[1]).toMatch(/align-items:\s*center/)
  })

  it('221 header source: enlarged back arrow, left-shifted back column and compact caption', () => {
    const headerSource = read('src/components/project/ProjectPageHeader.vue')
    const css = headerSource.slice(headerSource.indexOf('<style scoped>'))
    const iconRule = css.match(/\.project-back-icon\s*\{([^}]*)\}/)
    expect(iconRule, '.project-back-icon rule').toBeTruthy()
    expect(Number(iconRule![1]!.match(/width:\s*([\d.]+)px/)?.[1] ?? 0)).toBeGreaterThanOrEqual(24)
    // The left shift belongs to the whole back column (not the icon alone) so
    // the caption stays centred under the enlarged arrow (15-admin-issues e2e).
    expect(iconRule![1]).toMatch(/margin:\s*0;/)
    const backRule = css.match(/\.project-page-head-back\s*\{([^}]*)\}/)
    expect(backRule, '.project-page-head-back rule').toBeTruthy()
    expect(backRule![1]).toMatch(/margin-left:\s*calc\(var\(--space-3\)\s*\*\s*-1\)/)
    const captionRule = css.match(/\.project-back-caption\s*\{([^}]*)\}/)
    expect(captionRule, '.project-back-caption rule').toBeTruthy()
    expect(Number(captionRule![1]!.match(/font-size:\s*([\d.]+)px/)?.[1] ?? 99)).toBeLessThanOrEqual(10.5)
    const copyRule = css.match(/\.project-page-head-copy\s*\{([^}]*)\}/)
    expect(copyRule, '.project-page-head-copy rule').toBeTruthy()
    expect(copyRule![1]).toMatch(/grid-template-columns:\s*minmax\(0,\s*1fr\)/)
    expect(css).not.toMatch(/flex-wrap:\s*wrap/)
  })

  it('184 adds a project UI skill banning left-border selected states and removes the remaining left bars', () => {
    const root = resolve(webRoot, '..')
    const skill = readFileSync(join(root, '.agents/skills/ui/SKILL.md'), 'utf8')
    expect(skill).toMatch(/^---\nname: ui\n/)
    expect(skill).toContain('左侧')
    expect(skill).toContain('border')
    expect(skill).toContain('圆角填充')
    expect(skill).toContain('ghost')
    expect(skill).toContain('nav-item.active')
    const agents = readFileSync(join(root, 'AGENTS.md'), 'utf8')
    expect(agents).toMatch(/\|\s*改 UI[^|]*\|\s*`ui`\s*\|/)
    const readme = readFileSync(join(root, 'docs/README.md'), 'utf8')
    expect(readme).toContain('`ui`')

    const playbookSource = read('src/components/project/ProjectPlaybookPanel.vue')
    const playbookStyle = playbookSource.slice(playbookSource.indexOf('<style scoped>'))
    expect(playbookStyle).not.toMatch(/\.playbook-toc-item\s*\{[^}]*border-left:/s)
    expect(playbookStyle).not.toMatch(/\.playbook-toc-item\.active\s*\{[^}]*border-left-color/s)
    const activeToc = playbookStyle.match(/\.playbook-toc-item\.active\s*\{([^}]*)\}/)
    expect(activeToc, '.playbook-toc-item.active rule').toBeTruthy()
    expect(activeToc![1]).toMatch(/background:/)

    const issueDetail = read('src/components/project/IssueDetail.vue')
    expect(issueDetail).not.toContain('box-shadow: inset 2px 0 0')
  })
})

/* -------------------------------------------------------------------------- */
/* issue #115 T1a Wave2: room-list-page source CSS contracts                  */
/* -------------------------------------------------------------------------- */

// Moved verbatim from test/smoke/room-list-page.test.ts (pure CSS / source
// regex assertions that read DesktopLeaderPage.vue / DesktopLeaderIndex.vue /
// TeamAvatar.vue / app.css). Assertions, regexes and messages are unchanged.

describe('issue #115 T1a Wave2: room-list-page source CSS contracts', () => {
  it('176 room header source: body padding parity and centred settings gear', () => {
    const pageSource = read('src/components/leader/DesktopLeaderPage.vue')
    const appCss = read('src/styles/app.css')
    // Header inset mirrors the message area: 14px top/bottom, 20px sides on
    // desktop (the same values as .room-body), 12px/16px on mobile.
    expect(pageSource).toMatch(/\.room-head \{ padding: var\(--space-3-5\) var\(--space-5\); \}/)
    expect(pageSource).toMatch(/\.room-head \{ padding: var\(--space-3\) var\(--space-4\); \}/)
    expect(appCss).toMatch(/\.room-body \{ padding: var\(--space-3-5\) var\(--space-5\) var\(--space-5\); \}/)
    // The gear is positioned inside the measured header column (not the card
    // edge) and vertically centered on the 24px header row.
    expect(appCss).toMatch(/\.room-head-inner \{ position: relative; \}/)
    expect(appCss).toMatch(/\.room-config-entry \{ position: absolute; right: 0; top: 50%; transform: translateY\(-50%\); \}/)
    expect(appCss).not.toMatch(/\.room-config-entry \{[^}]*top:\s*15px/)
  })

  it('194 room list source: nav-style left highlight bar in list and rail', () => {
    const appCss = read('src/styles/app.css')
    // Same copper rounded bar as .nav-item.active::before.
    expect(appCss).toMatch(/\.nav-item\.active::before \{[^}]*width:\s*2px;[^}]*border-radius:\s*2px;[^}]*background:\s*var\(--copper\)/)
    expect(appCss).toMatch(
      /\.leader-row\.active::before \{[^}]*content:\s*"";[^}]*position:\s*absolute;[^}]*width:\s*2px;[^}]*border-radius:\s*2px;[^}]*background:\s*var\(--copper\)/,
    )
    expect(appCss).toMatch(/\.leader-row\.active::before \{\s*left:\s*calc\(var\(--space-2-5\) \* -1\);\s*\}/)
    // The list column must not clip the bar outside the row: the scroll
    // container starts 12px left of the rows and rows keep their padding, so
    // the bar sits in the gutter and never overlaps the avatar.
    expect(appCss).toMatch(
      /\.leader-index \{\s*display:\s*flex;\s*flex-direction:\s*column;\s*min-height:\s*0;\s*overflow:\s*visible;\s*\}/,
    )
    expect(appCss).toMatch(
      /\.leader-index > \.leader-index-inner \{[^}]*margin-left: calc\(var\(--space-3\) \* -1\);[^}]*padding-left: var\(--space-3\);/,
    )
  })

  it('aligns the avatar with the room name and keeps a stable rail animation anchor', () => {
    const appCss = read('src/styles/app.css')
    // 141/142: three-line rows are top-aligned; avatar top = room name top.
    expect(appCss).toMatch(/\.leader-layout:not\(\.is-open\) \.leader-row \{[^}]*align-items:\s*flex-start/)
    expect(appCss).toMatch(/\.leader-layout:not\(\.is-open\) \.leader-row \{[^}]*padding:\s*var\(--space-3\) var\(--space-5\) var\(--space-2-5\)/)
    expect(appCss).toMatch(/\.leader-layout:not\(\.is-open\) \.leader-row \.leader-main \{[^}]*align-self:\s*flex-start/)
    // 143: collapsed rail keeps the same avatar anchor (left/top padding) and
    // fades text instead of removing it, so width transitions do not jump.
    expect(appCss).toMatch(/\.leader-layout\.is-open \.leader-row \{[^}]*padding:\s*var\(--space-3\) 0 var\(--space-2-5\) var\(--space-5\)/)
    expect(appCss).toMatch(/\.leader-layout\.is-open \.leader-row \.ui-row__leading \{[^}]*transform:\s*none/)
    expect(appCss).toMatch(/\.leader-layout\.is-open \.leader-row \.leader-main \{[^}]*display:\s*grid/)
    expect(appCss).toMatch(/\.leader-layout\.is-open \.leader-row \.leader-main \{[^}]*opacity:\s*0/)
    expect(appCss).toMatch(/\.leader-layout:not\(\.is-open\) \.leader-row \.leader-main \{[^}]*opacity:\s*1/)
    expect(appCss).toMatch(/\.leader-index \{[^}]*transition:\s*width \.32s var\(--ease\), flex-basis \.32s var\(--ease\)/)
    expect(appCss).toMatch(/\.leader-rail-name \{[^}]*top:\s*calc\(var\(--space-3\) \+ 32px \+ var\(--space-1-5\)\)/)
  })

  it('constrains its 2×2 tracks so cells cannot outgrow the fixed box (feedback 135)', () => {
    const sfc = read('src/components/ui/TeamAvatar.vue')
    const style = sfc.slice(sfc.indexOf('<style'))
    // The fixed-size root must pin both of its own tracks, otherwise its auto
    // row grows to the grid's content height and the rows overflow the box.
    expect(style).toMatch(/\.team-avatar\s*\{[^}]*grid-template-columns:\s*minmax\(0,\s*1fr\)/)
    expect(style).toMatch(/\.team-avatar\s*\{[^}]*grid-template-rows:\s*minmax\(0,\s*1fr\)/)
    // The 2×2 rows and columns share the inner box equally, with min 0.
    expect(style).toMatch(/\.team-avatar-grid\s*\{[^}]*grid-template-columns:\s*repeat\(2,\s*minmax\(0,\s*1fr\)\)/)
    expect(style).toMatch(/\.team-avatar-grid\s*\{[^}]*grid-template-rows:\s*repeat\(2,\s*minmax\(0,\s*1fr\)\)/)
    // Cells lay out as blocks without the inherited line-box strut, and the
    // avatar child is a block filling the cell.
    expect(style).toMatch(/\.team-avatar-cell\s*\{[^}]*line-height:\s*0/)
    expect(style).toMatch(/\.team-avatar-cell :deep\(\.avatar\)\s*\{[^}]*display:\s*block/)
  })

  it('hides the list scrollbar, keeps it scrollable, and blocks horizontal overflow', () => {
    const sfc = read('src/components/leader/DesktopLeaderIndex.vue')
    const style = sfc.slice(sfc.indexOf('<style'))
    // Strip block comments so explanatory prose cannot satisfy or trip the
    // declaration assertions below.
    const inner = (style.match(/\.leader-index-inner\s*\{[^}]*\}/)?.[0] ?? '').replace(/\/\*[\s\S]*?\*\//g, '')
    expect(inner).toMatch(/scrollbar-width:\s*none/)
    expect(inner).toMatch(/overflow-x:\s*hidden/)
    expect(inner).toMatch(/min-width:\s*0/)
    // #96: the -12px gutter must not be re-clamped; a max-width here squeezes
    // the inner's margin box to the aside width and clips the list on the right.
    expect(inner).not.toMatch(/max-width/)
    expect(style).toMatch(/\.leader-index-inner::-webkit-scrollbar\s*\{[^}]*display:\s*none/)

    // The list still scrolls vertically (wheel / keyboard) in the desktop layout.
    const appCss = read('src/styles/app.css')
    expect(appCss).toMatch(/\.leader-index > \.leader-index-inner \{[^}]*overflow-y:\s*auto/)
    // The gutter that keeps the active row's ::before bar visible stays in place.
    expect(appCss).toMatch(
      /\.leader-index > \.leader-index-inner \{[^}]*margin-left: calc\(var\(--space-3\) \* -1\);[^}]*padding-left: var\(--space-3\);/,
    )
    // Rail labels stay clipped inside the collapsed sidebar.
    expect(style).toMatch(/:global\(\.leader-layout\.is-open \.leader-rail-meta\)\s*\{[^}]*max-width:\s*100%/)
  })

  it('also hides the archived toggle on narrow screens (max-width: 720px)', () => {
    const sfc = read('src/components/leader/DesktopLeaderIndex.vue')
    const style = sfc.slice(sfc.indexOf('<style'))
    expect(style).toMatch(
      /@media\s*\(max-width:\s*720px\)\s*\{\s*\.archived-toggle\s*\{\s*display:\s*none;\s*\}\s*\}/,
    )
  })

  it('keeps every :global() selector whole so Vue cannot mangle the scoped CSS (regression)', () => {
    const sfc = read('src/components/leader/DesktopLeaderIndex.vue')
    const style = sfc.slice(sfc.indexOf('<style'))
    const css = style.replace(/\/\*[\s\S]*?\*\//g, '')
    // Vue's scoped compiler turns `global(A) B { ... }` into `A { ... }`,
    // dropping B; that once hid the whole leader layout. Each :global(...) must
    // wrap the complete selector, so only `{` may follow its closing paren.
    const re = /:global\(/g
    const trailing: string[] = []
    let match: RegExpExecArray | null
    while ((match = re.exec(css))) {
      let depth = 1
      let i = match.index + match[0].length
      while (i < css.length && depth > 0) {
        if (css[i] === '(') depth++
        else if (css[i] === ')') depth--
        i++
      }
      const brace = css.indexOf('{', i)
      trailing.push(css.slice(i, brace < 0 ? undefined : brace).trim())
    }
    expect(trailing.length).toBeGreaterThan(0)
    expect(trailing).toEqual(trailing.map(() => ''))
    // The resizer-hiding rule stays inside a single :global(...).
    expect(style).toMatch(
      /:global\(\.leader-layout:not\(\.is-narrow\) \.leader-index-resizer\)\s*\{\s*display:\s*none;\s*\}/,
    )
  })
})

/* -------------------------------------------------------------------------- */
/* issue #115 T1a Wave2: issue-detail source CSS contracts                    */
/* -------------------------------------------------------------------------- */

// Moved verbatim from test/smoke/issue-detail.test.ts (pure CSS / source regex
// assertions that read IssueDetail.vue). Assertions, regexes and messages are
// unchanged.

describe('issue #115 T1a Wave2: issue-detail source CSS contracts', () => {
  it('118 places the check/cancel icon pair at the bottom-right of the section and keeps the empty Frame copy', () => {
    const source = read('src/components/project/IssueDetail.vue')
    const css = source.slice(source.indexOf('<style scoped>'))
    expect(css).toMatch(/\.issue-edit-actions\s*\{[^}]*justify-content:\s*space-between/s)
    expect(css).toMatch(/\.issue-edit-icons\s*\{[^}]*margin-left:\s*auto/s)
    expect(css).toMatch(/\.issue-direct-edit\s*\{[^}]*cursor:\s*text/s)
    const goalPart = source.slice(
      source.indexOf('data-testid="issue-goal-section"'),
      source.indexOf('data-testid="issue-frame-section"'),
    )
    expect(goalPart).not.toContain('issue-goal-edit')
    expect(goalPart.indexOf('issue-goal-input')).toBeLessThan(goalPart.indexOf('issue-goal-actions'))
    expect(goalPart.indexOf('issue-goal-actions')).toBeLessThan(goalPart.indexOf('issue-goal-view'))
    const framePart = source.slice(
      source.indexOf('data-testid="issue-frame-section"'),
      source.indexOf('data-testid="issue-tasks"'),
    )
    expect(framePart).not.toContain('issue-frame-edit')
    expect(framePart).toContain('issue-frame-empty')
  })

  it('062 source: issue change card is bounded and scrolls vertically', () => {
    const source = read('src/components/project/IssueDetail.vue')
    const css = source.slice(source.indexOf('<style scoped>'))
    expect(css).toMatch(/\.issue-change-card\s*\{[^}]*max-height\s*:/s)
    expect(css).toMatch(/\.issue-change-card\s*\{[^}]*overflow-y\s*:\s*auto/s)
  })

  it('064 source: issue detail header removes the shared bottom divider', () => {
    const source = read('src/components/project/IssueDetail.vue')
    const css = source.slice(source.indexOf('<style scoped>'))
    // The shared .issue-detail-head rule draws a bottom border; the component
    // must remove it so the next section's top border is the only divider.
    expect(css).toMatch(/\.issue-detail-head\s*\{[^}]*border-bottom\s*:\s*(0|none)/s)
  })

  it('148 issue tags share one font-size/line-height/height/padding treatment', () => {
    const source = read('src/components/project/IssueDetail.vue')
    const css = source.slice(source.indexOf('<style scoped>'))
    const rule = (selector: string) => {
      const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
      const match = css.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))
      expect(match, `${selector} rule`).toBeTruthy()
      return match![1]!
    }
    const sizeOf = (body: string) => Number(body.match(/font-size:\s*([\d.]+)px/)?.[1] ?? 0)
    const base = rule('.issue-tag')
    expect(sizeOf(base)).toBe(11.5)
    expect(base).toMatch(/line-height:\s*1\.4/)
    expect(base).toMatch(/min-height:\s*28px/)
    expect(base).toMatch(/padding:\s*2px 10px/)
    // Status / key / note / select trigger / task count / inflight chip all match.
    expect(sizeOf(rule('.issue-tag--status'))).toBe(sizeOf(base))
    expect(sizeOf(rule('.issue-tag-key'))).toBe(sizeOf(base))
    expect(sizeOf(rule('.issue-tag-note'))).toBe(sizeOf(base))
    expect(sizeOf(rule('.issue-task-count'))).toBe(sizeOf(base))
    expect(sizeOf(rule('.issue-tag-list .issue-inflight-chip'))).toBe(sizeOf(base))
    const trigger = css.match(/\.issue-tag--select :deep\(\.ui-select-trigger\)\s*\{([^}]*)\}/)
    expect(trigger, '.issue-tag--select trigger rule').toBeTruthy()
    expect(sizeOf(trigger![1]!)).toBe(sizeOf(base))
    expect(rule('.issue-tag--select')).toMatch(/padding:\s*2px 10px/)
  })
})

/* -------------------------------------------------------------------------- */
/* issue #115 T1a Wave2: agent-config-page + cos-status source CSS contracts  */
/* -------------------------------------------------------------------------- */

// Moved verbatim from test/smoke/agent-config-page.test.ts and
// test/smoke/cos-status.test.ts (pure CSS / source regex assertions that read
// LeaderConfig.vue / settings.css / AppTopbar.vue). Assertions, regexes and
// messages are unchanged.

describe('issue #115 T1a Wave2: agent-config-page + cos-status source CSS contracts', () => {
  it('styles config header icon buttons square and centered with ~18px icons (feedback 211)', () => {
    const files = [
      'src/components/LeaderConfig.vue',
    ]
    for (const file of files) {
      const source = read(file)
      const match = source.match(/\.config-icon-btn\s*\{([^}]*)\}/)
      expect(match, file).not.toBeNull()
      const rule = match?.[1] ?? ''
      expect(rule, file).toContain('width: 32px')
      expect(rule, file).toContain('height: 32px')
      expect(rule, file).toContain('padding: 0')
      expect(rule, file).toContain('display: inline-flex')
      expect(rule, file).toContain('align-items: center')
      expect(rule, file).toContain('justify-content: center')
    }
    // Feedback 209: switch rows keep the left label and the switch aligned on
    // the same center line.
    const settingsCss = read('src/styles/settings.css')
    expect(settingsCss).toMatch(/\.ui-field--row[^{]*\.switch[^{]*\{[^}]*align-items:\s*center/)
  })

  it('cos status pill source: centered pill, tag, text, shortcut, name, phase and dot contracts', () => {
    // Centered at the top: absolute 50% left/top with translate(-50%, -50%).
    const source = read('src/components/AppTopbar.vue')
    const statusRule = /\.cos-status\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(statusRule).toMatch(/position:\s*absolute/)
    expect(statusRule).toMatch(/left:\s*50%/)
    expect(statusRule).toMatch(/top:\s*50%/)
    expect(statusRule).toMatch(/transform:\s*translate\(-50%,\s*-50%\)/)
    // 192: readable 13-14px ink text, constrained so it never overlaps brand/right.
    expect(statusRule).toMatch(/font-size:\s*1[34]px/)
    expect(statusRule).toMatch(/color:\s*var\(--ink\)/)
    expect(statusRule).toMatch(/max-width:\s*calc\(100% - \d+px\)/)
    const tagRule = /\.cos-status-tag\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(tagRule).toMatch(/border:\s*1px solid var\(--hair/)
    expect(tagRule).toMatch(/border-radius:/)
    expect(tagRule).toMatch(/background:\s*var\(--sheet-2\)/)
    // 197: unified 32px pill with hairline border, sheet background and hover.
    expect(statusRule).toMatch(/height:\s*32px/)
    expect(statusRule).toMatch(/border:\s*1px solid var\(--hair\)/)
    expect(statusRule).toMatch(/border-radius:\s*999px/)
    expect(statusRule).toMatch(/background:\s*var\(--sheet\)/)
    expect(source).toMatch(/\.cos-status:hover\s*\{[^}]*border-color:\s*var\(--hair-strong\)/)
    const textRule = /\.cos-status-text\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(textRule).toMatch(/display:\s*(inline-)?flex/)
    expect(textRule).toMatch(/align-items:\s*center/)
    expect(textRule).toMatch(/gap:/)
    const shortcutRule = /\.cos-status-shortcut\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(shortcutRule).toMatch(/font-family:\s*var\(--mono\)/)
    expect(shortcutRule).toMatch(/box-shadow:/)
    const nameRule = /\.cos-status-name\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(nameRule).toMatch(/color:\s*var\(--ink\)/)
    expect(nameRule).toMatch(/font-weight:\s*[56]00/)
    // #110: the site chip (and its CSS) is removed from the topbar.
    expect(source).not.toContain('cos-status-site')
    const phaseRule = /\.cos-status-phase\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(phaseRule).toMatch(/display:\s*(inline-)?flex/)
    expect(phaseRule).toMatch(/font-weight:\s*[56]00/)
    const dotRule = /\.cos-status-dot\s*\{([^}]*)\}/.exec(source)?.[1] ?? ''
    expect(dotRule).toMatch(/border-radius:\s*50%/)
    expect(source).toMatch(/\.cos-status\.is-thinking\s+\.cos-status-dot[^{]*\{[^}]*background:/)
    expect(source).toMatch(/\.cos-status\.is-working\s+\.cos-status-phase[^{]*\{[^}]*color:\s*var\(--copper-ink\)/)
    expect(source).toMatch(/\.cos-status\.is-bad\s+\.cos-status-dot[^{]*\{[^}]*background:\s*var\(--red\)/)
    expect(source).toContain('@media (prefers-reduced-motion: reduce)')
    expect(source).not.toContain("import Avatar from './ui/Avatar.vue'")
  })
})
