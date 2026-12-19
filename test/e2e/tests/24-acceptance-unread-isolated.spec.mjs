import { test, expect } from '../fixtures/isolated-hub.mjs';
import {
  apiFetch,
  apiOK,
  createLeaderApi,
  ensureOnboardingCompleted,
  getRoomApi,
  listMessagesApi,
  listRoomsApi,
  mcpTool,
  openShell,
  uid,
  waitForStableSeq,
  waitUntilApi,
} from '../helpers.mjs';

// H4 regression (isolated hub): the shared suite hub accumulates unread DIRECT
// leader rooms from earlier specs (01–04), so the global `nav-leaders-unread`
// dot cannot be asserted on it. This fresh hub leaves exactly one unread room —
// the legacy acceptance room — and verifies:
//   1. `nav-leaders-unread` is visible before approve (the room is never opened
//      from the UI, so only the queue outcome can mark it read);
//   2. approving from `/acceptances` clears the server `unreadCount` to 0 AND
//      clears the live nav dot through SSE (no reload), covering the local
//      `room.closed` / late `message.updated` handling in the rooms store.
test('H4 isolated: queue approve clears the live Leader nav unread dot', async ({ page, isolatedHubs }) => {
  const iso = await isolatedHubs.start();
  const hub = iso.hub;

  await ensureOnboardingCompleted(hub);
  const leader = await createLeaderApi(hub, { name: uid('H4 未读隔离') });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('H4 未读隔离项目') });
  const requirement = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: uid('H4 未读隔离需求'),
    goal: 'g',
    acceptance: 'a',
  });
  const submitted = await mcpTool(hub, leader.token, 'acceptance_submit', {
    requirementId: requirement.id,
    summary: '唯一未读来源',
    howVerified: 'go test ./...',
    evidence: ['commit:isolated-unread'],
  });
  expect(submitted.roomId).toBeTruthy();

  // Archive the leader before Boss resolution. An accepted outcome would send
  // the leader a notice; a live fake runtime would answer in the direct room,
  // which is itself a legitimate unread source. Archived agents are skipped by
  // delivery, so the legacy acceptance room stays the only possible unread.
  const archived = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(leader.agentId)}`, { method: 'DELETE' });
  expect(archived.status, JSON.stringify(archived.body)).toBe(200);

  // Let any in-flight leader creation reply settle and mark the direct room
  // read (the wait helper reads messages, which advances the Boss cursor).
  await waitForStableSeq(hub, leader.roomId, { quietMs: 800, timeout: 15_000 });
  // Clear any other non-acceptance unread room left by onboarding (e.g. a
  // secretary/leader notice) so the global nav dot can only come from the
  // acceptance room under test. Never read the acceptance room itself.
  const otherUnread = (await listRoomsApi(hub)).filter(
    (entry) => entry.unreadCount > 0 && entry.room?.id !== submitted.roomId,
  );
  for (const entry of otherUnread) await listMessagesApi(hub, entry.room.id);

  const unreadBefore = (await listRoomsApi(hub))
    .filter((entry) => entry.unreadCount > 0)
    .map((entry) => entry.room?.id);
  expect(unreadBefore).toEqual([submitted.roomId]);
  expect((await getRoomApi(hub, submitted.roomId)).unreadCount).toBeGreaterThan(0);

  await openShell(page, { hub, path: '/acceptances' });
  await expect(page.getByTestId('acceptances-page')).toBeVisible({ timeout: 25_000 });
  const row = page.locator(`[data-testid="acceptance-queue-item"][data-acceptance-id="${submitted.acceptanceId}"]`);
  await expect(row).toBeVisible({ timeout: 20_000 });
  // Global nav dot: visible before approve, sourced only from the acceptance room.
  await expect(page.getByTestId('nav-leaders-unread')).toBeVisible({ timeout: 15_000 });

  await row.getByTestId('acceptance-queue-approve').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('acceptance-queue-confirm-approve').click();
  await expect(row).toHaveCount(0, { timeout: 20_000 });

  // Server projection cleared, and the live SSE local clear must drop the dot
  // without a reload.
  await waitUntilApi(async () => (await getRoomApi(hub, submitted.roomId)).unreadCount === 0, {
    timeout: 15_000,
    message: 'acceptance room unreadCount cleared after queue approve',
  });
  await expect(page.getByTestId('nav-leaders-unread')).toHaveCount(0, { timeout: 15_000 });

  // Stay clear: no late message update / direct-room notice re-lights the dot.
  await page.waitForTimeout(600);
  expect((await listRoomsApi(hub)).filter((entry) => entry.unreadCount > 0)).toEqual([]);
  await expect(page.getByTestId('nav-leaders-unread')).toHaveCount(0);

  const approved = await apiOK(hub, `/api/v1/requirements/${requirement.id}`);
  expect(approved.requirement.status).toBe('accepted');
});
