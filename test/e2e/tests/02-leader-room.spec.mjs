import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  getCoSApi,
  getRoomApi,
  hubState,
  listMessagesApi,
  openShell,
  uid,
  waitForStableSeq,
  waitUntilApi,
} from '../helpers.mjs';

function plainText(message) {
  if (!message) return '';
  if (typeof message.text === 'string' && message.text.trim()) return message.text;
  const parts = Array.isArray(message.content) ? message.content : [];
  return parts
    .map((part) => {
      if (typeof part === 'string') return part;
      if (part && typeof part === 'object' && typeof part.text === 'string') return part.text;
      return '';
    })
    .join(' ')
    .trim();
}

// E2 (rewritten): leader room `/rooms/:roomId` — Boss sends a message
// (rendered through the CoS identity with a Boss badge, per P1 F13), the fake
// runtime replies through the real delivery → MCP room_say → SSE path; the
// echo guard must stop any ping-pong after the first round.
test('E2 leader room: Boss message shows as CoS with Boss badge, fake leader echoes live and echo is bounded', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E2 Leader') });

  await openShell(page);
  const collapse = page.locator('[data-testid="cos-chat"] [data-testid="cos-chat-collapse"]');
  if (await collapse.isVisible().catch(() => false)) await collapse.click();

  const row = page.locator(`[data-testid="leader-row"][data-room-kind="leader"][data-room-id="${leader.roomId}"]`);
  await expect(row).toBeVisible({ timeout: 25_000 });
  await row.click();
  await expect(page).toHaveURL(new RegExp(`/rooms/${leader.roomId}`), { timeout: 15_000 });
  const room = page.locator('section.room');
  const composer = room.getByTestId('chat-composer');
  await expect(composer).toBeVisible({ timeout: 20_000 });
  // Leader room header has no avatar (prototype rule) and the composer is wired.
  await expect(page.locator('.room-head .avatar')).toHaveCount(0);

  const text = `你好，报个到 ${uid('ping')}`;
  await composer.fill(text);
  await room.getByTestId('chat-send').click();
  const sentBubble = room.getByTestId('message-item').filter({ hasText: text }).first();
  await expect(sentBubble).toBeVisible({ timeout: 20_000 });

  // Boss speaks through the CoS identity in a Leader room; the Boss badge
  // marks the message as Boss-authored (P1 F13).
  const cos = await getCoSApi(hub);
  const cosName = cos?.agent?.name || cos?.name || '';
  await expect(sentBubble.getByTestId('boss-authored-badge')).toHaveText('Boss');
  if (cosName) await expect(sentBubble.locator('.msg-author-name')).toHaveText(cosName);

  // Fake leader reply arrives over SSE (no reload).
  await waitUntilApi(async () => {
    const messages = await listMessagesApi(hub, leader.roomId);
    return messages.some((m) => m.authorKind === 'leader' && plainText(m).includes('收到:'));
  }, { timeout: 25_000, message: 'leader fake reply' });

  const received = room.getByTestId('message-item').filter({ hasText: '收到:' });
  await expect(received.first()).toBeVisible({ timeout: 20_000 });

  // Echo guard: after the first round the room seq must stop growing.
  const stable = await waitForStableSeq(hub, leader.roomId, { quietMs: 2200, timeout: 15_000 });
  const messages = await listMessagesApi(hub, leader.roomId);
  const seqs = messages.map((m) => m.seq);
  expect(seqs.length).toBeGreaterThanOrEqual(2);
  expect(seqs).toEqual([...seqs].sort((a, b) => a - b));
  const bossMsg = messages.find((m) => m.bossAuthored === true && plainText(m).includes(text));
  expect(bossMsg).toBeTruthy();
  expect(bossMsg.authorKind).toBe('cos');
  expect(messages.some((m) => m.authorKind === 'leader' && plainText(m).includes('收到:'))).toBe(true);
  // Bounded: the old infinite ping-pong reached 160+ messages in a minute.
  expect(stable).toBeLessThanOrEqual(12);
  expect(messages.length).toBeLessThanOrEqual(12);

  // Persisted projections: agent lastMessage and room kind.
  const detail = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
  expect(detail.status).toBe(200);
  expect(detail.body.data.agent.lastMessage || '').toContain('收到:');
  const roomDetail = await getRoomApi(hub, leader.roomId);
  expect(roomDetail.room.kind).toBe('leader');

  // No /todos endpoint survives CR-004.
  const todos = await apiFetch(hub, '/api/v1/todos?status=all');
  expect(todos.status).toBe(404);
});
