#!/usr/bin/env node
// Self-test for scripts/changed-checks.mjs (issue #67 T67e).
//
// Pure-node, seconds, no tests/browser/network. Exercises the path→module→plan
// mapping (docs skip, web component vs interactive, Go packages, fallback
// safety net, unknown paths) and the CLI --json contract against a throwaway
// git repo.
//
// Run: node scripts/test-changed-checks.mjs
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  buildPlan,
  classifyPath,
  DOCS_MODULE,
  extractGoTestFuncNames,
  isFixtureFile,
} from '../scripts/changed-checks.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SCRIPT = path.join(HERE, 'changed-checks.mjs');

const failures = [];
let checks = 0;
function check(name, fn) {
  checks += 1;
  try {
    fn();
    console.log(`ok: ${name}`);
  } catch (err) {
    failures.push(name);
    console.error(`FAIL: ${name}: ${err.message || err}`);
  }
}

const planIds = (plan) => plan.map((s) => s.id);
const planFor = (plan, id) => plan.find((s) => s.id === id);
const withTempDir = (fn) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-changed-checks-'));
  try {
    return fn(dir);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
};

check('docs-only change runs the docs IA boundary contract', () => {
  const out = buildPlan(['docs/engineering/ci.md', 'README.md', 'docs/README.md']);
  assert.equal(out.skipped, false);
  assert.deepEqual(out.modules, [DOCS_MODULE]);
  assert.equal(out.fallback, null);
  assert.equal(out.skipReason, '');
  assert.deepEqual(planIds(out.plan), ['docs-ia']);
  const step = out.plan[0];
  assert.equal(step.command, "go test ./internal/domain/agents -run 'TestDocsIA' -count=1");
  assert.ok(step.reason.includes('docs-only'), step.reason);
});

check('empty change set is skipped', () => {
  const out = buildPlan([]);
  assert.equal(out.skipped, true);
  assert.deepEqual(out.plan, []);
});

check('docs + code mix is not skipped and docs do not add a module', () => {
  const out = buildPlan(['docs/engineering/ci.md', 'internal/hub/x.go']);
  assert.equal(out.skipped, false);
  assert.deepEqual(out.modules, ['hub']);
  assert.deepEqual(planIds(out.plan), ['go-test-hub', 'go-test-race-hub', 'docs-ia']);
});

check('single web component test: single-file vitest + typecheck', () => {
  const out = buildPlan(['web/test/smoke/board-edit.test.ts']);
  assert.deepEqual(out.modules, ['web-components']);
  assert.equal(out.fallback, null);
  const vitest = planFor(out.plan, 'web-components-vitest');
  assert.ok(vitest, `missing web-components-vitest in ${planIds(out.plan)}`);
  assert.equal(vitest.command, 'cd web && npx vitest run test/smoke/board-edit.test.ts');
  assert.equal(planFor(out.plan, 'web-components-typecheck').command, 'cd web && pnpm typecheck');
});

check('web/src component without a direct test runs full vitest + typecheck', () => {
  const out = buildPlan(['web/src/components/BoardView.vue']);
  assert.deepEqual(out.modules, ['web-components']);
  assert.equal(planFor(out.plan, 'web-components-vitest').command, 'cd web && pnpm test:unit');
  assert.equal(planFor(out.plan, 'web-components-typecheck').command, 'cd web && pnpm typecheck');
});

check('web/src/lib change maps to the related vitest file by name', () => {
  const out = buildPlan(['web/src/lib/board.ts'], {
    webTestFiles: ['test/smoke/board-edit.test.ts', 'test/smoke/room-list-page.test.ts'],
  });
  assert.deepEqual(out.modules, ['web-components']);
  assert.equal(
    planFor(out.plan, 'web-components-vitest').command,
    'cd web && npx vitest run test/smoke/board-edit.test.ts',
  );
  // shared styles upgrade to the full vitest suite (CSS assertions are spread
  // across vitest files)
  const styles = buildPlan(['web/src/styles/tokens.css'], {
    webTestFiles: ['test/contracts/css-contracts.test.ts'],
  });
  assert.equal(planFor(styles.plan, 'web-components-vitest').command, 'cd web && pnpm test:unit');
});

check('web interactive flow: full vitest + one e2e spec', () => {
  const out = buildPlan(['web/src/router.ts']);
  assert.deepEqual(out.modules, ['web-interactive']);
  assert.equal(planFor(out.plan, 'web-interactive-vitest').command, 'cd web && pnpm test:unit');
  const e2e = planFor(out.plan, 'web-interactive-e2e');
  assert.ok(e2e && e2e.command.includes('npx playwright test tests/'), `e2e command missing: ${e2e?.command}`);
  assert.ok(e2e.command.includes('tests/p1-f15-page-router.spec.mjs'), e2e.command);
  assert.equal(planFor(out.plan, 'web-interactive-typecheck').command, 'cd web && pnpm typecheck');
  const sse = buildPlan(['web/src/stores/events.ts']);
  assert.deepEqual(sse.modules, ['web-interactive']);
  assert.ok(planFor(sse.plan, 'web-interactive-e2e').command.includes('tests/25-sse-realtime.spec.mjs'));
  const pwa = buildPlan(['web/src/pwa.ts']);
  assert.deepEqual(pwa.modules, ['web-interactive']);
  assert.ok(planFor(pwa.plan, 'web-interactive-e2e').command.includes('tests/29-pwa.spec.mjs'));
});

check('Go app package uses a targeted -run prefix', () => {
  const out = buildPlan(['internal/app/delivery.go']);
  assert.deepEqual(out.modules, ['app']);
  const step = planFor(out.plan, 'go-test-app');
  assert.ok(step, `missing go-test-app in ${planIds(out.plan)}`);
  assert.ok(step.command.startsWith("go test ./internal/app -run '"), step.command);
  assert.ok(step.command.includes('TestDelivery'), step.command);
  assert.ok(step.command.endsWith("-count=1"), step.command);
});

