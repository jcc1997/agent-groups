import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// Static review UI-04: undefined CSS custom properties.
// jsdom does not resolve var() fallbacks, so these checks read the real source
// files: every var(--name) reference in web/src must resolve to a definition
// (`--name:`) in the same source tree, and the reported surfaces must use the
// real theme tokens / mobile safe-area fallback.

const webRoot = process.cwd()
const srcRoot = resolve(webRoot, 'src')

function read(rel: string): string {
  return readFileSync(resolve(webRoot, rel), 'utf8')
}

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

function contrast(a: string, b: string): number {
  const rgb = (hex: string) => {
    let value = hex.replace('#', '')
    if (value.length === 3) value = value.split('').map((c) => c + c).join('')
    return [0, 2, 4].map((i) => parseInt(value.slice(i, i + 2), 16))
  }
  const luminance = (hex: string) => {
    const channel = (value: number) => {
      const c = value / 255
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
    }
    const [r, g, b] = rgb(hex)
    return 0.2126 * channel(r!) + 0.7152 * channel(g!) + 0.0722 * channel(b!)
  }
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi! + 0.05) / (lo! + 0.05)
}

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

    const app = read('src/styles/app.css')
    const light = tokenBlock(app, /:root\s*\{([\s\S]*?)\}/)
    const dark = tokenBlock(app, /html\[data-theme="dark"\]\s*\{([\s\S]*?)\}/)
    for (const [theme, tokens] of [['light', light], ['dark', dark]] as const) {
      expect(tokens['--cover-fg'], `${theme} --cover-fg`).toBeDefined()
      expect(contrast(tokens['--cover-fg']!, tokens['--ink']!), `${theme} cover-fg/ink`).toBeGreaterThanOrEqual(4.5)
    }
    expect(dark['--cover-fg']).not.toBe(light['--cover-fg'])
  })
})
