import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const read = (p: string) => readFileSync(resolve(process.cwd(), p), 'utf8')

describe('mobile batch 2c residuals (issue #125)', () => {
  it('A-04: Dashboard leader rows expose inline labels for the stacked <=720 layout', () => {
    const sfc = read('src/components/dashboard/DashboardPage.vue')
    expect(sfc).toContain('data-label="Issue"')
    expect(sfc).toContain('data-label="Niuma"')
    expect(sfc).toContain('data-label="Token"')
    expect(sfc).toContain('data-label="运行"')
    expect(sfc).toContain('data-label="节点"')
    expect(sfc).toMatch(/\.dash-table \{ min-width: 0; \}/)
    expect(sfc).toMatch(/\.dash-table__row--head \{ display: none; \}/)
    expect(sfc).toMatch(/\.dash-table__row \{\s*display: flex;\s*flex-wrap: wrap;/)
    expect(sfc).toMatch(/\.dash-cell\[data-label\]::before \{\s*content: attr\(data-label\) " ";/)
    // Desktop 7-column grid stays intact.
    expect(sfc).toMatch(/\.dash-table \{\s*display: grid;\s*min-width: 760px;/)
  })

  it('A-05/M8/A-09/A-10: app.css <=720 overrides (desktop rules untouched)', () => {
    const css = read('src/styles/app.css')
    const tail = css.slice(css.lastIndexOf('@media (max-width: 720px)'))
    expect(tail).toMatch(/\.page-title \{ font-size: 28px; \}/)
    // Phone topbar stays 48px; T125-3d adds the notch safe-top inset on top.
    expect(tail).toMatch(
      /\.topbar \{\s*height: calc\(48px \+ var\(--safe-top, 0px\)\);\s*flex: 0 0 calc\(48px \+ var\(--safe-top, 0px\)\);/,
    )
    expect(tail).toMatch(/\.md-table > table \{ min-width: 520px; \}/)
    expect(tail).toMatch(/\.md-table th \{ white-space: nowrap; \}/)
    expect(tail).toMatch(
      /pre\.md-code-block\[data-md-copy-ready\] \{ padding-top: calc\(var\(--space-2\) \+ 20px\); \}/,
    )
    // Desktop rules remain the source of truth above 720px.
    expect(css).toMatch(/\.md-table > table \{ min-width: 100%; border-collapse: collapse; \}/)
    expect(css).toMatch(/\.topbar \{ height: var\(--layout-topbar\); flex: 0 0 var\(--layout-topbar\);/)
    expect(css).toMatch(/\.page-title \{ font-size: 32px; line-height: 1\.1; \}/)
  })
})