check('Go packages map to their own package tests', () => {
  assert.deepEqual(planIds(buildPlan(['internal/hub/server.go']).plan), ['go-test-hub', 'go-test-race-hub']);
  assert.equal(planFor(buildPlan(['internal/hub/server.go']).plan, 'go-test-hub').command, 'go test ./internal/hub -count=1');
  assert.deepEqual(planIds(buildPlan(['internal/node/ws.go']).plan), [
    'go-test-node',
    'go-test-race-node',
    'test-distributed',
  ]);
  const adapters = buildPlan(['internal/runtime/adapters/claude/claude.go']);
  assert.deepEqual(planIds(adapters.plan), ['go-test-adapters', 'go-test-race-runtime']);
  assert.equal(
    planFor(adapters.plan, 'go-test-adapters').command,
    'go test ./internal/runtime/adapters/claude -count=1',
  );
  const shared = buildPlan(['internal/runtime/adapters/adapterutil/turn_engine.go']);
  assert.deepEqual(planIds(shared.plan), ['go-test-adapters', 'go-test-conformance', 'go-test-race-runtime']);
  const sqlite = buildPlan(['internal/infra/sqlite/agents_rooms.go']);
  assert.deepEqual(planIds(sqlite.plan), ['go-test-sqlite', 'go-test-delivery']);
  const knowledge = buildPlan(['internal/infra/autogit/autogit.go']);
  assert.deepEqual(planIds(knowledge.plan), ['go-test-knowledge', 'go-test-knowledge-app']);
});

check('race check: internal/app adds a bounded -race run (same -run prefix)', () => {
  const out = buildPlan(['internal/app/delivery.go']);
  assert.deepEqual(out.modules, ['app']);
  const race = planFor(out.plan, 'go-test-race-app');
  assert.ok(race, `missing go-test-race-app in ${planIds(out.plan)}`);
  assert.equal(race.command, "go test -race ./internal/app -run 'TestDelivery|TestM65|TestT4' -timeout 20m -count=1");
  // the plain (non-race) app check stays
  assert.ok(planFor(out.plan, 'go-test-app'), `missing go-test-app in ${planIds(out.plan)}`);
});

check('extractGoTestFuncNames pulls only top-level Test funcs', () => {
  const src = [
    'package app',
    '',
    'func helper() {}',
    'func TestAlpha(t *testing.T) {}',
    'func  TestBeta(t *testing.T) {}',
    'func testLower(t *testing.T) {}',
    'func TestGamma(t *testing.T) {',
    '\t_ = "func TestFake(t *testing.T)"',
    '}',
  ].join('\n');
  assert.deepEqual(extractGoTestFuncNames(src), ['TestAlpha', 'TestBeta', 'TestGamma']);
  assert.deepEqual(extractGoTestFuncNames(''), []);
});

check('race check: internal/app _test.go narrows to the Test funcs it defines', () => {
  const names = { 'internal/app/team_test.go': ['TestBeta', 'TestAlpha'] };
  const out = buildPlan(['internal/app/team_test.go'], { appTestNames: names });
  const race = planFor(out.plan, 'go-test-race-app');
  assert.ok(race, `missing go-test-race-app in ${planIds(out.plan)}`);
  assert.equal(race.command, "go test -race ./internal/app -run '^(TestAlpha|TestBeta)$' -timeout 20m -count=1");
  // without discovered names the appTestPrefix heuristic is the fallback
  const fallback = planFor(buildPlan(['internal/app/team_test.go']).plan, 'go-test-race-app');
  assert.equal(fallback.command, "go test -race ./internal/app -run 'Test' -timeout 20m -count=1");
});

check('race check: mixed app source + _test.go unions prefix and test funcs', () => {
  const out = buildPlan(['internal/app/delivery.go', 'internal/app/team_test.go'], {
    appTestNames: { 'internal/app/team_test.go': ['TestAlpha'] },
  });
  const race = planFor(out.plan, 'go-test-race-app');
  assert.ok(race, `missing go-test-race-app in ${planIds(out.plan)}`);
  assert.equal(
    race.command,
    "go test -race ./internal/app -run 'TestDelivery|TestM65|TestT4|^(TestAlpha)$' -timeout 20m -count=1",
  );
});

check('race check: node/hub add their package race run', () => {
  const node = buildPlan(['internal/node/ws.go']);
  assert.deepEqual(planIds(node.plan), ['go-test-node', 'go-test-race-node', 'test-distributed']);
  assert.equal(planFor(node.plan, 'go-test-race-node').command, 'go test -race ./internal/node -timeout 20m -count=1');
  const hub = buildPlan(['internal/hub/room_members_test.go']);
  assert.deepEqual(planIds(hub.plan), ['go-test-hub', 'go-test-race-hub']);
  assert.equal(planFor(hub.plan, 'go-test-race-hub').command, 'go test -race ./internal/hub -timeout 20m -count=1');
});

check('race check: runtime narrows to touched adapter, shared files widen to internal/runtime', () => {
  const claude = buildPlan(['internal/runtime/adapters/claude/claude.go']);
  assert.equal(
    planFor(claude.plan, 'go-test-race-runtime').command,
    'go test -race ./internal/runtime/adapters/claude -timeout 20m -count=1',
  );
  const shared = buildPlan(['internal/runtime/compact.go']);
  assert.equal(
    planFor(shared.plan, 'go-test-race-runtime').command,
    'go test -race ./internal/runtime -timeout 20m -count=1',
  );
  const util = buildPlan(['internal/runtime/adapters/adapterutil/turn_engine.go']);
  assert.equal(
    planFor(util.plan, 'go-test-race-runtime').command,
    'go test -race ./internal/runtime -timeout 20m -count=1',
  );
});

check('starter contract: template/work.go/knowledge_tools/tools_work/projects trigger the fast contract', () => {
  const hits = [
    'internal/domain/work/templates/starter.md',
    'internal/domain/work/work.go',
    'internal/app/knowledge_tools.go',
    'internal/app/tools_work.go',
    'internal/app/projects.go',
  ];
  for (const f of hits) {
    const out = buildPlan([f]);
    const step = planFor(out.plan, 'go-test-starter-contract');
    assert.ok(step, `${f} should schedule go-test-starter-contract (${planIds(out.plan)})`);
    assert.ok(step.command.includes('TestStarterPlaybookPRDV10'), step.command);
    assert.ok(step.command.includes('TestProjectToolsInlineBudget'), step.command);
    assert.ok(step.command.includes('TestProjectPlaybookStarterToolsAndIsolation'), step.command);
  }
});

