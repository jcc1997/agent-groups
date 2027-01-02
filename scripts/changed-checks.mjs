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
// changes (docs/** or root *.md) run the docs IA boundary contract (TestDocsIA)
// instead of skipping; an empty change set is still skipped.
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
  'nodewire',
  'runtime-adapters',
  'knowledge',
  'agent-guidance',
  'work-domain',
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
  if (/^internal\/nodewire\//.test(f)) return 'nodewire';
  if (/^internal\/runtime\//.test(f)) return 'runtime-adapters';
  if (/^internal\/infra\/sqlite\//.test(f) || /^internal\/domain\/delivery\//.test(f)) return 'sqlite-domain';
  if (/^internal\/domain\/work\//.test(f)) return 'work-domain';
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
    case 'nodewire':
      // internal/nodewire is the hub<->node wire protocol shared by the node,
      // hub and app packages: run the wire tests plus the two eager consumers
      // (the distributed selector adds the end-to-end flows on top).
      return [
        {
          id: 'go-test-nodewire',
          command: 'go test ./internal/nodewire ./internal/node ./internal/hub -count=1',
          reason: 'internal/nodewire changed',
        },
      ];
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
    case 'work-domain':
      // internal/domain/work holds the starter Playbook template (go:embed
      // templates/starter.md), StarterPlaybook and task-truth rules. The
      // package tests are fast; starter/project_create contract coverage is
      // added separately by planStarterContractChecks below.
      return [
        {
          id: 'go-test-work-domain',
          command: 'go test ./internal/domain/work -count=1',
          reason: 'internal/domain/work changed',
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

// --- issue #118: race + starter contract selection -------------------------
//
// Release verify kept catching what the pr-gate plan missed:
//   - race-prone app/runtime/node/hub code changed without a -race run;
//   - starter playbook / project_create / inline-budget changes that broke
//     project_create's inline response budget only at release time.
// These selectors add narrow extra checks on top of the module plan; they
// never widen a docs-only or unrelated plan.

// extractGoTestFuncNames pulls the top-level `func TestXxx(` names out of a Go
// test file's source. Used to narrow `go test -run` for a changed
// internal/app/*_test.go to the tests it actually defines (a name like
// team_test.go has no useful appTestPrefix, so the prefix fallback would be
// the whole package: `-run 'Test'`, i.e. a full `-race ./internal/app` run).
export function extractGoTestFuncNames(source) {
  const names = [];
  for (const m of String(source || '').matchAll(/^func\s+(Test\w+)\s*\(/gm)) names.push(m[1]);
  return [...new Set(names)].sort();
}

// racePackages reports the bounded `go test -race` targets for changed
// concurrency-sensitive packages. app is narrowed by the same -run prefixes
// as the normal app check (full `-race ./internal/app` is now ~10 min, right
// at go test's default 10m timeout, so every race command below passes
// `-timeout 20m` like the Makefile's test-race target); changed app *_test.go
// files are narrowed to the Test funcs they define. node and hub run their
// own package; runtime runs the touched adapter package(s) or
// `./internal/runtime` when shared runtime files changed.
export function planRaceChecks(rawFiles, context = {}) {
  const files = rawFiles.map(normalize).filter(Boolean).sort();
  const out = [];
  const appFiles = files.filter((f) => /^internal\/app\//.test(f));
  if (appFiles.length > 0) {
    const parts = new Set();
    for (const f of appFiles) {
      if (/_test\.go$/.test(f)) {
        const names = context?.appTestNames?.[f];
        if (Array.isArray(names) && names.length > 0) {
          parts.add(`^(${[...new Set(names)].sort().join('|')})$`);
          continue;
        }
      }
      parts.add(appTestPrefix(f));
    }
    const prefixes = [...parts].sort().join('|');
    out.push({
      id: 'go-test-race-app',
      command: `go test -race ./internal/app -run '${prefixes}' -timeout 20m -count=1`,
      reason: `internal/app changed (${appFiles.join(', ')}): affected app tests under -race`,
    });
  }
  if (files.some((f) => /^internal\/node\//.test(f))) {
    out.push({
      id: 'go-test-race-node',
      command: 'go test -race ./internal/node -timeout 20m -count=1',
      reason: 'internal/node changed: package race run',
    });
  }
  if (files.some((f) => /^internal\/hub\//.test(f))) {
    out.push({
      id: 'go-test-race-hub',
      command: 'go test -race ./internal/hub -timeout 20m -count=1',
      reason: 'internal/hub changed: package race run',
    });
  }
  const runtimeFiles = files.filter((f) => /^internal\/runtime\//.test(f));
  if (runtimeFiles.length > 0) {
    const pkgs = new Set();
    let shared = false;
    for (const f of runtimeFiles) {
      const m = f.match(/^internal\/runtime\/adapters\/([^/]+)/);
      if (m && m[1] !== 'adapterutil') pkgs.add(`./internal/runtime/adapters/${m[1]}`);
      else shared = true;
    }
    const targets = shared || pkgs.size === 0 ? ['./internal/runtime'] : [...pkgs].sort();
    out.push({
      id: 'go-test-race-runtime',
      command: `go test -race ${targets.join(' ')} -timeout 20m -count=1`,
      reason: `internal/runtime changed (${runtimeFiles.join(', ')}): race run (${targets.join(' ')})`,
    });
  }
  return out;
}

// starterContractFiles: a change to the starter Playbook template,
// StarterPlaybook, the app inline byte budget (knowledge_tools.go) or the
// project_create/project_read wiring must run the fast contract tests that
// caught the alpha.9 regression (project_create response over the 1KB inline
// budget). A full distributed run (`make test-distributed-only`) would need a
// rebuilt binary and add minutes to every such PR; these contract tests cover
// the same budget/starter/tool-isolation behaviour in seconds, so the cheap
// contract is the selected check.
export const STARTER_CONTRACT_PATTERNS = [
  /^internal\/domain\/work\/templates\//,
  /^internal\/domain\/work\/work\.go$/,
  /^internal\/app\/knowledge_tools\.go$/,
  /^internal\/app\/tools_work\.go$/,
  /^internal\/app\/projects\.go$/,
];

export function planStarterContractChecks(rawFiles) {
  const files = rawFiles.map(normalize).filter(Boolean).sort();
  const hits = files.filter((f) => STARTER_CONTRACT_PATTERNS.some((re) => re.test(f)));
  if (hits.length === 0) return [];
  return [
    {
      id: 'go-test-starter-contract',
      command:
        "go test ./internal/domain/work -run 'TestStarterPlaybookPRDV10' -count=1 && go test ./internal/app -run 'TestProjectToolsInlineBudget|TestProjectPlaybookStarterToolsAndIsolation' -count=1",
      reason: `starter playbook / inline budget / project tools changed (${hits.join(', ')}): fast contract (distributed skipped: needs a rebuilt binary)`,
    },
  ];
}

// --- issue #118 T118c: e2e impact selection --------------------------------
//
// alpha.12 release verify failed on three e2e specs whose source surface the
// pr-gate plan never selected:
//   - m7-02-mentions: the web Composer skill/mention trigger (skills moved
//     from `/` to `$`);
//   - p1-f22-legacy-gone: the MCP tool count/name list (`tools/list`);
//   - m7-03-settings-cos: Settings -> CoS runtime/model save + node model
//     validation (Codex model check).
// These rules map the source files that change that surface to the spec that
// pins it. Additive only: the module plan and the race/starter selectors stay,
// specs already scheduled by an existing e2e check are skipped (dedupe), and
// docs-only / unrelated paths / fallback plans are untouched.
export const E2E_IMPACT_RULES = [
  {
    key: 'composer-skill',
    spec: 'tests/m7-02-mentions.spec.mjs',
    why: 'web Composer / skill / mention trigger',
    patterns: [
      /^web\/src\/components\/ui\/Composer\.vue$/,
      /^web\/src\/components\/ui\/ComposerCandidates\.vue$/,
      /^web\/src\/lib\/composerTokens\.ts$/,
      /^web\/src\/lib\/composerHtml\.ts$/,
      /^web\/src\/lib\/mentionChips\.ts$/,
      /^web\/src\/stores\/skills\.ts$/,
      /^web\/src\/api\/skills\.ts$/,
      /^web\/src\/components\/ui\/SkillChecklist\.vue$/,
    ],
  },
  {
    key: 'tool-surface',
    spec: 'tests/p1-f22-legacy-gone.spec.mjs',
    why: 'MCP tool registry / tool count',
    patterns: [
      // tools.go (registry), *_tools*.go, tools_*.go, tool_*.go
      /^internal\/app\/[^/]*tool[^/]*\.go$/,
      // wantToolCount assertions
      /^internal\/(?:app|hub)\/testenv_test\.go$/,
    ],
    // any internal/app source that calls registerTool can change the tool surface
    dynamic: 'toolRegistry',
  },
  {
    key: 'settings-cos',
    spec: 'tests/m7-03-settings-cos.spec.mjs',
    why: 'settings / CoS runtime config',
    patterns: [
      /^web\/src\/components\/settings\//,
      /^web\/src\/components\/SettingsPage\.vue$/,
      /^web\/src\/lib\/settingsView\.ts$/,
      /^web\/src\/stores\/settings\.ts$/,
      /^web\/src\/stores\/cos\.ts$/,
      /^web\/src\/api\/(?:settings|cos)\.ts$/,
      /^internal\/app\/(?:agents|cos|m7_agents)\.go$/,
      /^internal\/hub\/(?:cos_handlers|m7_agent_handlers)\.go$/,
    ],
  },
  {
    key: 'node-models',
    spec: 'tests/m7-03-settings-cos.spec.mjs',
    why: 'node models / runtime model validation',
    patterns: [
      /^internal\/app\/(?:nodes|node_models|node_execution)\.go$/,
      /^internal\/hub\/nodes\.go$/,
      /^internal\/node\/(?:models|node)\.go$/,
    ],
  },
  // alpha.16 release verify failed in 28-reference-cards: #119 switched the
  // file reference card from a popup to current-window navigation
  // (window.location.assign(blobUrl)) and the e2e still waited for a popup.
  // Map the card/open surfaces to the spec that pins them, so a future
  // in-app link / file-open change cannot slip past pr-gate again.
  {
    key: 'reference-cards',
    spec: 'tests/28-reference-cards.spec.mjs',
    why: 'reference card open (knowledge/board/file) + authenticated file open',
    patterns: [
      /^web\/src\/components\/ui\/ReferenceCard\.vue$/,
      /^web\/src\/components\/ui\/MessageImages\.vue$/,
      /^web\/src\/lib\/referenceCards\.ts$/,
      /^web\/src\/lib\/chatImages\.ts$/,
      /^web\/src\/lib\/chatQuotes\.ts$/,
    ],
  },
  {
    key: 'request-card',
    spec: 'tests/31-card-title-markdown.spec.mjs',
    why: 'request card body/actions',
    patterns: [/^web\/src\/components\/room\/RequestCard\.vue$/],
  },
  {
    key: 'link-card',
    spec: 'tests/p0-happy-flow.spec.mjs',
    why: 'in-app link card open/navigation',
    patterns: [/^web\/src\/components\/ui\/LinkCard\.vue$/],
  },
  // #143 (PR #381) changed the project page filtered-empty copy in
  // DesktopProjectPage / IssueFilterBar / issueList.ts, but pr-gate only ran
  // web-components-vitest + typecheck and never 34-project-status-filter,
  // so main's e2e went red on the stale assertion. Map the project page /
  // issue-list surfaces to the spec that pins their status filter + empty
  // states.
  {
    key: 'project-issue-list',
    spec: 'tests/34-project-status-filter.spec.mjs',
    why: 'project page issue list / status filter / filtered empty state',
    patterns: [
      /^web\/src\/components\/project\//,
      /^web\/src\/lib\/issueList\.ts$/,
    ],
  },
  // #151 (alpha.29 verify): #148 bumped the sqlite migration to v109 but
  // 09-restart / 11-migration-upgrade still pinned EXPECTED_SCHEMA_VERSION=108
  // via test/e2e/fixtures/schema-version.mjs. pr-gate classified db.go as
  // sqlite-domain only, so the schema-version e2e never ran. Map the migration
  // surfaces to those two specs; keep it narrow so unrelated sqlite files
  // (e.g. agents_rooms.go) still do not pull in e2e.
  {
    key: 'schema-version-restart',
    spec: 'tests/09-restart.spec.mjs',
    why: 'schema version / migration bump (restart meta)',
    patterns: [
      /^internal\/infra\/sqlite\/db\.go$/,
      /^internal\/infra\/sqlite\/schema\.sql$/,
      /^test\/e2e\/fixtures\/schema-version\.mjs$/,
    ],
  },
  {
    key: 'schema-version-migration-upgrade',
    spec: 'tests/11-migration-upgrade.spec.mjs',
    why: 'schema version / migration bump (migration upgrade)',
    patterns: [
      /^internal\/infra\/sqlite\/db\.go$/,
      /^internal\/infra\/sqlite\/schema\.sql$/,
      /^test\/e2e\/fixtures\/schema-version\.mjs$/,
    ],
  },
];

const E2E_SPEC_TOKEN_RE = /tests\/[^\s'"]+\.spec\.[cm]?[jt]sx?/g;

// specsScheduledByPlan lists the e2e spec files already run by a plan step.
function specsScheduledByPlan(plan) {
  const out = new Set();
  for (const step of plan || []) {
    for (const m of String(step?.command || '').matchAll(E2E_SPEC_TOKEN_RE)) out.add(m[0]);
  }
  return out;
}

export function planE2eImpactChecks(rawFiles, context = {}, existingPlan = []) {
  const files = rawFiles.map(normalize).filter(Boolean).sort();
  const dynamicFiles = new Set((context?.toolRegistryFiles || []).map(normalize).filter(Boolean));
  const bySpec = new Map();
  for (const rule of E2E_IMPACT_RULES) {
    const hits = files.filter(
      (f) =>
        rule.patterns.some((re) => re.test(f)) ||
        (rule.dynamic === 'toolRegistry' && dynamicFiles.has(f)),
    );
    if (hits.length === 0) continue;
    const entry = bySpec.get(rule.spec) || { why: [], files: new Set() };
    entry.why.push(rule.why);
    for (const f of hits) entry.files.add(f);
    bySpec.set(rule.spec, entry);
  }
  if (bySpec.size === 0) return [];
  const scheduled = specsScheduledByPlan(existingPlan);
  const specs = [...bySpec.keys()].filter((spec) => !scheduled.has(spec)).sort();
  if (specs.length === 0) return [];
  const parts = specs.map((spec) => {
    const entry = bySpec.get(spec);
    return `${entry.why.join(' + ')} (${[...entry.files].sort().join(', ')} -> ${spec})`;
  });
  return [
    {
      id: 'e2e-impact',
      command: `cd test/e2e && E2E_HUB_PORT=46400 npx playwright test ${specs.join(' ')}`,
      reason: `e2e impact: ${parts.join('; ')}`,
    },
  ];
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

// --- issue #118 T118d: distributed selection --------------------------------
//
// alpha.13 verify failed in `test-distributed` F7/F8/F9: #56 made node
// hello/heartbeat report lifecycle=recovering for the first 15s after the
// node process starts, so creating an agent while the node was recovering
// returned 503 — and the pr-gate plan never ran the distributed harness.
// These patterns map the node / node-wire / lifecycle / placement / startup
// recovery surface to `make test-distributed` (build + F1-F11, ~80s local:
// build ~15s + harness ~63s, no Chromium/credentials needed).
export const DISTRIBUTED_TRIGGER_PATTERNS = [
  // Node process + wire protocol (hello/heartbeat/lifecycle).
  /^internal\/node\//,
  /^internal\/nodewire\//,
  // Node CLI startup retry (#56 N2) + the shared node status enum
  // (NodeRecovering, #56 N3).
  /^cmd\/agent-groups\/node[^/]*\.go$/,
  /^internal\/domain\/shared\/types\.go$/,
  // Hub node connection lifecycle (hello/heartbeat/ws).
  /^internal\/hub\/nodes[^/]*\.go$/,
  /^internal\/hub\/nodews[^/]*\.go$/,
  // App node placement / execution / reconciler / evidence / lifecycle.
  /^internal\/app\/nodes\.go$/,
  /^internal\/app\/node_[^/]*\.go$/,
  /^internal\/app\/agents\.go$/,
  /^internal\/app\/agent_recovery[^/]*\.go$/,
  /^internal\/app\/agent_lifecycle_lock\.go$/,
  /^internal\/app\/agent_stalled_notice\.go$/,
  /^internal\/app\/manager_runtime\.go$/,
  // Hub-side runtime manager: hub.sock owner diagnosis + node startup retry.
  /^internal\/runtime\/manager\.go$/,
];

export const DISTRIBUTED_COMMAND = 'make test-distributed';

export function planDistributedChecks(rawFiles) {
  const files = rawFiles.map(normalize).filter(Boolean).sort();
  const hits = files.filter((f) => DISTRIBUTED_TRIGGER_PATTERNS.some((re) => re.test(f)));
  if (hits.length === 0) return [];
  return [
    {
      id: 'test-distributed',
      command: DISTRIBUTED_COMMAND,
      reason: `node/nodewire lifecycle, placement or startup recovery changed (${hits.join(', ')}): run the distributed flows (F1-F11; make test-distributed, build + harness ~80s)`,
    },
  ];
}

// --- issue #153: docs IA boundary contracts for any docs change ------------
//
// TestDocsIA* (internal/domain/agents/docs_ia_test.go: no internal markers,
// repo-relative links, skill list, internal docs not in repo, rule anchors)
// only ran in full make check/verify, so docs-only PRs (#405, #411) could
// merge green and turn main red. Every docs change (docs/** or root *.md) now
// schedules the suite (a few seconds).
export const DOCS_IA_COMMAND = "go test ./internal/domain/agents -run 'TestDocsIA' -count=1";

export function isDocsPath(file) {
  return /^docs\//.test(file) || (!file.includes('/') && file.endsWith('.md'));
}

export function planDocsIaChecks(rawFiles) {
  const files = rawFiles.map(normalize).filter(Boolean).sort();
  const docs = files.filter(isDocsPath);
  if (docs.length === 0) return [];
  return [
    {
      id: 'docs-ia',
      command: DOCS_IA_COMMAND,
      reason: `docs changed (${docs.join(', ')}): docs IA boundary contracts`,
    },
  ];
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
      skipped: false,
      skipReason: '',
      plan: [
        {
          id: 'docs-ia',
          command: DOCS_IA_COMMAND,
          reason: 'docs-only change: docs IA boundary contracts',
        },
      ],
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
    // The additive selectors apply to fallback plans too. A fallback is a
    // big (>6 files / >=3 modules) or unknown-path change, which is exactly
    // when a -race run, a starter contract, an e2e impact spec or the
    // distributed flows matter most: #56 (PR #306, 14 files) and #92's
    // 11-23 file PRs all fell back to `make check` and silently skipped
    // p1-f22 / m7-03 / the node recovering flows.
    const fallbackPlan = FULL_PLAN(reasons.join('; '));
    const additive = [
      ...planRaceChecks(changedFiles, context),
      ...planStarterContractChecks(changedFiles),
      ...planE2eImpactChecks(changedFiles, context, fallbackPlan),
      ...planDistributedChecks(changedFiles),
      ...planDocsIaChecks(changedFiles),
    ];
    return {
      changedFiles,
      modules,
      fallback: 'full',
      skipped: false,
      skipReason: '',
      plan: dedupePlan([...fallbackPlan, ...additive]),
    };
  }
  const plan = [];
  for (const module of modules) {
    const files = classified.filter((c) => c.module === module).map((c) => c.file);
    plan.push(...planForModule(module, files, context));
  }
  // issue #118: bounded -race + starter/project_create contract checks are
  // additive (they never replace the module plan and never trigger a fallback
  // on their own).
  plan.push(...planRaceChecks(changedFiles, context));
  plan.push(...planStarterContractChecks(changedFiles));
  plan.push(...planE2eImpactChecks(changedFiles, context, plan));
  plan.push(...planDistributedChecks(changedFiles));
  plan.push(...planDocsIaChecks(changedFiles));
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

// discoverAppTestNames maps each changed internal/app/*_test.go file to the
// Test funcs it defines, so the -race check can run those tests instead of
// the whole app package. Unreadable / no-test files map to [] and fall back
// to the appTestPrefix heuristic.
function discoverAppTestNames(changedFiles) {
  const out = {};
  for (const f of changedFiles) {
    if (!/^internal\/app\/[^/]*_test\.go$/.test(f)) continue;
    try {
      out[f] = extractGoTestFuncNames(fs.readFileSync(f, 'utf8'));
    } catch {
      out[f] = [];
    }
  }
  return out;
}

// discoverToolRegistryFiles lists the internal/app source files that register
// MCP tools (call registerTool). Any change there can change the tool surface
// that p1-f22 pins (tools/list count and names), so the e2e impact selector
// maps them to that spec.
function discoverToolRegistryFiles() {
  let entries;
  try {
    entries = fs.readdirSync('internal/app', { withFileTypes: true });
  } catch {
    return [];
  }
  const out = [];
  for (const entry of entries) {
    if (!entry.isFile() || !entry.name.endsWith('.go') || entry.name.endsWith('_test.go')) continue;
    const rel = `internal/app/${entry.name}`;
    try {
      if (/\bregisterTool\s*\(/.test(fs.readFileSync(rel, 'utf8'))) out.push(rel);
    } catch {
      // unreadable file: skip (static patterns still cover the common paths)
    }
  }
  return out.sort();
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
        appTestNames: discoverAppTestNames(changedFiles),
        toolRegistryFiles: discoverToolRegistryFiles(),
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
