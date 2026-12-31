#!/usr/bin/env node
// Changed paths → check plan (issue #67 T67e, plan B).
//
// Maps `git diff --name-only <base>...HEAD` onto the "按改动选测" matrix in
// docs/engineering/ci.md and prints the minimal light check plan for the
// change. Pure computation: never runs a test itself.
//
// CLI: node scripts/changed-checks.mjs [--base <ref>] [--json]
//   --base <ref>  diff base (default origin/main, falls back to main)
//   --json        machine-readable output:
//     {"base","changedFiles":[...],"modules":[...],"fallback":null|"full",
//      "skipped":bool,"skipReason":"","plan":[{"id","command","reason"}]}
//
// Safety net: >6 changed (non-fixture) files, >=3 modules, or any unknown path
// falls back to the full plan (`make check` + `make test-contract`). Pure
// fixture/data files (fixtures/, testdata/, snapshots/ + a data extension) do
// not count toward the >6 threshold so a single-module fixture batch stays on
// its small plan; source files (even under testdata/) still count. Docs-only
// changes (docs/** or root *.md) are skipped with a skipReason and an empty plan.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

export const DOCS_MODULE = 'docs/none';
export const MODULE_ORDER = [
  'web-components',
  'web-interactive',
  'hub',
  'node',
  'runtime-adapters',
  'knowledge',
  'agent-guidance',
  'app',
  'sqlite-domain',
  'scripts-architecture-workflows',
  'preview',
  'e2e-tests',
];
export const MAX_CHANGED_FILES = 6;
export const MAX_MODULES = 3;

// Fixture directories and the extensions that count as pure data. Code
// (e.g. testdata/fake* adapters or architecture fixture packages) is never a
// fixture file: changing it still counts toward the >6 threshold.
const FIXTURE_DIR_RE = /(^|\/)(fixtures|__fixtures__|testdata|snapshots)\//;
const FIXTURE_DATA_EXT_RE =
  /\.(json|jsonl|ndjson|txt|csv|tsv|yaml|yml|sql|md|log|out|golden|snap|png|jpg|jpeg|gif|webp|svg)$/i;

const FULL_PLAN = (why) => [
  { id: 'make-check', command: 'make check', reason: `fallback full (${why})` },
  { id: 'make-test-contract', command: 'make test-contract', reason: `fallback full (${why})` },
];

function usage() {
  console.error('usage: node scripts/changed-checks.mjs [--base <ref>] [--json]');
  console.error('       --base defaults to origin/main, falling back to main');
}

