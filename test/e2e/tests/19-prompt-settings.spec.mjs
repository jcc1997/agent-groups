import { test, expect } from '@playwright/test';
import { apiFetch, hubState, openApp } from '../helpers.mjs';

// T8: global prompt settings expose fixed platform intro + editable role common
// layers; saving persists to config.toml through PATCH /settings.
test('T8 global prompt settings persist leader/niuma common responsibilities', async ({ page }) => {
  const hub = hubState();
  await openApp(page);
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('link', { name: '设置', exact: true }).click();
  await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 20_000 });

  const intro = page.getByTestId('settings-prompt-role-leader');
  await intro.scrollIntoViewIfNeeded();
  await expect(page.getByText('平台介绍', { exact: true }).first()).toBeVisible();
  await expect(page.getByTestId('settings-prompt-role-niuma')).toBeVisible();

  await intro.fill('E2E leader 通用职责');
  await page.getByTestId('settings-prompt-role-niuma').fill('E2E niuma 通用职责');
  await page.getByTestId('settings-save').click();
  await expect
    .poll(async () => {
      const settings = await apiFetch(hub, '/api/v1/settings');
      return settings.body.data?.prompts?.roleLeader;
    }, { timeout: 10_000 })
    .toBe('E2E leader 通用职责');

  const settings = await apiFetch(hub, '/api/v1/settings');
  expect(settings.body.data?.prompts?.roleNiuma).toBe('E2E niuma 通用职责');
});
