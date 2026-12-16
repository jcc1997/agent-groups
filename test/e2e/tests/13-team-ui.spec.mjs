import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, openShell, uid } from '../helpers.mjs';

// B8/T2-UI (Stage 4): team management through the real UI — Leader config page
// (new route `/leaders/:id/config`, 5 sections), niuma create dialog, stop /
// start, per-niuma config save; persisted state is verified via the boss API.
// Office rooms stay invisible/forbidden for the boss.
test('T2-UI leader config team panel manages niuma end to end', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T2-UI 团队') });
  const workerName = uid('UI niuma');

  await openShell(page, { path: `/leaders/${leader.agentId}/config` });
  const config = page.getByTestId('leader-config-panel');
  await expect(config).toBeVisible({ timeout: 20_000 });
  await expect(config).toHaveAttribute('data-agent-id', leader.agentId);

  // Five config sections exist (01 basic .. 05 team); the team tab scrolls to
  // the inline team panel.
  for (const section of ['basic', 'prompt', 'skills', 'tools', 'team']) {
    await expect(page.getByTestId(`config-tab-${section}`)).toBeVisible();
  }
  await page.getByTestId('config-tab-team').click();
  await expect(page.getByTestId('team-panel')).toBeVisible();
  await expect(page.getByTestId('niuma-create').first()).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('niuma-create').first().click();
  await expect(page.getByTestId('worker-dialog')).toBeVisible();
  await expect(page.getByTestId('worker-name-input')).toBeVisible();
  await page.getByTestId('worker-name-input').fill(workerName);
  // The submit stays disabled until the (required) niuma prompt is filled.
  await expect(page.getByTestId('worker-submit')).toBeDisabled();
  await page.getByTestId('worker-prompt-input').fill('负责 UI 测试执行与证据。');
  await expect(page.getByTestId('worker-submit')).toBeEnabled();
  await page.getByTestId('worker-submit').click();

  const row = page.getByTestId('niuma-row').filter({ hasText: workerName });
  await expect(row).toBeVisible({ timeout: 25_000 });
  const niumaId = await row.getAttribute('data-agent-id');
  expect(niumaId).toBeTruthy();

  // stop -> status stopped; start -> non-stopped
  await expect(row.getByTestId('niuma-stop')).toBeVisible({ timeout: 20_000 });
  await row.getByTestId('niuma-stop').click();
  await expect(row).toHaveAttribute('data-status', 'stopped', { timeout: 20_000 });
  await row.getByTestId('niuma-start').click();
  await expect.poll(async () => row.getAttribute('data-status'), { timeout: 20_000 }).not.toBe('stopped');

  // per-niuma config: prompt persist -> boss API effectiveConfig reflects it.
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

  // Team office room stays invisible to the boss (and direct read is 403).
  const detail = await apiFetch(hub, `/api/v1/agents/${niumaId}`);
  const officeRoomId = detail.body.data?.agent?.roomId;
  expect(officeRoomId).toBeTruthy();
  const rooms = await apiFetch(hub, `/api/v1/rooms?agentId=${niumaId}`);
  expect(rooms.status).toBe(200);
  expect((rooms.body.data.rooms || []).some((r) => r.room?.kind === 'office')).toBe(false);
  const officeRead = await apiFetch(hub, `/api/v1/rooms/${officeRoomId}/messages?afterSeq=0&limit=10`);
  expect(officeRead.status).toBe(403);

  const workers = await apiFetch(hub, `/api/v1/agents?leaderId=${leader.agentId}&role=niuma`);
  expect((workers.body.data.agents || []).some((a) => a.id === niumaId)).toBe(true);
});
