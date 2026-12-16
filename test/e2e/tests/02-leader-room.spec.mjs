import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  getRoomApi,
  hubState,
  listMessagesApi,
  listSitesApi,
  openShell,
  uid,
  waitForStableSeq,
  waitUntilApi,
} from '../helpers.mjs';

// E2 (rewritten): leader room `/leaders/:id/direct` — boss sends a message,
// the fake runtime replies through the real delivery → MCP room_say → SSE
// path. The room also contains the Secretary, so the fake runtime replies
// once for the leader and once for the Secretary; the echo guard must stop
// any ping-pong after the first round.
test('E2 leader room: message reaches fake leader + secretary, replies arrive live and echo is bounded', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E2 Leader') });

  await openShell(page);
  const row = page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`);
  await expect(row).toBeVisible({ timeout: 25_000 });
  await row.click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  // Leader room header has no avatar (prototype rule) and the composer is wired.
  await expect(page.locator('.room-head .avatar')).toHaveCount(0);

  const text = `你好，报个到 ${uid('ping')}`;
  await page.getByTestId('chat-composer').fill(text);
  await page.getByTestId('chat-send').click();
  await expect(page.getByTestId('message-item').filter({ hasText: text })).toBeVisible({ timeout: 20_000 });

  // Leader reply + Secretary reply both arrive over SSE (no reload).
  await waitUntilApi(async () => {
    const messages = await listMessagesApi(hub, leader.roomId);
    const leaderReply = messages.some((m) => m.authorKind === 'leader' && (m.text || '').includes('收到:'));
    const secretaryReply = messages.some((m) => m.authorKind === 'secretary' && (m.text || '').includes('收到:'));
    return leaderReply && secretaryReply;
  }, { timeout: 25_000, message: 'leader + secretary fake replies' });

  const received = page.getByTestId('message-item').filter({ hasText: '收到:' });
  await expect(received.first()).toBeVisible({ timeout: 20_000 });
  await expect.poll(async () => received.count(), { timeout: 20_000 }).toBeGreaterThanOrEqual(2);

  // Echo guard: after the first round the room seq must stop growing.
  const stable = await waitForStableSeq(hub, leader.roomId, { quietMs: 2200, timeout: 15_000 });
  const messages = await listMessagesApi(hub, leader.roomId);
  const seqs = messages.map((m) => m.seq);
  expect(seqs.length).toBeGreaterThanOrEqual(3);
  expect(seqs).toEqual([...seqs].sort((a, b) => a - b));
  expect(messages.some((m) => m.authorKind === 'boss' && (m.text || '').includes(text))).toBe(true);
  expect(messages.some((m) => m.authorKind === 'leader')).toBe(true);
  expect(messages.some((m) => m.authorKind === 'secretary')).toBe(true);
  // Bounded: the old infinite ping-pong reached 160+ messages in a minute.
  expect(stable).toBeLessThanOrEqual(12);
  expect(messages.length).toBeLessThanOrEqual(12);

  // Persisted projections: agent lastMessage, room kind, site follows the send.
  const detail = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
  expect(detail.status).toBe(200);
  expect(detail.body.data.agent.lastMessage || '').toContain('收到:');
  const room = await getRoomApi(hub, leader.roomId);
  expect(room.room.kind).toBe('leader');
  const sites = await listSitesApi(hub);
  const boss = sites.find((s) => s.agentId === 'boss');
  const secretary = sites.find((s) => s.agentId === 'secretary');
  expect(boss.currentRoomId).toBe(leader.roomId);
  expect(secretary.currentRoomId).toBe(leader.roomId);

  // No /todos endpoint survives CR-004.
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  expect(todos.status).toBe(404);
});