check('starter template change is a small plan (not unknown fallback) with no race check', () => {
  const out = buildPlan(['internal/domain/work/templates/starter.md']);
  assert.equal(out.fallback, null);
  assert.deepEqual(out.modules, ['work-domain']);
  assert.deepEqual(planIds(out.plan), ['go-test-work-domain', 'go-test-starter-contract']);
  assert.ok(!planIds(out.plan).some((id) => id.startsWith('go-test-race-')));
});

check('no race/starter contract on unrelated web, sqlite or scripts changes', () => {
  const web = buildPlan(['web/src/components/BoardView.vue']);
  assert.ok(
    !planIds(web.plan).some((id) => id.startsWith('go-test-race-') || id === 'go-test-starter-contract'),
    planIds(web.plan).join(','),
  );
  const sqlite = buildPlan(['internal/infra/sqlite/agents_rooms.go']);
  assert.deepEqual(planIds(sqlite.plan), ['go-test-sqlite', 'go-test-delivery']);
  const scripts = buildPlan(['scripts/changed-checks.mjs']);
  assert.ok(
    !planIds(scripts.plan).some((id) => id.startsWith('go-test-race-') || id === 'go-test-starter-contract'),
    planIds(scripts.plan).join(','),
  );
});

check('docs-only change schedules only docs-ia (no race/starter/e2e/distributed)', () => {
  const out = buildPlan(['docs/engineering/ci.md']);
  assert.equal(out.skipped, false);
  assert.deepEqual(planIds(out.plan), ['docs-ia']);
});

check('docs IA contract: #405 / #411 docs-only replays schedule docs-ia', () => {
  // #405 (docs/compact.md) and #411 (docs/engineering/frontend-test-strategy.md)
  // both merged with an empty plan and turned main's TestDocsIA red.
  for (const files of [['docs/compact.md'], ['docs/engineering/frontend-test-strategy.md']]) {
    const out = buildPlan(files);
    assert.equal(out.skipped, false, files.join(','));
    assert.deepEqual(out.modules, [DOCS_MODULE], files.join(','));
    assert.deepEqual(planIds(out.plan), ['docs-ia'], files.join(','));
    const step = out.plan[0];
    assert.equal(step.command, "go test ./internal/domain/agents -run 'TestDocsIA' -count=1");
    assert.ok(step.reason.includes('docs-only'), step.reason);
  }
  // root markdown goes the same way; unrelated code never adds docs-ia
  assert.deepEqual(planIds(buildPlan(['SECURITY.md']).plan), ['docs-ia']);
  assert.equal(planFor(buildPlan(['internal/hub/x.go']).plan, 'docs-ia'), undefined);
});

const e2eImpactStep = (plan) => planFor(plan, 'e2e-impact');
const e2eImpactSpecs = (plan) => {
  const step = e2eImpactStep(plan);
  if (!step) return [];
  return step.command.replace(/^.*npx playwright test /, '').split(/\s+/).filter(Boolean);
};

check('e2e impact: web Composer/skill paths select m7-02-mentions', () => {
  for (const f of [
    'web/src/components/ui/Composer.vue',
    'web/src/components/ui/ComposerCandidates.vue',
    'web/src/lib/composerTokens.ts',
    'web/src/lib/composerHtml.ts',
    'web/src/lib/mentionChips.ts',
    'web/src/stores/skills.ts',
    'web/src/api/skills.ts',
    'web/src/components/ui/SkillChecklist.vue',
  ]) {
    const out = buildPlan([f]);
    const step = e2eImpactStep(out.plan);
    assert.ok(step, `${f} should schedule e2e-impact (${planIds(out.plan)})`);
    assert.deepEqual(e2eImpactSpecs(out.plan), ['tests/m7-02-mentions.spec.mjs'], f);
    assert.ok(step.reason.includes(f), step.reason);
  }
});

check('e2e impact: tool registry / tool count paths select p1-f22-legacy-gone', () => {
  for (const f of [
    'internal/app/tools.go',
    'internal/app/tools_work.go',
    'internal/app/knowledge_tools.go',
    'internal/app/board_tools.go',
    'internal/app/agent_tools_m7.go',
    'internal/app/testenv_test.go',
    'internal/hub/testenv_test.go',
  ]) {
    const out = buildPlan([f]);
    assert.deepEqual(e2eImpactSpecs(out.plan), ['tests/p1-f22-legacy-gone.spec.mjs'], f);
  }
  // any internal/app source that calls registerTool (discovered by the CLI)
  const dynamic = buildPlan(['internal/app/team.go'], {
    toolRegistryFiles: ['internal/app/team.go', 'internal/app/agents.go'],
  });
  assert.deepEqual(e2eImpactSpecs(dynamic.plan), ['tests/p1-f22-legacy-gone.spec.mjs']);
  // without the discovered list team.go has no static pattern -> no impact step
  assert.equal(e2eImpactStep(buildPlan(['internal/app/team.go']).plan), undefined);
});

check('e2e impact: settings / CoS runtime paths select m7-03-settings-cos', () => {
  for (const f of [
    'web/src/components/settings/CoSSection.vue',
    'web/src/components/settings/NodesSection.vue',
    'web/src/components/SettingsPage.vue',
    'web/src/lib/settingsView.ts',
    'web/src/stores/settings.ts',
    'web/src/stores/cos.ts',
    'web/src/api/settings.ts',
    'web/src/api/cos.ts',
    'internal/app/cos.go',
    'internal/app/agents.go',
    'internal/app/m7_agents.go',
    'internal/hub/cos_handlers.go',
    'internal/hub/m7_agent_handlers.go',
  ]) {
    const out = buildPlan([f]);
    assert.deepEqual(e2eImpactSpecs(out.plan), ['tests/m7-03-settings-cos.spec.mjs'], f);
  }
});

