#!/usr/bin/env node
// Unified frontend verification entry (issue #68 T2).
//
// One shared build (web/dist + bin/agent-groups), then orchestrate typecheck,
// Vitest and Playwright with a single log directory and summary:
//   .dev/test-frontend/<UTC timestamp>/{build,typecheck,vitest,e2e,preview}.log
//   .dev/test-frontend/<UTC timestamp>/summary.{json,md}
//
// Modes:
//   make test-frontend                        full: build + Vitest + Playwright
//   make test-frontend SMALL=1 CHANGED="..."  changed-paths quick set
//   make test-frontend LIST=1                 print the planned stages only
//   make test-frontend ONLY=e2e SKIP_BUILD=1  reuse existing build artifacts
//
// The Makefile wraps this script; `make verify` calls it with SKIP_BUILD=1
// ONLY=e2e after `test-distributed` has already produced the shared build.
//
// Only Node built-ins are used so it can run before any install beyond
// `web/node_modules` (which the build/typecheck/vitest stages need anyway).

import { execFileSync, spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const ROOT = path.resolve(HERE, '..')
const WEB_DIR = path.join(ROOT, 'web')
const E2E_DIR = path.join(ROOT, 'test', 'e2e')
const POSIX = process.platform !== 'win32'

const USAGE = `Usage: node scripts/test-frontend.mjs [options]

Options:
  --changed "<paths>"   changed paths (whitespace/comma separated) for the quick set
  --small               quick set; without --changed, derive paths from git
  --skip-build          reuse existing web/dist + bin/agent-groups
  --only <list>         run only these stages: e2e,vitest,typecheck,preview
  --shards <n>          Playwright shards (default: E2E_SHARDS or 4/2)
  --base-port <p>       E2E hub base port (default: E2E_PORT_BASE or 46400)
  --parallel            run Vitest and Playwright concurrently after typecheck
  --with-preview        include the preview toolchain regression suite
  --force-typecheck     run vue-tsc even when "make build" already did
  --no-fail-fast        keep running remaining stages after a failure
  --out <dir>           log directory (default: .dev/test-frontend/<timestamp>)
  --list                print the plan and exit (no commands executed)
  -h, --help            show this help

Environment equivalents: CHANGED, SMALL=1, SKIP_BUILD=1, ONLY, E2E_SHARDS,
E2E_PORT_BASE, PARALLEL=1, WITH_PREVIEW=1, VITEST_WORKERS, TEST_FRONTEND_OUT.`

function readNvmrcMajor() {
  try {
    const raw = fs.readFileSync(path.join(ROOT, '.nvmrc'), 'utf8').trim()
    const m = raw.match(/^v?(\d+)/)
    return m ? Number(m[1]) : null
  } catch {
    return null
  }
}

function parseArgs(argv) {
  const env = process.env
  const opts = {
    changed: env.CHANGED || '',
    small: env.SMALL === '1' || env.SMALL === 'true',
    skipBuild: env.SKIP_BUILD === '1' || env.SKIP_BUILD === 'true',
    only: env.ONLY || '',
    shards: env.E2E_SHARDS ? Number(env.E2E_SHARDS) : null,
    basePort: env.E2E_PORT_BASE ? Number(env.E2E_PORT_BASE) : 46400,
    parallel: env.PARALLEL === '1' || env.PARALLEL === 'true',
    withPreview: env.WITH_PREVIEW === '1' || env.PREVIEW === '1' || env.WITH_PREVIEW === 'true',
    forceTypecheck: false,
    failFast: true,
    outDir: env.TEST_FRONTEND_OUT || '',
    list: false,
    help: false,
  }
  const value = (i, argv) => {
    const v = argv[i + 1]
    if (v === undefined) throw new Error(`missing value after ${argv[i]}`)
    return v
  }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg === '--changed') opts.changed = value(i, argv), (i += 1)
    else if (arg === '--small') opts.small = true
    else if (arg === '--skip-build') opts.skipBuild = true
    else if (arg === '--only') opts.only = value(i, argv), (i += 1)
    else if (arg === '--shards') opts.shards = Number(value(i, argv)), (i += 1)
    else if (arg === '--base-port') opts.basePort = Number(value(i, argv)), (i += 1)
    else if (arg === '--parallel') opts.parallel = true
    else if (arg === '--with-preview') opts.withPreview = true
    else if (arg === '--force-typecheck') opts.forceTypecheck = true
    else if (arg === '--no-fail-fast') opts.failFast = false
    else if (arg === '--out') opts.outDir = value(i, argv), (i += 1)
    else if (arg === '--list' || arg === '--dry-run') opts.list = true
    else if (arg === '-h' || arg === '--help') opts.help = true
    else throw new Error(`unknown argument: ${arg}`)
  }
  return opts
}

