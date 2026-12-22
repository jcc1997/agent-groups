import { EXPECTED_SCHEMA_VERSION } from '../fixtures/schema-version.mjs';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import { apiFetch, openApp, startIsolatedHub, waitUntilApi } from '../helpers.mjs';
import {
  assertDistinctHubs,
  assertIsolatedHub,
  expectHubStopped,
  readSharedHubState,
} from '../fixtures/isolation-assertions.mjs';
import { listProcessesForDataDir } from '../fixtures/harness-lifecycle.mjs';

// E1 (rewritten for the Stage 4 IA): first run goes through the real 8-step
// onboarding UI in the embedded SPA of a pristine, throwaway hub:
//   01–04 intro → 05 node → 06 Secretary (required) → 07 leader (optional)
//   → 08 project (optional) → lands on /secretary (boss room).
// The shared E2E hub is deliberately NOT used here so this test can run
// alone and always starts from a genuinely fresh data dir.

test('E1 8-step onboarding creates Secretary, leader and project and lands on /secretary', async ({ page, isolatedHubs }) => {
  const iso = await isolatedHubs.start();
  assertIsolatedHub(iso.hub);
  try {
    const hub = iso.hub;
    // M9 prompt defaults + builtin leader template (used to verify the
    // onboarding 06 persona/skill defaults and 07 template prefill).
    const initialMeta = await apiFetch(hub, '/api/v1/meta');
    expect(initialMeta.status).toBe(200);
    const pd = initialMeta.body.data.promptDefaults;
    expect(pd.defaultLeaderTemplateId).toBe('leader-design-veteran');
    expect(pd.defaultSecretaryPersona).toBeTruthy();
    const leaderTemplates = (await apiFetch(hub, '/api/v1/persona-templates?role=leader')).body.data.templates;
    const defaultLeaderTpl = leaderTemplates.find((tpl) => tpl.id === 'leader-design-veteran');
    expect(defaultLeaderTpl?.builtin).toBe(true);

    await openApp(page, { hub });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '1');
    await expect(page.getByTestId('setup-step-label')).toHaveText('01 / 08');

    // 01–04: four intro slides, each one step at a time.
    for (let step = 1; step <= 4; step += 1) {
      await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', String(step));
      await expect(page.getByTestId('setup-step-label')).toHaveText(`0${step} / 08`);
      if (step === 1) await expect(page.getByTestId('setup-skip-intro')).toBeVisible();
      await page.getByTestId('setup-next').click();
    }
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '5');

    // 05: the local execution node auto-joins; the step is skippable but the
    // default path continues with the online node.
    await expect(page.getByTestId('setup-node-step')).toBeVisible();
    await expect(page.getByTestId('setup-node-continue')).toBeEnabled({ timeout: 25_000 });
    const nodeOptions = await page.getByTestId('setup-node-select').locator('option').allTextContents();
    expect(nodeOptions.some((label) => label.includes('在线'))).toBe(true);
    await page.getByTestId('setup-node-continue').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '6');

    // 06: Secretary is required — there is no skip and no generic "next".
    await expect(page.getByTestId('setup-secretary-step')).toBeVisible();
    await expect(page.getByTestId('setup-secretary-create')).toBeVisible();
    await expect(page.getByTestId('setup-leader-skip')).toHaveCount(0);
    await expect(page.getByTestId('setup-next')).toHaveCount(0);
    await expect(page.getByTestId('setup-skip-intro')).toHaveCount(0);
    // M9: 06 defaults to the new Secretary persona from meta + managing-up.
    await expect(page.getByTestId('setup-secretary-prompt')).toHaveValue(pd.defaultSecretaryPersona, { timeout: 15_000 });
    await expect(page.getByTestId('setup-secretary-fixed-layers')).toBeVisible();
    await expect(page.getByTestId('setup-secretary-fixed-layers')).toContainText(pd.collaborationWorkflow);
    await expect(page.getByTestId('setup-secretary-fixed-layers')).toContainText(pd.hardRules);
    await expect(page.getByTestId('setup-secretary-skill-managing-up')).toBeChecked({ timeout: 15_000 });
    await expect(page.getByTestId('setup-secretary-skill-secretary-duty')).toHaveCount(0);

    await page.getByTestId('setup-secretary-name').fill('E2E 秘书');
    await page.getByTestId('setup-secretary-runtime').selectOption('fake');
    await expect(page.getByTestId('setup-secretary-create')).toBeEnabled();
    await page.getByTestId('setup-secretary-create').click();
    await expect(page.getByTestId('setup-secretary-created')).toBeVisible({ timeout: 30_000 });
    // Creation keeps the user on step 06 until the explicit "继续" click.
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '6');

    const secretary = await waitUntilApi(async () => {
      const res = await apiFetch(hub, '/api/v1/secretary');
      if (res.status !== 200) return null;
      const data = res.body.data;
      return data?.agent?.id && data.agent.status !== 'created' ? data : null;
    }, { timeout: 15_000, message: 'secretary created and started' });
    expect(secretary.agent.name).toBe('E2E 秘书');
    expect(secretary.agent.runtime).toBe('fake');
    expect(secretary.agent.status).not.toBe('stopped');
    expect(secretary.skills).toEqual(['managing-up']);
    expect(secretary.prompt).toBe(pd.defaultSecretaryPersona);

    await page.getByTestId('setup-secretary-create').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '7');

    // 07: first leader (optional, but exercised here on the default fake runtime).
    await expect(page.getByTestId('setup-leader-step')).toBeVisible();
    await expect(page.getByTestId('setup-leader-node-select')).toBeVisible({ timeout: 15_000 });
    // M9: default builtin template pre-fills the editable Leader persona.
    await expect(page.getByTestId('setup-leader-template-select')).toHaveValue('leader-design-veteran', { timeout: 15_000 });
    await expect(page.getByTestId('setup-leader-prompt')).toHaveValue(defaultLeaderTpl.body, { timeout: 15_000 });
    await page.getByTestId('setup-leader-name').fill('E2E 首个 Leader');
    await page.getByTestId('setup-leader-runtime').selectOption('fake');
    await expect(page.getByTestId('setup-leader-create')).toBeEnabled({ timeout: 20_000 });
    await page.getByTestId('setup-leader-create').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '8', { timeout: 30_000 });

    const agents = await waitUntilApi(async () => {
      const res = await apiFetch(hub, '/api/v1/agents');
      const list = res.body?.data?.agents || [];
      const leader = list.find((agent) => agent.name === 'E2E 首个 Leader');
      return leader ? list : null;
    }, { timeout: 15_000, message: 'leader created' });
    const leader = agents.find((agent) => agent.name === 'E2E 首个 Leader');
    expect(leader.role).toBe('leader');
    expect(leader.runtime).toBe('fake');
    expect(leader.status).not.toBe('stopped');
    const leaderDetail = await apiFetch(hub, `/api/v1/agents/${leader.id}`);
    expect(leaderDetail.status).toBe(200);
    expect(leaderDetail.body.data.config.personaTemplateId).toBe('leader-design-veteran');
    expect(leaderDetail.body.data.config.prompt).toBe(defaultLeaderTpl.body);
    expect([...(leaderDetail.body.data.effectiveConfig.skills || [])].sort()).toEqual([
      'managing-up',
      'platform-model',
      'project-playbook',
      'task-execution',
      'task-framing',
      'team-delivery',
    ]);

    // 08: first project (optional) → finish.
    await expect(page.getByTestId('setup-project-step')).toBeVisible();
    await page.getByTestId('setup-project-name').fill('E2E 首个项目');
    await page.getByTestId('setup-project-create').click();

    await expect(page).toHaveURL(/\/secretary$/, { timeout: 30_000 });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('boss-room')).toBeVisible({ timeout: 25_000 });

    // Persisted contract: onboarding completed, secretary exists, project created.
    const meta = await waitUntilApi(async () => {
      const res = await apiFetch(hub, '/api/v1/meta');
      return res.body?.data?.onboardingCompleted === true ? res.body.data : null;
    }, { timeout: 15_000, message: 'onboardingCompleted true' });
    expect(meta.db_schema_version).toBe(EXPECTED_SCHEMA_VERSION);
    expect(meta.needsSecretary).not.toBe(true);
    const projects = await apiFetch(hub, '/api/v1/projects');
    expect((projects.body.data.projects || []).some((p) => p.name === 'E2E 首个项目')).toBe(true);

    // D6 E1 assertions: config.toml + hub.db generated; auth enforced; CR-004 /todos gone.
    expect(fs.existsSync(path.join(hub.dataDir, 'config.toml'))).toBe(true);
    expect(fs.existsSync(path.join(hub.dataDir, 'hub.db'))).toBe(true);
    const anon = await fetch(`${hub.baseURL}/api/v1/meta`);
    expect(anon.status).toBe(401);
    const health = await fetch(`${hub.baseURL}/api/v1/health`);
    expect(health.status).toBe(200);
    const todos = await apiFetch(hub, '/api/v1/todos?status=all');
    expect(todos.status).toBe(404);

    // Sites: boss + secretary share the boss room; the first leader sits in its leader room.
    const sites = await apiFetch(hub, '/api/v1/sites');
    expect(sites.status).toBe(200);
    const byAgent = Object.fromEntries(sites.body.data.map((row) => [row.agentId, row]));
    expect(byAgent.boss.room.kind).toBe('boss');
    expect(byAgent.secretary.currentRoomId).toBe(byAgent.boss.currentRoomId);
    expect(byAgent[leader.id].room.kind).toBe('leader');
  } finally {
    await iso.stop();
  }
});

