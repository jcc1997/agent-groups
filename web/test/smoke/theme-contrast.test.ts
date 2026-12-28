import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// Static review UI-01 / UI-03: dark-theme contrast.
// jsdom has no stylesheet cascade, so these checks read the real CSS sources:
// the settings page must not shadow global color tokens, hardcoded whites on
// copper fills must use the theme token, and the token pairs must stay
// readable (WCAG AA >= 4.5:1) in both light and dark themes.

function read(rel: string): string {
  return readFileSync(resolve(process.cwd(), rel), 'utf8')
}

const appCss = read('src/styles/app.css')

function tokenBlock(selector: RegExp): Record<string, string> {
  const match = appCss.match(selector)
  const body = match?.[1] ?? ''
  const tokens: Record<string, string> = {}
  for (const entry of body.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    tokens[entry[1]!] = entry[2]!.trim()
  }
  return tokens
}

const lightTokens = tokenBlock(/:root\s*\{([\s\S]*?)\}/)
const darkTokens = tokenBlock(/html\[data-theme="dark"\]\s*\{([\s\S]*?)\}/)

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
