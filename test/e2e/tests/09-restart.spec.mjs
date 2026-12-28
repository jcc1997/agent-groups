import { EXPECTED_SCHEMA_VERSION } from '../fixtures/schema-version.mjs';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import {
  apiFetch,
  createLeaderApi,
  ensureOnboardingCompleted,
  getCoSApi,
  listMessagesApi,
  openShell,
  sleep,
  waitUntilApi,
} from '../helpers.mjs';
import { assertIsolatedHub, expectHubStopped } from '../fixtures/isolation-assertions.mjs';

const LEADER_NAME = 'E9 隔离重启';
const RESTART_MARKER = 'E9-isolated-restart-marker';

// E9 (Stage 4 + E1): restart the hub on the SAME data dir. Uses an untracked
// throwaway instance (like 01/11) instead of killing the shared suite hub:
// restarting the shared hub would leave every agent without a runtime for the
// rest of the run (the node/executor is recreated), which is orthogonal to
// this test and would make later specs order-dependent.
//
// E1: the instance is owned by the per-test isolatedHubs fixture (temp data
// dir, ephemeral port, own process group). A failure anywhere still tears
// down both the first and restarted hub trees and removes their temp dirs.
//
// Asserts: before/after profiles differ only by PID while port/data dir stay
// the same; the current schema after restart; onboarding/cos/data intact; the
// auto-started local node reconnects; all 3 current nav routes still render.
//
// Messages use the current content-part format ({content:[...]}).
const messageText = (m) =>
  (m.content || [])
    .map((part) => (typeof part === 'string' ? part : part?.text || ''))
    .join('');

test('E9 hub restarts on the same data dir with the current schema, data intact and 3 nav routes working', async ({ page, isolatedHubs }) => {
  let iso = await isolatedHubs.start();
  assertIsolatedHub(iso.hub);
  const firstRun = {
    pid: iso.hub.pid,
    port: iso.hub.port,
    dataDir: iso.hub.dataDir,
  };

  // Seed state on the isolated hub before the restart.
  await ensureOnboardingCompleted(iso.hub);
  const leader = await createLeaderApi(iso.hub, { name: LEADER_NAME });
  const posted = await apiFetch(iso.hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({ content: [RESTART_MARKER] }),
  });
  expect(posted.status).toBe(200);
  await expect
    .poll(async () => (await listMessagesApi(iso.hub, leader.roomId)).some((m) => messageText(m).includes(RESTART_MARKER)), {
      timeout: 10_000,
    })
    .toBe(true);
  const token = iso.hub.token;
  const leaderId = leader.agentId;
  const roomId = leader.roomId;

  // Stop the hub + its local node, keep the data dir, then start again on
  // the very same port/data dir.
  await iso.stop({ keepData: true });
  expectHubStopped(iso.hub, { dataRemoved: false });
  const firstPid = iso.hub.pid;
  await sleep(600);
  iso = await isolatedHubs.start({ dataDir: firstRun.dataDir, port: firstRun.port, token });
  const hub = iso.hub;
  expect(hub.pid).not.toBe(firstPid);
  expect(hub.port).toBe(firstRun.port);
  expect(path.resolve(hub.dataDir)).toBe(path.resolve(firstRun.dataDir));
  assertIsolatedHub(hub);

  // Current schema after restart; no downgrade/re-migration drift.
  const meta = await apiFetch(hub, '/api/v1/meta');
  expect(meta.status).toBe(200);
  expect(meta.body.data.db_schema_version).toBe(EXPECTED_SCHEMA_VERSION);
  expect(meta.body.data.onboardingCompleted).toBe(true);
  const dbPath = path.join(firstRun.dataDir, 'hub.db');
  if (fs.existsSync(dbPath)) {
    const userVersion = execFileSync('sqlite3', [dbPath, 'PRAGMA user_version;'], { encoding: 'utf8' }).trim();
    expect(Number(userVersion)).toBe(EXPECTED_SCHEMA_VERSION);
  }

  // Data written before the restart is still there (cos, leader, message).
  const cos = await getCoSApi(hub);
  expect(cos?.agent?.id).toBeTruthy();
  const agents = await apiFetch(hub, '/api/v1/agents');
  expect(agents.status).toBe(200);
  expect((agents.body.data.agents || []).some((a) => a.id === leaderId)).toBe(true);
  const messages = await listMessagesApi(hub, roomId);
  expect(messages.some((m) => messageText(m).includes(RESTART_MARKER))).toBe(true);

  // The auto-started local execution node reconnects after the restart.
  await waitUntilApi(async () => {
    const nodes = await apiFetch(hub, '/api/v1/nodes');
    const list = nodes.body.data.nodes || nodes.body.data || [];
    return Array.isArray(list) && list.some((n) => n.status === 'online');
  }, { timeout: 20_000, message: 'local node reconnects after restart' });

  // All three current nav entries still work on the restarted hub (real
  // embedded SPA); the removed /meetings address shows the not-found page.
  await openShell(page, { hub, path: '/rooms' });
  for (const id of ['leaders', 'projects', 'settings']) {
    await expect(page.getByTestId(`nav-${id}`)).toBeVisible();
  }

  await openShell(page, { hub, path: '/meetings' });
  await expect(page).toHaveURL(/\/meetings$/);
  await expect(page.getByTestId('not-found-page')).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('nav-projects').click();
  await expect(page).toHaveURL(/\/projects$/);
  await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('nav-settings').click();
  await expect(page).toHaveURL(/\/settings/);
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('nav-leaders').click();
  await expect(page).toHaveURL(/\/rooms$/);
  await expect(page.getByTestId('leader-index')).toBeVisible({ timeout: 15_000 });
  await expect(
    page.locator(`[data-testid="leader-row"][data-leader-id="${leaderId}"][data-room-id="${roomId}"]`),
  ).toBeVisible();

  // Explicit successful-path cleanup proof; fixture teardown still handles
  // early failures and is idempotent after this call.
  await iso.stop();
  expectHubStopped(hub);
});