test('M7 onboarding gate: 06 Secretary cannot be skipped and completion is rejected without one', async ({ page, isolatedHubs }) => {
  const iso = await isolatedHubs.start();
  assertIsolatedHub(iso.hub);
  try {
    const hub = iso.hub;
    // Backend gate: onboarding cannot complete before the singleton Secretary exists.
    const before = await apiFetch(hub, '/api/v1/meta');
    expect(before.body.data.onboardingCompleted).toBe(false);
    const notCreated = await apiFetch(hub, '/api/v1/secretary');
    expect(notCreated.status).toBe(404);
    expect(notCreated.body.error.code).toBe('SECRETARY_NOT_CREATED');

    const rejected = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true } }),
    });
    expect(rejected.status).toBe(409);
    expect(rejected.body.error.code).toBe('SECRETARY_REQUIRED');
    const afterReject = await apiFetch(hub, '/api/v1/meta');
    expect(afterReject.body.data.onboardingCompleted).toBe(false);

    // UI gate: step 06 exposes no skip/next and going back/forward stays on 06.
    await openApp(page, { hub });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await page.getByTestId('setup-skip-intro').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '5');
    await expect(page.getByTestId('setup-node-continue')).toBeEnabled({ timeout: 25_000 });
    await page.getByTestId('setup-node-continue').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '6');
    await expect(page.getByTestId('setup-secretary-step')).toBeVisible();
    await expect(page.getByTestId('setup-leader-skip')).toHaveCount(0);
    await expect(page.getByTestId('setup-project-skip')).toHaveCount(0);
    await expect(page.getByTestId('setup-next')).toHaveCount(0);
    await expect(page.getByTestId('setup-secretary-create')).toBeVisible();

    // Reloading step 06 does not let the user jump past it either.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '6');
    await page.getByTestId('setup-prev').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '5');
    await page.getByTestId('setup-node-continue').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '6');

    const still = await apiFetch(hub, '/api/v1/meta');
    expect(still.body.data.onboardingCompleted).toBe(false);
  } finally {
    await iso.stop();
  }
});