function normalize(file) {
  return String(file || '')
    .trim()
    .replace(/\\/g, '/')
    .replace(/^\.\//, '');
}

// isFixtureFile reports whether a changed path is pure fixture/data content
// that should not count toward the >6-file fallback threshold. It only looks
// at the path (pure function, deterministic): the file must live under a
// fixtures/testdata/snapshots directory AND have a data extension.
export function isFixtureFile(rawFile) {
  const f = normalize(rawFile);
  if (!f) return false;
  if (!FIXTURE_DIR_RE.test(f)) return false;
  return FIXTURE_DATA_EXT_RE.test(f);
}

// classifyPath maps one repo-relative path to a module name from MODULE_ORDER,
// to DOCS_MODULE for pure docs, or to 'unknown' (conservative: forces fallback).
export function classifyPath(rawFile) {
  const f = normalize(rawFile);
  if (!f) return 'unknown';
  if (/^docs\//.test(f) || (!f.includes('/') && f.endsWith('.md'))) return DOCS_MODULE;
  if (/^scripts\/preview\//.test(f) || /^deploy\/preview\//.test(f) || /^test\/preview\//.test(f)) return 'preview';
  if (/^test\/e2e\//.test(f)) return 'e2e-tests';
  if (
    /^scripts\//.test(f) ||
    f === 'Makefile' ||
    /^test\/architecture\//.test(f) ||
    /^\.github\/workflows\//.test(f)
  ) {
    return 'scripts-architecture-workflows';
  }
  if (
    /^internal\/infra\/(boards|files|autogit)\//.test(f) ||
    /^internal\/domain\/(knowledge|whiteboard)\//.test(f)
  ) {
    return 'knowledge';
  }
  if (
    /^internal\/domain\/agents\/prompts\/[^/]+\.md$/.test(f) ||
    /^internal\/domain\/agents\/skills\/[^/]+\.md$/.test(f) ||
    /^internal\/domain\/agents\/personas\//.test(f)
  ) {
    return 'agent-guidance';
  }
  if (/^internal\/hub\//.test(f)) return 'hub';
  if (/^internal\/node\//.test(f)) return 'node';
  if (/^internal\/runtime\//.test(f)) return 'runtime-adapters';
  if (/^internal\/infra\/sqlite\//.test(f) || /^internal\/domain\/delivery\//.test(f)) return 'sqlite-domain';
  if (/^internal\/app\//.test(f)) return 'app';
  if (
    f === 'web/src/router.ts' ||
    /^web\/src\/lib\/(route|pageRouter|pageContext|navigation|sse|events)/.test(f) ||
    /^web\/src\/stores\/(sse|events)/.test(f) ||
    /^web\/src\/components\/(RouteContent\.vue|ConnectionBanner|AppTopbar)/.test(f) ||
    /^web\/src\/(pwa|sw)/.test(f) ||
    /^web\/src\/lib\/pwa/.test(f) ||
    /^web\/public\/(manifest|sw|service-worker)/i.test(f)
  ) {
    return 'web-interactive';
  }
  if (
    /^web\/(src|test|public)\//.test(f) ||
    f === 'web/package.json' ||
    /^web\/[^/]*\.config\.[cm]?[jt]s$/.test(f) ||
    f === 'web/index.html'
  ) {
    return 'web-components';
  }
  return 'unknown';
}

// appTestPrefix picks a -run regex hint for a changed internal/app file so the
// app check stays targeted instead of running the whole package.
function appTestPrefix(file) {
  const base = file.slice('internal/app/'.length);
  if (/delivery|requeue|backpressure|resolved|interrupt/i.test(base)) return 'TestDelivery|TestM65|TestT4';
  if (/notice/i.test(base)) return 'TestT3b|TestNotice|TestKickoff';
  if (/issue|task/i.test(base)) return 'TestIssue|TestTask|TestT3';
  if (/knowledge/i.test(base)) return 'TestKnowledge';
  if (/room|thread|message|say|inbox|card|request/i.test(base)) return 'TestRoom|TestT7|TestT4';
  if (/project|playbook|board/i.test(base)) return 'TestProject|TestBoard|TestPlaybook';
  if (/turn|working|token/i.test(base)) return 'TestTurn|TestWorking|TestTokenUsage';
  if (/agent|worker|cos|settings|manager|runtime|node/i.test(base)) {
    return 'TestAgent|TestSettings|TestCoS|TestM7|TestManager';
  }
  return 'Test';
}

function nodeCheckCommand(files) {
  return files.map((f) => `node --check ${f}`).join(' && ');
}

// relatedWebTests finds vitest files whose name matches a changed web/src file
// (e.g. web/src/lib/board.ts -> test/smoke/board-edit.test.ts). Shared styles
// are excluded by the caller: CSS assertions live across many vitest files.
function relatedWebTests(srcFile, webTestFiles) {
  const rel = srcFile.replace(/^web\/src\//, '').replace(/\.[^.]+$/, '');
  const name = path.posix.basename(rel).toLowerCase();
  if (name.length < 3) return [];
  return webTestFiles.filter((t) => {
    const tb = path.posix
      .basename(t)
      .toLowerCase()
      .replace(/\.(test|spec)\.[cm]?[jt]sx?$/, '');
    if (tb === name) return true;
    const tokens = tb.split(/[-_.]/).filter(Boolean);
    return tokens.some((tok) => tok === name || tok.startsWith(name));
  });
}

// webInteractiveSpecs picks the related single e2e spec(s) for browser-flow
// changes (router navigation, SSE, PWA/offline).
function webInteractiveSpecs(files) {
  const specs = new Set();
  if (files.some((f) => /router|route|pageRouter|pageContext|navigation/i.test(f))) {
    specs.add('tests/p1-f15-page-router.spec.mjs');
  }
  if (files.some((f) => /(sse|events|ConnectionBanner|AppTopbar)/i.test(f))) {
    specs.add('tests/25-sse-realtime.spec.mjs');
  }
  if (files.some((f) => /(pwa|sw|service-worker|manifest|offline)/i.test(f))) {
    specs.add('tests/29-pwa.spec.mjs');
  }
  if (specs.size === 0) specs.add('tests/p0-happy-flow.spec.mjs');
  return [...specs].sort();
}

function planForModule(module, files, context) {
  switch (module) {
    case 'web-components': {
      const tests = files
        .filter((f) => /^web\/test\/.+\.(test|spec)\.[cm]?[jt]sx?$/.test(f))
        .map((f) => f.replace(/^web\//, ''));
      const srcFiles = files.filter((f) => f.startsWith('web/src/'));
      const styleChange = srcFiles.some((f) => /^web\/src\/styles\//.test(f));
      let vitest;
      if (tests.length > 0) {
        vitest = {
          id: 'web-components-vitest',
          command: `cd web && npx vitest run ${tests.join(' ')}`,
          reason: `changed web test file(s): ${tests.join(', ')}`,
        };
      } else {
        const related = new Set();
        if (!styleChange && Array.isArray(context?.webTestFiles)) {
          for (const f of srcFiles) {
            for (const t of relatedWebTests(f, context.webTestFiles)) related.add(t);
          }
        }
        if (!styleChange && related.size > 0 && related.size <= 8) {
          const list = [...related].sort();
          vitest = {
            id: 'web-components-vitest',
            command: `cd web && npx vitest run ${list.join(' ')}`,
            reason: `related vitest file(s) for ${srcFiles.join(', ')}: ${list.join(', ')}`,
          };
        } else {
          vitest = {
            id: 'web-components-vitest',
            command: 'cd web && pnpm test:unit',
            reason: styleChange
              ? 'shared styles changed: full vitest (CSS assertions live in vitest files)'
              : `web/src changed without a direct test mapping: full vitest (${files.join(', ')})`,
          };
        }
      }
      return [
        vitest,
        {
          id: 'web-components-typecheck',
          command: 'cd web && pnpm typecheck',
          reason: 'web component/test change needs typecheck',
        },
      ];
    }
    case 'web-interactive': {
      const specs = webInteractiveSpecs(files);
      return [
        {
          id: 'web-interactive-typecheck',
          command: 'cd web && pnpm typecheck',
          reason: 'browser-flow change needs typecheck',
        },
        {
          id: 'web-interactive-vitest',
          command: 'cd web && pnpm test:unit',
          reason: 'shared router/sse/pwa flow change: full vitest',
        },
        {
          id: 'web-interactive-e2e',
          command: `cd test/e2e && E2E_HUB_PORT=46400 npx playwright test ${specs.join(' ')}`,
          reason: `browser-flow change: run related single e2e spec(s) (${specs.join(', ')})`,
        },
      ];
    }
    case 'hub':
      return [{ id: 'go-test-hub', command: 'go test ./internal/hub -count=1', reason: 'internal/hub changed' }];
    case 'node':
      return [{ id: 'go-test-node', command: 'go test ./internal/node -count=1', reason: 'internal/node changed' }];
    case 'runtime-adapters': {
      const pkgs = new Set();
      let conformance = false;
      for (const f of files) {
        const m = f.match(/^internal\/runtime\/adapters\/([^/]+)/);
        if (m) {
          pkgs.add(`./internal/runtime/adapters/${m[1]}`);
          if (m[1] === 'adapterutil') conformance = true;
        } else {
          conformance = true;
        }
      }
      const out = [];
      if (pkgs.size > 0) {
        out.push({
          id: 'go-test-adapters',
          command: `go test ${[...pkgs].sort().join(' ')} -count=1`,
          reason: 'runtime adapter changed',
        });
      }
      if (conformance) {
        out.push({
          id: 'go-test-conformance',
          command: 'go test ./internal/runtime -run TestRuntimeConformance -count=3',
          reason: 'shared runtime/adapter contract changed: conformance',
        });
      }
      return out;
    }
    case 'knowledge':
      return [
        {
          id: 'go-test-knowledge',
          command: 'go test ./internal/infra/boards ./internal/infra/files ./internal/infra/autogit -count=1',
          reason: 'knowledge/board storage changed',
        },
        {
          id: 'go-test-knowledge-app',
          command: "go test ./internal/app -run 'TestKnowledge' -count=1",
          reason: 'knowledge paths changed: app TestKnowledge',
        },
      ];
    case 'agent-guidance':
      // Built-in prompts/skills/personas are go:embed content: the domain
      // package tests pin the embedded text directly, the app tests cover
      // guidance, preview, role defaults and instruction refresh.
      return [
        {
          id: 'go-test-agents-domain',
          command: 'go test ./internal/domain/agents -count=1',
          reason: 'built-in prompts/skills/personas changed',
        },
        {
          id: 'go-test-agent-guidance-app',
          command:
            "go test ./internal/app -run 'TestAgentFacingPromptAndSkillGuidance|TestCommonPromptToolOverviewRegistered|TestPromptPreviewV10|TestRoleDefaultSkillSelections|TestInstructionRefresh|TestListSkillsRepoBuiltinOrder|TestSkillToolWordingUsesManagementNotBoss' -count=1",
          reason: 'built-in prompts/skills guidance app tests',
        },
        {
          id: 'arch-test',
          command: 'go test ./test/architecture -count=1',
          reason: 'architecture contract for changed guidance files',
        },
      ];
    case 'app': {
      const prefixes = [...new Set(files.map(appTestPrefix))].sort().join('|');
      return [
        {
          id: 'go-test-app',
          command: `go test ./internal/app -run '${prefixes}' -count=1`,
          reason: `internal/app changed (${files.join(', ')})`,
        },
      ];
    }
    case 'sqlite-domain':
      return [
        {
          id: 'go-test-sqlite',
          command: 'go test ./internal/infra/sqlite -count=1',
          reason: 'internal/infra/sqlite changed',
        },
        {
          id: 'go-test-delivery',
          command: "go test ./internal/domain/delivery ./internal/app -run 'TestDelivery|TestM65' -count=1",
          reason: 'delivery/storage change: delivery + M65',
        },
      ];
    case 'scripts-architecture-workflows': {
      const out = [
        {
          id: 'arch-test',
          command: 'go test ./test/architecture -count=1',
          reason: 'scripts/Makefile/architecture/workflow change',
        },
      ];
      const selfTestSet = new Set(
        files.filter(
          (f) => /^scripts\/test-.+\.(sh|py|mjs)$/.test(f) && !NON_SELF_TEST_SCRIPTS.has(f),
        ),
      );
      // A fixture change under scripts/fixtures/<name>/ exercises the matching
      // scripts/test-<name>.{sh,py,mjs} helper self-test (when it exists), so
      // keeping fixture batches on the small plan does not drop that coverage.
      for (const f of files) {
        const m = f.match(/^scripts\/fixtures\/([^/]+)\//);
        if (!m) continue;
        const match = (context?.scriptSelfTests || []).find((s) =>
          [`scripts/test-${m[1]}.sh`, `scripts/test-${m[1]}.py`, `scripts/test-${m[1]}.mjs`].includes(s),
        );
        if (match) selfTestSet.add(match);
      }
      const selftests = [...selfTestSet].sort();
      if (selftests.length > 0) {
        const cmds = selftests.map((f) =>
          f.endsWith('.sh') ? `bash ${f}` : f.endsWith('.py') ? `python3 ${f}` : `node ${f}`,
        );
        out.push({
          id: 'helper-selftests',
          command: cmds.join(' && '),
          reason: `changed helper self-test(s): ${selftests.join(', ')}`,
        });
      }
      const mjs = files.filter((f) => /\.(mjs|js)$/.test(f)).sort();
      if (mjs.length > 0) {
        out.push({ id: 'node-check', command: nodeCheckCommand(mjs), reason: 'changed JS/MJS syntax check' });
      }
      return out;
    }
    case 'preview':
      return [
        {
          id: 'preview-test',
          command: 'bash test/preview/preview_test.sh',
          reason: 'preview tooling changed',
        },
      ];
    case 'e2e-tests': {
      const out = [];
      const mjs = files.filter((f) => /\.(mjs|js)$/.test(f)).sort();
      if (mjs.length > 0) {
        out.push({ id: 'e2e-node-check', command: nodeCheckCommand(mjs), reason: 'changed e2e JS/MJS syntax check' });
      }
      const specs = files
        .filter((f) => /^test\/e2e\/tests\/[^/]+\.spec\.[cm]?[jt]sx?$/.test(f))
        .map((f) => f.replace(/^test\/e2e\//, ''))
        .sort();
      if (specs.length > 0) {
        out.push({
          id: 'e2e-spec',
          command: `cd test/e2e && E2E_HUB_PORT=46400 npx playwright test ${specs.join(' ')}`,
          reason: `changed e2e spec(s): ${specs.join(', ')}`,
        });
      } else {
        out.push({
          id: 'e2e-spec',
          command:
            'cd test/e2e && E2E_HUB_PORT=46400 npx playwright test tests/01-setup-onboarding.spec.mjs tests/p0-happy-flow.spec.mjs',
          reason: 'e2e harness/helper/config changed: run representative specs',
        });
      }
      return out;
    }
    default:
      return [];
  }
}

function dedupePlan(plan) {
  const seen = new Set();
  const out = [];
  for (const step of plan) {
    const key = `${step.id}\u0000${step.command}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(step);
  }
  return out;
}

// buildPlan turns a list of changed repo-relative paths into the check plan.
// Pure and deterministic: output depends only on the (order-independent) set
// of paths.
export function buildPlan(rawChangedFiles, context = {}) {
  const changedFiles = [...new Set(rawChangedFiles.map(normalize).filter(Boolean))].sort();
  if (changedFiles.length === 0) {
    return {
      changedFiles,
      modules: [DOCS_MODULE],
      fallback: null,
      skipped: true,
      skipReason: 'no changed files',
      plan: [],
    };
  }
  const classified = changedFiles.map((file) => ({ file, module: classifyPath(file) }));
  const allDocs = classified.every((c) => c.module === DOCS_MODULE);
  if (allDocs) {
    return {
      changedFiles,
      modules: [DOCS_MODULE],
      fallback: null,
      skipped: true,
      skipReason: 'docs-only change (docs/** or root *.md)',
      plan: [],
    };
  }
  const unknown = classified.filter((c) => c.module === 'unknown').map((c) => c.file);
  const modules = MODULE_ORDER.filter((m) => classified.some((c) => c.module === m));
  const fixtureFiles = classified.filter((c) => isFixtureFile(c.file)).map((c) => c.file);
  const countedFiles = changedFiles.length - fixtureFiles.length;
  const reasons = [];
  if (unknown.length > 0) reasons.push(`unknown path(s): ${unknown.join(', ')}`);
  if (countedFiles > MAX_CHANGED_FILES) {
    const excluded =
      fixtureFiles.length > 0 ? ` (${fixtureFiles.length} fixture/data file(s) not counted)` : '';
    reasons.push(`non-fixture changed files ${countedFiles} > ${MAX_CHANGED_FILES}${excluded}`);
  }
  if (modules.length >= MAX_MODULES) reasons.push(`modules ${modules.length} >= ${MAX_MODULES}`);
  if (reasons.length > 0) {
    return {
      changedFiles,
      modules,
      fallback: 'full',
      skipped: false,
      skipReason: '',
      plan: FULL_PLAN(reasons.join('; ')),
    };
  }
  const plan = [];
  for (const module of modules) {
    const files = classified.filter((c) => c.module === module).map((c) => c.file);
    plan.push(...planForModule(module, files, context));
  }
  return {
    changedFiles,
    modules,
    fallback: null,
    skipped: false,
    skipReason: '',
    plan: dedupePlan(plan),
  };
}

// --- git plumbing + CLI ------------------------------------------------------

function gitRefExists(ref) {
  try {
    execFileSync('git', ['rev-parse', '--verify', '--quiet', `${ref}^{commit}`], { stdio: 'ignore' });
    return true;
  } catch {
    return false;
  }
}

function resolveBase(explicit) {
  if (explicit) {
    if (!gitRefExists(explicit)) throw new Error(`base ref not found: ${explicit}`);
    return explicit;
  }
  for (const ref of ['origin/main', 'main']) {
    if (gitRefExists(ref)) return ref;
  }
  throw new Error('cannot resolve a base ref (tried origin/main, main); pass --base <ref>');
}

function gitChangedFiles(base) {
  const out = execFileSync('git', ['diff', '--name-only', '--diff-filter=ACMRTUXB', `${base}...HEAD`], {
    encoding: 'utf8',
  });
  return out.split('\n').map(normalize).filter(Boolean);
}

// discoverWebTestFiles lists the vitest files under web/test (relative to web)
// so small web/src changes can be mapped to related test files by name.
function discoverWebTestFiles() {
  const webRoot = path.resolve('web');
  const out = [];
  const walk = (dir) => {
    let entries;
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) walk(full);
      else if (/\.(test|spec)\.[cm]?[jt]sx?$/.test(entry.name)) {
        out.push(path.relative(webRoot, full).split(path.sep).join('/'));
      }
    }
  };
  walk(path.join(webRoot, 'test'));
  return out.sort();
}

// scripts/test-frontend.mjs is the unified frontend runner (build + typecheck +
// vitest + e2e), not a helper self-test: running it from the gate would nest a
// full build/e2e inside the gate (and fail in CI where e2e deps are absent).
// Keep the name-based self-test discovery from treating it as one.
const NON_SELF_TEST_SCRIPTS = new Set(['scripts/test-frontend.mjs']);

// discoverScriptSelfTests lists the helper self-tests under scripts/ so a
// fixture change can pick up its matching scripts/test-<name>.* self-test.
function discoverScriptSelfTests() {
  let entries;
  try {
    entries = fs.readdirSync('scripts', { withFileTypes: true });
  } catch {
    return [];
  }
  return entries
    .filter(
      (e) =>
        e.isFile() &&
        /^test-.+\.(sh|py|mjs)$/.test(e.name) &&
        !NON_SELF_TEST_SCRIPTS.has(`scripts/${e.name}`),
    )
    .map((e) => `scripts/${e.name}`)
    .sort();
}

function parseArgs(argv) {
  const out = { base: '', json: false };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--base') {
      const v = argv[++i];
      if (v === undefined) throw new Error('missing value for --base');
      out.base = v;
    } else if (arg.startsWith('--base=')) {
      out.base = arg.slice('--base='.length);
    } else if (arg === '--json') {
      out.json = true;
    } else if (arg === '-h' || arg === '--help') {
      usage();
      process.exit(0);
    } else {
      throw new Error(`unknown argument ${arg}`);
    }
  }
  return out;
}

function printHuman(out) {
  console.log(`base: ${out.base}`);
  console.log(`changed files: ${out.changedFiles.length}`);
  for (const file of out.changedFiles) console.log(`  - ${file}`);
  console.log(`modules: ${out.modules.join(', ') || '(none)'}`);
  if (out.fallback) console.log(`fallback: ${out.fallback}`);
  if (out.skipped) console.log(`skipped: ${out.skipReason}`);
  if (out.plan.length === 0) {
    console.log('plan: (empty)');
    return;
  }
  console.log('plan:');
  for (const step of out.plan) {
    console.log(`  - [${step.id}] ${step.command}`);
    console.log(`      reason: ${step.reason}`);
  }
}

async function main() {
  let opts;
  try {
    opts = parseArgs(process.argv.slice(2));
  } catch (err) {
    console.error(String(err.message || err));
    usage();
    process.exit(2);
  }
  let out;
  try {
    const base = resolveBase(opts.base);
    const changedFiles = gitChangedFiles(base);
    out = {
      base,
      ...buildPlan(changedFiles, {
        webTestFiles: discoverWebTestFiles(),
        scriptSelfTests: discoverScriptSelfTests(),
      }),
    };
  } catch (err) {
    console.error(`changed-checks: ${err.message || err}`);
    process.exit(2);
  }
  if (opts.json) {
    process.stdout.write(`${JSON.stringify(out)}\n`);
  } else {
    printHuman(out);
  }
}

function invokedDirectly() {
  const entry = process.argv[1];
  if (!entry) return false;
  try {
    return pathToFileURL(path.resolve(entry)).href === import.meta.url;
  } catch {
    return false;
  }
}

if (invokedDirectly()) {
  main().catch((err) => {
    console.error(err?.stack || String(err));
    process.exit(1);
  });
}
