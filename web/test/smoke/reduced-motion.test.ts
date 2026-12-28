import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// Static review UI-20: toast and button spinner animations must honour
// `prefers-reduced-motion: reduce`. jsdom has no stylesheet cascade, so these
// checks read the real SFC style blocks.

function read(rel: string): string {
  return readFileSync(resolve(process.cwd(), rel), 'utf8')
}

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