check('e2e impact: node models / validation paths select m7-03-settings-cos', () => {
  for (const f of [
    'internal/app/nodes.go',
    'internal/app/node_models.go',
    'internal/app/node_execution.go',
    'internal/hub/nodes.go',
    'internal/node/models.go',
    'internal/node/node.go',
  ]) {
    const out = buildPlan([f]);
    assert.deepEqual(e2eImpactSpecs(out.plan), ['tests/m7-03-settings-cos.spec.mjs'], f);
  }
});

check('e2e impact: reference card / in-app link surfaces select their e2e specs', () => {
  // alpha.16 verify: #119 changed ReferenceCard openFile to the current window
  // but pr-gate never ran 28-reference-cards; these rules close that gap.
  for (const f of [
    'web/src/components/ui/ReferenceCard.vue',
    'web/src/components/ui/MessageImages.vue',
    'web/src/lib/referenceCards.ts',
    'web/src/lib/chatImages.ts',
    'web/src/lib/chatQuotes.ts',
  ]) {
    const out = buildPlan([f]);
    const step = e2eImpactStep(out.plan);
    assert.ok(step, `${f} should schedule e2e-impact (${planIds(out.plan)})`);
    assert.deepEqual(e2eImpactSpecs(out.plan), ['tests/28-reference-cards.spec.mjs'], f);
    assert.ok(step.reason.includes(f), step.reason);
  }
  for (const f of ['web/src/components/room/RequestCard.vue']) {
    const out = buildPlan([f]);
    assert.deepEqual(e2eImpactSpecs(out.plan), ['tests/31-card-title-markdown.spec.mjs'], f);
  }
  for (const f of ['web/src/components/ui/LinkCard.vue']) {
    const out = buildPlan([f]);
    assert.deepEqual(e2eImpactSpecs(out.plan), ['tests/p0-happy-flow.spec.mjs'], f);
  }
});

check('e2e impact: project page / issue list paths select 34-project-status-filter', () => {
  // #143 (PR #381) changed the project page filtered-empty copy in
  // DesktopProjectPage / IssueFilterBar / issueList.ts but pr-gate never ran
  // 34-project-status-filter, so main's e2e went red on a stale assertion.
  // Replay those six files and require the e2e-impact step.
  const replay = buildPlan([
    'web/src/components/project/DesktopProjectPage.vue',
    'web/src/components/project/IssueFilterBar.vue',
    'web/src/lib/issueList.ts',
    'web/test/smoke/issue-list-search.test.ts',
    'web/test/smoke/issue-list.test.ts',
    'web/test/smoke/project-filter.test.ts',
  ]);
  const step = e2eImpactStep(replay.plan);
  assert.ok(step, `#381 replay should schedule e2e-impact (${planIds(replay.plan)})`);
  assert.deepEqual(e2eImpactSpecs(replay.plan), ['tests/34-project-status-filter.spec.mjs']);
  assert.ok(step.reason.includes('web/src/components/project/DesktopProjectPage.vue'), step.reason);
  for (const f of [
    'web/src/components/project/DesktopProjectPage.vue',
    'web/src/components/project/IssueFilterBar.vue',
    'web/src/components/project/IssueList.vue',
    'web/src/lib/issueList.ts',
  ]) {
    const out = buildPlan([f]);
    assert.deepEqual(e2eImpactSpecs(out.plan), ['tests/34-project-status-filter.spec.mjs'], f);
  }
  // unrelated web changes must not trigger the project page spec
  for (const f of ['web/src/components/room/BoardView.vue', 'web/src/components/ui/Icon.vue']) {
    assert.equal(e2eImpactStep(buildPlan([f]).plan), undefined, f);
  }
});

check('e2e impact: sqlite schema/migration paths select 09-restart + 11-migration-upgrade', () => {
  // #151 (alpha.29 verify): #148 bumped the sqlite migration to v109 but the
  // schema-version e2e fixture still said 108 and pr-gate never selected
  // 09-restart / 11-migration-upgrade. The migration surfaces must now map to
  // both specs.
  for (const f of [
    'internal/infra/sqlite/db.go',
    'internal/infra/sqlite/schema.sql',
    'test/e2e/fixtures/schema-version.mjs',
  ]) {
    const out = buildPlan([f]);
    const step = e2eImpactStep(out.plan);
    assert.ok(step, `${f} should schedule e2e-impact (${planIds(out.plan)})`);
    assert.deepEqual(
      e2eImpactSpecs(out.plan),
      ['tests/09-restart.spec.mjs', 'tests/11-migration-upgrade.spec.mjs'],
      f,
    );
    assert.ok(step.reason.includes(f), step.reason);
  }
  // the rules stay narrow: unrelated sqlite files must not pull in e2e
  assert.equal(e2eImpactStep(buildPlan(['internal/infra/sqlite/agents_rooms.go']).plan), undefined);
});

check('e2e impact: multiple categories combine into one sorted spec list', () => {
  const out = buildPlan([
    'web/src/components/ui/Composer.vue',
    'internal/app/tools.go',
    'internal/app/node_models.go',
  ]);
  const impact = out.plan.filter((s) => s.id === 'e2e-impact');
  assert.equal(impact.length, 1, planIds(out.plan).join(','));
  assert.deepEqual(e2eImpactSpecs(out.plan), [
    'tests/m7-02-mentions.spec.mjs',
    'tests/m7-03-settings-cos.spec.mjs',
    'tests/p1-f22-legacy-gone.spec.mjs',
  ]);
  assert.ok(impact[0].command.startsWith('cd test/e2e && E2E_HUB_PORT=46400 npx playwright test '));
});

check('e2e impact: unrelated web/sqlite/scripts paths do not add an e2e check', () => {
  for (const f of [
    'web/src/components/BoardView.vue',
    'web/src/lib/board.ts',
    'internal/infra/sqlite/agents_rooms.go',
    'scripts/changed-checks.mjs',
  ]) {
    const out = buildPlan([f]);
    assert.equal(e2eImpactStep(out.plan), undefined, `${f}: ${planIds(out.plan)}`);
  }
});

