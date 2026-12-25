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

// H4 regression (isolated hub, conversation-first): the active leader room
// holds the acceptance card, so that room is the only unread source. On
// `/acceptances` the Leader nav dot is visible before the queue outcome. A
// queue approve updates the card in place — the leader room stays open and
// unread (the queue never marks the whole conversation read) and the live
// `message.updated` event does not raise the unread count. Opening the leader
// room reads it and clears the live nav dot without a reload.
test('H4 isolated: queue approve keeps the unread leader room open; opening it clears the live Leader nav unread dot', async ({ page, isolatedHubs }) => {
  const iso = await isolatedHubs.start();
  const hub = iso.hub;

  await ensureOnboardingCompleted(hub);
  const leader = await createLeaderApi(hub, { name: uid('H4 未读隔离') });
  // Let any in-flight leader creation reply settle and mark the direct room
  // read (GET messages advances the Boss cursor).
  await waitForStableSeq(hub, leader.roomId, { quietMs: 800, timeout: 15_000 });
  // Clear any other unread rooms left by onboarding (e.g. the boss room) so
  // the global nav dot can only come from the card's leader room under test.
  const otherUnread = (await listRoomsApi(hub)).filter((entry) => entry.unreadCount > 0);
  for (const entry of otherUnread) await listMessagesApi(hub, entry.room.id);
  expect((await listRoomsApi(hub)).filter((entry) => entry.unreadCount > 0)).toEqual([]);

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
  expect(submitted.roomId).toBe(leader.roomId);

  // Archive the leader before Boss resolution. An accepted outcome sends the
  // leader a notice; a live fake runtime would answer in the leader room,
  // which is itself a legitimate unread source. Archived agents are skipped by
  // delivery, so the submitted card stays the only unread message.
  const archived = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(leader.agentId)}`, { method: 'DELETE' });
  expect(archived.status, JSON.stringify(archived.body)).toBe(200);

  const unreadBefore = (await listRoomsApi(hub))
    .filter((entry) => entry.unreadCount > 0)
    .map((entry) => entry.room?.id);
  expect(unreadBefore).toEqual([submitted.roomId]);
  expect((await getRoomApi(hub, submitted.roomId)).unreadCount).toBeGreaterThan(0);

  // Open directly on `/acceptances`: `/leaders` auto-opens the active leader
  // room (and would mark the acceptance card read) before the queue outcome.
  await openShell(page, { hub, path: '/acceptances' });
  await expect(page.getByTestId('acceptances-page')).toBeVisible({ timeout: 25_000 });
  const row = page.locator(`[data-testid="acceptance-queue-item"][data-acceptance-id="${submitted.acceptanceId}"]`);
  await expect(row).toBeVisible({ timeout: 20_000 });
  // Global nav dot: visible before approve, sourced only from the leader room.
  await expect(page.getByTestId('nav-leaders-unread')).toBeVisible({ timeout: 15_000 });

  await row.getByTestId('acceptance-queue-approve').click();
  await expect(page.getByTestId('confirm-dialog')).toBeVisible();
  await page.getByTestId('acceptance-queue-approve-note').fill('验收通过');
  await page.getByTestId('acceptance-queue-confirm-approve').click();
  await expect(row).toHaveCount(0, { timeout: 20_000 });

  // In-place card outcome: the leader room stays open and unread (the queue
  // never advances the Boss cursor over the whole conversation).
  await waitUntilApi(async () => {
    const room = await getRoomApi(hub, submitted.roomId);
    return room.room.status === 'open' && room.unreadCount > 0;
  }, { timeout: 15_000, message: 'leader room stays open + unread after queue approve' });
  const approved = await apiOK(hub, `/api/v1/requirements/${requirement.id}`);
  expect(approved.requirement.status).toBe('accepted');
  const stillUnread = (await listRoomsApi(hub)).filter((entry) => entry.unreadCount > 0);
  expect(stillUnread.map((entry) => entry.room?.id)).toEqual([submitted.roomId]);
  await expect(page.getByTestId('nav-leaders-unread')).toBeVisible();

  // Opening the leader room reads it (GET messages advances the Boss cursor):
  // the server unread clears and the live nav dot disappears without a reload.
  await page.getByTestId('nav-leaders').click();
  await expect(page).toHaveURL(/\/leaders$/, { timeout: 15_000 });
  await page.getByTestId('leader-toggle-archived').click();
  const leaderRow = page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`);
  await expect(leaderRow).toBeVisible({ timeout: 15_000 });
  await leaderRow.click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct$`), { timeout: 15_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('message-item').filter({ hasText: '唯一未读来源' }).first()).toBeVisible({ timeout: 20_000 });
  await waitUntilApi(async () => (await getRoomApi(hub, submitted.roomId)).unreadCount === 0, {
    timeout: 15_000,
    message: 'leader room unread clears after opening it',
  });
  await expect(page.getByTestId('nav-leaders-unread')).toHaveCount(0, { timeout: 15_000 });
  expect((await listRoomsApi(hub)).filter((entry) => entry.unreadCount > 0)).toEqual([]);

  // The card itself was updated in place: approved with the note, one card
  // message only, and no separate decision line in the conversation.
  const msgs = await listMessagesApi(hub, submitted.roomId);
  const card = msgs.find((m) => m.id === submitted.messageId);
  expect(card?.card?.status).toBe('approved');
  expect(card?.card?.note).toBe('验收通过');
  expect(card?.data?.decision).toBe('approved');
  expect(msgs.filter((m) => m.kind === 'acceptance')).toHaveLength(1);
  expect(msgs.filter((m) => m.kind === 'decision')).toEqual([]);
});