test('E1 isolation: two isolated hubs keep distinct PIDs, data dirs and ports and clean up independently', async ({ isolatedHubs }) => {
  const first = await isolatedHubs.start();
  const second = await isolatedHubs.start();
  const shared = readSharedHubState();
  assertIsolatedHub(first.hub, { shared });
  assertIsolatedHub(second.hub, { shared });
  assertDistinctHubs(first.hub, second.hub);

  for (const iso of [first, second]) {
    const meta = await apiFetch(iso.hub, '/api/v1/meta');
    expect(meta.status).toBe(200);
    expect(meta.body.data.onboardingCompleted).toBe(false);
  }

  // Stopping one hub must neither touch the shared hub/other isolated hub nor
  // leave its own hub/node processes or harness temp dirs behind.
  await first.stop();
  expectHubStopped(first.hub);
  const stillAlive = await apiFetch(second.hub, '/api/v1/meta');
  expect(stillAlive.status).toBe(200);
  assertIsolatedHub(second.hub, { shared });

  await second.stop();
  expectHubStopped(second.hub);
});

test('E1 isolation: failed isolated-hub startup removes its temp dirs and child processes', async () => {
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-failed-start-'));
  const nodeDataDir = `${dataDir}-node`;
  // A corrupt SQLite file makes the real hub exit during startup, before it
  // is healthy. startIsolatedHub must reject, kill any started children and
  // remove the fixture's temp dirs instead of leaking them.
  fs.writeFileSync(path.join(dataDir, 'hub.db'), 'not a sqlite database\n');
  await expect(startIsolatedHub({ dataDir })).rejects.toThrow(/startIsolatedHub failed/);
  expect(fs.existsSync(dataDir)).toBe(false);
  expect(fs.existsSync(nodeDataDir)).toBe(false);
  expect(listProcessesForDataDir(dataDir, nodeDataDir)).toEqual([]);
});