check('e2e impact: dedupes specs already scheduled by an e2e-tests change', () => {
  // changing the spec itself already runs it via e2e-spec
  const specOnly = buildPlan(['test/e2e/tests/m7-02-mentions.spec.mjs']);
  assert.deepEqual(planIds(specOnly.plan), ['e2e-node-check', 'e2e-spec']);
  // a Composer change + that spec change must not schedule m7-02 twice
  const mixed = buildPlan(['test/e2e/tests/m7-02-mentions.spec.mjs', 'web/src/components/ui/Composer.vue']);
  assert.equal(e2eImpactStep(mixed.plan), undefined, planIds(mixed.plan).join(','));
  assert.equal(
    mixed.plan.filter((s) => s.command.includes('npx playwright test') && s.command.includes('tests/m7-02-mentions.spec.mjs'))
      .length,
    1,
    mixed.plan.map((s) => s.command).join('\n'),
  );
  // an unrelated changed spec keeps the impact spec as a separate step
  const other = buildPlan(['test/e2e/tests/p1-f14-page-edit.spec.mjs', 'web/src/components/ui/Composer.vue']);
  assert.deepEqual(e2eImpactSpecs(other.plan), ['tests/m7-02-mentions.spec.mjs']);
});

check('e2e impact keeps -race / starter contract / fallback behavior intact', () => {
  const knowledge = buildPlan(['internal/app/knowledge_tools.go']);
  assert.ok(planFor(knowledge.plan, 'go-test-race-app'), planIds(knowledge.plan).join(','));
  assert.ok(planFor(knowledge.plan, 'go-test-starter-contract'), planIds(knowledge.plan).join(','));
  assert.deepEqual(e2eImpactSpecs(knowledge.plan), ['tests/p1-f22-legacy-gone.spec.mjs']);
  // additive selectors also apply to fallback plans (a big change is exactly
  // where the e2e impact spec / race run matter): 7 app tool files fall back
  // to make check + make test-contract and still get the app race + p1-f22.
  const fallback = buildPlan(Array.from({ length: 7 }, (_, i) => `internal/app/tools${i}.go`));
  assert.equal(fallback.fallback, 'full');
  assert.deepEqual(planIds(fallback.plan), [
    'make-check',
    'make-test-contract',
    'go-test-race-app',
    'e2e-impact',
  ]);
  assert.deepEqual(e2eImpactSpecs(fallback.plan), ['tests/p1-f22-legacy-gone.spec.mjs']);
});

const distributedStep = (plan) => planFor(plan, 'test-distributed');

check('distributed: node / nodewire / hub node lifecycle paths select make test-distributed', () => {
  for (const f of [
    'internal/node/ws.go',
    'internal/node/models.go',
    'internal/nodewire/nodewire.go',
    'internal/nodewire/nodewire_lifecycle_test.go',
    'internal/hub/nodes.go',
    'internal/hub/nodews.go',
  ]) {
    const out = buildPlan([f]);
    const step = distributedStep(out.plan);
    assert.ok(step, `${f} should schedule test-distributed (${planIds(out.plan)})`);
    assert.equal(step.command, 'make test-distributed', f);
    assert.ok(step.reason.includes(f), step.reason);
  }
});

check('distributed: app node placement / lifecycle / startup recovery paths trigger it', () => {
  for (const f of [
    'internal/app/nodes.go',
    'internal/app/node_broker.go',
    'internal/app/node_execution.go',
    'internal/app/node_evidence.go',
    'internal/app/node_reconciler.go',
    'internal/app/node_tools.go',
    'internal/app/agents.go',
    'internal/app/agent_recovery.go',
    'internal/app/agent_lifecycle_lock.go',
    'internal/app/agent_stalled_notice.go',
    'internal/app/manager_runtime.go',
    'internal/runtime/manager.go',
  ]) {
    const out = buildPlan([f]);
    const step = distributedStep(out.plan);
    assert.ok(step, `${f} should schedule test-distributed (${planIds(out.plan)})`);
    assert.equal(step.command, 'make test-distributed', f);
    assert.ok(step.reason.includes(f), step.reason);
  }
});

check('distributed: nodewire gets its own wire tests (no unknown fallback)', () => {
  const out = buildPlan(['internal/nodewire/nodewire.go']);
  assert.equal(out.fallback, null);
  assert.deepEqual(out.modules, ['nodewire']);
  assert.deepEqual(planIds(out.plan), ['go-test-nodewire', 'test-distributed']);
  assert.equal(
    planFor(out.plan, 'go-test-nodewire').command,
    'go test ./internal/nodewire ./internal/node ./internal/hub -count=1',
  );
});

check('distributed: sits alongside -race and e2e impact selectors', () => {
  // hub/nodes.go: hub package + hub race + m7-03 e2e impact + distributed
  const hubNodes = buildPlan(['internal/hub/nodes.go']);
  assert.deepEqual(planIds(hubNodes.plan), [
    'go-test-hub',
    'go-test-race-hub',
    'e2e-impact',
    'test-distributed',
  ]);
  // node + app: module plans + race for both + distributed, no unknown/fallback
  const mixed = buildPlan(['internal/node/ws.go', 'internal/app/node_evidence.go']);
  assert.equal(mixed.fallback, null);
  assert.deepEqual(planIds(mixed.plan), [
    'go-test-node',
    'go-test-app',
    'go-test-race-app',
    'go-test-race-node',
    'test-distributed',
  ]);
});

check('distributed: unrelated paths and docs do not trigger test-distributed', () => {
  for (const f of [
    'web/src/components/BoardView.vue',
    'internal/infra/sqlite/agents_rooms.go',
    'internal/app/delivery.go',
    'internal/app/tools.go',
    'internal/hub/server.go',
    'scripts/changed-checks.mjs',
    'docs/engineering/ci.md',
  ]) {
    const out = buildPlan([f]);
    assert.equal(distributedStep(out.plan), undefined, `${f}: ${planIds(out.plan)}`);
  }
});

check('distributed: fallback plans also append test-distributed when a trigger path hits', () => {
  const fallback = buildPlan(Array.from({ length: 7 }, (_, i) => `internal/node/file${i}.go`));
  assert.equal(fallback.fallback, 'full');
  assert.deepEqual(planIds(fallback.plan), [
    'make-check',
    'make-test-contract',
    'go-test-race-node',
    'test-distributed',
  ]);
  // a fallback with no additive trigger stays plain make check + test-contract
  const plain = buildPlan(Array.from({ length: 7 }, (_, i) => `internal/infra/sqlite/file${i}.go`));
  assert.equal(plain.fallback, 'full');
  assert.deepEqual(planIds(plain.plan), ['make-check', 'make-test-contract']);
});

