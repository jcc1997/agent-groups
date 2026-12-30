#!/usr/bin/env node
// Frontend changed-paths -> required checks planner (issue #67/#68 方案 B 前端部分).
//
// Single machine-readable matrix: scripts/changed-checks.frontend.json.
// This CLI turns a list of changed paths into a deterministic plan that can be
// compared with `scripts/test-frontend.mjs --small --changed ... --list` and
// consumed by a repo-wide `changed-checks` entry (Kind, #67).
//
// Usage:
//   node scripts/changed-checks.mjs --changed "web/src/components/project/IssueList.vue web/test/smoke/issue-list.test.ts"
//   node scripts/changed-checks.mjs --changed-file list.txt      # one path per line
//   node scripts/changed-checks.mjs --changed-from-git [base]    # git diff --name-only <base>...HEAD + worktree
//   node scripts/changed-checks.mjs --changed "..." --explain    # add human-readable stage lines
//   node scripts/changed-checks.mjs --validate                   # run test-changed-checks.mjs checks
//
// Output: JSON plan on stdout. Exit 0 always (plan is informational); pass
// --fail-on-unmatched to exit 3 when any web/src path fell back to full.

import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const ROOT = path.resolve(HERE, '..')
const MATRIX_FILE = path.join(HERE, 'changed-checks.frontend.json')

export function loadMatrix() {
  const raw = JSON.parse(fs.readFileSync(MATRIX_FILE, 'utf8'))
  const compiled = raw.rules.map((r) => ({
    name: r.name,
    match: r.match.map((m) => new RegExp(m)),
    vitest: r.vitest === 'all' ? 'all' : [...r.vitest],
    e2e: [...r.e2e],
  }))
  const infra = Object.fromEntries(Object.entries(raw.infra).map(([k, v]) => [k, new RegExp(v)]))
  return { raw, rules: compiled, infra }
}

