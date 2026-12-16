import { test, expect } from '@playwright/test';
import { apiFetch, hubState, openShell, uid } from '../helpers.mjs';

// T8 (Stage 4): `/settings/prompts` exposes the fixed platform intro and the
// three editable role common layers — leader / secretary / niuma — and saving
// persists them to config.toml through PATCH /settings.
test('T8 global prompt settings persist leader/secretary/niuma common responsibilities', async ({ page }) => {
  const hub = hubState();
  const mark = uid('E2E prompt');
  const leaderPrompt = `${mark} leader 通用职责`;
  const secretaryPrompt = `${mark} secretary 通用职责`;
  const niumaPrompt = `${mark} niuma 通用职责`;

  await openShell(page, { path: '/settings/prompts' });
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('settings-section-prompts')).toBeVisible({ timeout: 20_000 });

  const leader = page.getByTestId('settings-prompt-role-leader');
  const secretary = page.getByTestId('settings-prompt-role-secretary');
  const niuma = page.getByTestId('settings-prompt-role-niuma');
  await leader.scrollIntoViewIfNeeded();
  await expect(page.getByText('平台介绍', { exact: true }).first()).toBeVisible();
  await expect(leader).toBeVisible();
  await expect(secretary).toBeVisible();
  await expect(niuma).toBeVisible();

  await leader.fill(leaderPrompt);
  await secretary.fill(secretaryPrompt);
  await niuma.fill(niumaPrompt);
  await expect(page.getByTestId('settings-save')).toBeEnabled({ timeout: 10_000 });
  await page.getByTestId('settings-save').click();

  await expect
    .poll(async () => {
      const settings = await apiFetch(hub, '/api/v1/settings');
      return settings.body.data?.prompts?.roleLeader;
    }, { timeout: 10_000 })
    .toBe(leaderPrompt);

  const settings = await apiFetch(hub, '/api/v1/settings');
  expect(settings.body.data?.prompts?.roleNiuma).toBe(niumaPrompt);
  expect(settings.body.data?.prompts?.roleSecretary).toBe(secretaryPrompt);

  // The /meta promptDefaults now also expose roleSecretary.
  const meta = await apiFetch(hub, '/api/v1/meta');
  expect(meta.status).toBe(200);
  expect(meta.body.data.promptDefaults).toHaveProperty('roleSecretary');
});