check('distributed: #56 (14 files, fallback full) replay still gets the node/e2e checks', () => {
  // The real alpha.13 regression (#56 / PR #306) changed 14 files across 5
  // modules with 2 unknown paths -> fallback full. The additive selectors must
  // still fire on that exact file list.
  const files = [
    'cmd/agent-groups/node.go',
    'cmd/agent-groups/node_start_test.go',
    'internal/app/node_evidence.go',
    'internal/app/node_lifecycle_test.go',
    'internal/app/node_tools.go',
    'internal/app/nodes.go',
    'internal/domain/shared/types.go',
    'internal/hub/nodews.go',
    'internal/node/ws.go',
    'internal/node/ws_lifecycle_test.go',
    'internal/nodewire/nodewire.go',
    'internal/nodewire/nodewire_lifecycle_test.go',
    'internal/runtime/manager.go',
    'internal/runtime/manager_hubsock_owner_test.go',
  ];
  const out = buildPlan(files);
  assert.equal(out.fallback, 'full');
  assert.deepEqual(out.modules, ['hub', 'node', 'nodewire', 'runtime-adapters', 'app']);
  assert.deepEqual(planIds(out.plan), [
    'make-check',
    'make-test-contract',
    'go-test-race-app',
    'go-test-race-node',
    'go-test-race-hub',
    'go-test-race-runtime',
    'e2e-impact',
    'test-distributed',
  ]);
  assert.deepEqual(e2eImpactSpecs(out.plan), [
    'tests/m7-03-settings-cos.spec.mjs',
    'tests/p1-f22-legacy-gone.spec.mjs',
  ]);
  assert.equal(planFor(out.plan, 'test-distributed').command, 'make test-distributed');
});

check('distributed: cmd/agent-groups/node*.go and shared/types.go hit the distributed triggers', () => {
  for (const f of ['cmd/agent-groups/node.go', 'internal/domain/shared/types.go']) {
    const out = buildPlan([f]);
    assert.equal(out.fallback, 'full', `${f} still unknown -> fallback full`);
    const step = distributedStep(out.plan);
    assert.ok(step, `${f} should schedule test-distributed on the fallback plan (${planIds(out.plan)})`);
    assert.equal(step.command, 'make test-distributed', f);
  }
});

check('e2e-tests change: node --check + the changed spec', () => {
  const out = buildPlan(['test/e2e/tests/p1-f14-page-edit.spec.mjs']);
  assert.deepEqual(out.modules, ['e2e-tests']);
  assert.deepEqual(planIds(out.plan), ['e2e-node-check', 'e2e-spec']);
  assert.equal(planFor(out.plan, 'e2e-node-check').command, 'node --check test/e2e/tests/p1-f14-page-edit.spec.mjs');
  assert.equal(
    planFor(out.plan, 'e2e-spec').command,
    'cd test/e2e && E2E_HUB_PORT=46400 npx playwright test tests/p1-f14-page-edit.spec.mjs',
  );
  const harness = buildPlan(['test/e2e/run-shards.mjs']);
  assert.equal(planFor(harness.plan, 'e2e-node-check').command, 'node --check test/e2e/run-shards.mjs');
  assert.ok(planFor(harness.plan, 'e2e-spec').command.includes('tests/'), 'harness change should run representative specs');
});

check('scripts/Makefile/architecture/workflows map to arch test (+ self-tests)', () => {
  const out = buildPlan(['scripts/check-job.py', 'Makefile', '.github/workflows/ci.yml']);
  assert.deepEqual(out.modules, ['scripts-architecture-workflows']);
  assert.equal(planFor(out.plan, 'arch-test').command, 'go test ./test/architecture -count=1');
  const withTest = buildPlan(['scripts/test-heavy-gate.sh', 'scripts/check-job.py']);
  assert.equal(planFor(withTest.plan, 'helper-selftests').command, 'bash scripts/test-heavy-gate.sh');
  const withMjs = buildPlan(['scripts/changed-checks.mjs']);
  assert.equal(planFor(withMjs.plan, 'node-check').command, 'node --check scripts/changed-checks.mjs');
});

check('preview paths map to preview_test.sh', () => {
  assert.deepEqual(planIds(buildPlan(['deploy/preview/preview.sh']).plan), ['preview-test']);
  assert.deepEqual(planIds(buildPlan(['test/preview/preview_test.sh']).plan), ['preview-test']);
});

check('scripts/test-frontend.mjs is the unified runner, not a helper self-test', () => {
  // Changing the unified frontend entry must not make the gate run it: that
  // would nest a full build + vitest + e2e inside the gate.
  const out = buildPlan(['scripts/test-frontend.mjs'], {
    scriptSelfTests: ['scripts/test-frontend.mjs', 'scripts/test-changed-checks.mjs'],
  });
  assert.equal(planFor(out.plan, 'helper-selftests'), undefined);
  assert.ok(planIds(out.plan).includes('node-check'));
});

check('safety net: >6 changed files fall back to full', () => {
  const files = Array.from({ length: 7 }, (_, i) => `internal/hub/file${i}.go`);
  const out = buildPlan(files);
  assert.equal(out.fallback, 'full');
  // fallback keeps make check + test-contract first, then runs the additive
  // selectors (here the hub -race run; hub/file*.go triggers no e2e/distributed)
  assert.deepEqual(planIds(out.plan), ['make-check', 'make-test-contract', 'go-test-race-hub']);
  assert.ok(out.plan[0].command === 'make check');
  assert.ok(out.plan[1].command === 'make test-contract');
});

