import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  getCoSApi,
  getRoomApi,
  hideCosChat,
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
  await hideCosChat(page);

  const row = page.locator(`[data-testid="leader-row"][data-room-kind="leader"][data-room-id="${leader.roomId}"]`);
  await expect(row).toBeVisible({ timeout: 25_000 });
  await row.click();
  await expect(page).toHaveURL(new RegExp(`/rooms/${leader.roomId}`), { timeout: 15_000 });
  const room = page.locator('section.room');
  const composer = room.getByTestId('chat-composer');
  await expect(composer).toBeVisible({ timeout: 20_000 });
  // Leader room header has no avatar (prototype rule) and the composer is wired.
  await expect(page.locator('.room-head .avatar')).toHaveCount(0);

  // Issue #96: selecting a row leaves the list in the narrow state. The inner
  // scrollport and the active row must flush with the aside's right edge and
  // must not overflow horizontally (the -12px gutter must not be clamped back).
  const aside = page.locator('aside.leader-index');
  const indexInner = page.locator('.leader-index-inner');
  const activeRow = page.locator('.leader-row.active');
  await expect(activeRow).toHaveCount(1);
  await expect
    .poll(
      async () => {
        const [a, i, r] = await Promise.all([
          aside.boundingBox(),
          indexInner.boundingBox(),
          activeRow.boundingBox(),
        ]);
        if (!a || !i || !r) return 9999;
        const asideRight = a.x + a.width;
        return Math.max(Math.abs(i.x + i.width - asideRight), Math.abs(r.x + r.width - asideRight));
      },
      { timeout: 10_000, message: 'room list column right edge flush with aside (#96)' },
    )
    .toBeLessThanOrEqual(1);
  const overflow = await indexInner.evaluate((el) => ({
    scrollWidth: el.scrollWidth,
    clientWidth: el.clientWidth,
  }));
  expect(overflow.scrollWidth).toBeLessThanOrEqual(overflow.clientWidth);

  const text = `你好，报个到 ${uid('ping')}`;
  await composer.fill(text);
  // Focusing the composer collapses the list into the narrow 72px rail; the
  // rail meta label must stay inside the inner scrollport (not clipped right).
  await expect(page.locator('.leader-layout')).toHaveClass(/is-open/);
  const railMeta = page.locator('.leader-row.active .leader-rail-meta');
  await expect
    .poll(
      async () => {
        const [a, i, m] = await Promise.all([
          aside.boundingBox(),
          indexInner.boundingBox(),
          railMeta.boundingBox(),
        ]);
        if (!a || !i || !m) return 9999;
        if (a.width > 74) return 9999; // wait for the rail collapse animation
        return m.x + m.width - (i.x + i.width);
      },
      { timeout: 10_000, message: 'rail meta stays inside the inner scrollport (#96)' },
    )
    .toBeLessThanOrEqual(1);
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
