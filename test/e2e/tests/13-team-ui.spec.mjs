import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, openApp } from '../helpers.mjs';

// B8/T2-UI: team management through the real UI (leader config -> team):
// create niuma via dialog, stop/start it, save its prompt, verify via boss API.
test('T2-UI leader-config team panel manages niuma end to end', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 团队UI' });

  await openApp(page);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await page.getByTestId('leader-config-open').click();
  await expect(page.getByTestId('leader-config-panel')).toBeVisible({ timeout: 20_000 });

  await page.getByTestId('config-tab-team').click();
  await expect(page.getByTestId('team-panel')).toBeVisible();

  await page.getByTestId('niuma-create').click();
  await expect(page.getByTestId('worker-dialog')).toBeVisible();
  await page.getByTestId('worker-name-input').fill('UI niuma');
  await expect(page.getByTestId('worker-submit')).toBeDisabled();
  await page.getByTestId('worker-prompt-input').fill('负责 UI 测试执行与证据。');
  await expect(page.getByTestId('worker-submit')).toBeEnabled();
  await page.getByTestId('worker-submit').click();

  const row = page.getByTestId('niuma-row').filter({ hasText: 'UI niuma' });
  await expect(row).toBeVisible({ timeout: 25_000 });
  const niumaId = await row.getAttribute('data-agent-id');
  expect(niumaId).toBeTruthy();

  // stop -> status stopped; start -> non-stopped
  await row.getByTestId('niuma-stop').click();
  await expect(row).toHaveAttribute('data-status', 'stopped', { timeout: 20_000 });
  await row.getByTestId('niuma-start').click();
  await expect.poll(async () => row.getAttribute('data-status'), { timeout: 20_000 }).not.toBe('stopped');

  // per-niuma config: prompt persist -> boss API effectiveConfig reflects it
  await row.getByTestId('niuma-config').click();
  const panel = page.getByTestId('niuma-config-panel');
  await expect(panel).toBeVisible();
  await panel.getByTestId('niuma-config-prompt').fill('UI 保存的 prompt');
  await panel.getByTestId('niuma-config-save').click();
  await expect
    .poll(async () => {
      const detail = await apiFetch(hub, `/api/v1/agents/${niumaId}`);
      return detail.body.data?.effectiveConfig?.prompt;
    }, { timeout: 20_000 })
    .toBe('UI 保存的 prompt');

  // team rooms stay invisible to boss; niuma lists only under its leader filter
  const rooms = await apiFetch(hub, `/api/v1/rooms?agentId=${niumaId}`);
  expect((rooms.body.data.rooms || []).some((r) => r.room?.kind === 'work')).toBe(false);
  const workers = await apiFetch(hub, `/api/v1/agents?leaderId=${leader.agentId}&role=niuma`);
  expect((workers.body.data.agents || []).some((a) => a.id === niumaId)).toBe(true);
});