check('fixture/data files are excluded from the >6 threshold (single module small plan)', () => {
  const fixtures = Array.from(
    { length: 21 },
    (_, i) => `scripts/fixtures/release-record/case${i}/build-info.json`,
  );
  const out = buildPlan([...fixtures, 'scripts/release-record.sh', 'scripts/test-release-record.sh'], {
    scriptSelfTests: ['scripts/test-release-record.sh', 'scripts/test-gate.mjs'],
  });
  assert.equal(out.fallback, null);
  assert.deepEqual(out.modules, ['scripts-architecture-workflows']);
  assert.equal(planFor(out.plan, 'arch-test').command, 'go test ./test/architecture -count=1');
  assert.equal(planFor(out.plan, 'helper-selftests').command, 'bash scripts/test-release-record.sh');
  assert.ok(!planIds(out.plan).includes('make-check'), 'fixture batch must not fall back to make check');
});

check('fixture-only change picks up the matching scripts/test-<name> self-test', () => {
  const out = buildPlan(['scripts/fixtures/release-record/success/build-info.json'], {
    scriptSelfTests: ['scripts/test-release-record.sh', 'scripts/test-gate.mjs'],
  });
  assert.equal(out.fallback, null);
  assert.deepEqual(planIds(out.plan), ['arch-test', 'helper-selftests']);
  assert.equal(planFor(out.plan, 'helper-selftests').command, 'bash scripts/test-release-record.sh');
  // pure call without the discovered list stays deterministic and does not guess
  assert.deepEqual(planIds(buildPlan(['scripts/fixtures/release-record/success/build-info.json']).plan), [
    'arch-test',
  ]);
});

check('isFixtureFile only matches pure data under fixture/testdata/snapshot dirs', () => {
  assert.equal(isFixtureFile('scripts/fixtures/release-record/success/build-info.json'), true);
  assert.equal(isFixtureFile('scripts/fixtures/release-record/success/deploy.txt'), true);
  assert.equal(isFixtureFile('internal/runtime/testdata/conformance/matrix.json'), true);
  assert.equal(isFixtureFile('internal/infra/sqlite/testdata/legacy_v1.sql'), true);
  assert.equal(isFixtureFile('test/e2e/snapshots/home.png'), true);
  // source files inside testdata/fixtures are code, not fixture data
  assert.equal(isFixtureFile('test/architecture/testdata/fixtures/bad-domain-import/internal/app/app.go'), false);
  assert.equal(isFixtureFile('internal/runtime/adapters/claude/testdata/fakeclaude/main.go'), false);
  assert.equal(isFixtureFile('internal/runtime/testdata/fake-plugin.mjs'), false);
  assert.equal(isFixtureFile('internal/hub/hub.go'), false);
  assert.equal(isFixtureFile('some/weird/file.txt'), false);
  assert.equal(isFixtureFile(''), false);
});

check('safety net: >6 code files under testdata/fixtures still fall back to full', () => {
  const files = Array.from(
    { length: 7 },
    (_, i) => `test/architecture/testdata/fixtures/bad-${i}/internal/app/app.go`,
  );
  const out = buildPlan(files);
  assert.equal(out.fallback, 'full');
  assert.deepEqual(planIds(out.plan), ['make-check', 'make-test-contract']);
});

check('safety net: >6 non-fixture files still fall back even when fixtures are present', () => {
  const files = [
    ...Array.from({ length: 7 }, (_, i) => `internal/hub/file${i}.go`),
    ...Array.from({ length: 9 }, (_, i) => `scripts/fixtures/release-record/case${i}/build-info.json`),
  ];
  const out = buildPlan(files);
  assert.equal(out.fallback, 'full');
  assert.ok(out.plan[0].reason.includes('non-fixture changed files 7 > 6'), out.plan[0].reason);
  assert.ok(out.plan[0].reason.includes('9 fixture/data file(s) not counted'), out.plan[0].reason);
});

check('safety net: fixtures across >=3 modules still fall back to full', () => {
  const out = buildPlan([
    'scripts/fixtures/release-record/success/build-info.json',
    'internal/runtime/testdata/conformance/matrix.json',
    'internal/infra/sqlite/testdata/legacy_v1.sql',
  ]);
  assert.equal(out.fallback, 'full');
  assert.deepEqual(out.modules, ['runtime-adapters', 'sqlite-domain', 'scripts-architecture-workflows']);
});

check('unknown fixture path still falls back to full', () => {
  const out = buildPlan(['some/weird/fixtures/x.json']);
  assert.equal(out.fallback, 'full');
  assert.deepEqual(planIds(out.plan), ['make-check', 'make-test-contract']);
  assert.ok(out.plan[0].reason.includes('some/weird/fixtures/x.json'), out.plan[0].reason);
});

check('safety net: >=3 modules fall back to full', () => {
  const out = buildPlan(['internal/hub/a.go', 'internal/node/b.go', 'internal/app/c.go']);
  assert.equal(out.fallback, 'full');
  assert.deepEqual(out.modules, ['hub', 'node', 'app']);
  // fallback + additive selectors: race for all three packages, and the node
  // path also pulls in distributed
  assert.deepEqual(planIds(out.plan), [
    'make-check',
    'make-test-contract',
    'go-test-race-app',
    'go-test-race-node',
    'go-test-race-hub',
    'test-distributed',
  ]);
});

check('unknown path falls back to full with the path in the reason', () => {
  const out = buildPlan(['some/weird/file.txt']);
  assert.equal(out.fallback, 'full');
  assert.deepEqual(planIds(out.plan), ['make-check', 'make-test-contract']);
  assert.ok(out.plan[0].reason.includes('some/weird/file.txt'), out.plan[0].reason);
});

check('built-in prompts/skills markdown map to agent-guidance (no full fallback)', () => {
  const out = buildPlan([
    'internal/domain/agents/prompts/cos.md',
    'internal/domain/agents/skills/do-task.md',
  ]);
  assert.equal(out.skipped, false);
  assert.equal(out.fallback, null);
  assert.deepEqual(out.modules, ['agent-guidance']);
  const domain = planFor(out.plan, 'go-test-agents-domain');
  assert.ok(domain, `missing go-test-agents-domain in ${planIds(out.plan)}`);
  assert.equal(domain.command, 'go test ./internal/domain/agents -count=1');
  const app = planFor(out.plan, 'go-test-agent-guidance-app');
  assert.ok(app, `missing go-test-agent-guidance-app in ${planIds(out.plan)}`);
  for (const want of [
    'TestAgentFacingPromptAndSkillGuidance',
    'TestPromptPreviewV10',
    'TestRoleDefaultSkillSelections',
    'TestInstructionRefresh',
    'TestListSkillsRepoBuiltinOrder',
  ]) {
    assert.ok(app.command.includes(want), `${app.command} missing ${want}`);
  }
  assert.equal(planFor(out.plan, 'arch-test').command, 'go test ./test/architecture -count=1');
  assert.ok(!planIds(out.plan).includes('make-check'), 'guidance markdown must not fall back to make check');
});

