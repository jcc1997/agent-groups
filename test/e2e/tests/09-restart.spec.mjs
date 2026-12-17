import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureOnboardingCompleted,
  freePort,
  getSecretaryApi,
  listMessagesApi,
  openShell,
  sleep,
  startIsolatedHub,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// E9 (Stage 4): restart the hub on the SAME data dir. Uses an isolated
// throwaway instance (like 01/11) instead of killing the shared suite hub:
// restarting the shared hub would leave every agent without a runtime for the
// rest of the run (the node/executor is recreated), which is orthogonal to
// this test and would make later specs order-dependent.
//
// Asserts: schema v9 after restart, onboarding/secretary/data intact, the
// auto-started local node reconnects, and all 4 nav routes still render.
test('E9 hub restarts on the same data dir with schema v9, data intact and 4 nav routes working', async ({ page }) => {
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-restart-'));
  const nodeDataDir = `${dataDir}-node`;
  const port = await freePort();
  let iso = await startIsolatedHub({ dataDir, port });
  try {
    // Seed state on the isolated hub before the restart.
    await ensureOnboardingCompleted(iso.hub);
    const leader = await createLeaderApi(iso.hub, { name: uid('E9 重启') });
    const marker = `restart-marker-${Date.now()}`;
    const posted = await apiFetch(iso.hub, `/api/v1/rooms/${leader.roomId}/messages`, {
      method: 'POST',
      body: JSON.stringify({ text: marker }),
    });
    expect(posted.status).toBe(200);
    await expect
      .poll(async () => (await listMessagesApi(iso.hub, leader.roomId)).some((m) => (m.text || '').includes(marker)), {
        timeout: 10_000,
      })
      .toBe(true);
    const token = iso.hub.token;
    const leaderId = leader.agentId;
    const roomId = leader.roomId;

    // Stop the hub + its local node, keep the data dir, then start again on
    // the very same port/data dir.
    await iso.stop({ keepData: true });
    await sleep(600);
    iso = await startIsolatedHub({ dataDir, port, token });
    const hub = iso.hub;

    // Schema v9 after restart; no downgrade/re-migration drift.
    const meta = await apiFetch(hub, '/api/v1/meta');
    expect(meta.status).toBe(200);
    expect(meta.body.data.db_schema_version).toBe(9);
    expect(meta.body.data.onboardingCompleted).toBe(true);
    const dbPath = path.join(dataDir, 'hub.db');
    if (fs.existsSync(dbPath)) {
      const userVersion = execFileSync('sqlite3', [dbPath, 'PRAGMA user_version;'], { encoding: 'utf8' }).trim();
      expect(Number(userVersion)).toBe(9);
    }

    // Data written before the restart is still there (secretary, leader, message).
    const secretary = await getSecretaryApi(hub);
    expect(secretary?.agent?.id).toBeTruthy();
    const agents = await apiFetch(hub, '/api/v1/agents');
    expect(agents.status).toBe(200);
    expect((agents.body.data.agents || []).some((a) => a.id === leaderId)).toBe(true);
    const messages = await listMessagesApi(hub, roomId);
    expect(messages.some((m) => (m.text || '').includes(marker))).toBe(true);

    // The auto-started local execution node reconnects after the restart.
    await waitUntilApi(async () => {
      const nodes = await apiFetch(hub, '/api/v1/nodes');
      const list = nodes.body.data.nodes || nodes.body.data || [];
      return Array.isArray(list) && list.some((n) => n.status === 'online');
    }, { timeout: 20_000, message: 'local node reconnects after restart' });

    // All four nav entries still work on the restarted hub (real embedded SPA).
    await openShell(page, { hub });
    for (const id of ['leaders', 'meetings', 'projects', 'settings']) {
      await expect(page.getByTestId(`nav-${id}`)).toBeVisible();
    }

    await page.getByTestId('nav-meetings').click();
    await expect(page).toHaveURL(/\/meetings$/);
    await expect(page.getByTestId('meetings-page')).toBeVisible({ timeout: 15_000 });

    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/);
    await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 15_000 });

    await page.getByTestId('nav-settings').click();
    await expect(page).toHaveURL(/\/settings/);
    await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 15_000 });

    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/leaders$/);
    await expect(page.getByTestId('leader-index')).toBeVisible({ timeout: 15_000 });
    await expect(page.locator(`[data-testid="leader-row"][data-agent-id="${leaderId}"]`)).toBeVisible();
  } finally {
    await iso.stop();
    fs.rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
    fs.rmSync(nodeDataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  }
});
