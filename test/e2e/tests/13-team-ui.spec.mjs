import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, openShell, uid } from '../helpers.mjs';

// B8/T2-UI (Stage 4): team management through the real UI — Leader config page
// (route `/agents/:id`, 5 sections with icon header actions), existing niuma
// rows (created by the leader / API; Boss UI has no create entry, feedback 052),
// stop / start, restart confirmation, per-niuma config save; persisted state
// is verified via the boss API. Office rooms are visible/readable by the boss (T6).
async function createNiumaApi(hub, leaderId, name) {
  const created = await apiFetch(hub, '/api/v1/agents', {
    method: 'POST',
    body: JSON.stringify({
      role: 'niuma',
      leaderId,
      name,
      runtime: 'fake',
      prompt: '负责 UI 测试执行与证据。',
    }),
  });
  expect(created.status).toBe(200);
  const agent = created.body.data?.agent;
  expect(agent?.id).toBeTruthy();
  const started = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agent.id)}/start`, {
    method: 'POST',
    body: '{}',
  });
  expect(started.status).toBe(200);
  return agent.id;
}

test('T2-UI leader config team panel manages niuma end to end', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('T2-UI 团队') });
  const workerName = uid('UI niuma');
  const createdId = await createNiumaApi(hub, leader.agentId, workerName);

  await openShell(page, { path: `/agents/${leader.agentId}` });
  const config = page.getByTestId('leader-config-panel');
  await expect(config).toBeVisible({ timeout: 20_000 });
  await expect(config).toHaveAttribute('data-agent-id', leader.agentId);
  // T4 header: icon-only restart/save actions keep accessible labels/titles.
  await expect(page.getByTestId('config-restart')).toHaveAttribute('title', /重启 Leader/);
  await expect(page.getByTestId('config-save')).toHaveAttribute('title', '保存配置');

  // Five config sections exist (01 basic .. 05 team); the team tab scrolls to
  // the inline team panel.
  for (const section of ['basic', 'prompt', 'skills', 'tools', 'team']) {
    await expect(page.getByTestId(`config-tab-${section}`)).toBeVisible();
  }
  await page.getByTestId('config-tab-team').click();
  await expect(page.getByTestId('team-panel')).toBeVisible();
  // Feedback 052: Boss has no UI entry to create a niuma.
  await expect(page.getByTestId('niuma-create')).toHaveCount(0);

  const row = page.getByTestId('niuma-row').filter({ hasText: workerName });
  await expect(row).toBeVisible({ timeout: 25_000 });
  const niumaId = await row.getAttribute('data-agent-id');
  expect(niumaId).toBe(createdId);

  // stop -> status stopped; start -> non-stopped
  await expect(row.getByTestId('niuma-stop')).toBeVisible({ timeout: 20_000 });
  await row.getByTestId('niuma-stop').click();
  await expect(row).toHaveAttribute('data-status', 'stopped', { timeout: 20_000 });
  await row.getByTestId('niuma-start').click();
  await expect.poll(async () => row.getAttribute('data-status'), { timeout: 20_000 }).not.toBe('stopped');

  // T4: restart asks for confirmation before restarting the niuma.
  await row.getByTestId('niuma-restart').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('niuma-restart-confirm').click();
  await expect(page.getByTestId('confirm-dialog')).toBeHidden({ timeout: 15_000 });
  await expect
    .poll(async () => row.getAttribute('data-status'), { timeout: 20_000 })
    .not.toBe('stopped');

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

  // Team office room is listed for the niuma and readable by the boss (T6).
  const detail = await apiFetch(hub, `/api/v1/agents/${niumaId}`);
  const officeRoomId = detail.body.data?.agent?.roomId;
  expect(officeRoomId).toBeTruthy();
  const rooms = await apiFetch(hub, `/api/v1/rooms?agentId=${niumaId}`);
  expect(rooms.status).toBe(200);
  const officeSummary = (rooms.body.data.rooms || []).find((r) => r.room?.id === officeRoomId);
  expect(officeSummary?.room?.kind).toBe('office');
  const officeRead = await apiFetch(hub, `/api/v1/rooms/${officeRoomId}/messages?afterSeq=0&limit=10`);
  expect(officeRead.status).toBe(200);

  const workers = await apiFetch(hub, `/api/v1/agents?leaderId=${leader.agentId}&role=niuma`);
  expect((workers.body.data.agents || []).some((a) => a.id === niumaId)).toBe(true);
});