check('personas markdown maps to agent-guidance too', () => {
  const out = buildPlan(['internal/domain/agents/personas/leader-design-veteran.md']);
  assert.equal(out.fallback, null);
  assert.deepEqual(out.modules, ['agent-guidance']);
});

check('agent-guidance does not weaken the unknown-path safety net', () => {
  const out = buildPlan(['internal/domain/agents/prompts/cos.md', 'some/weird/file.txt']);
  assert.equal(out.fallback, 'full');
  assert.deepEqual(planIds(out.plan), ['make-check', 'make-test-contract']);
});

check('classifyPath covers the module names', () => {
  const cases = {
    'docs/x.md': 'docs/none',
    'README.md': 'docs/none',
    'web/src/components/A.vue': 'web-components',
    'web/src/lib/board.ts': 'web-components',
    'web/src/router.ts': 'web-interactive',
    'web/src/lib/sse.ts': 'web-interactive',
    'web/src/stores/events.ts': 'web-interactive',
    'internal/hub/x.go': 'hub',
    'internal/node/x.go': 'node',
    'internal/nodewire/nodewire.go': 'nodewire',
    'internal/runtime/adapters/pi/x.go': 'runtime-adapters',
    'internal/domain/knowledge/x.go': 'knowledge',
    'internal/domain/agents/prompts/cos.md': 'agent-guidance',
    'internal/domain/agents/skills/do-task.md': 'agent-guidance',
    'internal/domain/agents/personas/leader.md': 'agent-guidance',
    'internal/domain/work/work.go': 'work-domain',
    'internal/domain/work/templates/starter.md': 'work-domain',
    'internal/app/x.go': 'app',
    'internal/infra/sqlite/x.go': 'sqlite-domain',
    'scripts/x.mjs': 'scripts-architecture-workflows',
    'deploy/preview/preview.sh': 'preview',
    'test/e2e/tests/a.spec.mjs': 'e2e-tests',
    'unknown/thing.txt': 'unknown',
  };
  for (const [file, want] of Object.entries(cases)) assert.equal(classifyPath(file), want, file);
});

check('deterministic regardless of input order', () => {
  const files = ['internal/hub/b.go', 'web/test/smoke/x.test.ts'];
  assert.deepEqual(buildPlan(files), buildPlan([...files].reverse()));
});

check('CLI --json contract against a temp git repo', () => {
  withTempDir((dir) => {
    const git = (args) => execFileSync('git', args, { cwd: dir, stdio: 'pipe' });
    git(['init', '-q', '-b', 'main']);
    git(['config', 'user.email', 'test@example.com']);
    git(['config', 'user.name', 'Test']);
    fs.mkdirSync(path.join(dir, 'internal/hub'), { recursive: true });
    fs.writeFileSync(path.join(dir, 'internal/hub/a.go'), 'package hub\n');
    git(['add', '.']);
    git(['commit', '-q', '-m', 'base']);
    const base = execFileSync('git', ['rev-parse', 'HEAD'], { cwd: dir, encoding: 'utf8' }).trim();
    git(['checkout', '-q', '-b', 'feature']);
    fs.writeFileSync(path.join(dir, 'internal/hub/a.go'), 'package hub\n// change\n');
    git(['add', '.']);
    git(['commit', '-q', '-m', 'change']);

    const run = (args) => spawnSync(process.execPath, [SCRIPT, ...args], { cwd: dir, encoding: 'utf8' });
    const jsonRun = run(['--json', '--base', base]);
    assert.equal(jsonRun.status, 0, jsonRun.stderr);
    const parsed = JSON.parse(jsonRun.stdout);
    assert.deepEqual(
      Object.keys(parsed),
      ['base', 'changedFiles', 'modules', 'fallback', 'skipped', 'skipReason', 'plan'],
    );
    assert.equal(parsed.base, base);
    assert.deepEqual(parsed.changedFiles, ['internal/hub/a.go']);
    assert.deepEqual(parsed.modules, ['hub']);
    assert.equal(parsed.fallback, null);
    assert.equal(parsed.skipped, false);
    assert.equal(parsed.skipReason, '');
    assert.deepEqual(parsed.plan, [
      { id: 'go-test-hub', command: 'go test ./internal/hub -count=1', reason: 'internal/hub changed' },
      {
        id: 'go-test-race-hub',
        command: 'go test -race ./internal/hub -timeout 20m -count=1',
        reason: 'internal/hub changed: package race run',
      },
    ]);

    // default base falls back to `main` when origin/main is absent
    const defaultRun = run(['--json']);
    assert.equal(defaultRun.status, 0, defaultRun.stderr);
    const def = JSON.parse(defaultRun.stdout);
    assert.equal(def.base, 'main');
    assert.deepEqual(def.changedFiles, ['internal/hub/a.go']);

    // human-readable output shows the plan and reasons
    const humanRun = run(['--base', 'main']);
    assert.equal(humanRun.status, 0, humanRun.stderr);
    assert.ok(humanRun.stdout.includes('plan:'), humanRun.stdout);
    assert.ok(humanRun.stdout.includes('reason:'), humanRun.stdout);
    assert.ok(humanRun.stdout.includes('go test ./internal/hub -count=1'), humanRun.stdout);

    // unknown base is a clear non-zero error
    const badRun = run(['--json', '--base', 'does-not-exist']);
    assert.notEqual(badRun.status, 0);
    assert.ok(badRun.stderr.includes('base ref not found'), badRun.stderr);
  });
});

if (failures.length > 0) {
  console.error(`\nchanged-checks tests: ${checks - failures.length}/${checks} passed, ${failures.length} failed`);
  process.exit(1);
}
console.log(`\nchanged-checks tests: all ${checks} checks passed`);