function uniq(values) {
  return [...new Set(values.map((v) => String(v).trim()).filter(Boolean))]
}

function normalizePath(p) {
  return String(p).trim().replace(/\\/g, '/').replace(/^\.\//, '')
}

function parseChanged(raw) {
  return uniq(String(raw || '').split(/[\s,]+/).map(normalizePath))
}

function git(args) {
  return execFileSync('git', ['-C', ROOT, ...args], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim()
}

function deriveChangedPaths() {
  const out = []
  let base = null
  try {
    base = git(['merge-base', 'origin/main', 'HEAD'])
  } catch {
    try {
      base = git(['rev-parse', 'HEAD~1'])
    } catch {
      base = null
    }
  }
  if (base) {
    try {
      out.push(...git(['diff', '--name-only', base]).split('\n'))
    } catch {}
  }
  try {
    out.push(...git(['diff', '--name-only']).split('\n'))
  } catch {}
  try {
    out.push(...git(['diff', '--cached', '--name-only']).split('\n'))
  } catch {}
  try {
    out.push(...git(['ls-files', '--others', '--exclude-standard']).split('\n'))
  } catch {}
  return uniq(out.map(normalizePath))
}

// Path -> test mapping for the changed-paths quick set. Rules are additive;
// anything under web/src that matches no rule falls back to the full Vitest
// suite plus p0-happy-flow (conservative: never silently skip coverage).
const ALL_VITEST = Symbol('all-vitest')

const PATH_RULES = [
  {
    name: 'global-css',
    match: [/^web\/src\/styles\/(app|pages)\.css$/],
    vitest: ALL_VITEST,
    specs: ['p0-happy-flow.spec.mjs'],
  },
  {
    name: 'project',
    match: [
      /^web\/src\/components\/(project|projects)\//,
      /^web\/src\/components\/(IssueList|IssueFilterBar)\.vue$/,
      /^web\/src\/lib\/(issueList|project|projectForm|projectShell)\.ts$/,
      /^web\/src\/stores\/projects\.ts$/,
    ],
    vitest: [
      'test/smoke/issue-list.test.ts',
      'test/smoke/project-shell.test.ts',
      'test/smoke/project-filter.test.ts',
      'test/smoke/issue-detail.test.ts',
      'test/smoke/issue-actions.test.ts',
      'test/smoke/playbook.test.ts',
    ],
    specs: [
      '15-admin-issues.spec.mjs',
      '18-project-create.spec.mjs',
      'p1-f9-two-projects.spec.mjs',
      '34-project-status-filter.spec.mjs',
    ],
  },
  {
    name: 'settings',
    match: [
      /^web\/src\/components\/(SettingsPage\.vue|settings\/)/,
      /^web\/src\/styles\/settings\.css$/,
      /^web\/src\/lib\/settings/,
    ],
    vitest: [
      'test/smoke/settings-sections.test.ts',
      'test/smoke/settings-unsaved.test.ts',
      'test/smoke/unsaved-changes.test.ts',
    ],
    specs: ['19-prompt-settings.spec.mjs', '20-settings-nodes.spec.mjs', 'm7-03-settings-cos.spec.mjs'],
  },
  {
    name: 'onboarding-model',
    match: [
      /^web\/src\/components\/(Onboarding\.vue|ui\/ModelPicker\.vue)$/,
      /^web\/src\/lib\/model/,
    ],
    vitest: [
      'test/smoke/model-picker.test.ts',
      'test/smoke/setup-onboarding.test.ts',
      'test/smoke/cos-model-control.test.ts',
    ],
    specs: ['01-setup-onboarding.spec.mjs', 'm7-03-settings-cos.spec.mjs'],
  },
  {
    name: 'rooms',
    match: [
      /^web\/src\/components\/(room\/|DesktopLeaderIndex|LeaderConfig|Team|room)/,
      /^web\/src\/components\/leader\//,
      /^web\/src\/lib\/room/,
      /^web\/src\/lib\/sidebar/,
      /^web\/src\/stores\/(rooms|room)/,
    ],
    vitest: [
      'test/smoke/room-list-page.test.ts',
      'test/smoke/room-activity.test.ts',
      'test/smoke/room-unread.test.ts',
      'test/smoke/room-window-scroll.test.ts',
      'test/smoke/room-drafts.test.ts',
      'test/rooms/chat-scroll.test.ts',
      'test/rooms/message-sync.test.ts',
      'test/rooms/boss-room-scroll.test.ts',
    ],
    specs: ['02-leader-room.spec.mjs', '25-sse-realtime.spec.mjs', 'm7-02-mentions.spec.mjs'],
  },
  {
    name: 'markdown-messages',
    match: [
      /^web\/src\/lib\/markdown/,
      /^web\/src\/components\/(MarkdownView|ui\/MarkdownView|ui\/MessageContent|room\/RequestCard|room\/MessageBubble|room\/ThreadPanel)/,
    ],
    vitest: [
      'test/smoke/markdown.test.ts',
      'test/smoke/markdown-view.test.ts',
      'test/smoke/thread-markdown.test.ts',
      'test/smoke/card-title-markdown.test.ts',
      'test/smoke/message-content.test.ts',
      'test/smoke/message-content-render.test.ts',
      'test/smoke/message-render.test.ts',
      'test/smoke/security-rendering.test.ts',
    ],
    specs: ['27-markdown-messages.spec.mjs', '31-card-title-markdown.spec.mjs', '32-thread-markdown.spec.mjs'],
  },
  {
    name: 'pwa',
    match: [/^web\/public\//, /^web\/src\/(pwa|lib\/pwa|sw)/, /service-worker/i, /manifest/i],
    vitest: ['test/smoke/pwa.test.ts'],
    specs: ['29-pwa.spec.mjs', 'p1-f18-offline-send.spec.mjs'],
  },
  {
    name: 'working-pill',
    match: [
      /^web\/src\/components\/(ui\/WorkingAgentsPill\.vue|GlobalNav\.vue|DesktopShell\.vue)$/,
      /^web\/src\/lib\/working/,
    ],
    vitest: ['test/smoke/working-agents.test.ts', 'test/smoke/working.test.ts', 'test/smoke/status-bar.test.ts'],
    specs: ['23-working-indicator.spec.mjs', '33-working-agents-pill.spec.mjs'],
  },
  {
    name: 'composer-chat',
    match: [
      /^web\/src\/components\/(Composer\.vue|ui\/Composer|room\/)/,
      /^web\/src\/lib\/(chat|composer|drafts)/,
    ],
    vitest: [
      'test/smoke/composer-input.test.ts',
      'test/smoke/composer-draft.test.ts',
      'test/smoke/composer-images.test.ts',
      'test/smoke/composer-reference.test.ts',
      'test/smoke/chat-quote.test.ts',
      'test/smoke/room-drafts.test.ts',
    ],
    specs: ['26-chat-images.spec.mjs', 'p1-f17-history-thread.spec.mjs'],
  },
  {
    name: 'sse-events',
    match: [
      /^web\/src\/stores\/(events|sse)/,
      /^web\/src\/lib\/(sse|events)/,
      /^web\/src\/components\/(ConnectionBanner|AppTopbar)/,
    ],
    vitest: [
      'test/smoke/sse-connection.test.ts',
      'test/smoke/sse-status.test.ts',
      'test/smoke/events-store.test.ts',
      'test/smoke/message-stream.test.ts',
    ],
    specs: ['25-sse-realtime.spec.mjs'],
  },
  {
    name: 'board',
    match: [
      /^web\/src\/components\/docs\/BoardView/,
      /^web\/src\/lib\/board/,
      /^web\/src\/styles\/board\.css$/,
    ],
    vitest: ['test/smoke/board-edit.test.ts'],
    specs: ['p1-f16-board.spec.mjs'],
  },
  {
    name: 'router',
    match: [
      /^web\/src\/router\.ts$/,
      /^web\/src\/lib\/(routeTable|pageRouter|route)/,
      /^web\/src\/components\/RouteContent\.vue$/,
    ],
    vitest: [
      'test/smoke/router.test.ts',
      'test/smoke/route-table.test.ts',
      'test/smoke/page-router.test.ts',
      'test/smoke/page-context.test.ts',
    ],
    specs: ['p1-f15-page-router.spec.mjs', '10-embedded-spa.spec.mjs'],
  },
  {
    name: 'ui-kit',
    match: [/^web\/src\/components\/ui\//, /^web\/src\/styles\/(tokens|ui-kit)\.css$/],
    vitest: [
      'test/smoke/css-tokens.test.ts',
      'test/smoke/theme-contrast.test.ts',
      'test/smoke/reduced-motion.test.ts',
      'test/smoke/components.test.ts',
    ],
    specs: ['p0-happy-flow.spec.mjs'],
  },
]

const WEB_INFRA = /^web\/(package\.json|pnpm-lock\.yaml|vite\.config\.ts|vitest\.config\.ts|tsconfig[^/]*\.json|index\.html)$/
const WEB_TEST_FILE = /^web\/test\/.*\.test\.ts$/
const E2E_SPEC_FILE = /^test\/e2e\/tests\/.*\.spec\.mjs$/
const E2E_SUPPORT_FILE = /^test\/e2e\/(helpers\.mjs|fixtures\/|global-setup\.mjs|global-teardown\.mjs|playwright\.config\.ts|run-shards\.mjs)/i
const PREVIEW_PATH = /^(deploy\/preview\/|test\/preview\/)/

function pathIsFrontendRelevant(p) {
  return (
    /^web\/(src|test|public)\//.test(p) ||
    WEB_INFRA.test(p) ||
    E2E_SPEC_FILE.test(p) ||
    E2E_SUPPORT_FILE.test(p) ||
    PREVIEW_PATH.test(p)
  )
}

function existingVitestFile(file) {
  return fs.existsSync(path.join(WEB_DIR, file)) ? file : null
}

function existingSpec(name) {
  return fs.existsSync(path.join(E2E_DIR, 'tests', name)) ? name : null
}

function buildPlan(paths, opts, { full }) {
  const notes = []
  const vitestFiles = new Set()
  const e2eSpecs = new Set()
  let vitestAll = full
  let typecheck = full
  let preview = opts.withPreview
  let webSrcChanged = false
  let unmatchedWebSrc = []

  if (full) {
    e2eSpecs.add('*')
  } else {
    for (const p of paths) {
      if (PREVIEW_PATH.test(p)) preview = true
      if (WEB_TEST_FILE.test(p)) {
        vitestFiles.add(p.replace(/^web\//, ''))
        continue
      }
      if (E2E_SPEC_FILE.test(p)) {
        e2eSpecs.add(path.basename(p))
        continue
      }
      if (WEB_INFRA.test(p) || p === 'web/test/setup.ts') {
        vitestAll = true
        typecheck = true
        continue
      }
      if (E2E_SUPPORT_FILE.test(p)) {
        vitestAll = true
        e2eSpecs.add('p0-happy-flow.spec.mjs')
        continue
      }
      if (!p.startsWith('web/src/')) continue
      webSrcChanged = true
      typecheck = true
      let matched = false
      for (const rule of PATH_RULES) {
        if (!rule.match.some((re) => re.test(p))) continue
        matched = true
        if (rule.vitest === ALL_VITEST) vitestAll = true
        else rule.vitest.forEach((f) => vitestFiles.add(f))
        rule.specs.forEach((s) => e2eSpecs.add(s))
      }
      if (!matched) {
        unmatchedWebSrc.push(p)
        vitestAll = true
        e2eSpecs.add('p0-happy-flow.spec.mjs')
      }
    }
    if (unmatchedWebSrc.length) {
      notes.push(`no path rule matched, falling back to full Vitest + p0-happy-flow: ${unmatchedWebSrc.join(', ')}`)
    }
    if (!webSrcChanged && paths.every((p) => WEB_TEST_FILE.test(p))) {
      typecheck = false
    }
    if (!paths.some((p) => p.startsWith('web/') || p.startsWith('test/e2e/') || PREVIEW_PATH.test(p))) {
      typecheck = false
    }
  }

  if (full) {
    vitestAll = true
    typecheck = true
  }

  if (opts.withPreview) preview = true

  // Resolve existing files; warn (not silently drop) for stale mappings.
  const vitestList = [...vitestFiles].sort()
  const missingVitest = vitestList.filter((f) => !existingVitestFile(f))
  if (missingVitest.length) notes.push(`vitest files not found (ignored): ${missingVitest.join(', ')}`)
  const selectedVitest = vitestList.filter(existingVitestFile)

  const specList = [...e2eSpecs].sort()
  let missingSpecs = []
  let selectedSpecs = []
  if (specList.includes('*')) {
    selectedSpecs = ['*']
  } else {
    missingSpecs = specList.filter((s) => !existingSpec(s))
    if (missingSpecs.length) notes.push(`e2e specs not found (ignored): ${missingSpecs.join(', ')}`)
    selectedSpecs = specList.filter(existingSpec)
  }

  const only = parseOnly(opts.only)
  const hasE2E = only ? only.includes('e2e') : selectedSpecs.length > 0
  const hasVitest = only ? only.includes('vitest') : vitestAll || selectedVitest.length > 0
  const hasTypecheck = only ? only.includes('typecheck') : typecheck
  const hasPreview = only ? only.includes('preview') : preview

  // Quick sets without e2e do not need the shared build; full mode and any e2e
  // stage do.
  const needBuild = !opts.skipBuild && (hasE2E || (full && !only))
  const coveredTypecheck = hasTypecheck && needBuild
  const runTypecheck = hasTypecheck && !coveredTypecheck

  const stages = []
  if (needBuild) stages.push({ name: 'build', detail: 'make build (web/dist + bin/agent-groups)' })
  if (coveredTypecheck) {
    stages.push({
      name: 'typecheck',
      coveredBy: 'build',
      detail: 'covered by `make build` (web build script runs `vue-tsc --noEmit`)',
    })
  }
  if (runTypecheck) stages.push({ name: 'typecheck', detail: 'cd web && pnpm typecheck (vue-tsc --noEmit)' })
  if (hasVitest) {
    stages.push({
      name: 'vitest',
      detail: vitestAll ? 'all web/test/**/*.test.ts' : `${selectedVitest.length} file(s): ${selectedVitest.join(', ')}`,
    })
  }
  if (hasE2E) {
    const fullE2E = selectedSpecs.includes('*')
    stages.push({
      name: 'e2e',
      detail: fullE2E
        ? `all specs via run-shards (${opts.shards ?? 'default'} shard(s))`
        : `${selectedSpecs.length} spec(s): ${selectedSpecs.join(', ')}`,
    })
  }
  if (hasPreview) stages.push({ name: 'preview', detail: 'bash test/preview/preview_test.sh (25 cases)' })

  return {
    mode: full ? 'full' : 'small',
    changed: paths,
    stages,
    vitestAll,
    vitestFiles: selectedVitest,
    e2eSpecs: selectedSpecs,
    needBuild,
    coveredTypecheck,
    runTypecheck,
    hasVitest,
    hasE2E,
    hasPreview,
    notes,
  }
}

function parseOnly(raw) {
  const parts = String(raw || '')
    .split(/[,\s]+/)
    .map((s) => s.trim().toLowerCase())
    .filter(Boolean)
  if (!parts.length) return null
  const valid = new Set(['e2e', 'vitest', 'typecheck', 'preview'])
  for (const p of parts) {
    if (!valid.has(p)) throw new Error(`--only/ONLY: unknown stage "${p}" (use e2e,vitest,typecheck,preview)`)
  }
  return parts
}

function resolveShards(opts, fullE2E) {
  if (opts.shards !== null) {
    if (!Number.isInteger(opts.shards) || opts.shards < 1 || opts.shards > 16) {
      throw new Error(`--shards must be an integer 1..16 (got ${opts.shards})`)
    }
    return opts.shards
  }
  const envShards = Number(process.env.E2E_SHARDS || 0)
  if (Number.isInteger(envShards) && envShards > 0) return Math.min(envShards, 16)
  if (!fullE2E) return 1
  const cores = os.availableParallelism?.() ?? os.cpus().length
  // Sequential full run: 4 shards (matches `make e2e` on a 12-core Mac).
  // Parallel run (Vitest alongside): cap at 2 to avoid saturating Hub RPC.
  if (opts.parallel) return Math.max(1, Math.min(2, Math.floor(cores / 6) || 1))
  return Math.max(1, Math.min(4, Math.floor(cores / 3) || 1))
}

function resolveVitestWorkers() {
  const raw = process.env.VITEST_WORKERS
  if (raw) {
    const n = Number(raw)
    if (!Number.isInteger(n) || n < 1 || n > 16) throw new Error(`VITEST_WORKERS must be 1..16 (got ${raw})`)
    return n
  }
  const cores = os.availableParallelism?.() ?? os.cpus().length
  return Math.max(1, Math.min(4, Math.floor(cores / 3) || 1))
}

function makeTimestamp() {
  return new Date().toISOString().replace(/[-:.TZ]/g, '').slice(0, 14)
}

function assertBuildArtifacts() {
  const missing = []
  if (!fs.existsSync(path.join(ROOT, 'bin', 'agent-groups'))) missing.push('bin/agent-groups')
  if (!fs.existsSync(path.join(WEB_DIR, 'dist', 'index.html'))) missing.push('web/dist/index.html')
  if (missing.length) {
    throw new Error(`--skip-build/--only needs existing build artifacts; missing: ${missing.join(', ')} (run \`make build\` first)`)
  }
}

function stageLogName(stage) {
  if (stage.name === 'typecheck' && stage.coveredBy === 'build') return null
  return `${stage.name}.log`
}

const children = new Set()
let interrupted = false

function killChildren(signal) {
  for (const child of children) {
    try {
      if (POSIX) process.kill(-child.pid, signal)
      else child.kill(signal)
    } catch {
      try {
        child.kill(signal)
      } catch {}
    }
  }
}

for (const sig of ['SIGINT', 'SIGTERM']) {
  process.on(sig, () => {
    if (interrupted) return
    interrupted = true
    console.error(`\ntest-frontend: interrupted (${sig}); stopping children…`)
    killChildren(sig)
    setTimeout(() => {
      killChildren('SIGKILL')
      process.exit(130)
    }, 3000).unref()
  })
}

function runStage({ name, cmd, args, cwd, env, logFile }) {
  return new Promise((resolve) => {
    const started = Date.now()
    let out = ''
    let logStream = null
    if (logFile) {
      fs.mkdirSync(path.dirname(logFile), { recursive: true })
      logStream = fs.createWriteStream(logFile, { flags: 'w' })
    }
    const child = spawn(cmd, args, { cwd, env: { ...process.env, ...env }, stdio: ['ignore', 'pipe', 'pipe'], detached: POSIX })
    children.add(child)
    const write = (chunk) => {
      const text = chunk.toString()
      out += text
      if (logStream) logStream.write(text)
      process.stdout.write(text)
    }
    child.stdout.on('data', write)
    child.stderr.on('data', write)
    const finish = (code, signal) => {
      children.delete(child)
      const elapsed = (Date.now() - started) / 1000
      const done = () => resolve({ name, exitCode: code ?? 1, signal: signal || null, elapsed, output: out })
      if (logStream) logStream.end(done)
      else done()
    }
    child.on('error', (err) => {
      const msg = `spawn error: ${err.message}\n`
      out += msg
      if (logStream) logStream.write(msg)
      process.stderr.write(msg)
      finish(1, null)
    })
    child.on('close', (code, signal) => finish(code, signal))
  })
}

function extractVitestSummary(output) {
  const files = output.match(/^\s*Test Files\s+(.+)$/m)?.[1]?.trim() || ''
  const tests = output.match(/^\s*Tests\s+(.+)$/m)?.[1]?.trim() || ''
  return [files && `test files: ${files}`, tests && `tests: ${tests}`].filter(Boolean).join('; ')
}

function summarizePlaywrightJsonDoc(doc) {
  const stats = doc?.stats || {}
  return {
    expected: Number(stats.expected || 0),
    unexpected: Number(stats.unexpected || 0),
    flaky: Number(stats.flaky || 0),
    skipped: Number(stats.skipped || 0),
  }
}

function summarizeE2EOutput(dir, file, output) {
  const totals = { expected: 0, unexpected: 0, flaky: 0, skipped: 0, reports: 0 }
  if (file && fs.existsSync(file)) {
    try {
      const s = summarizePlaywrightJsonDoc(JSON.parse(fs.readFileSync(file, 'utf8')))
      const total = s.expected + s.unexpected + s.flaky + s.skipped
      return `playwright: ${total} tests, ${s.expected} passed, ${s.unexpected} failed, ${s.flaky} flaky, ${s.skipped} skipped (see ${file})`
    } catch {}
  }
  if (dir && fs.existsSync(dir)) {
    for (const entry of fs.readdirSync(dir)) {
      if (!entry.endsWith('.json')) continue
      try {
        const doc = JSON.parse(fs.readFileSync(path.join(dir, entry), 'utf8'))
        const s = summarizePlaywrightJsonDoc(doc)
        totals.expected += s.expected
        totals.unexpected += s.unexpected
        totals.flaky += s.flaky
        totals.skipped += s.skipped
        totals.reports += 1
      } catch {}
    }
  }
  if (totals.reports > 0) {
    const total = totals.expected + totals.unexpected + totals.flaky + totals.skipped
    return `playwright reports (${totals.reports}): ${total} tests, ${totals.expected} passed, ${totals.unexpected} failed, ${totals.flaky} flaky, ${totals.skipped} skipped (see ${dir})`
  }
  const m = output.match(/E2E result: (.+)/)
  return m ? `E2E result: ${m[1]}` : ''
}

function printPlan(plan, opts) {
  console.log(`test-frontend plan (${plan.mode})`)
  console.log(`  changed: ${plan.changed.length ? plan.changed.join(' ') : '(none)'}`)
  console.log(`  stages:`)
  for (const stage of plan.stages) {
    if (stage.coveredBy) console.log(`    - ${stage.name} (covered by ${stage.coveredBy}): ${stage.detail}`)
    else console.log(`    - ${stage.name}: ${stage.detail}`)
  }
  for (const note of plan.notes) console.log(`  note: ${note}`)
  if (plan.vitestFiles.length) console.log(`  vitest files: ${plan.vitestFiles.join(' ')}`)
  if (plan.e2eSpecs.length) console.log(`  e2e specs: ${plan.e2eSpecs.join(' ')}`)
  console.log(`  parallel: ${opts.parallel ? 'yes' : 'no'}`)
}

function renderSummaryMd(summary) {
  const rows = summary.stages
    .map((s) => `| ${s.name} | ${s.status} | ${s.elapsedSec != null ? `${s.elapsedSec.toFixed(1)}s` : '-'} | ${s.log || '-'} | ${(s.detail || '').replace(/\|/g, '/')} |`)
    .join('\n')
  return [
    '# test-frontend summary',
    '',
    `- ok: **${summary.ok ? 'yes' : 'no'}**`,
    `- mode: ${summary.mode}`,
    `- started: ${summary.startedAt}`,
    `- finished: ${summary.finishedAt}`,
    `- total: ${summary.totalSec.toFixed(1)}s`,
    `- log dir: ${summary.outDir}`,
    `- changed: ${summary.changed.length ? summary.changed.join(' ') : '(none)'}`,
    '',
    '| stage | status | elapsed | log | detail |',
    '|---|---|---:|---|---|',
    rows,
    '',
    ...(summary.notes.length ? ['Notes:', '', ...summary.notes.map((n) => `- ${n}`), ''] : []),
    ...(summary.failures.length ? ['Failures:', '', ...summary.failures.map((f) => `- ${f}`)] : []),
    '',
  ].join('\n')
}

async function main() {
  let opts
  try {
    opts = parseArgs(process.argv.slice(2))
  } catch (err) {
    console.error(`test-frontend: ${err.message}`)
    console.error(USAGE)
    process.exit(2)
  }
  if (opts.help) {
    console.log(USAGE)
    return 0
  }

  const full = !opts.small && !opts.changed
  let paths = []
  if (!full) {
    paths = parseChanged(opts.changed)
    if (!paths.length && opts.small) {
      paths = deriveChangedPaths()
      if (paths.length) console.log(`test-frontend: derived ${paths.length} changed path(s) from git`)
    }
  }

  const isList = opts.list
  if (!isList) {
    const need = readNvmrcMajor()
    const got = Number(process.versions.node.split('.')[0])
    if (need && got !== need) {
      console.error(
        `test-frontend: Node ${need} required by .nvmrc, active node is v${process.versions.node}; activate it or \`source .dev/env.sh\` first`,
      )
      return 2
    }
  }

  let plan
  try {
    plan = buildPlan(paths, opts, { full })
  } catch (err) {
    console.error(`test-frontend: ${err.message}`)
    return 2
  }

  if (isList) {
    printPlan(plan, opts)
    return 0
  }

  if (!full && paths.length > 0 && !paths.some(pathIsFrontendRelevant)) {
    console.log('test-frontend: no frontend-relevant changes; nothing to run')
    return 0
  }
  if (!full && paths.length === 0) {
    console.log('test-frontend: no changed paths; nothing to run (pass CHANGED=... or run without SMALL=1)')
    return 0
  }

  const outDir = path.resolve(opts.outDir || path.join(ROOT, '.dev', 'test-frontend', makeTimestamp()))
  fs.mkdirSync(outDir, { recursive: true })
  console.log(`test-frontend: mode=${plan.mode} logDir=${path.relative(ROOT, outDir)}`)
  for (const note of plan.notes) console.log(`test-frontend: note: ${note}`)

  const started = Date.now()
  const startedAt = new Date().toISOString()
  const stageResults = []
  let failed = false

  const record = (stage, res, detail) => {
    const ok = res.exitCode === 0 && !res.signal
    stageResults.push({
      name: stage.name,
      status: ok ? 'passed' : 'failed',
      exitCode: res.exitCode,
      signal: res.signal,
      elapsedSec: res.elapsed,
      log: stage.logFile ? path.relative(ROOT, stage.logFile) : null,
      detail: detail ?? stage.detail ?? '',
    })
    if (!ok) failed = true
    return ok
  }

  const runOne = async (stage) => {
    const logFile = stage.logFile || null
    console.log(`\n[test-frontend] ${stage.name}: ${stage.cmd} ${stage.args.join(' ')}`)
    const res = await runStage({ ...stage, logFile })
    let detail = stage.detail || ''
    if (stage.name === 'vitest') {
      const s = extractVitestSummary(res.output)
      if (s) detail = s
    } else if (stage.name === 'e2e') {
    const s = summarizeE2EOutput(stage.jsonDir, stage.jsonPath, res.output)
      if (s) detail = s
    }
    record(stage, res, detail)
    return res.exitCode === 0 && !res.signal
  }

  const baseStages = []
  for (const stage of plan.stages) {
    if (stage.coveredBy === 'build') {
      stageResults.push({
        name: 'typecheck',
        status: 'covered',
        exitCode: 0,
        signal: null,
        elapsedSec: 0,
        log: null,
        detail: stage.detail,
      })
      continue
    }
    baseStages.push(stage)
  }

  let typecheckStage = null
  let vitestStage = null
  let e2eStage = null
  let previewStage = null
  for (const s of baseStages) {
    if (s.name === 'build') {
      const stage = { ...s, cmd: 'make', args: ['build'], cwd: ROOT, logFile: path.join(outDir, 'build.log') }
      const ok = await runOne(stage)
      if (!ok && opts.failFast) return finish(false)
    } else if (s.name === 'typecheck') {
      typecheckStage = { ...s, cmd: 'pnpm', args: ['typecheck'], cwd: WEB_DIR, logFile: path.join(outDir, 'typecheck.log') }
    } else if (s.name === 'vitest') {
      const args = ['run']
      if (opts.parallel || process.env.VITEST_WORKERS) args.push('--maxWorkers', String(resolveVitestWorkers()))
      if (!plan.vitestAll) args.push(...plan.vitestFiles)
      vitestStage = { ...s, cmd: path.join(WEB_DIR, 'node_modules', '.bin', 'vitest'), args, cwd: WEB_DIR, logFile: path.join(outDir, 'vitest.log') }
    } else if (s.name === 'e2e') {
      const fullE2E = plan.e2eSpecs.includes('*')
      if (fullE2E) {
        const shards = resolveShards(opts, true)
        const jsonDir = path.join(outDir, 'e2e')
        e2eStage = {
          ...s,
          cmd: process.execPath,
          args: [
            path.join(E2E_DIR, 'run-shards.mjs'),
            '--shards',
            String(shards),
            '--base-port',
            String(opts.basePort),
            '--out',
            jsonDir,
          ],
          cwd: ROOT,
          logFile: path.join(outDir, 'e2e.log'),
          jsonDir,
        }
      } else {
        const cli = path.join(E2E_DIR, 'node_modules', '@playwright', 'test', 'cli.js')
        if (!fs.existsSync(cli)) throw new Error(`Playwright not installed at ${cli}; run "cd test/e2e && npm ci"`)
        const jsonFile = path.join(outDir, 'e2e.json')
        e2eStage = {
          ...s,
          cmd: process.execPath,
          args: [cli, 'test', ...plan.e2eSpecs.map((sp) => `tests/${sp}`), '--reporter=list,json'],
          cwd: E2E_DIR,
          env: {
            E2E_HUB_PORT: String(opts.basePort + 1),
            PLAYWRIGHT_JSON_OUTPUT_NAME: jsonFile,
          },
          logFile: path.join(outDir, 'e2e.log'),
          jsonPath: jsonFile,
        }
      }
    } else if (s.name === 'preview') {
      previewStage = { ...s, cmd: 'bash', args: ['test/preview/preview_test.sh'], cwd: ROOT, logFile: path.join(outDir, 'preview.log') }
    }
  }

  // Quick sets that need a build must have `web/dist` + `bin/agent-groups`
  // before Playwright starts. The build stage above already produced them.
  if (opts.skipBuild && e2eStage) assertBuildArtifacts()

  if (typecheckStage) {
    const ok = await runOne(typecheckStage)
    if (!ok && opts.failFast) return finish(false)
  }

  if (opts.parallel && vitestStage && e2eStage) {
    const results = await Promise.all([runOne(vitestStage), runOne(e2eStage)])
    if (results.some((ok) => !ok) && opts.failFast) return finish(false)
  } else {
    if (vitestStage) {
      const ok = await runOne(vitestStage)
      if (!ok && opts.failFast) return finish(false)
    }
    if (e2eStage) {
      const ok = await runOne(e2eStage)
      if (!ok && opts.failFast) return finish(false)
    }
  }

  if (previewStage) {
    const ok = await runOne(previewStage)
    if (!ok && opts.failFast) return finish(false)
  }

  return finish(true)

  function finish(ok) {
    const finishedAt = new Date().toISOString()
    const totalSec = (Date.now() - started) / 1000
    const failures = stageResults.filter((s) => s.status === 'failed').map((s) => `${s.name} (exit ${s.exitCode}${s.signal ? `, ${s.signal}` : ''})`)
    const summary = {
      tool: 'test-frontend',
      version: 1,
      ok: ok && failures.length === 0,
      mode: plan.mode,
      startedAt,
      finishedAt,
      totalSec,
      outDir: path.relative(ROOT, outDir),
      changed: plan.changed,
      notes: plan.notes,
      stages: stageResults,
      failures,
    }
    fs.writeFileSync(path.join(outDir, 'summary.json'), `${JSON.stringify(summary, null, 2)}\n`)
    fs.writeFileSync(path.join(outDir, 'summary.md'), renderSummaryMd(summary))
    console.log('')
    console.log('================ test-frontend summary ================')
    for (const s of stageResults) {
      const elapsed = s.elapsedSec != null ? `${s.elapsedSec.toFixed(1)}s` : '-'
      console.log(`  ${s.status.padEnd(8)} ${s.name.padEnd(10)} ${elapsed.padStart(8)}  ${s.detail}`)
      if (s.log) console.log(`           log: ${s.log}`)
    }
    console.log(`  total: ${totalSec.toFixed(1)}s`)
    console.log(`  logs:  ${summary.outDir}/`)
    console.log(`  summary: ${summary.outDir}/summary.md`)
    console.log(`  result: ${summary.ok ? 'OK' : 'FAILED'}`)
    console.log('=======================================================')
    process.exitCode = summary.ok ? 0 : 1
    return summary.ok ? 0 : 1
  }
}

main()
  .then((code) => {
    if (typeof code === 'number') process.exitCode = code
  })
  .catch((err) => {
    console.error(`test-frontend: ${err?.stack || err}`)
    process.exitCode = 2
  })