export function buildFrontendPlan(changedPaths, matrix = loadMatrix()) {
  const { rules, infra } = matrix
  const paths = changedPaths.map((p) => p.trim().replace(/^\.\//, '')).filter(Boolean)
  const notes = []
  const vitestFiles = new Set()
  const e2eSpecs = new Set()
  const matchedRules = new Map()
  let vitestAll = false
  let e2eAll = false
  let typecheck = false
  let preview = false
  let webSrcChanged = false
  let unmatchedWebSrc = []
  let fallback = null

  const mark = (ruleName, p) => {
    if (!matchedRules.has(ruleName)) matchedRules.set(ruleName, [])
    matchedRules.get(ruleName).push(p)
  }

  for (const p of paths) {
    if (infra.preview.test(p)) {
      preview = true
      continue
    }
    if (infra.webTestFile.test(p)) {
      vitestFiles.add(p.replace(/^web\//, ''))
      continue
    }
    if (infra.e2eSpecFile.test(p)) {
      e2eSpecs.add(path.basename(p))
      continue
    }
    if (infra.webInfra.test(p) || p === matrix.raw.infra.webSetup) {
      vitestAll = true
      typecheck = true
      fallback = fallback || 'webInfraChanged'
      notes.push(`web infra changed -> full vitest: ${p}`)
      continue
    }
    if (infra.e2eSupport.test(p)) {
      vitestAll = true
      e2eSpecs.add('p0-happy-flow.spec.mjs')
      fallback = fallback || 'e2eSupportChanged'
      notes.push(`e2e support changed -> full vitest + p0-happy-flow: ${p}`)
      continue
    }
    if (!p.startsWith('web/src/')) continue
    webSrcChanged = true
    typecheck = true
    let matched = false
    for (const rule of rules) {
      if (!rule.match.some((re) => re.test(p))) continue
      matched = true
      mark(rule.name, p)
      if (rule.vitest === 'all') vitestAll = true
      else rule.vitest.forEach((f) => vitestFiles.add(f))
      rule.e2e.forEach((s) => e2eSpecs.add(s))
    }
    if (!matched) {
      unmatchedWebSrc.push(p)
      vitestAll = true
      e2eSpecs.add('p0-happy-flow.spec.mjs')
      fallback = 'webSrcUnmatched'
    }
  }

  if (unmatchedWebSrc.length) {
    notes.push(`no path rule matched, falling back to full Vitest + p0-happy-flow: ${unmatchedWebSrc.join(', ')}`)
  }
  if (!webSrcChanged && paths.length && paths.every((p) => infra.webTestFile.test(p))) typecheck = false
  if (paths.length && !paths.some((p) => infra.frontendRelevant.test(p))) typecheck = false

  const frontendRelevant = paths.some((p) => infra.frontendRelevant.test(p))
  return {
    frontendRelevant,
    changed: paths,
    matchedRules: [...matchedRules.entries()].map(([name, ps]) => ({ name, paths: ps })),
    vitest: vitestAll ? 'all' : [...vitestFiles].sort(),
    e2e: e2eSpecs.has('*') ? 'all' : [...e2eSpecs].sort(),
    typecheck,
    preview,
    fallback,
    notes,
  }
}

function gitChanged(base) {
  const out = []
  try {
    const tracked = execFileSync('git', ['-C', ROOT, 'diff', '--name-only', `${base}...HEAD`], { encoding: 'utf8' })
    out.push(...tracked.split('\n'))
    const wt = execFileSync('git', ['-C', ROOT, 'diff', '--name-only'], { encoding: 'utf8' })
    out.push(...wt.split('\n'))
    const untracked = execFileSync('git', ['-C', ROOT, 'ls-files', '--others', '--exclude-standard'], { encoding: 'utf8' })
    out.push(...untracked.split('\n'))
  } catch (err) {
    throw new Error(`git diff failed (base=${base}): ${err.message}`)
  }
  return out
}

function parseArgs(argv) {
  const opts = { changed: [], changedFile: null, fromGit: null, explain: false, validate: false, failOnUnmatched: false, help: false }
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i]
    if (a === '--changed') {
      const v = argv[++i] || ''
      opts.changed.push(...v.split(/[\s,]+/))
    } else if (a === '--changed-file') {
      opts.changedFile = argv[++i]
    } else if (a === '--changed-from-git') {
      opts.fromGit = argv[i + 1] && !argv[i + 1].startsWith('--') ? argv[++i] : 'origin/main'
    } else if (a === '--explain') opts.explain = true
    else if (a === '--validate') opts.validate = true
    else if (a === '--fail-on-unmatched') opts.failOnUnmatched = true
    else if (a === '-h' || a === '--help') opts.help = true
    else if (a) opts.changed.push(...a.split(/[\s,]+/))
  }
  return opts
}

function main() {
  const opts = parseArgs(process.argv.slice(2))
  if (opts.help) {
    console.log(fs.readFileSync(new URL(import.meta.url).pathname, 'utf8').split('\n').slice(1, 18).join('\n'))
    return 0
  }
  if (opts.validate) {
    execFileSync(process.execPath, [path.join(HERE, 'test-changed-checks.mjs')], { stdio: 'inherit' })
    return 0
  }
  let changed = [...opts.changed]
  if (opts.changedFile) changed.push(...fs.readFileSync(opts.changedFile, 'utf8').split(/\r?\n/))
  if (opts.fromGit) changed.push(...gitChanged(opts.fromGit))
  const plan = buildFrontendPlan(changed)
  if (opts.explain) {
    console.error(`frontendRelevant=${plan.frontendRelevant} rules=${plan.matchedRules.map((r) => r.name).join(',') || '-'}`)
    console.error(`vitest=${Array.isArray(plan.vitest) ? plan.vitest.length + ' file(s)' : plan.vitest}`)
    console.error(`e2e=${Array.isArray(plan.e2e) ? plan.e2e.join(', ') : plan.e2e}`)
    console.error(`typecheck=${plan.typecheck} preview=${plan.preview} fallback=${plan.fallback || '-'}`)
  }
  console.log(JSON.stringify(plan, null, 2))
  if (opts.failOnUnmatched && plan.fallback === 'webSrcUnmatched') return 3
  return 0
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exit(main())
}
