// S1 plugin-form spike: minimal Host-only probe plugin.
// Proves: the bundle was installed into the profile and its `apply` ran inside the Host process.
// The reported version is read from this package's own package.json, so a version switch can be
// observed from stdout alone (no model, no login, no network).
import { appendFileSync, readFileSync } from 'node:fs'

const pkg = JSON.parse(readFileSync(new URL('./package.json', import.meta.url), 'utf8'))

function record(event) {
  const path = process.env.S1_PROBE_LOG
  if (!path) return
  try {
    appendFileSync(
      path,
      `${JSON.stringify({ event, version: pkg.version, pid: process.pid, dshHome: process.env.DSH_HOME ?? '', ts: Date.now() })}\n`,
    )
  } catch {
    /* diagnostics only */
  }
}

export const name = 'ag-s1-probe'

export function apply(ctx) {
  console.log(`[ag-s1-probe] active version=${pkg.version} pid=${process.pid} dshHome=${process.env.DSH_HOME ?? ''}`)
  record('active')
  ctx.effect(() => {
    return () => {
      console.log(`[ag-s1-probe] disposed version=${pkg.version} pid=${process.pid}`)
      record('disposed')
    }
  })
}
