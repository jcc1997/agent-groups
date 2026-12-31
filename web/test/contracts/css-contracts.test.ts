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
