import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// jsdom has no stylesheet cascade, so these checks read the real CSS sources:
// generic Markdown tables get a visible token border, while chat tables keep
// their own scoped border (more specific, same property -> no doubled edge).

const webRoot = process.cwd()
const appCss = readFileSync(resolve(webRoot, 'src/styles/app.css'), 'utf8')
const tokensCss = readFileSync(resolve(webRoot, 'src/styles/tokens.css'), 'utf8')
const messageWidthCss = readFileSync(resolve(webRoot, 'src/styles/message-width.css'), 'utf8')

/** Returns all declaration bodies whose selector list lists `selector` verbatim. */
function ruleBodies(css: string, selector: string): string {
  const bodies: string[] = []
  for (const match of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const selectors = match[1]!.split(',').map((part) => part.trim())
    if (selectors.includes(selector)) bodies.push(match[2]!)
  }
  if (bodies.length === 0) throw new Error(`missing CSS rule: ${selector}`)
  return bodies.join(' ')
}

describe('markdown table borders', () => {
  it('generic .md-table cells get a visible theme-token border', () => {
    const cells = ruleBodies(appCss, '.md-table td')
    expect(cells).toMatch(/border:\s*1px solid var\(--hair\)/)
    expect(cells).toMatch(/padding:\s*var\(--space-0-5\)\s+var\(--space-1-5\)/)
    expect(ruleBodies(appCss, '.md-table th')).toMatch(/background:\s*var\(--sheet-2\)/)
  })

  it('border tokens resolve in both light and dark themes', () => {
    const darkStart = tokensCss.indexOf('html[data-theme="dark"]')
    expect(darkStart).toBeGreaterThan(0)
    const light = tokensCss.slice(0, darkStart)
    const dark = tokensCss.slice(darkStart)
    expect(light).toMatch(/--hair:\s*#/)
    expect(dark).toMatch(/--hair:\s*#/)
    expect(light).toMatch(/--sheet-2:\s*#/)
    expect(dark).toMatch(/--sheet-2:\s*#/)
  })

  it('chat-scoped tables keep their own border and are not targeted by app.css', () => {
    expect(ruleBodies(messageWidthCss, '.msg-text .md-table td')).toMatch(
      /border:\s*1px solid var\(--hair\)/,
    )
    expect(appCss).not.toMatch(/\.msg-text(?:-rich)?\s+\.md-table/)
  })
})
