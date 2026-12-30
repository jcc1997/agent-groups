#!/usr/bin/env node
// Static validation for scripts/changed-checks.frontend.json (issue #67/#68).
// No network, no test execution: only reads files and runs the pure planner.
//
// Checks:
//   1. matrix JSON loads; rule names unique; regexes compile
//   2. every referenced vitest file / e2e spec exists on disk
//   3. the planner behaves as documented for representative changed paths
//   4. rule names stay in parity with scripts/test-frontend.mjs PATH_RULES

import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const ROOT = path.resolve(HERE, '..')
const WEB_DIR = path.join(ROOT, 'web')
const E2E_TESTS = path.join(ROOT, 'test', 'e2e', 'tests')

const { loadMatrix, buildFrontendPlan } = await import('./changed-checks.mjs')

let failed = 0
const ok = (msg) => console.log(`ok - ${msg}`)
const fail = (msg) => {
  failed += 1
  console.error(`not ok - ${msg}`)
}

const matrix = loadMatrix()
const raw = matrix.raw

// 1. schema / regex compile
const names = raw.rules.map((r) => r.name)
if (new Set(names).size !== names.length) fail('rule names must be unique')
else ok(`rules: ${names.length} unique names`)
for (const r of matrix.rules) {
  if (!r.match.length) fail(`rule ${r.name}: no match patterns`)
}
ok('regexes compiled')

// 2. referenced files exist
for (const r of raw.rules) {
  for (const f of r.vitest === 'all' ? [] : r.vitest) {
    if (!fs.existsSync(path.join(WEB_DIR, f))) fail(`rule ${r.name}: missing vitest file ${f}`)
  }
  for (const s of r.e2e) {
    if (!fs.existsSync(path.join(E2E_TESTS, s))) fail(`rule ${r.name}: missing e2e spec ${s}`)
  }
}
ok('all referenced vitest files and e2e specs exist')

// 3. representative plans
const cases = [
  {
    name: 'global css -> full vitest + p0',
    paths: ['web/src/styles/app.css'],
    expect: (p) => p.vitest === 'all' && p.e2e.includes('p0-happy-flow.spec.mjs') && p.typecheck === true && p.fallback === null,
  },
  {
    name: 'project component -> project vitest + specs',
    paths: ['web/src/components/project/IssueList.vue'],
    expect: (p) =>
      p.matchedRules.some((r) => r.name === 'project') &&
      p.vitest.includes('test/smoke/issue-list.test.ts') &&
      p.e2e.includes('15-admin-issues.spec.mjs') &&
      p.vitest !== 'all',
  },
  {
    name: 'unmatched web/src -> fallback full vitest + p0',
    paths: ['web/src/lib/doesNotExistYet.ts'],
    expect: (p) => p.vitest === 'all' && p.e2e.includes('p0-happy-flow.spec.mjs') && p.fallback === 'webSrcUnmatched',
  },
  {
    name: 'web test file -> that file only, no typecheck',
    paths: ['web/test/smoke/board-edit.test.ts'],
    expect: (p) => p.vitest.length === 1 && p.vitest[0] === 'test/smoke/board-edit.test.ts' && p.typecheck === false && p.e2e.length === 0,
  },
  {
    name: 'e2e spec itself -> that spec only',
    paths: ['test/e2e/tests/29-pwa.spec.mjs'],
    expect: (p) => p.e2e.length === 1 && p.e2e[0] === '29-pwa.spec.mjs' && p.vitest.length === 0 && p.typecheck === false,
  },
  {
    name: 'e2e helpers -> full vitest + p0',
    paths: ['test/e2e/helpers.mjs'],
    expect: (p) => p.vitest === 'all' && p.e2e.includes('p0-happy-flow.spec.mjs') && p.fallback === 'e2eSupportChanged',
  },
  {
    name: 'preview path -> preview only',
    paths: ['deploy/preview/preview.sh'],
    expect: (p) => p.preview === true && p.vitest.length === 0 && p.e2e.length === 0,
  },
  {
    name: 'non-frontend path -> nothing',
    paths: ['internal/app/turns.go'],
    expect: (p) => p.frontendRelevant === false && p.vitest.length === 0 && p.e2e.length === 0 && p.typecheck === false,
  },
  {
    name: 'web infra (package.json) -> full vitest + typecheck',
    paths: ['web/package.json'],
    expect: (p) => p.vitest === 'all' && p.typecheck === true && p.fallback === 'webInfraChanged',
  },
]
for (const c of cases) {
  const plan = buildFrontendPlan(c.paths, matrix)
  if (c.expect(plan)) ok(`plan: ${c.name}`)
  else fail(`plan: ${c.name} -> ${JSON.stringify(plan)}`)
}

// 4. parity with scripts/test-frontend.mjs PATH_RULES names
const tfSrc = fs.readFileSync(path.join(HERE, 'test-frontend.mjs'), 'utf8')
for (const name of names) {
  if (!tfSrc.includes(`name: '${name}'`)) fail(`parity: rule ${name} not found in scripts/test-frontend.mjs PATH_RULES`)
}
ok('rule names present in scripts/test-frontend.mjs')

if (failed) {
  console.error(`\n${failed} check(s) failed`)
  process.exit(1)
}
console.log('\nchanged-checks.frontend.json OK')
