import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  ensureOnboardingCompleted,
  getSecretaryApi,
  hubState,
  listSitesApi,
  openApp,
  openShell,
  startIsolatedHub,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

const normalize = (value) => (value || '').replace(/\s+/g, ' ').trim();

// E-M7-05: Settings → Secretary reads the real singleton, saves
// runtime/model/prompt/skills through the real API, restarts, resets the
// session, rejects deletion, and renders its site in exactly one place (same
// source as the topbar pill).
test('M7-05 Settings → Secretary reads and saves real config, restart/reset, no delete entry, single site', async ({ page }) => {
  const hub = hubState();
  await openShell(page);
  await page.getByTestId('nav-settings').click();
  await expect(page).toHaveURL(/\/settings(?:\/.*)?$/, { timeout: 15_000 });
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('settings-link-secretary').click();
  await expect(page).toHaveURL(/\/settings\/secretary$/, { timeout: 15_000 });
  const section = page.getByTestId('settings-section-secretary');
  await expect(section).toBeVisible({ timeout: 15_000 });
  await expect(section.getByTestId('secretary-identity')).toBeVisible({ timeout: 20_000 });

  const sec = await getSecretaryApi(hub);
  expect(sec).toBeTruthy();
  const secretaryName = sec.agent.name;
  const metaRes = await apiFetch(hub, '/api/v1/meta');
  expect(metaRes.status).toBe(200);
  const pd = metaRes.body.data.promptDefaults;

  // Reads the real singleton values.
  await expect(section.getByTestId('secretary-name')).toHaveValue(secretaryName);
  await expect(section.getByTestId('secretary-runtime')).toHaveValue(sec.agent.runtime);
  await expect(section).toContainText('Secretary 人格（Persona）');
  const promptBox = section.getByTestId('secretary-prompt');
  const restoreDefaultBtn = section.getByTestId('secretary-prompt-restore-default');
  await expect(promptBox).toHaveValue(sec.prompt || pd.defaultSecretaryPersona);
  if ((sec.prompt || '') === pd.defaultSecretaryPersona) {
    // M9 default Secretary persona comes from /meta.promptDefaults.
    await expect(restoreDefaultBtn).toBeDisabled();
  } else {
    await expect(restoreDefaultBtn).toBeEnabled();
  }
  // M9 fixed layers are read-only and match the meta promptDefaults.
  const fixedLayers = section.getByTestId('secretary-fixed-layers');
  await expect(fixedLayers).toBeVisible();
  await fixedLayers.locator('summary').click();
  await expect(section.getByTestId('secretary-fixed-platform')).toHaveText(pd.platformIntro);
  await expect(section.getByTestId('secretary-fixed-workflow')).toHaveText(pd.collaborationWorkflow);
  await expect(section.getByTestId('secretary-fixed-hardrules')).toHaveText(pd.hardRules);
  await expect(fixedLayers.locator('textarea, input, select, [contenteditable="true"]')).toHaveCount(0);

  // M9 skills: boss-communication is the Secretary default; retired ids are gone.
  await expect(section.getByTestId('secretary-skill-boss-communication')).toBeChecked({ timeout: 15_000 });
  await expect(section.getByTestId('secretary-skill-secretary-duty')).toHaveCount(0);
  await expect(section.getByTestId('secretary-skill-platform-model')).not.toBeChecked();
  await expect(section.getByTestId('secretary-default-skill-warning')).toHaveCount(0);
  for (const skillId of sec.skills || []) {
    const box = section.getByTestId(`secretary-skill-${skillId}`);
    if (await box.count()) await expect(box).toBeChecked();
  }
  // Status is derived from the real agent status; non-empty label.
  const status = section.getByTestId('secretary-status');
  await expect(status).toBeVisible();
  await expect(status).toHaveAttribute('data-status', /idle|working/);
  await expect(status).not.toContainText('已停止');

  // Site appears exactly once in this section and equals the topbar pill (same store).
  await expect(page.getByTestId('secretary-site')).toHaveCount(1, { timeout: 15_000 });
  const chip = normalize(await page.getByTestId('secretary-site').innerText());
  const pill = normalize((await page.getByTestId('site-pill').innerText()).replace(/⌄/g, ''));
  expect(chip).toBe(pill);
  expect(chip).toMatch(/^site: /);

  // No delete entry, no second create entry while a secretary exists, and the
  // API enforces the same invariant.
  await expect(section.getByRole('button', { name: /删除/ })).toHaveCount(0);
  await expect(section.getByText('删除', { exact: false })).toHaveCount(0);
  await expect(section.getByText('移除', { exact: false })).toHaveCount(0);
  await expect(section.getByTestId('secretary-create')).toHaveCount(0);
  const del = await apiFetch(hub, '/api/v1/agents/secretary', { method: 'DELETE' });
  expect(del.status).toBe(403);
  expect(del.body.error.code).toBe('SECRETARY_UNDELETABLE');
  expect((await getSecretaryApi(hub)).agent.id).toBe(sec.agent.id);

  // Save model + prompt + skills through the UI.
  const modelValue = `e2e-model-${Date.now().toString(36)}`;
  const promptValue = `E2E 秘书专属 prompt ${uid('p')}`;
  await section.getByTestId('secretary-model').fill(modelValue);
  await section.getByTestId('secretary-prompt').fill(promptValue);
  await section.getByTestId('secretary-skill-platform-model').check();
  await expect(section.getByTestId('secretary-dirty')).toBeVisible({ timeout: 10_000 });
  await section.getByTestId('secretary-save').click();
  await expect(section.getByTestId('secretary-feedback')).toContainText('已保存', { timeout: 20_000 });
  const saved = await waitUntilApi(async () => {
    const info = await getSecretaryApi(hub);
    return info.agent.model === modelValue && info.prompt === promptValue && info.skills.includes('platform-model')
      ? info
      : null;
  }, { timeout: 15_000, message: 'secretary model/prompt/skills saved' });
  expect(saved.skills).toContain('boss-communication');
  expect(saved.skills).toContain('platform-model');
  await expect(section.getByTestId('secretary-save-error')).toHaveCount(0);

  // Runtime save: switch fake → codex, verify persisted, then switch back to fake.
  // (No turn/start happens between the two saves, so the real codex binary is never spawned.)
  await section.getByTestId('secretary-runtime').selectOption('codex');
  await section.getByTestId('secretary-save').click();
  await waitUntilApi(async () => (await getSecretaryApi(hub)).agent.runtime === 'codex', {
    timeout: 15_000,
    message: 'runtime saved as codex',
  });
  await expect(section.getByTestId('secretary-feedback')).toContainText('已保存', { timeout: 15_000 });
  await section.getByTestId('secretary-runtime').selectOption('fake');
  await section.getByTestId('secretary-save').click();
  await waitUntilApi(async () => (await getSecretaryApi(hub)).agent.runtime === 'fake', {
    timeout: 15_000,
    message: 'runtime saved back as fake',
  });
  await expect(section.getByTestId('secretary-save-error')).toHaveCount(0);

  // Restart: real POST /agents/secretary/restart; the agent comes back running.
  await section.getByTestId('secretary-restart').click();
  await expect(section.getByTestId('secretary-feedback')).toContainText('已重启', { timeout: 25_000 });
  await waitUntilApi(async () => {
    const info = await getSecretaryApi(hub);
    return info.agent.runtime === 'fake' && info.agent.status !== 'stopped' && info.agent.status !== 'created';
  }, { timeout: 15_000, message: 'secretary running after restart' });
  await expect(section.getByTestId('secretary-action-error')).toHaveCount(0);

  // Reset session: armed two-step confirmation; session cleared + restarted.
  await section.getByTestId('secretary-reset').click();
  await expect(section.getByTestId('secretary-reset-warning')).toBeVisible({ timeout: 5_000 });
  await expect(section.getByTestId('secretary-reset')).toHaveAttribute('data-armed', 'true');
  await section.getByTestId('secretary-reset').click();
  await expect(section.getByTestId('secretary-feedback')).toContainText('已重置', { timeout: 25_000 });
  const reset = await waitUntilApi(async () => {
    const info = await getSecretaryApi(hub);
    return info.agent.status !== 'stopped' && info.agent.status !== 'created' ? info : null;
  }, { timeout: 15_000, message: 'secretary running after reset' });
  expect(reset.agent.runtime).toBe('fake');
  // A session reset only clears conversation context: saved config survives.
  expect(reset.agent.model).toBe(modelValue);
  expect(reset.prompt).toBe(promptValue);
  expect(reset.skills).toEqual(expect.arrayContaining(['boss-communication', 'platform-model']));

  // M9 恢复默认人格: restores the meta default Secretary persona and saves it.
  await expect(restoreDefaultBtn).toBeEnabled();
  await restoreDefaultBtn.click();
  await expect(promptBox).toHaveValue(pd.defaultSecretaryPersona, { timeout: 10_000 });
  await expect(section.getByTestId('secretary-dirty')).toBeVisible({ timeout: 10_000 });
  await section.getByTestId('secretary-save').click();
  await expect(section.getByTestId('secretary-feedback')).toContainText('已保存', { timeout: 20_000 });
  const restored = await waitUntilApi(async () => {
    const info = await getSecretaryApi(hub);
    return info.prompt === pd.defaultSecretaryPersona ? info : null;
  }, { timeout: 15_000, message: 'secretary persona restored to meta default' });
  expect(restored.skills).toEqual(expect.arrayContaining(['boss-communication', 'platform-model']));
  await expect(section.getByTestId('secretary-save-error')).toHaveCount(0);

  // Stop → status stopped and start button appears; start → running again.
  await section.getByTestId('secretary-stop').click();
  await expect(section.getByTestId('secretary-start')).toBeVisible({ timeout: 20_000 });
  await waitUntilApi(async () => (await getSecretaryApi(hub)).agent.status === 'stopped', {
    timeout: 15_000,
    message: 'secretary stopped',
  });
  await section.getByTestId('secretary-start').click();
  await expect(section.getByTestId('secretary-stop')).toBeVisible({ timeout: 25_000 });
  await waitUntilApi(async () => {
    const info = await getSecretaryApi(hub);
    return info.agent.status !== 'stopped' && info.agent.status !== 'created';
  }, { timeout: 15_000, message: 'secretary restarted after stop' });

  // Site still only rendered once and same as topbar.
  await expect(page.getByTestId('secretary-site')).toHaveCount(1);
  expect(normalize(await page.getByTestId('secretary-site').innerText())).toBe(
    normalize((await page.getByTestId('site-pill').innerText()).replace(/⌄/g, '')),
  );
});

