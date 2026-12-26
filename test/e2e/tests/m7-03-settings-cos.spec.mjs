import { test, expect } from '@playwright/test';
import {
  apiFetch,
  getCoSApi,
  hubState,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// E-M7-05: Settings → CoS reads the real singleton, saves
// runtime/model/prompt/skills through the real API, restarts, resets the
// session, and rejects deletion. CoS no longer has a site pill (its site is
// fixed in CoS Chat); the settings section shows the identity and its own
// space instead.
test('M7-05 Settings → CoS reads and saves real config, restart/reset, no delete entry', async ({ page }) => {
  const hub = hubState();
  await openShell(page);
  await page.getByTestId('nav-settings').click();
  await expect(page).toHaveURL(/\/settings(?:\/.*)?$/, { timeout: 15_000 });
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('settings-link-cos').click();
  await expect(page).toHaveURL(/\/settings\/cos$/, { timeout: 15_000 });
  const section = page.getByTestId('settings-section-cos');
  await expect(section).toBeVisible({ timeout: 15_000 });
  await expect(section.getByTestId('cos-identity')).toBeVisible({ timeout: 20_000 });

  const sec = await getCoSApi(hub);
  expect(sec).toBeTruthy();
  const cosName = sec.agent.name;
  const metaRes = await apiFetch(hub, '/api/v1/meta');
  expect(metaRes.status).toBe(200);
  const pd = metaRes.body.data.promptDefaults;

  // Reads the real singleton values.
  await expect(section.getByTestId('cos-name')).toHaveValue(cosName);
  await expect(section.getByTestId('cos-runtime')).toHaveValue(sec.agent.runtime);
  await expect(section).toContainText('CoS 人格（Persona）');
  const promptBox = section.getByTestId('cos-prompt');
  const restoreDefaultBtn = section.getByTestId('cos-prompt-restore-default');
  await expect(promptBox).toHaveValue(sec.prompt || pd.defaultCoSPersona);
  if ((sec.prompt || '') === pd.defaultCoSPersona) {
    // M9 default CoS persona comes from /meta.promptDefaults.
    await expect(restoreDefaultBtn).toBeDisabled();
  } else {
    await expect(restoreDefaultBtn).toBeEnabled();
  }
  // M9 fixed layers are read-only and match the meta promptDefaults.
  const fixedLayers = section.getByTestId('cos-fixed-layers');
  await expect(fixedLayers).toBeVisible();
  await fixedLayers.locator('summary').click();
  await expect(section.getByTestId('cos-fixed-common')).toHaveText(pd.commonPrompt);
  await expect(section.getByTestId('cos-fixed-role')).toHaveText(pd.cosPrompt);
  await expect(section.getByTestId('cos-fixed-hardrules')).toHaveText(pd.hardRules);
  await expect(fixedLayers.locator('textarea, input, select, [contenteditable="true"]')).toHaveCount(0);

  // prompt-v10 skills: the 5 CoS skills are checked by default; retired ids
  // are gone and a Leader-only skill is not part of the CoS defaults.
  await expect(section.getByTestId('cos-skill-chat-requirements')).toBeChecked({ timeout: 15_000 });
  await expect(section.getByTestId('cos-skill-kickoff-project')).toBeChecked();
  await expect(section.getByTestId('cos-skill-talk-to-leaders')).toBeChecked();
  await expect(section.getByTestId('cos-skill-review-frame')).toBeChecked();
  await expect(section.getByTestId('cos-skill-show-boss-page')).toBeChecked();
  await expect(section.getByTestId('cos-skill-cos-duty')).toHaveCount(0);
  await expect(section.getByTestId('cos-skill-write-frame')).not.toBeChecked();
  await expect(section.getByTestId('cos-default-skill-warning')).toHaveCount(0);
  for (const skillId of sec.skills || []) {
    const box = section.getByTestId(`cos-skill-${skillId}`);
    if (await box.count()) await expect(box).toBeChecked();
  }
  // No delete entry, no second create entry while a cos exists, and the API
  // enforces the same invariant. Prompt bodies mention 删除 as a hard rule; check
  // for delete/remove actions instead.
  await expect(section.getByRole('button', { name: /删除|移除/ })).toHaveCount(0);
  await expect(section.locator('[data-testid*="delete"], [data-testid*="remove"]')).toHaveCount(0);
  await expect(section.getByTestId('cos-create')).toHaveCount(0);
  const del = await apiFetch(hub, '/api/v1/agents/cos', { method: 'DELETE' });
  expect(del.status).toBe(403);
  expect(del.body.error.code).toBe('COS_UNDELETABLE');
  expect((await getCoSApi(hub)).agent.id).toBe(sec.agent.id);

  // Save model + prompt + skills through the UI.
  const modelValue = `e2e-model-${Date.now().toString(36)}`;
  const promptValue = `E2E CoS 专属 prompt ${uid('p')}`;
  await section.getByTestId('cos-model').fill(modelValue);
  await section.getByTestId('cos-prompt').fill(promptValue);
  await section.getByTestId('cos-skill-write-frame').check();
  await expect(section.getByTestId('cos-dirty')).toBeVisible({ timeout: 10_000 });
  await section.getByTestId('cos-save').click();
  await expect(section.getByTestId('cos-feedback')).toContainText('已保存', { timeout: 20_000 });
  const saved = await waitUntilApi(async () => {
    const info = await getCoSApi(hub);
    return info.agent.model === modelValue && info.prompt === promptValue && info.skills.includes('write-frame')
      ? info
      : null;
  }, { timeout: 15_000, message: 'cos model/prompt/skills saved' });
  expect(saved.skills).toContain('chat-requirements');
  expect(saved.skills).toContain('write-frame');
  await expect(section.getByTestId('cos-save-error')).toHaveCount(0);

  // Runtime save: switch fake → codex, verify persisted, then switch back to fake.
  // (No turn/start happens between the two saves, so the real codex binary is never spawned.)
  await section.getByTestId('cos-runtime').selectOption('codex');
  await section.getByTestId('cos-save').click();
  await waitUntilApi(async () => (await getCoSApi(hub)).agent.runtime === 'codex', {
    timeout: 15_000,
    message: 'runtime saved as codex',
  });
  await expect(section.getByTestId('cos-feedback')).toContainText('已保存', { timeout: 15_000 });
  await section.getByTestId('cos-runtime').selectOption('fake');
  await section.getByTestId('cos-save').click();
  await waitUntilApi(async () => (await getCoSApi(hub)).agent.runtime === 'fake', {
    timeout: 15_000,
    message: 'runtime saved back as fake',
  });
  await expect(section.getByTestId('cos-save-error')).toHaveCount(0);

  // Restart: real POST /agents/cos/restart; the agent comes back running.
  await section.getByTestId('cos-restart').click();
  await expect(section.getByTestId('cos-feedback')).toContainText('已重启', { timeout: 25_000 });
  await waitUntilApi(async () => {
    const info = await getCoSApi(hub);
    return info.agent.runtime === 'fake' && info.agent.status !== 'stopped' && info.agent.status !== 'created';
  }, { timeout: 15_000, message: 'cos running after restart' });
  await expect(section.getByTestId('cos-action-error')).toHaveCount(0);

  // Reset session: armed two-step confirmation; session cleared + restarted.
  await section.getByTestId('cos-reset').click();
  await expect(section.getByTestId('cos-reset-warning')).toBeVisible({ timeout: 5_000 });
  await expect(section.getByTestId('cos-reset')).toHaveAttribute('data-armed', 'true');
  await section.getByTestId('cos-reset').click();
  await expect(section.getByTestId('cos-feedback')).toContainText('已重置', { timeout: 25_000 });
  const reset = await waitUntilApi(async () => {
    const info = await getCoSApi(hub);
    return info.agent.status !== 'stopped' && info.agent.status !== 'created' ? info : null;
  }, { timeout: 15_000, message: 'cos running after reset' });
  expect(reset.agent.runtime).toBe('fake');
  // A session reset only clears conversation context: saved config survives.
  expect(reset.agent.model).toBe(modelValue);
  expect(reset.prompt).toBe(promptValue);
  expect(reset.skills).toEqual(expect.arrayContaining(['chat-requirements', 'write-frame']));

  // M9 恢复默认人格: restores the meta default CoS persona and saves it.
  await expect(restoreDefaultBtn).toBeEnabled();
  await restoreDefaultBtn.click();
  await expect(promptBox).toHaveValue(pd.defaultCoSPersona, { timeout: 10_000 });
  await expect(section.getByTestId('cos-dirty')).toBeVisible({ timeout: 10_000 });
  await section.getByTestId('cos-save').click();
  await expect(section.getByTestId('cos-feedback')).toContainText('已保存', { timeout: 20_000 });
  const restored = await waitUntilApi(async () => {
    const info = await getCoSApi(hub);
    return info.prompt === pd.defaultCoSPersona ? info : null;
  }, { timeout: 15_000, message: 'cos persona restored to meta default' });
  expect(restored.skills).toEqual(expect.arrayContaining(['chat-requirements', 'write-frame']));
  await expect(section.getByTestId('cos-save-error')).toHaveCount(0);

  // Stop → status stopped and start button appears; start → running again.
  await section.getByTestId('cos-stop').click();
  await expect(section.getByTestId('cos-start')).toBeVisible({ timeout: 20_000 });
  await waitUntilApi(async () => (await getCoSApi(hub)).agent.status === 'stopped', {
    timeout: 15_000,
    message: 'cos stopped',
  });
  await section.getByTestId('cos-start').click();
  await expect(section.getByTestId('cos-stop')).toBeVisible({ timeout: 25_000 });
  await waitUntilApi(async () => {
    const info = await getCoSApi(hub);
    return info.agent.status !== 'stopped' && info.agent.status !== 'created';
  }, { timeout: 15_000, message: 'cos restarted after stop' });
});
