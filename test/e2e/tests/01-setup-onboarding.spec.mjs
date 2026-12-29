import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import { apiFetch, openApp, startIsolatedHub } from '../helpers.mjs';
import {
  assertDistinctHubs,
  assertIsolatedHub,
  expectHubStopped,
  readSharedHubState,
} from '../fixtures/isolation-assertions.mjs';
import { listProcessesForDataDir } from '../fixtures/harness-lifecycle.mjs';

// M7: the two-step setup UI cannot skip the CoS step (backend gate:
// PATCH onboarding.completed=true without a CoS → 409 COS_REQUIRED), and a
// reload / back-forward around step 2 still leaves onboarding incomplete.

test('M7 onboarding gate: 06 CoS cannot be skipped and completion is rejected without one', async ({ page, isolatedHubs }) => {
  const iso = await isolatedHubs.start();
  assertIsolatedHub(iso.hub);
  try {
    const hub = iso.hub;
    // Backend gate: onboarding cannot complete before the singleton CoS exists.
    const before = await apiFetch(hub, '/api/v1/meta');
    expect(before.body.data.onboardingCompleted).toBe(false);
    const notCreated = await apiFetch(hub, '/api/v1/cos');
    expect(notCreated.status).toBe(404);
    expect(notCreated.body.error.code).toBe('COS_NOT_CREATED');

    const rejected = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true } }),
    });
    expect(rejected.status).toBe(409);
    expect(rejected.body.error.code).toBe('COS_REQUIRED');
    const afterReject = await apiFetch(hub, '/api/v1/meta');
    expect(afterReject.body.data.onboardingCompleted).toBe(false);

    // UI gate: the two-step setup cannot skip the CoS step; step 2 exposes no
    // skip/next and going back/forward stays inside the two steps.
    await openApp(page, { hub });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '1');
    await expect(page.getByTestId('setup-step-label')).toHaveText('1 / 2');
    await expect(page.getByTestId('setup-skip-intro')).toHaveCount(0);
    await expect(page.getByTestId('setup-node-step')).toBeVisible();
    await expect(page.getByTestId('setup-next')).toBeEnabled({ timeout: 25_000 });
    await page.getByTestId('setup-next').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '2');
    await expect(page.getByTestId('setup-step-label')).toHaveText('2 / 2');
    await expect(page.getByTestId('setup-cos-step')).toBeVisible();
    await expect(page.getByTestId('setup-cos-create')).toBeVisible();
    for (const stale of ['setup-leader-skip', 'setup-project-skip', 'setup-next', 'setup-skip-intro']) {
      await expect(page.getByTestId(stale)).toHaveCount(0);
    }

    // Reloading step 2 does not let the user jump past it either; going back
    // to step 1 and forward again still lands on the required CoS step.
    // The step/progress is persisted by the app (localStorage); wait for the
    // saved record to show step 2 so the reload really tests resume-from-saved
    // progress instead of racing the persist write.
    await expect
      .poll(
        () =>
          page.evaluate(() => {
            try {
              const raw = localStorage.getItem('ag.onboarding.progress.v2');
              return raw ? JSON.parse(raw).step : null;
            } catch {
              return null;
            }
          }),
        { timeout: 10_000 },
      )
      .toBe(2);
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '2');
    await expect(page.getByTestId('setup-step-label')).toHaveText('2 / 2');
    await expect(page.getByTestId('setup-cos-step')).toBeVisible();
    await page.getByTestId('setup-prev').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '1');
    await expect(page.getByTestId('setup-step-label')).toHaveText('1 / 2');
    await page.getByTestId('setup-next').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '2');
    await expect(page.getByTestId('setup-step-label')).toHaveText('2 / 2');
    await expect(page.getByTestId('setup-cos-step')).toBeVisible();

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