// Legacy instance: onboarding was completed on an older build but no Secretary
// exists. `/meta` reports needsSecretary=true, the app lands on the leader list
// with a one-time "创建秘书" entry, and Settings → Secretary creates + starts it.
test('M7-05 legacy instance without Secretary gets the one-time create entry and completes onboarding', async ({ page }) => {
  const first = await startIsolatedHub();
  let second = null;
  const cleanupDirs = (hub) => {
    for (const dir of [hub.dataDir, hub.nodeDataDir, hub.workspaceDir]) {
      try { fs.rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 150 }); } catch {}
    }
  };
  try {
    // Build a completed instance (secretary + onboarding + autogit) via the real API.
    await ensureOnboardingCompleted(first.hub);
    const before = await apiFetch(first.hub, '/api/v1/meta');
    expect(before.body.data.onboardingCompleted).toBe(true);

    const { dataDir, port, token } = first.hub;
    await first.stop({ keepData: true });

    // Simulate an upgraded pre-Secretary instance: remove the Secretary rows
    // while leaving config.toml's onboarding.completed = true in place.
    const dbPath = path.join(dataDir, 'hub.db');
    const sql = [
      "DELETE FROM agent_sites;",
      "DELETE FROM messages WHERE room_id IN (SELECT id FROM rooms WHERE kind='boss');",
      "DELETE FROM room_members WHERE room_id IN (SELECT id FROM rooms WHERE kind='boss');",
      "DELETE FROM rooms WHERE kind='boss';",
      "DELETE FROM room_members WHERE agent_id='secretary';",
      "DELETE FROM access_tokens WHERE agent_id='secretary';",
      "DELETE FROM agent_configs WHERE agent_id='secretary';",
      "DELETE FROM agent_config_audits WHERE agent_id='secretary';",
      "DELETE FROM agents WHERE role='secretary';",
    ].join('\n');
    execFileSync('sqlite3', [dbPath], { input: sql });
    const check = execFileSync('sqlite3', [dbPath, "SELECT count(*) FROM agents WHERE role='secretary';"], { encoding: 'utf8' }).trim();
    expect(check).toBe('0');

    // Restart on the same data dir: needsSecretary (not a fresh /setup).
    second = await startIsolatedHub({ dataDir, port, token });
    const hub = second.hub;
    const meta = await waitUntilApi(async () => {
      const res = await apiFetch(hub, '/api/v1/meta');
      return res.body?.data ? res.body.data : null;
    }, { timeout: 10_000, message: 'restarted meta' });
    expect(meta.needsSecretary).toBe(true);
    expect(meta.onboardingCompleted).toBe(false);
    expect(await getSecretaryApi(hub)).toBeNull();

    // UI: lands on the leader list (not /setup) with the missing-secretary entry.
    await openApp(page, { hub });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page).toHaveURL(/\/leaders$/, { timeout: 15_000 });
    const missing = page.getByTestId('secretary-missing');
    await expect(missing).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('secretary-row')).toHaveCount(0);
    await missing.getByTestId('secretary-create').click();
    await expect(page).toHaveURL(/\/settings\/secretary$/, { timeout: 15_000 });
    const section = page.getByTestId('settings-section-secretary');
    await expect(section.getByTestId('secretary-empty')).toBeVisible({ timeout: 20_000 });
    await expect(section.getByTestId('secretary-empty')).toContainText('还没有秘书');
    await section.getByTestId('secretary-create').click();
    const dialog = page.getByTestId('secretary-create-dialog');
    await expect(dialog).toBeVisible({ timeout: 10_000 });
    await dialog.getByTestId('secretary-create-name').fill('E2E 补建秘书');
    // Wait for the runtime options (meta load) before selecting fake.
    await expect(dialog.getByTestId('secretary-create-runtime')).toContainText('Fake', { timeout: 15_000 });
    await dialog.getByTestId('secretary-create-runtime').selectOption('fake');
    await expect(dialog.getByTestId('secretary-create-submit')).toBeEnabled({ timeout: 10_000 });
    await dialog.getByTestId('secretary-create-submit').click();
    await expect(dialog.getByTestId('secretary-create-done')).toBeVisible({ timeout: 30_000 });
    await expect(dialog.getByTestId('secretary-create-enter')).toBeVisible({ timeout: 15_000 });

    const created = await waitUntilApi(async () => {
      const info = await getSecretaryApi(hub);
      return info && info.agent.name === 'E2E 补建秘书' && info.agent.status !== 'stopped' && info.agent.status !== 'created'
        ? info
        : null;
    }, { timeout: 15_000, message: 'secretary created + started' });
    expect(created.agent.runtime).toBe('fake');
    expect(created.skills).toEqual(['boss-communication']);
    const after = await apiFetch(hub, '/api/v1/meta');
    expect(after.body.data.onboardingCompleted).toBe(true);
    expect(after.body.data.needsSecretary).not.toBe(true);
    const sites = await listSitesApi(hub);
    const boss = sites.find((s) => s.agentId === 'boss');
    const secretary = sites.find((s) => s.agentId === 'secretary');
    expect(boss.room.kind).toBe('boss');
    expect(secretary.currentRoomId).toBe(boss.currentRoomId);

    // Entering the boss room lands on /secretary and shows the real boss room.
    await dialog.getByTestId('secretary-create-enter').click();
    await expect(page).toHaveURL(/\/secretary$/, { timeout: 15_000 });
    await expect(page.getByTestId('boss-room')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('boss-room')).toContainText('E2E 补建秘书');
  } finally {
    try { if (second) await second.stop(); } catch {}
    try { await first.stop(); } catch {}
    cleanupDirs(first.hub);
  }
});
